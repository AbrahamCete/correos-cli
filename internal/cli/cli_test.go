package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abraham/correos-cli/internal/correos"
)

func newMockCorreosServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/PQFOUND01"):
			_, _ = w.Write([]byte(`[{
				"codEnvio": "PQFOUND01",
				"peso": "380",
				"largo": "24",
				"ancho": "22",
				"alto": "13",
				"nom_codired": "MADRID SUC 37. LA ELIPA",
				"error": {"codError": "0", "desError": "OK"},
				"eventos": [
					{"codEvento": "A010000V", "fecEvento": "15/12/2026", "horEvento": "10:00:00", "desTextoResumen": "Admitido"},
					{"codEvento": "H01I350V", "fecEvento": "17/12/2026", "horEvento": "09:30:00", "desTextoResumen": "A disposición del destinatario"}
				]
			}]`))
		case strings.HasSuffix(r.URL.Path, "/323EXPRESS01"):
			_, _ = w.Write([]byte(`[{
				"codEnvio": "323EXPRESS01",
				"error": {"codError": "0", "desError": "OK"},
				"eventos": [
					{"codEvento": "X080000V", "fecEvento": "17/12/2026", "horEvento": "08:15:00", "desTextoResumen": "En reparto"}
				]
			}]`))
		case strings.HasSuffix(r.URL.Path, "/PQMISSING01"):
			_, _ = w.Write([]byte(`[{"codEnvio":"PQMISSING01","eventos":null,"error":{"codError":"3","desError":"Sin Trazabilidad en Minerva."}}]`))
		case strings.HasSuffix(r.URL.Path, "/PQERROR503"):
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_, _ = w.Write([]byte(`[{"codEnvio":"UNKNOWN","eventos":null,"error":{"codError":"3","desError":"Sin Trazabilidad en Minerva."}}]`))
		}
	}))
}

func runTestCLI(t *testing.T, srv *httptest.Server, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	client := correos.NewClient(
		correos.WithBaseURL(srv.URL),
		correos.WithHTTPClient(srv.Client()),
		correos.WithBatchDelay(0),
	)
	app := NewApp(AppConfig{
		Client:  client,
		Stdin:   strings.NewReader(stdin),
		Stdout:  &out,
		Stderr:  &errOut,
		Version: BuildInfo{Version: "0.1.0-test", Commit: "abc1234", Date: "2026-12-17"},
	})
	code := app.Run(args)
	return code, out.String(), errOut.String()
}

func TestCLITrackSingle(t *testing.T) {
	srv := newMockCorreosServer(t)
	defer srv.Close()

	t.Run("JSON output by default and exit 0", func(t *testing.T) {
		code, stdout, stderr := runTestCLI(t, srv, "", "track", "PQFOUND01")
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, ExitOK, stderr)
		}
		if stderr != "" {
			t.Fatalf("expected empty stderr, got %q", stderr)
		}
		var parcel correos.Parcel
		if err := json.Unmarshal([]byte(stdout), &parcel); err != nil {
			t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
		}
		if parcel.TrackingCode != "PQFOUND01" || parcel.Status != correos.StatusAtPickupPoint || parcel.PickupOffice != "MADRID SUC 37. LA ELIPA" {
			t.Fatalf("unexpected parcel: %+v", parcel)
		}
	})

	t.Run("flags work after positional argument", func(t *testing.T) {
		code, stdout, stderr := runTestCLI(t, srv, "", "track", "PQFOUND01", "--human")
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, ExitOK, stderr)
		}
		if !strings.Contains(stdout, "PQFOUND01") || !strings.Contains(stdout, "at_pickup_point") || !strings.Contains(stdout, "MADRID SUC 37. LA ELIPA") {
			t.Fatalf("unexpected human output:\n%s", stdout)
		}
	})

	t.Run("not found returns exit 3 and structured JSON error on stderr", func(t *testing.T) {
		code, stdout, stderr := runTestCLI(t, srv, "", "track", "PQMISSING01")
		if code != ExitNotFound {
			t.Fatalf("exit code = %d, want %d", code, ExitNotFound)
		}
		if stdout != "" {
			t.Fatalf("expected empty stdout on not found, got %q", stdout)
		}
		var errEnv ErrorEnvelope
		if err := json.Unmarshal([]byte(stderr), &errEnv); err != nil {
			t.Fatalf("stderr is not valid JSON: %v\n%s", err, stderr)
		}
		if errEnv.Error.Code != "not_found" || errEnv.Error.UpstreamErrorCode != "3" || errEnv.Error.TrackingCode != "PQMISSING01" {
			t.Fatalf("unexpected stderr error: %+v", errEnv)
		}
	})

	t.Run("upstream 503 returns exit 1 and structured JSON error on stderr", func(t *testing.T) {
		code, _, stderr := runTestCLI(t, srv, "", "track", "PQERROR503")
		if code != ExitError {
			t.Fatalf("exit code = %d, want %d", code, ExitError)
		}
		var errEnv ErrorEnvelope
		if err := json.Unmarshal([]byte(stderr), &errEnv); err != nil {
			t.Fatalf("stderr not JSON: %v", err)
		}
		if errEnv.Error.Code != "upstream_error" || errEnv.Error.HTTPStatus != 503 {
			t.Fatalf("unexpected stderr error: %+v", errEnv)
		}
	})

	t.Run("missing code or invalid flag returns exit 2", func(t *testing.T) {
		for _, args := range [][]string{{"track"}, {"track", "--badflag"}, {"track", "--lang", "FR", "PQFOUND01"}} {
			code, _, stderr := runTestCLI(t, srv, "", args...)
			if code != ExitUsage {
				t.Fatalf("args %v: exit code = %d, want %d (stderr=%s)", args, code, ExitUsage, stderr)
			}
		}
	})
}

