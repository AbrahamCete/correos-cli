package correos

import (
	"testing"
)

func TestMapStatus(t *testing.T) {
	tests := []struct {
		name      string
		code      string
		want      Status
		wantKnown bool
	}{
		// Correos standard codes
		{name: "admitido", code: "A010000V", want: StatusRegistered, wantKnown: true},
		{name: "preregistrado", code: "A090000V", want: StatusRegistered, wantKnown: true},
		{name: "clasificado P04", code: "P040000V", want: StatusInTransit, wantKnown: true},
		{name: "clasificado P10", code: "P100000V", want: StatusInTransit, wantKnown: true},
		{name: "clasificado P11", code: "P110000V", want: StatusInTransit, wantKnown: true},
		{name: "en transito salida", code: "P101110V", want: StatusInTransit, wantKnown: true},
		{name: "en transito destino", code: "P101120V", want: StatusInTransit, wantKnown: true},
		{name: "proveedor externo", code: "P090000V", want: StatusInTransit, wantKnown: true},
		{name: "unidad de reparto", code: "G01L010V", want: StatusInTransit, wantKnown: true},
		{name: "entrega concertada", code: "H01I360V", want: StatusInTransit, wantKnown: true},
		{name: "en reparto", code: "H020000V", want: StatusOutForDelivery, wantKnown: true},
		{name: "en oficina L01", code: "L010000V", want: StatusAtPickupPoint, wantKnown: true},
		{name: "a disposicion H01I350V", code: "H01I350V", want: StatusAtPickupPoint, wantKnown: true},
		{name: "entregado I010000V", code: "I010000V", want: StatusDelivered, wantKnown: true},
		{name: "entregado I01H210V", code: "I01H210V", want: StatusDelivered, wantKnown: true},
		{name: "intento fallido H010930R", code: "H010930R", want: StatusProblem, wantKnown: true},
		{name: "ausente nuevo intento H01R390V", code: "H01R390V", want: StatusProblem, wantKnown: true},
		{name: "direccion incorrecta M01E020R", code: "M01E020R", want: StatusProblem, wantKnown: true},
		{name: "en proceso de entrega H06P010V", code: "H06P010V", want: StatusProblem, wantKnown: true},
		{name: "solicitada devolucion O140000V", code: "O140000V", want: StatusReturning, wantKnown: true},

		// Correos Express codes (X*)
		{name: "express informado", code: "X010000V", want: StatusRegistered, wantKnown: true},
		{name: "express en ruta X02", code: "X020000V", want: StatusInTransit, wantKnown: true},
		{name: "express en ruta X04", code: "X040000V", want: StatusInTransit, wantKnown: true},
		{name: "express en destino X06", code: "X060000V", want: StatusInTransit, wantKnown: true},
		{name: "express en destino X07", code: "X070000V", want: StatusInTransit, wantKnown: true},
		{name: "express en reparto", code: "X080000V", want: StatusOutForDelivery, wantKnown: true},
		{name: "express estacionado X090100R", code: "X090100R", want: StatusProblem, wantKnown: true},
		{name: "express estacionado X090060R", code: "X090060R", want: StatusProblem, wantKnown: true},
		{name: "express nuevo reparto", code: "X110100V", want: StatusInTransit, wantKnown: true},
		{name: "express entregado en PUDO", code: "X380000V", want: StatusAtPickupPoint, wantKnown: true},
		{name: "express disponible en PUDO", code: "X390000V", want: StatusAtPickupPoint, wantKnown: true},
		{name: "express entregado", code: "X120000V", want: StatusDelivered, wantKnown: true},
		{name: "express en gestion", code: "X130000R", want: StatusProblem, wantKnown: true},

		// Unknown / empty
		{name: "unmapped code never guesses", code: "Z999999X", want: StatusUnknown, wantKnown: false},
		{name: "empty code", code: "", want: StatusUnknown, wantKnown: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, known := MapStatus(tt.code)
			if got != tt.want || known != tt.wantKnown {
				t.Fatalf("MapStatus(%q) = (%q, %v), want (%q, %v)", tt.code, got, known, tt.want, tt.wantKnown)
			}
		})
	}
}

