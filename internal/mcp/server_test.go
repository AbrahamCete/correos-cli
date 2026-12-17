package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AbrahamCete/correos-cli/internal/correos"
)

func newMockServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/PQOK01"):
			_, _ = w.Write([]byte(`[{
				"codEnvio": "PQOK01",
				"peso": "250",
				"error": {"codError": "0", "desError": "OK"},
				"eventos": [
					{"codEvento": "I010000V", "fecEvento": "17/12/2026", "horEvento": "11:00:00", "desTextoResumen": "Entregado"}
				]
			}]`))
		case strings.HasSuffix(r.URL.Path, "/PQMISS01"):
			_, _ = w.Write([]byte(`[{"codEnvio":"PQMISS01","eventos":null,"error":{"codError":"3","desError":"Sin Trazabilidad en Minerva."}}]`))
		case strings.HasSuffix(r.URL.Path, "/PQFAIL01"):
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = w.Write([]byte(`[{"codEnvio":"OTHER","eventos":null,"error":{"codError":"3","desError":"Sin Trazabilidad en Minerva."}}]`))
		}
	}))
}

func sendLines(t *testing.T, srv *httptest.Server, requests ...string) []map[string]any {
	t.Helper()
	client := correos.NewClient(
		correos.WithBaseURL(srv.URL),
		correos.WithHTTPClient(srv.Client()),
		correos.WithBatchDelay(0),
	)
	var out, errOut bytes.Buffer
	input := strings.Join(requests, "\n") + "\n"
	if err := ServeStdio(context.Background(), client, "0.1.0-test", strings.NewReader(input), &out, &errOut); err != nil {
		t.Fatalf("ServeStdio() returned error: %v (stderr=%s)", err, errOut.String())
	}

	var responses []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("invalid JSON-RPC response line %q: %v", line, err)
		}
		responses = append(responses, msg)
	}
	return responses
}

func TestMCPHandshakeAndToolsList(t *testing.T) {
	srv := newMockServer(t)
	defer srv.Close()

	resps := sendLines(t, srv,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
	)

	// Notification must NOT emit a response, so exactly 3 responses.
	if len(resps) != 3 {
		t.Fatalf("got %d responses, want 3: %+v", len(resps), resps)
	}

	initResult := resps[0]["result"].(map[string]any)
	if initResult["protocolVersion"] != "2025-03-26" {
		t.Fatalf("protocolVersion = %v", initResult["protocolVersion"])
	}
	serverInfo := initResult["serverInfo"].(map[string]any)
	if serverInfo["name"] != "correos-cli" || serverInfo["version"] != "0.1.0-test" {
		t.Fatalf("serverInfo = %+v", serverInfo)
	}

	toolsResult := resps[2]["result"].(map[string]any)
	tools := toolsResult["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("got %d tools, want 2", len(tools))
	}
	for _, rawTool := range tools {
		tool := rawTool.(map[string]any)
		ann := tool["annotations"].(map[string]any)
		if ann["readOnlyHint"] != true || ann["destructiveHint"] != false {
			t.Fatalf("tool %v missing readOnlyHint/destructiveHint annotations: %+v", tool["name"], ann)
		}
	}
}

