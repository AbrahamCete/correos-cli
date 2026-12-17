package cli

// Stable process exit codes documented for scripts and AI agents.
const (
	ExitOK       = 0 // Parcel found (or batch completed with found items and no upstream errors).
	ExitError    = 1 // Network, upstream HTTP, response contract, or runtime error.
	ExitUsage    = 2 // Invalid flags, missing required arguments, or invalid input.
	ExitNotFound = 3 // Correos reported no traceability (codError != "0").
)

// ErrorDetail is the structured stderr error payload emitted in JSON mode.
type ErrorDetail struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	TrackingCode      string `json:"tracking_code,omitempty"`
	UpstreamErrorCode string `json:"upstream_error_code,omitempty"`
	HTTPStatus        int    `json:"http_status,omitempty"`
}

// ErrorEnvelope wraps ErrorDetail for consistent machine-readable stderr output.
type ErrorEnvelope struct {
	Error ErrorDetail `json:"error"`
}
