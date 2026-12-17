package correos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is Correos' public keyless traceability host.
	DefaultBaseURL = "https://localizador.correos.es"

	// DefaultTimeout bounds each HTTP tracking lookup.
	DefaultTimeout = 15 * time.Second

	// DefaultBatchDelay politely paces consecutive requests in batch lookups.
	DefaultBatchDelay = 250 * time.Millisecond

	// DefaultUserAgent identifies this CLI honestly without spoofing browsers.
	DefaultUserAgent = "correos-cli/0.1.0 (+https://github.com/abraham/correos-cli)"

	maxResponseBytes = 4 << 20 // 4 MiB safety ceiling
)

var validTrackingCode = regexp.MustCompile(`^[A-Za-z0-9_-]{3,40}$`)

// Client queries Correos and Correos Express public tracking endpoints.
type Client struct {
	baseURL    string
	httpClient *http.Client
	userAgent  string
	batchDelay time.Duration
}

// ClientOption customizes a Client.
type ClientOption func(*Client)

// WithBaseURL overrides the upstream base URL (useful in tests).
func WithBaseURL(baseURL string) ClientOption {
	return func(c *Client) {
		c.baseURL = strings.TrimRight(baseURL, "/")
	}
}

// WithHTTPClient supplies a custom HTTP client.
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithTimeout configures the default HTTP client's timeout.
func WithTimeout(d time.Duration) ClientOption {
	return func(c *Client) {
		if d > 0 {
			c.httpClient.Timeout = d
		}
	}
}

// WithUserAgent overrides the HTTP User-Agent header.
func WithUserAgent(ua string) ClientOption {
	return func(c *Client) {
		if strings.TrimSpace(ua) != "" {
			c.userAgent = ua
		}
	}
}

// WithBatchDelay configures the pause between consecutive calls in TrackBatch.
func WithBatchDelay(d time.Duration) ClientOption {
	return func(c *Client) {
		if d >= 0 {
			c.batchDelay = d
		}
	}
}

// NewClient constructs a Client with safe defaults.
func NewClient(opts ...ClientOption) *Client {
	c := &Client{
		baseURL: DefaultBaseURL,
		httpClient: &http.Client{
			Timeout: DefaultTimeout,
		},
		userAgent:  DefaultUserAgent,
		batchDelay: DefaultBatchDelay,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// SanitizeTrackingCode trims and uppercases a tracking code and checks safety.
func SanitizeTrackingCode(code string) (string, error) {
	cleaned := strings.ToUpper(strings.TrimSpace(code))
	if cleaned == "" {
		return "", &ValidationError{Field: "tracking_code", Message: "must not be empty"}
	}
	if !validTrackingCode.MatchString(cleaned) {
		return "", &ValidationError{
			Field:   "tracking_code",
			Message: fmt.Sprintf("%q must be 3-40 alphanumeric characters (letters, digits, '-' or '_')", code),
		}
	}
	return cleaned, nil
}

// NormalizeLang validates and normalizes the language code (ES or EN).
func NormalizeLang(lang string) (string, error) {
	cleaned := strings.ToUpper(strings.TrimSpace(lang))
	if cleaned == "" {
		return "ES", nil
	}
	if cleaned != "ES" && cleaned != "EN" {
		return "", &ValidationError{Field: "lang", Message: fmt.Sprintf("unsupported language %q (allowed: ES, EN)", lang)}
	}
	return cleaned, nil
}

// Track fetches and normalizes one parcel from Correos / Correos Express.
func (c *Client) Track(ctx context.Context, trackingCode string, opts TrackOptions) (*Parcel, error) {
	code, err := SanitizeTrackingCode(trackingCode)
	if err != nil {
		return nil, err
	}
	lang, err := NormalizeLang(opts.Lang)
	if err != nil {
		return nil, err
	}

	indUlt := "N"
	if opts.LastOnly {
		indUlt = "S"
	}

	endpoint := fmt.Sprintf(
		"%s/canonico/eventos_envio_servicio/%s?codAplicacion=60&codCanal=3&codIdioma=%s&indUltEvento=%s",
		c.baseURL,
		url.PathEscape(code),
		url.QueryEscape(lang),
		indUlt,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, &UpstreamError{Detail: "failed to build request", Err: err}
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, &UpstreamError{Detail: "request failed", Err: err}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Detail: "failed to read response body", Err: err}
	}
	if int64(len(body)) > maxResponseBytes {
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Detail: "response exceeded size limit"}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Detail: http.StatusText(resp.StatusCode)}
	}

	envelope, err := decodeEnvelope(body)
	if err != nil {
		return nil, err
	}
	if envelope.Error == nil || strings.TrimSpace(string(envelope.Error.CodError)) == "" {
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Detail: "missing error.codError in response envelope"}
	}

	codError := strings.TrimSpace(string(envelope.Error.CodError))
	if codError != "0" {
		return nil, &NotFoundError{
			TrackingCode: code,
			ErrorCode:    codError,
			Description:  strings.TrimSpace(envelope.Error.DesError),
		}
	}

	if strings.TrimSpace(envelope.CodEnvio) == "" {
		envelope.CodEnvio = code
	}

	parcel := Normalize(envelope, opts.IncludeRaw)
	return &parcel, nil
}