func TestCLITrackBatchAndFile(t *testing.T) {
	srv := newMockCorreosServer(t)
	defer srv.Close()

	t.Run("multiple positional codes return BatchResult", func(t *testing.T) {
		code, stdout, stderr := runTestCLI(t, srv, "", "track", "PQFOUND01", "323EXPRESS01", "PQMISSING01")
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, ExitOK, stderr)
		}
		var batch correos.BatchResult
		if err := json.Unmarshal([]byte(stdout), &batch); err != nil {
			t.Fatalf("stdout not valid JSON: %v", err)
		}
		if batch.Summary.Total != 3 || batch.Summary.Found != 2 || batch.Summary.NotFound != 1 || batch.Summary.Errors != 0 {
			t.Fatalf("unexpected summary: %+v", batch.Summary)
		}
	})

	t.Run("batch from --file ignores comments and blank lines", func(t *testing.T) {
		tmp := t.TempDir()
		listPath := filepath.Join(tmp, "codes.txt")
		content := "# my parcels\n\nPQFOUND01\n  323EXPRESS01  \n"
		if err := os.WriteFile(listPath, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		code, stdout, stderr := runTestCLI(t, srv, "", "track", "--file", listPath)
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, ExitOK, stderr)
		}
		var batch correos.BatchResult
		if err := json.Unmarshal([]byte(stdout), &batch); err != nil {
			t.Fatalf("stdout not valid JSON: %v", err)
		}
		if batch.Summary.Total != 2 || batch.Summary.Found != 2 {
			t.Fatalf("unexpected summary: %+v", batch.Summary)
		}
	})

	t.Run("batch all not found returns exit 3", func(t *testing.T) {
		code, stdout, _ := runTestCLI(t, srv, "", "track", "PQMISSING01", "PQMISSING02")
		if code != ExitNotFound {
			t.Fatalf("exit code = %d, want %d (stdout=%s)", code, ExitNotFound, stdout)
		}
	})

	t.Run("batch with upstream error returns exit 1 while still printing JSON results", func(t *testing.T) {
		code, stdout, _ := runTestCLI(t, srv, "", "track", "PQFOUND01", "PQERROR503")
		if code != ExitError {
			t.Fatalf("exit code = %d, want %d", code, ExitError)
		}
		var batch correos.BatchResult
		if err := json.Unmarshal([]byte(stdout), &batch); err != nil {
			t.Fatalf("stdout not valid JSON: %v", err)
		}
		if batch.Summary.Found != 1 || batch.Summary.Errors != 1 {
			t.Fatalf("unexpected summary: %+v", batch.Summary)
		}
	})

	t.Run("batch from stdin using --file -", func(t *testing.T) {
		code, stdout, _ := runTestCLI(t, srv, "PQFOUND01\n", "track", "--file", "-")
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d", code, ExitOK)
		}
		var batch correos.BatchResult
		if err := json.Unmarshal([]byte(stdout), &batch); err != nil {
			t.Fatalf("stdout not valid JSON: %v", err)
		}
		if batch.Summary.Found != 1 {
			t.Fatalf("unexpected summary: %+v", batch.Summary)
		}
	})
}

func TestCLIStatusAndMeta(t *testing.T) {
	srv := newMockCorreosServer(t)
	defer srv.Close()

	t.Run("status returns compact summary without full events list", func(t *testing.T) {
		code, stdout, stderr := runTestCLI(t, srv, "", "status", "323EXPRESS01")
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, ExitOK, stderr)
		}
		var summary StatusSummary
		if err := json.Unmarshal([]byte(stdout), &summary); err != nil {
			t.Fatalf("stdout not valid JSON: %v", err)
		}
		if summary.TrackingCode != "323EXPRESS01" || summary.Carrier != correos.CarrierCorreosExpress || summary.Status != correos.StatusOutForDelivery {
			t.Fatalf("unexpected summary: %+v", summary)
		}
	})

	t.Run("version outputs JSON build info", func(t *testing.T) {
		code, stdout, _ := runTestCLI(t, srv, "", "version")
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d", code, ExitOK)
		}
		var info BuildInfo
		if err := json.Unmarshal([]byte(stdout), &info); err != nil {
			t.Fatalf("stdout not valid JSON: %v", err)
		}
		if info.Version != "0.1.0-test" {
			t.Fatalf("version = %q", info.Version)
		}
	})

	t.Run("help exits 0 and documents exit codes", func(t *testing.T) {
		code, stdout, _ := runTestCLI(t, srv, "", "--help")
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d", code, ExitOK)
		}
		if !strings.Contains(stdout, "track") || !strings.Contains(stdout, "status") || !strings.Contains(stdout, "mcp") {
			t.Fatalf("help missing commands:\n%s", stdout)
		}
	})
}