func TestNormalizeParcel(t *testing.T) {
	t.Run("correos parcel with pickup office, dimensions, weight and delivery", func(t *testing.T) {
		raw := RawEnvelope{
			CodEnvio:   "PQ4F7G0712345670128001A",
			Peso:       "380",
			Largo:      "24",
			Ancho:      "22",
			Alto:       "13",
			NomCodired: "MADRID SUC 37. LA ELIPA",
			Codired:    "2803794",
			Error:      &RawError{CodError: "0", DesError: "OK"},
			Eventos: []RawEvent{
				{
					CodEvento:       "A010000V",
					FecEvento:       "20/08/2026",
					HorEvento:       "10:15:00",
					DesTextoResumen: "Admitido",
					DesTextoAmplio:  "El envío ha sido admitido en Correos.",
				},
				{
					CodEvento:       "H010930R",
					FecEvento:       "22/08/2026",
					HorEvento:       "11:40:00",
					DesTextoResumen: "Realizado intento de entrega",
					DesTextoAmplio:  "Envío de tamaño superior al buzón.",
				},
				{
					CodEvento:       "H01I350V",
					FecEvento:       "22/08/2026",
					HorEvento:       "14:05:00",
					DesTextoResumen: "A disposición del destinatario",
				},
				{
					CodEvento:       "I01H210V",
					FecEvento:       "24/08/2026",
					HorEvento:       "09:30:15",
					DesTextoResumen: "Entregado",
				},
			},
		}

		p, err := Normalize(raw, false)
		if err != nil {
			t.Fatalf("Normalize returned unexpected error: %v", err)
		}

		if p.TrackingCode != "PQ4F7G0712345670128001A" {
			t.Fatalf("TrackingCode = %q", p.TrackingCode)
		}
		if p.Carrier != CarrierCorreos {
			t.Fatalf("Carrier = %q, want %q", p.Carrier, CarrierCorreos)
		}
		if p.Status != StatusDelivered {
			t.Fatalf("Status = %q, want %q", p.Status, StatusDelivered)
		}
		if !p.Delivered {
			t.Fatalf("Delivered = false, want true")
		}
		if p.DeliveredAt != "2026-08-24T09:30:15+02:00" {
			t.Fatalf("DeliveredAt = %q, want CEST +02:00 timestamp", p.DeliveredAt)
		}
		if !p.Pickup || p.PickupOffice != "MADRID SUC 37. LA ELIPA" {
			t.Fatalf("Pickup = (%v, %q), want (true, MADRID SUC 37. LA ELIPA)", p.Pickup, p.PickupOffice)
		}
		if p.WeightGrams == nil || *p.WeightGrams != 380 {
			t.Fatalf("WeightGrams = %v, want 380", p.WeightGrams)
		}
		if p.WeightKg == nil || *p.WeightKg != 0.38 {
			t.Fatalf("WeightKg = %v, want 0.38", p.WeightKg)
		}
		if p.Dimensions == nil || p.Dimensions.Text != "24 x 22 x 13 cm" {
			t.Fatalf("Dimensions = %+v, want 24 x 22 x 13 cm", p.Dimensions)
		}
		if len(p.Events) != 4 {
			t.Fatalf("len(Events) = %d, want 4", len(p.Events))
		}
		if p.LatestEvent == nil || p.LatestEvent.Code != "I01H210V" {
			t.Fatalf("LatestEvent = %+v", p.LatestEvent)
		}
		wantURL := "https://www.correos.es/es/es/herramientas/localizador/envios/detalle?tracking-number=PQ4F7G0712345670128001A"
		if p.TrackingURL != wantURL {
			t.Fatalf("TrackingURL = %q, want %q", p.TrackingURL, wantURL)
		}
		if p.Raw != nil {
			t.Fatalf("Raw should be nil when includeRaw=false")
		}
	})

	t.Run("correos express parcel in winter CET timezone", func(t *testing.T) {
		raw := RawEnvelope{
			CodEnvio: "3230001234567890",
			Error:    &RawError{CodError: "0", DesError: "OK"},
			Eventos: []RawEvent{
				{
					CodEvento:       "X010000V",
					FecEvento:       "15/12/2026",
					HorEvento:       "18:00:00",
					DesTextoResumen: "Informado",
				},
				{
					CodEvento:       "X080000V",
					FecEvento:       "17/12/2026",
					HorEvento:       "08:15:00",
					DesTextoResumen: "En reparto",
				},
			},
		}

		p, err := Normalize(raw, true)
		if err != nil {
			t.Fatalf("Normalize returned unexpected error: %v", err)
		}

		if p.Carrier != CarrierCorreosExpress {
			t.Fatalf("Carrier = %q, want %q", p.Carrier, CarrierCorreosExpress)
		}
		if p.Status != StatusOutForDelivery {
			t.Fatalf("Status = %q, want %q", p.Status, StatusOutForDelivery)
		}
		if p.Delivered {
			t.Fatalf("Delivered = true, want false")
		}
		if p.LatestEvent == nil || p.LatestEvent.Timestamp != "2026-12-17T08:15:00+01:00" {
			t.Fatalf("LatestEvent.Timestamp = %+v, want CET +01:00", p.LatestEvent)
		}
		if p.Raw == nil {
			t.Fatalf("Raw should be populated when includeRaw=true")
		}
	})

	t.Run("unmapped event code surfaces unknown without guessing", func(t *testing.T) {
		raw := RawEnvelope{
			CodEnvio: "PQ0000000000ES",
			Error:    &RawError{CodError: "0", DesError: "OK"},
			Eventos: []RawEvent{
				{
					CodEvento:       "Z999999X",
					FecEvento:       "17/12/2026",
					HorEvento:       "",
					DesTextoResumen: "Evento experimental",
				},
			},
		}

		p, err := Normalize(raw, false)
		if err != nil {
			t.Fatalf("Normalize returned unexpected error: %v", err)
		}
		if p.Status != StatusUnknown {
			t.Fatalf("Status = %q, want %q", p.Status, StatusUnknown)
		}
		if p.RawStatusCode != "Z999999X" || p.RawStatus != "Evento experimental" {
			t.Fatalf("raw status not preserved: code=%q text=%q", p.RawStatusCode, p.RawStatus)
		}
		if p.LatestEvent == nil || p.LatestEvent.Timestamp != "2026-12-17T00:00:00+01:00" {
			t.Fatalf("missing time should default to midnight CET, got %+v", p.LatestEvent)
		}
	})

	t.Run("unparseable event timestamp returns upstream error instead of dropping event", func(t *testing.T) {
		raw := RawEnvelope{
			CodEnvio: "PQ0000000000ES",
			Error:    &RawError{CodError: "0", DesError: "OK"},
			Eventos: []RawEvent{
				{
					CodEvento:       "P040000V",
					FecEvento:       "15/12/2026",
					HorEvento:       "06:52:17",
					DesTextoResumen: "Clasificado",
				},
				{
					CodEvento:       "I01H210V",
					FecEvento:       "2026-12-16",
					HorEvento:       "13:12:42",
					DesTextoResumen: "Entregado",
				},
			},
		}
		if _, err := Normalize(raw, false); err == nil {
			t.Fatalf("expected error on unparseable event timestamp, got nil")
		}
	})
}
