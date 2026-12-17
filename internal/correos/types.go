package correos

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// FlexString accepts a JSON string, number, or null and stores it as a string.
// Correos endpoints occasionally serialize numeric fields (weights, dimensions,
// error codes) as either strings or bare JSON numbers.
type FlexString string

// UnmarshalJSON implements json.Unmarshaler for FlexString.
func (f *FlexString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = FlexString(s)
		return nil
	}
	var num json.Number
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&num); err != nil {
		return fmt.Errorf("cannot unmarshal %s into FlexString: %w", string(trimmed), err)
	}
	*f = FlexString(num.String())
	return nil
}

// RawEnvelope mirrors the JSON object returned by localizador.correos.es.
type RawEnvelope struct {
	CodEnvio       string     `json:"codEnvio"`
	NumReferencia1 string     `json:"numReferencia1,omitempty"`
	NumReferencia2 string     `json:"numReferencia2,omitempty"`
	NumReferencia3 string     `json:"numReferencia3,omitempty"`
	NombreCliente  string     `json:"nombre_cliente,omitempty"`
	Codired        FlexString `json:"codired,omitempty"`
	NomCodired     string     `json:"nom_codired,omitempty"`
	Largo          FlexString `json:"largo,omitempty"`
	Ancho          FlexString `json:"ancho,omitempty"`
	Alto           FlexString `json:"alto,omitempty"`
	Peso           FlexString `json:"peso,omitempty"`
	Gama           string     `json:"gama,omitempty"`
	Modalidad      string     `json:"modalidad,omitempty"`
	FecAdmision    string     `json:"fec_admision,omitempty"`
	FecEntregaSum  string     `json:"fec_entregasum,omitempty"`
	ResumenUltimo  string     `json:"resumen_ultimo,omitempty"`
	Observaciones  string     `json:"observaciones,omitempty"`
	Eventos        []RawEvent `json:"eventos"`
	Error          *RawError  `json:"error"`
}

// RawEvent mirrors one traceability entry inside RawEnvelope.Eventos.
type RawEvent struct {
	CodEvento        string `json:"codEvento"`
	FecEvento        string `json:"fecEvento"`
	HorEvento        string `json:"horEvento"`
	DesTextoResumen  string `json:"desTextoResumen"`
	DesTextoAmpliado string `json:"desTextoAmpliado,omitempty"`
	DesTextoAmplio   string `json:"desTextoAmplio,omitempty"`
	Unidad           string `json:"unidad,omitempty"`
}

// RawError mirrors the error block present on every localizador response.
type RawError struct {
	CodError FlexString `json:"codError"`
	DesError string     `json:"desError"`
}

// Dimensions represents parcel dimensions in centimetres.
type Dimensions struct {
	LengthCm float64 `json:"length_cm"`
	WidthCm  float64 `json:"width_cm"`
	HeightCm float64 `json:"height_cm"`
	Text     string  `json:"text"`
}

// Event is a normalized parcel traceability event.
type Event struct {
	Timestamp   string `json:"timestamp"`
	Date        string `json:"date"`
	Time        string `json:"time,omitempty"`
	Status      Status `json:"status"`
	KnownStatus bool   `json:"known_status"`
	Code        string `json:"code"`
	Summary     string `json:"summary"`
	Detail      string `json:"detail,omitempty"`
	Unit        string `json:"unit,omitempty"`
}

// Parcel is the normalized public tracking response for a single shipment.
type Parcel struct {
	TrackingCode  string       `json:"tracking_code"`
	Carrier       Carrier      `json:"carrier"`
	Status        Status       `json:"status"`
	KnownStatus   bool         `json:"known_status"`
	RawStatusCode string       `json:"raw_status_code,omitempty"`
	RawStatus     string       `json:"raw_status,omitempty"`
	Delivered     bool         `json:"delivered"`
	DeliveredAt   string       `json:"delivered_at,omitempty"`
	Pickup        bool         `json:"pickup"`
	PickupOffice  string       `json:"pickup_office,omitempty"`
	WeightGrams   *float64     `json:"weight_grams,omitempty"`
	WeightKg      *float64     `json:"weight_kg,omitempty"`
	Dimensions    *Dimensions  `json:"dimensions,omitempty"`
	TrackingURL   string       `json:"tracking_url"`
	LatestEvent   *Event       `json:"latest_event,omitempty"`
	Events        []Event      `json:"events"`
	Raw           *RawEnvelope `json:"raw,omitempty"`
}

// TrackOptions configures one tracking request.
type TrackOptions struct {
	Lang       string
	LastOnly   bool
	IncludeRaw bool
}

// ItemError captures a structured per-item failure in batch tracking.
type ItemError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	ErrorCode  string `json:"upstream_error_code,omitempty"`
	StatusCode int    `json:"http_status,omitempty"`
	RetryAfter string `json:"retry_after,omitempty"`
}

// BatchItem is one entry in a batch tracking response.
type BatchItem struct {
	TrackingCode string     `json:"tracking_code"`
	Found        bool       `json:"found"`
	Parcel       *Parcel    `json:"parcel,omitempty"`
	Error        *ItemError `json:"error,omitempty"`
}

// BatchSummary aggregates counts for a batch tracking run.
type BatchSummary struct {
	Total      int    `json:"total"`
	Found      int    `json:"found"`
	NotFound   int    `json:"not_found"`
	Errors     int    `json:"errors"`
	Skipped    int    `json:"skipped,omitempty"`
	Blocked    bool   `json:"blocked,omitempty"`
	RetryAfter string `json:"retry_after,omitempty"`
}

// BatchResult is the structured JSON payload returned for multi-parcel lookups.
type BatchResult struct {
	Results []BatchItem  `json:"results"`
	Summary BatchSummary `json:"summary"`
}

// ValidationError indicates invalid caller input (tracking code or option).
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("invalid %s: %s", e.Field, e.Message)
	}
	return e.Message
}

// NotFoundError indicates that Correos reported no traceability (codError != "0").
type NotFoundError struct {
	TrackingCode string
	ErrorCode    string
	Description  string
}

func (e *NotFoundError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("no traceability for %s (codError=%s: %s)", e.TrackingCode, e.ErrorCode, e.Description)
	}
	return fmt.Sprintf("no traceability for %s (codError=%s)", e.TrackingCode, e.ErrorCode)
}

// UpstreamError indicates a network, HTTP, or response-contract error.
type UpstreamError struct {
	StatusCode int
	Blocked    bool
	RetryAfter string
	Detail     string
	Err        error
}

func (e *UpstreamError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("correos upstream HTTP %d: %s", e.StatusCode, e.Detail)
	}
	if e.Err != nil {
		return fmt.Sprintf("correos upstream error: %s: %v", e.Detail, e.Err)
	}
	return fmt.Sprintf("correos upstream error: %s", e.Detail)
}

func (e *UpstreamError) Unwrap() error {
	return e.Err
}