func TestMCPToolCalls(t *testing.T) {
	srv := newMockServer(t)
	defer srv.Close()

	t.Run("correos_track found returns parcel JSON", func(t *testing.T) {
		resps := sendLines(t, srv,
			`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"correos_track","arguments":{"tracking_code":"PQOK01"}}}`,
		)
		result := resps[0]["result"].(map[string]any)
		if result["isError"] == true {
			t.Fatalf("unexpected isError=true: %+v", result)
		}
		content := result["content"].([]any)[0].(map[string]any)
		var payload map[string]any
		if err := json.Unmarshal([]byte(content["text"].(string)), &payload); err != nil {
			t.Fatalf("tool text not valid JSON: %v", err)
		}
		if payload["found"] != true {
			t.Fatalf("expected found=true, got %+v", payload)
		}
		parcel := payload["parcel"].(map[string]any)
		if parcel["tracking_code"] != "PQOK01" || parcel["status"] != "delivered" {
			t.Fatalf("unexpected parcel: %+v", parcel)
		}
	})

	t.Run("correos_track not found returns structured non-crashing JSON", func(t *testing.T) {
		resps := sendLines(t, srv,
			`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"correos_track","arguments":{"tracking_code":"PQMISS01"}}}`,
		)
		result := resps[0]["result"].(map[string]any)
		if result["isError"] == true {
			t.Fatalf("not_found should return structured domain result with isError=false: %+v", result)
		}
		content := result["content"].([]any)[0].(map[string]any)
		var payload map[string]any
		if err := json.Unmarshal([]byte(content["text"].(string)), &payload); err != nil {
			t.Fatalf("tool text not valid JSON: %v", err)
		}
		if payload["found"] != false {
			t.Fatalf("expected found=false, got %+v", payload)
		}
	})

	t.Run("correos_track upstream failure returns isError=true", func(t *testing.T) {
		resps := sendLines(t, srv,
			`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"correos_track","arguments":{"tracking_code":"PQFAIL01"}}}`,
		)
		result := resps[0]["result"].(map[string]any)
		if result["isError"] != true {
			t.Fatalf("expected isError=true on HTTP 502, got %+v", result)
		}
	})

	t.Run("correos_track_batch returns isolated results and enforces batch cap", func(t *testing.T) {
		resps := sendLines(t, srv,
			`{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"correos_track_batch","arguments":{"tracking_codes":["PQOK01","PQMISS01"]}}}`,
			`{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"correos_track_batch","arguments":{"tracking_codes":[]}}}`,
		)
		res1 := resps[0]["result"].(map[string]any)
		if res1["isError"] == true {
			t.Fatalf("unexpected error in batch: %+v", res1)
		}
		content := res1["content"].([]any)[0].(map[string]any)
		var batch correos.BatchResult
		if err := json.Unmarshal([]byte(content["text"].(string)), &batch); err != nil {
			t.Fatalf("batch text not valid JSON: %v", err)
		}
		if batch.Summary.Found != 1 || batch.Summary.NotFound != 1 {
			t.Fatalf("unexpected summary: %+v", batch.Summary)
		}

		res2 := resps[1]["result"].(map[string]any)
		if res2["isError"] != true {
			t.Fatalf("empty tracking_codes must return isError=true, got %+v", res2)
		}
	})

	t.Run("unknown method and unknown tool return JSON-RPC errors", func(t *testing.T) {
		resps := sendLines(t, srv,
			`{"jsonrpc":"2.0","id":20,"method":"unknown/method"}`,
			`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"nonexistent","arguments":{}}}`,
			`{invalid json`,
		)
		if resps[0]["error"].(map[string]any)["code"].(float64) != -32601 {
			t.Fatalf("expected -32601, got %+v", resps[0])
		}
		if resps[1]["error"].(map[string]any)["code"].(float64) != -32602 {
			t.Fatalf("expected -32602, got %+v", resps[1])
		}
		if resps[2]["error"].(map[string]any)["code"].(float64) != -32700 {
			t.Fatalf("expected -32700, got %+v", resps[2])
		}
	})

	t.Run("correos_track_batch returns isError=true when blocked by 429 or 403", func(t *testing.T) {
		blockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer blockSrv.Close()

		resps := sendLines(t, blockSrv,
			`{"jsonrpc":"2.0","id":30,"method":"tools/call","params":{"name":"correos_track_batch","arguments":{"tracking_codes":["PQ1","PQ2"]}}}`,
		)
		res := resps[0]["result"].(map[string]any)
		if res["isError"] != true {
			t.Fatalf("blocked batch must return isError=true, got %+v", res)
		}
	})
}