func decodeEnvelope(body []byte) (RawEnvelope, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return RawEnvelope{}, &UpstreamError{Detail: "empty response body"}
	}

	switch trimmed[0] {
	case '[':
		var list []RawEnvelope
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return RawEnvelope{}, &UpstreamError{Detail: "invalid JSON array", Err: err}
		}
		if len(list) == 0 {
			return RawEnvelope{}, &UpstreamError{Detail: "empty JSON array"}
		}
		return list[0], nil
	case '{':
		var single RawEnvelope
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return RawEnvelope{}, &UpstreamError{Detail: "invalid JSON object", Err: err}
		}
		return single, nil
	default:
		return RawEnvelope{}, &UpstreamError{Detail: "unexpected response body (not JSON object or array)"}
	}
}

// TrackBatch tracks multiple codes sequentially with polite pacing and isolated per-item errors.
func (c *Client) TrackBatch(ctx context.Context, codes []string, opts TrackOptions) BatchResult {
	res := BatchResult{
		Results: make([]BatchItem, 0, len(codes)),
		Summary: BatchSummary{Total: len(codes)},
	}

	for i, rawCode := range codes {
		if i > 0 && c.batchDelay > 0 {
			select {
			case <-ctx.Done():
				res.Results = append(res.Results, BatchItem{
					TrackingCode: strings.TrimSpace(rawCode),
					Found:        false,
					Error: &ItemError{
						Code:    "cancelled",
						Message: ctx.Err().Error(),
					},
				})
				res.Summary.Errors++
				continue
			case <-time.After(c.batchDelay):
			}
		}

		parcel, err := c.Track(ctx, rawCode, opts)
		if err == nil {
			res.Results = append(res.Results, BatchItem{
				TrackingCode: parcel.TrackingCode,
				Found:        true,
				Parcel:       parcel,
			})
			res.Summary.Found++
			continue
		}

		item := BatchItem{
			TrackingCode: strings.ToUpper(strings.TrimSpace(rawCode)),
			Found:        false,
		}
		var nf *NotFoundError
		var ve *ValidationError
		var ue *UpstreamError
		switch {
		case errors.As(err, &nf):
			item.Error = &ItemError{
				Code:      "not_found",
				Message:   nf.Error(),
				ErrorCode: nf.ErrorCode,
			}
			res.Summary.NotFound++
		case errors.As(err, &ve):
			item.Error = &ItemError{
				Code:    "invalid_input",
				Message: ve.Error(),
			}
			res.Summary.Errors++
		case errors.As(err, &ue):
			item.Error = &ItemError{
				Code:       "upstream_error",
				Message:    ue.Error(),
				StatusCode: ue.StatusCode,
			}
			res.Summary.Errors++
		default:
			item.Error = &ItemError{
				Code:    "error",
				Message: err.Error(),
			}
			res.Summary.Errors++
		}
		res.Results = append(res.Results, item)
	}

	return res
}
