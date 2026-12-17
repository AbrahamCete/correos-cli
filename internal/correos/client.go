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

	// DefaultRetryDelay is the backoff before a single retry on transient 5xx/network errors.
	DefaultRetryDelay = 500 * time.Millisecond

	// DefaultUserAgent identifies this CLI honestly without spoofing browsers.
	DefaultUserAgent = "correos-cli/0.1.0 (+https://github.com/AbrahamCete/correos-cli)"

	maxResponseBytes = 4 << 20 // 4 MiB safety ceiling
)

var validTrackingCode = regexp.MustCompile(`^[A-Za-z0-9_-]{3,40}$`)

// Client queries Correos and Correos Express public tracking endpoints.
type Client struct {
	baseURL    string
	httpClient *http.Client
	userAgent  string
	batchDelay time.Duration
	retryDelay time.Duration
}

// ClientOption customizes a Client.
type ClientOption func(*Client)

// WithBaseURL overrides the upstream base URL (useful in tests).
func WithBaseURL(baseURL string) ClientOption {
	return func(c *Client) {
		c.baseURL = strings.TrimRight(baseURL, "/")
	}
}

// WithHTTPClient supplies a custom HTTP client (same-origin redirect guard enforced).
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) {
		if hc != nil {
			cloned := *hc
			cloned.CheckRedirect = sameOriginCheckRedirect
			c.httpClient = &cloned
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

// WithRetryDelay configures the backoff before the single transient retry.
func WithRetryDelay(d time.Duration) ClientOption {
	return func(c *Client) {
		if d >= 0 {
			c.retryDelay = d
		}
	}
}

// NewClient constructs a Client with safe defaults and same-origin redirect protection.
func NewClient(opts ...ClientOption) *Client {
	c := &Client{
		baseURL: DefaultBaseURL,
		httpClient: &http.Client{
			Timeout:       DefaultTimeout,
			CheckRedirect: sameOriginCheckRedirect,
		},
		userAgent:  DefaultUserAgent,
		batchDelay: DefaultBatchDelay,
		retryDelay: DefaultRetryDelay,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// sameOriginCheckRedirect blocks cross-origin and HTTPS->HTTP downgrade redirects
// and strips Referer so private tracking codes never leak across hosts.
func sameOriginCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("stopped after 5 redirects")
	}
	if len(via) == 0 {
		return nil
	}
	orig := via[0].URL
	next := req.URL
	if !strings.EqualFold(orig.Scheme, next.Scheme) || !strings.EqualFold(orig.Host, next.Host) {
		return fmt.Errorf("blocked cross-origin redirect from %s://%s to %s://%s", orig.Scheme, orig.Host, next.Scheme, next.Host)
	}
	req.Header.Del("Referer")
	return nil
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
// It retries at most once on transient 5xx or network failures, and stops
// immediately without retrying on 403/429 blocks or client errors.
func (c *Client) Track(ctx context.Context, trackingCode string, opts TrackOptions) (*Parcel, error) {
	code, err := SanitizeTrackingCode(trackingCode)
	if err != nil {
		return nil, err
	}
	lang, err := NormalizeLang(opts.Lang)
	if err != nil {
		return nil, err
	}

	parcel, err := c.trackOnce(ctx, code, lang, opts)
	if err == nil || !isTransientError(ctx, err) {
		return parcel, err
	}

	if c.retryDelay > 0 {
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(c.retryDelay):
		}
	}
	return c.trackOnce(ctx, code, lang, opts)
}

func isTransientError(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		return false
	}
	if ue.Blocked {
		return false
	}
	if ue.StatusCode == 0 {
		// Network-level failure (not a contract/JSON parse error, which has Err == nil or json error).
		return ue.Err != nil && !strings.Contains(ue.Detail, "JSON")
	}
	return ue.StatusCode >= 500 && ue.StatusCode <= 599
}

func (c *Client) trackOnce(ctx context.Context, code, lang string, opts TrackOptions) (*Parcel, error) {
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

	// Classify 403/429 blocks at headers BEFORE reading the body.
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return nil, &UpstreamError{
			StatusCode: resp.StatusCode,
			Blocked:    true,
			RetryAfter: strings.TrimSpace(resp.Header.Get("Retry-After")),
			Detail:     http.StatusText(resp.StatusCode),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Detail: "failed to read response body", Err: err}
	}
	if int64(len(body)) > maxResponseBytes {
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Detail: "response exceeded size limit"}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &UpstreamError{
			StatusCode: resp.StatusCode,
			Detail:     http.StatusText(resp.StatusCode),
		}
	}

	envelope, err := decodeEnvelope(body)
	if err != nil {
		return nil, err
	}
	if envelope.Error == nil || strings.TrimSpace(string(envelope.Error.CodError)) == "" {
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Detail: "missing error.codError in response envelope"}
	}

	codError := strings.TrimSpace(string(envelope.Error.CodError))
	if codError == "3" {
		return nil, &NotFoundError{
			TrackingCode: code,
			ErrorCode:    codError,
			Description:  strings.TrimSpace(envelope.Error.DesError),
		}
	}
	if codError != "0" {
		desc := strings.TrimSpace(envelope.Error.DesError)
		detail := fmt.Sprintf("upstream error codError=%s", codError)
		if desc != "" {
			detail += fmt.Sprintf(" (%s)", desc)
		}
		return nil, &UpstreamError{
			StatusCode: resp.StatusCode,
			Detail:     detail,
		}
	}

	if strings.TrimSpace(envelope.CodEnvio) == "" {
		envelope.CodEnvio = code
	}

	parcel, err := Normalize(envelope, opts.IncludeRaw)
	if err != nil {
		return nil, err
	}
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
// On an explicit upstream block (HTTP 403 or 429), it stops immediately and marks remaining
// items as skipped without sending further requests.
func (c *Client) TrackBatch(ctx context.Context, codes []string, opts TrackOptions) BatchResult {
	res := BatchResult{
		Results: make([]BatchItem, 0, len(codes)),
		Summary: BatchSummary{Total: len(codes)},
	}

	var blockErr *UpstreamError
	for i, rawCode := range codes {
		if blockErr != nil {
			res.Results = append(res.Results, BatchItem{
				TrackingCode: strings.ToUpper(strings.TrimSpace(rawCode)),
				Found:        false,
				Error: &ItemError{
					Code:       "blocked_skipped",
					Message:    fmt.Sprintf("skipped after upstream block (HTTP %d)", blockErr.StatusCode),
					StatusCode: blockErr.StatusCode,
					RetryAfter: blockErr.RetryAfter,
				},
			})
			res.Summary.Errors++
			res.Summary.Skipped++
			continue
		}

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
				RetryAfter: ue.RetryAfter,
			}
			res.Summary.Errors++
			if ue.Blocked {
				blockErr = ue
				res.Summary.Blocked = true
				res.Summary.RetryAfter = ue.RetryAfter
			}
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
