package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/AbrahamCete/correos-cli/internal/correos"
)

const (
	defaultProtocolVersion = "2025-03-26"
	maxBatchSize           = 25
	maxScannerLineBytes    = 10 << 20 // 10 MiB
)

var supportedProtocolVersions = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type toolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations toolAnnotations `json:"annotations"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallResult struct {
	Content []toolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// ServeStdio runs a read-only MCP JSON-RPC 2.0 server over stdin/stdout.
func ServeStdio(ctx context.Context, client *correos.Client, version string, stdin io.Reader, stdout, _ io.Writer) error {
	if client == nil {
		client = correos.NewClient()
	}
	if version == "" {
		version = "dev"
	}

	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 64*1024), maxScannerLineBytes)

	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			resp := rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			}
			if err := enc.Encode(resp); err != nil {
				return err
			}
			continue
		}

		// JSON-RPC notifications have no id and must not receive a response.
		isNotification := len(req.ID) == 0 || string(req.ID) == "null"
		if isNotification && strings.HasPrefix(req.Method, "notifications/") {
			continue
		}

		resp := handleRequest(ctx, client, version, req)
		if isNotification && resp == nil {
			continue
		}
		if resp != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}

	return scanner.Err()
}

func handleRequest(ctx context.Context, client *correos.Client, version string, req rpcRequest) *rpcResponse {
	id := req.ID
	if len(id) == 0 {
		id = json.RawMessage("null")
	}

	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		proto := defaultProtocolVersion
		if supportedProtocolVersions[params.ProtocolVersion] {
			proto = params.ProtocolVersion
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "correos-cli",
					"version": version,
				},
			},
		}

	case "ping":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result:  map[string]any{},
		}

	case "tools/list":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: map[string]any{
				"tools": listTools(),
			},
		}

	case "tools/call":
		return handleToolCall(ctx, client, id, req.Params)

	default:
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func listTools() []toolDefinition {
	readOnly := toolAnnotations{
		ReadOnlyHint:    true,
		DestructiveHint: false,
		IdempotentHint:  true,
		OpenWorldHint:   true,
	}
	return []toolDefinition{
		{
			Name:        "correos_track",
			Description: "Track a single Correos or Correos Express shipment using Spain's public keyless traceability endpoint. Returns normalized status, events, pickup office, weight, dimensions, and public tracking URL.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"tracking_code"},
				"properties": map[string]any{
					"tracking_code": map[string]any{
						"type":        "string",
						"description": "Correos or Correos Express tracking number (3-40 alphanumeric characters).",
					},
					"lang": map[string]any{
						"type":        "string",
						"enum":        []string{"ES", "EN"},
						"description": "Language for event descriptions (defaults to ES).",
					},
					"last_only": map[string]any{
						"type":        "boolean",
						"description": "If true, request only the most recent event from Correos.",
					},
					"include_raw": map[string]any{
						"type":        "boolean",
						"description": "If true, attach the raw upstream Correos envelope.",
					},
				},
			},
			Annotations: readOnly,
		},
		{
			Name:        "correos_track_batch",
			Description: "Track up to 25 Correos or Correos Express shipments in a single read-only call with isolated per-item results and summary counts.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"tracking_codes"},
				"properties": map[string]any{
					"tracking_codes": map[string]any{
						"type":        "array",
						"minItems":    1,
						"maxItems":    maxBatchSize,
						"description": "List of Correos or Correos Express tracking numbers (1 to 25).",
						"items":       map[string]any{"type": "string"},
					},
					"lang": map[string]any{
						"type":        "string",
						"enum":        []string{"ES", "EN"},
						"description": "Language for event descriptions (defaults to ES).",
					},
					"last_only": map[string]any{
						"type":        "boolean",
						"description": "If true, request only the most recent event per shipment.",
					},
				},
			},
			Annotations: readOnly,
		},
	}
}

func handleToolCall(ctx context.Context, client *correos.Client, id json.RawMessage, rawParams json.RawMessage) *rpcResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32602, Message: "invalid params: " + err.Error()},
		}
	}

	switch params.Name {
	case "correos_track":
		return callTrack(ctx, client, id, params.Arguments)
	case "correos_track_batch":
		return callTrackBatch(ctx, client, id, params.Arguments)
	default:
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)},
		}
	}
}

func callTrack(ctx context.Context, client *correos.Client, id json.RawMessage, rawArgs json.RawMessage) *rpcResponse {
	var args struct {
		TrackingCode string `json:"tracking_code"`
		Lang         string `json:"lang"`
		LastOnly     bool   `json:"last_only"`
		IncludeRaw   bool   `json:"include_raw"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return toolErrorResponse(id, "invalid_arguments", err.Error())
		}
	}

	callCtx, cancel := context.WithTimeout(ctx, correos.DefaultTimeout)
	defer cancel()

	parcel, err := client.Track(callCtx, args.TrackingCode, correos.TrackOptions{
		Lang:       args.Lang,
		LastOnly:   args.LastOnly,
		IncludeRaw: args.IncludeRaw,
	})
	if err == nil {
		return toolJSONResponse(id, map[string]any{
			"found":  true,
			"parcel": parcel,
		}, false)
	}

	var nf *correos.NotFoundError
	if errors.As(err, &nf) {
		return toolJSONResponse(id, map[string]any{
			"found":         false,
			"tracking_code": nf.TrackingCode,
			"error": map[string]any{
				"code":                "not_found",
				"upstream_error_code": nf.ErrorCode,
				"message":             nf.Error(),
			},
		}, false)
	}

	var ve *correos.ValidationError
	if errors.As(err, &ve) {
		return toolErrorResponse(id, "invalid_arguments", ve.Error())
	}

	return toolErrorResponse(id, "upstream_error", err.Error())
}

