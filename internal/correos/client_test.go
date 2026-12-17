package correos

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientTrack(t *testing.T) {
	t.Run("found parcel in array envelope", func(t *testing.T) {
		var gotPath, gotQuery, gotUA string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotQuery = r.URL.RawQuery
			gotUA = r.Header.Get("User-Agent")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8") // verify content-type tolerance
			_, _ = w.Write([]byte(`[{
				"codEnvio": "PQ4F7G0712345670128001A",
				"peso": "500",
				"error": {"codError": "0", "desError": "OK"},
				"eventos": [
					{"codEvento": "A010000V", "fecEvento": "16/12/2026", "horEvento": "12:00:00", "desTextoResumen": "Admitido"},
					{"codEvento": "I010000V", "fecEvento": "17/12/2026", "horEvento": "10:05:00", "desTextoResumen": "Entregado"}
				]
			}]`))
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		parcel, err := c.Track(context.Background(), " pq4f7g0712345670128001a ", TrackOptions{Lang: "EN", LastOnly: true})
		if err != nil {
			t.Fatalf("Track() unexpected error: %v", err)
		}

		if gotPath != "/canonico/eventos_envio_servicio/PQ4F7G0712345670128001A" {
			t.Fatalf("request path = %q", gotPath)
		}
		if !strings.Contains(gotQuery, "codAplicacion=60") ||
			!strings.Contains(gotQuery, "codCanal=3") ||
			!strings.Contains(gotQuery, "codIdioma=EN") ||
			!strings.Contains(gotQuery, "indUltEvento=S") {
			t.Fatalf("unexpected query: %q", gotQuery)
		}
		if !strings.HasPrefix(gotUA, "correos-cli/") {
			t.Fatalf("unexpected User-Agent: %q", gotUA)
		}
		if parcel.Status != StatusDelivered || !parcel.Delivered {
			t.Fatalf("unexpected parcel status: %+v", parcel)
		}
	})

	t.Run("not found codError 3 on HTTP 200", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{"codEnvio":"PQ0011223344ES","eventos":null,"error":{"codError":"3","desError":"Sin Trazabilidad en Minerva."}}]`))
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		_, err := c.Track(context.Background(), "PQ0011223344ES", TrackOptions{})
		var nf *NotFoundError
		if !errors.As(err, &nf) {
			t.Fatalf("expected *NotFoundError, got %T (%v)", err, err)
		}
		if nf.ErrorCode != "3" || nf.TrackingCode != "PQ0011223344ES" {
			t.Fatalf("unexpected NotFoundError: %+v", nf)
		}
	})

	t.Run("bare object envelope accepted", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"codEnvio":"PQ0011223344ES","eventos":null,"error":{"codError":"3","desError":"Sin Trazabilidad en Minerva."}}`))
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		_, err := c.Track(context.Background(), "PQ0011223344ES", TrackOptions{})
		var nf *NotFoundError
		if !errors.As(err, &nf) {
			t.Fatalf("expected *NotFoundError, got %T (%v)", err, err)
		}
	})

	t.Run("invalid tracking code fails validation before HTTP call", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		for _, bad := range []string{"", "   ", "../etc/passwd", "ABC DEF", "PQ?foo=bar"} {
			_, err := c.Track(context.Background(), bad, TrackOptions{})
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("Track(%q): expected *ValidationError, got %T (%v)", bad, err, err)
			}
		}
		if calls.Load() != 0 {
			t.Fatalf("expected 0 HTTP calls on invalid codes, got %d", calls.Load())
		}
	})

	t.Run("transient 503 retries once and succeeds", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`[{"codEnvio":"PQRETRY01","error":{"codError":"0","desError":"OK"},"eventos":[{"codEvento":"I010000V","fecEvento":"17/12/2026","horEvento":"12:00:00","desTextoResumen":"Entregado"}]}]`))
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
		p, err := c.Track(context.Background(), "PQRETRY01", TrackOptions{})
		if err != nil {
			t.Fatalf("expected retry to succeed, got %v", err)
		}
		if calls.Load() != 2 || p.Status != StatusDelivered {
			t.Fatalf("calls=%d status=%s, want calls=2 delivered", calls.Load(), p.Status)
		}
	})

	t.Run("403 and 429 stop immediately without retrying", func(t *testing.T) {
		for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(status)
			}))
			c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
			_, err := c.Track(context.Background(), "PQBLOCK01", TrackOptions{})
			srv.Close()

			var ue *UpstreamError
			if !errors.As(err, &ue) {
				t.Fatalf("status %d: expected *UpstreamError, got %T (%v)", status, err, err)
			}
			if calls.Load() != 1 {
				t.Fatalf("status %d: expected 1 attempt (no retry), got %d", status, calls.Load())
			}
			if !ue.Blocked || ue.StatusCode != status {
				t.Fatalf("status %d: expected Blocked=true StatusCode=%d, got %+v", status, status, ue)
			}
		}
	})

	t.Run("HTTP 503 returns UpstreamError", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
		_, err := c.Track(context.Background(), "PQ0011223344ES", TrackOptions{})
		var ue *UpstreamError
		if !errors.As(err, &ue) {
			t.Fatalf("expected *UpstreamError, got %T (%v)", err, err)
		}
		if ue.StatusCode != http.StatusServiceUnavailable || calls.Load() != 2 {
			t.Fatalf("StatusCode=%d calls=%d, want 503 and 2 attempts", ue.StatusCode, calls.Load())
		}
	})

	t.Run("numeric peso/dimensions/codError and desTextoAmpliado deserialize cleanly", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{
				"codEnvio": "PQNUMERIC01",
				"peso": 380,
				"largo": 24,
				"ancho": 22,
				"alto": 13,
				"error": {"codError": 0, "desError": "OK"},
				"eventos": [
					{
						"codEvento": "H010930R",
						"fecEvento": "17/12/2026",
						"horEvento": "11:00:00",
						"desTextoResumen": "Realizado intento de entrega",
						"desTextoAmpliado": "Envío de tamaño superior al buzón."
					}
				]
			}]`))
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		parcel, err := c.Track(context.Background(), "PQNUMERIC01", TrackOptions{})
		if err != nil {
			t.Fatalf("Track() unexpected error: %v", err)
		}
		if parcel.WeightGrams == nil || *parcel.WeightGrams != 380 {
			t.Fatalf("WeightGrams = %v, want 380", parcel.WeightGrams)
		}
		if parcel.Dimensions == nil || parcel.Dimensions.Text != "24 x 22 x 13 cm" {
			t.Fatalf("Dimensions = %+v, want 24 x 22 x 13 cm", parcel.Dimensions)
		}
		if parcel.LatestEvent == nil || parcel.LatestEvent.Detail != "Envío de tamaño superior al buzón." {
			t.Fatalf("LatestEvent.Detail = %+v, want desTextoAmpliado text", parcel.LatestEvent)
		}
	})

	t.Run("numeric codError 3 returns NotFoundError", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{"codEnvio":"PQNUMMISS","eventos":null,"error":{"codError":3,"desError":"Sin Trazabilidad en Minerva."}}]`))
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		_, err := c.Track(context.Background(), "PQNUMMISS", TrackOptions{})
		var nf *NotFoundError
		if !errors.As(err, &nf) || nf.ErrorCode != "3" {
			t.Fatalf("expected *NotFoundError codError=3, got %T (%v)", err, err)
		}
	})

	t.Run("malformed JSON or missing error envelope returns UpstreamError", func(t *testing.T) {
		for _, body := range []string{"not-json", "[]", `[{"codEnvio":"PQ1"}]`} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
			_, err := c.Track(context.Background(), "PQ0011223344ES", TrackOptions{})
			srv.Close()
			var ue *UpstreamError
			if !errors.As(err, &ue) {
				t.Fatalf("body %q: expected *UpstreamError, got %T (%v)", body, err, err)
			}
		}
	})
}

func TestClientTrackBatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/OK001"):
			_, _ = w.Write([]byte(`[{"codEnvio":"OK001","error":{"codError":"0","desError":"OK"},"eventos":[{"codEvento":"X080000V","fecEvento":"17/12/2026","horEvento":"09:00:00","desTextoResumen":"En reparto"}]}]`))
		case strings.HasSuffix(r.URL.Path, "/MISS002"):
			_, _ = w.Write([]byte(`[{"codEnvio":"MISS002","error":{"codError":"3","desError":"Sin Trazabilidad en Minerva."}}]`))
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithBatchDelay(0))
	res := c.TrackBatch(context.Background(), []string{"OK001", "MISS002", "ERR003"}, TrackOptions{})

	if len(res.Results) != 3 {
		t.Fatalf("len(Results) = %d, want 3", len(res.Results))
	}
	if res.Summary.Total != 3 || res.Summary.Found != 1 || res.Summary.NotFound != 1 || res.Summary.Errors != 1 {
		t.Fatalf("unexpected summary: %+v", res.Summary)
	}
	if !res.Results[0].Found || res.Results[0].Parcel == nil || res.Results[0].Parcel.Carrier != CarrierCorreosExpress {
		t.Fatalf("result[0] mismatch: %+v", res.Results[0])
	}
	if res.Results[1].Found || res.Results[1].Error == nil || res.Results[1].Error.Code != "not_found" {
		t.Fatalf("result[1] mismatch: %+v", res.Results[1])
	}
	if res.Results[2].Found || res.Results[2].Error == nil || res.Results[2].Error.Code != "upstream_error" {
		t.Fatalf("result[2] mismatch: %+v", res.Results[2])
	}
}

