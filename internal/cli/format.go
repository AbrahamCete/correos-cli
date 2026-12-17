package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/AbrahamCete/correos-cli/internal/correos"
)

// StatusSummary is the compact JSON payload returned by `correos status`.
type StatusSummary struct {
	TrackingCode  string          `json:"tracking_code"`
	Carrier       correos.Carrier `json:"carrier"`
	Status        correos.Status  `json:"status"`
	KnownStatus   bool            `json:"known_status"`
	RawStatusCode string          `json:"raw_status_code,omitempty"`
	RawStatus     string          `json:"raw_status,omitempty"`
	Delivered     bool            `json:"delivered"`
	DeliveredAt   string          `json:"delivered_at,omitempty"`
	Pickup        bool            `json:"pickup"`
	PickupOffice  string          `json:"pickup_office,omitempty"`
	LatestEvent   *correos.Event  `json:"latest_event,omitempty"`
	TrackingURL   string          `json:"tracking_url"`
}

func summarizeParcel(p *correos.Parcel) StatusSummary {
	return StatusSummary{
		TrackingCode:  p.TrackingCode,
		Carrier:       p.Carrier,
		Status:        p.Status,
		KnownStatus:   p.KnownStatus,
		RawStatusCode: p.RawStatusCode,
		RawStatus:     p.RawStatus,
		Delivered:     p.Delivered,
		DeliveredAt:   p.DeliveredAt,
		Pickup:        p.Pickup,
		PickupOffice:  p.PickupOffice,
		LatestEvent:   p.LatestEvent,
		TrackingURL:   p.TrackingURL,
	}
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func writeHumanParcel(w io.Writer, p *correos.Parcel) {
	fmt.Fprintf(w, "Tracking: %s (%s)\n", p.TrackingCode, p.Carrier)
	if p.RawStatus != "" {
		fmt.Fprintf(w, "Status:   %s — %s", p.Status, p.RawStatus)
		if p.RawStatusCode != "" {
			fmt.Fprintf(w, " [%s]", p.RawStatusCode)
		}
		fmt.Fprintln(w)
	} else {
		fmt.Fprintf(w, "Status:   %s\n", p.Status)
	}
	if p.DeliveredAt != "" {
		fmt.Fprintf(w, "Delivered: %s\n", p.DeliveredAt)
	}
	if p.PickupOffice != "" {
		fmt.Fprintf(w, "Office:   %s\n", p.PickupOffice)
	}
	if p.WeightGrams != nil {
		fmt.Fprintf(w, "Weight:   %.0fg (%.3f kg)\n", *p.WeightGrams, *p.WeightKg)
	}
	if p.Dimensions != nil {
		fmt.Fprintf(w, "Size:     %s\n", p.Dimensions.Text)
	}
	if p.TrackingURL != "" {
		fmt.Fprintf(w, "URL:      %s\n", p.TrackingURL)
	}
	if len(p.Events) > 0 {
		fmt.Fprintln(w, "\nEvents:")
		for _, ev := range p.Events {
			fmt.Fprintf(w, "  %s  [%-16s] %s (%s)\n", ev.Timestamp, ev.Status, ev.Summary, ev.Code)
			if ev.Detail != "" && ev.Detail != ev.Summary {
				fmt.Fprintf(w, "                           %s\n", ev.Detail)
			}
		}
	}
}

func writeHumanStatus(w io.Writer, s StatusSummary) {
	fmt.Fprintf(w, "%s  %s  %s", s.TrackingCode, s.Carrier, s.Status)
	if s.RawStatus != "" {
		fmt.Fprintf(w, " — %s", s.RawStatus)
	}
	if s.LatestEvent != nil && s.LatestEvent.Timestamp != "" {
		fmt.Fprintf(w, " (%s)", s.LatestEvent.Timestamp)
	}
	fmt.Fprintln(w)
	if s.PickupOffice != "" {
		fmt.Fprintf(w, "Office: %s\n", s.PickupOffice)
	}
}

func writeHumanBatch(w io.Writer, res correos.BatchResult) {
	for _, item := range res.Results {
		if item.Found && item.Parcel != nil {
			writeHumanStatus(w, summarizeParcel(item.Parcel))
			continue
		}
		msg := "error"
		if item.Error != nil {
			msg = fmt.Sprintf("%s: %s", item.Error.Code, item.Error.Message)
		}
		fmt.Fprintf(w, "%s  %s\n", item.TrackingCode, msg)
	}
	fmt.Fprintf(w, "\nSummary: total=%d found=%d not_found=%d errors=%d\n",
		res.Summary.Total, res.Summary.Found, res.Summary.NotFound, res.Summary.Errors)
}