func callTrackBatch(ctx context.Context, client *correos.Client, id json.RawMessage, rawArgs json.RawMessage) *rpcResponse {
	var args struct {
		TrackingCodes []string `json:"tracking_codes"`
		Lang          string   `json:"lang"`
		LastOnly      bool     `json:"last_only"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return toolErrorResponse(id, "invalid_arguments", err.Error())
		}
	}
	if len(args.TrackingCodes) == 0 {
		return toolErrorResponse(id, "invalid_arguments", "tracking_codes must contain at least 1 code")
	}
	if len(args.TrackingCodes) > maxBatchSize {
		return toolErrorResponse(id, "invalid_arguments", fmt.Sprintf("tracking_codes exceeds maximum of %d items per call", maxBatchSize))
	}
	if _, err := correos.NormalizeLang(args.Lang); err != nil {
		return toolErrorResponse(id, "invalid_arguments", err.Error())
	}

	batchTimeout := time.Duration(len(args.TrackingCodes)) * (correos.DefaultTimeout + correos.DefaultBatchDelay)
	callCtx, cancel := context.WithTimeout(ctx, batchTimeout)
	defer cancel()

	res := client.TrackBatch(callCtx, args.TrackingCodes, correos.TrackOptions{
		Lang:     args.Lang,
		LastOnly: args.LastOnly,
	})
	isErr := res.Summary.Blocked || (res.Summary.Found == 0 && res.Summary.Errors > 0)
	return toolJSONResponse(id, res, isErr)
}

func toolJSONResponse(id json.RawMessage, payload any, isError bool) *rpcResponse {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return toolErrorResponse(id, "marshal_error", err.Error())
	}
	return &rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: toolCallResult{
			Content: []toolContent{{Type: "text", Text: string(encoded)}},
			IsError: isError,
		},
	}
}

func toolErrorResponse(id json.RawMessage, code, msg string) *rpcResponse {
	encoded, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": msg,
		},
	})
	return &rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: toolCallResult{
			Content: []toolContent{{Type: "text", Text: string(encoded)}},
			IsError: true,
		},
	}
}