func TestClientAuditRegressionsC1C2(t *testing.T) {
	t.Run("C1 cross-origin redirect blocked without leaking tracking code in Referer", func(t *testing.T) {
		second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("cross-origin host contacted with Referer=%q", r.Header.Get("Referer"))
			w.WriteHeader(http.StatusOK)
		}))
		defer second.Close()

		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, second.URL+"/leak", http.StatusFound)
		}))
		defer first.Close()

		c := NewClient(WithBaseURL(first.URL), WithHTTPClient(first.Client()), WithRetryDelay(0))
		_, err := c.Track(context.Background(), "AUDIT123", TrackOptions{})
		if err == nil || !strings.Contains(err.Error(), "cross-origin redirect") {
			t.Fatalf("expected cross-origin redirect block, got %v", err)
		}
	})

	t.Run("C2 batch stops immediately after first 429 or 403 block", func(t *testing.T) {
		for _, status := range []int{http.StatusTooManyRequests, http.StatusForbidden} {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(status)
			}))
			c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithBatchDelay(0), WithRetryDelay(0))
			res := c.TrackBatch(context.Background(), []string{"TEST1", "TEST2", "TEST3"}, TrackOptions{})
			srv.Close()

			if calls.Load() != 1 {
				t.Fatalf("status %d: expected exactly 1 HTTP request total for 3-item batch, got %d", status, calls.Load())
			}
			if !res.Summary.Blocked || res.Summary.Skipped != 2 || res.Summary.Errors != 3 || res.Summary.RetryAfter != "60" {
				t.Fatalf("status %d: unexpected summary: %+v", status, res.Summary)
			}
			if res.Results[1].Error == nil || res.Results[1].Error.Code != "blocked_skipped" {
				t.Fatalf("status %d: expected blocked_skipped for remaining items: %+v", status, res.Results[1])
			}
		}
	})

	t.Run("non-3 codError returns UpstreamError instead of NotFoundError", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			_, _ = w.Write([]byte(`[{"codEnvio":"PQ001","error":{"codError":"99","desError":"Error interno Minerva"}}]`))
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
		_, err := c.Track(context.Background(), "PQ001", TrackOptions{})
		var ue *UpstreamError
		if !errors.As(err, &ue) || calls.Load() != 1 {
			t.Fatalf("expected non-retried *UpstreamError for codError=99, got calls=%d err=%T (%v)", calls.Load(), err, err)
		}
	})

	t.Run("unparseable event date in Track fails with UpstreamError without retry", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			_, _ = w.Write([]byte(`[{"codEnvio":"PQ001","error":{"codError":"0","desError":"OK"},"eventos":[{"codEvento":"I01H210V","fecEvento":"2026-12-16","horEvento":"13:12:42","desTextoResumen":"Entregado"}]}]`))
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
		_, err := c.Track(context.Background(), "PQ001", TrackOptions{})
		var ue *UpstreamError
		if !errors.As(err, &ue) || calls.Load() != 1 {
			t.Fatalf("expected non-retried *UpstreamError for unparseable event date, got calls=%d err=%T (%v)", calls.Load(), err, err)
		}
	})
}

func TestClientTrackLive(t *testing.T) {
	if testing.Short() || os.Getenv("CORREOS_LIVE") != "1" {
		t.Skip("set CORREOS_LIVE=1 and omit -short to run live Correos endpoint check")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	c := NewClient()
	_, err := c.Track(ctx, "PQ0011223344ES", TrackOptions{Lang: "ES"})
	var nf *NotFoundError
	if !errors.As(err, &nf) {
		t.Fatalf("expected live *NotFoundError for synthetic code, got %T (%v)", err, err)
	}
}
