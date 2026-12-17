package correos

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const publicTrackingBaseURL = "https://www.correos.es/es/es/herramientas/localizador/envios/detalle?tracking-number="

var madridLocation = loadMadridLocation()

func loadMadridLocation() *time.Location {
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		// Embedded time/tzdata guarantees Europe/Madrid loads; fallback keeps
		// package initialization safe even in restricted environments.
		return time.FixedZone("CET", 3600)
	}
	return loc
}

// TrackingURL builds the official consumer tracking URL for a code.
func TrackingURL(code string) string {
	if code == "" {
		return ""
	}
	return publicTrackingBaseURL + url.QueryEscape(code)
}

// Normalize converts a RawEnvelope into a canonical Parcel.
// Any event with an unparseable timestamp returns an *UpstreamError instead of
// silently dropping events and fabricating a plausible but false parcel status.
func Normalize(raw RawEnvelope, includeRaw bool) (Parcel, error) {
	code := strings.TrimSpace(raw.CodEnvio)
	events, err := normalizeEvents(raw.Eventos)
	if err != nil {
		return Parcel{}, err
	}
	carrier := detectCarrier(raw.Eventos)

	var latest *Event
	status := StatusUnknown
	known := false
	rawCode := ""
	rawStatus := ""
	if len(events) > 0 {
		last := events[len(events)-1]
		latest = &last
		status = last.Status
		known = last.KnownStatus
		rawCode = last.Code
		rawStatus = last.Summary
	}

	delivered := status == StatusDelivered
	deliveredAt := ""
	if delivered && latest != nil {
		deliveredAt = latest.Timestamp
	}

	pickup := status == StatusAtPickupPoint
	if !pickup {
		for _, ev := range events {
			if ev.Status == StatusAtPickupPoint {
				pickup = true
				break
			}
		}
	}

	pickupOffice := ""
	if pickup {
		pickupOffice = strings.TrimSpace(raw.NomCodired)
	}

	weightGrams := parseFloat(string(raw.Peso))
	var weightKg *float64
	if weightGrams != nil {
		kg := math.Round((*weightGrams/1000.0)*10000) / 10000
		weightKg = &kg
	}

	dims := parseDimensions(string(raw.Largo), string(raw.Ancho), string(raw.Alto))

	p := Parcel{
		TrackingCode:  code,
		Carrier:       carrier,
		Status:        status,
		KnownStatus:   known,
		RawStatusCode: rawCode,
		RawStatus:     rawStatus,
		Delivered:     delivered,
		DeliveredAt:   deliveredAt,
		Pickup:        pickup,
		PickupOffice:  pickupOffice,
		WeightGrams:   weightGrams,
		WeightKg:      weightKg,
		Dimensions:    dims,
		TrackingURL:   TrackingURL(code),
		LatestEvent:   latest,
		Events:        events,
	}
	if includeRaw {
		rawCopy := raw
		p.Raw = &rawCopy
	}
	return p, nil
}

func detectCarrier(events []RawEvent) Carrier {
	for _, ev := range events {
		if strings.HasPrefix(strings.TrimSpace(ev.CodEvento), "X") {
			return CarrierCorreosExpress
		}
	}
	return CarrierCorreos
}

type datedEvent struct {
	moment time.Time
	index  int
	event  Event
}

func normalizeEvents(rawEvents []RawEvent) ([]Event, error) {
	dated := make([]datedEvent, 0, len(rawEvents))
	for i, raw := range rawEvents {
		moment, ok := parseEventTime(raw.FecEvento, raw.HorEvento)
		if !ok {
			return nil, &UpstreamError{
				StatusCode: 200,
				Detail:     fmt.Sprintf("unparseable event timestamp at index %d (date=%q time=%q)", i, strings.TrimSpace(raw.FecEvento), strings.TrimSpace(raw.HorEvento)),
			}
		}
		code := strings.TrimSpace(raw.CodEvento)
		status, known := MapStatus(code)
		summary := strings.TrimSpace(raw.DesTextoResumen)
		if summary == "" {
			summary = code
		}
		detail := strings.TrimSpace(raw.DesTextoAmpliado)
		if detail == "" {
			detail = strings.TrimSpace(raw.DesTextoAmplio)
		}
		dated = append(dated, datedEvent{
			moment: moment,
			index:  i,
			event: Event{
				Timestamp:   moment.Format(time.RFC3339),
				Date:        strings.TrimSpace(raw.FecEvento),
				Time:        strings.TrimSpace(raw.HorEvento),
				Status:      status,
				KnownStatus: known,
				Code:        code,
				Summary:     summary,
				Detail:      detail,
				Unit:        strings.TrimSpace(raw.Unidad),
			},
		})
	}

	sort.SliceStable(dated, func(i, j int) bool {
		if dated[i].moment.Equal(dated[j].moment) {
			return dated[i].index < dated[j].index
		}
		return dated[i].moment.Before(dated[j].moment)
	})

	events := make([]Event, 0, len(dated))
	for _, item := range dated {
		events = append(events, item.event)
	}
	return events, nil
}

func parseEventTime(dateStr, timeStr string) (time.Time, bool) {
	dateStr = strings.TrimSpace(dateStr)
	if dateStr == "" {
		return time.Time{}, false
	}
	timeStr = strings.TrimSpace(timeStr)
	if timeStr == "" {
		timeStr = "00:00:00"
	}
	t, err := time.ParseInLocation("02/01/2006 15:04:05", dateStr+" "+timeStr, madridLocation)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func parseFloat(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

func parseDimensions(lengthStr, widthStr, heightStr string) *Dimensions {
	l := parseFloat(lengthStr)
	w := parseFloat(widthStr)
	h := parseFloat(heightStr)
	if l == nil || w == nil || h == nil {
		return nil
	}
	return &Dimensions{
		LengthCm: *l,
		WidthCm:  *w,
		HeightCm: *h,
		Text:     fmt.Sprintf("%d x %d x %d cm", int(math.Round(*l)), int(math.Round(*w)), int(math.Round(*h))),
	}
}
