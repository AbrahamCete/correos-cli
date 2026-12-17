package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/AbrahamCete/correos-cli/internal/correos"
)

func TestMockServerScenarios(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()

	client := correos.NewClient(
		correos.WithBaseURL(srv.URL),
		correos.WithHTTPClient(srv.Client()),
		correos.WithBatchDelay(0),
	)

	t.Run("delivered correos fixture", func(t *testing.T) {
		p, err := client.Track(context.Background(), "PQDEMO0001ES", correos.TrackOptions{})
		if err != nil {
			t.Fatalf("Track failed: %v", err)
		}
		if p.Status != correos.StatusDelivered || p.Carrier != correos.CarrierCorreos || len(p.Events) != 4 {
			t.Fatalf("unexpected parcel: %+v", p)
		}
	})

	t.Run("last_only returns 1 event", func(t *testing.T) {
		p, err := client.Track(context.Background(), "PQDEMO0001ES", correos.TrackOptions{LastOnly: true})
		if err != nil {
			t.Fatalf("Track failed: %v", err)
		}
		if len(p.Events) != 1 || p.Status != correos.StatusDelivered {
			t.Fatalf("expected 1 event, got %d", len(p.Events))
		}
	})

	t.Run("pickup office fixture", func(t *testing.T) {
		p, err := client.Track(context.Background(), "PQDEMO0002ES", correos.TrackOptions{})
		if err != nil {
			t.Fatalf("Track failed: %v", err)
		}
		if p.Status != correos.StatusAtPickupPoint || p.PickupOffice != "MADRID SUC 37. LA ELIPA" {
			t.Fatalf("unexpected pickup parcel: %+v", p)
		}
	})

	t.Run("correos express fixture", func(t *testing.T) {
		p, err := client.Track(context.Background(), "3230001234567890", correos.TrackOptions{})
		if err != nil {
			t.Fatalf("Track failed: %v", err)
		}
		if p.Carrier != correos.CarrierCorreosExpress || p.Status != correos.StatusOutForDelivery {
			t.Fatalf("unexpected express parcel: %+v", p)
		}
	})

	t.Run("unmapped event stays unknown", func(t *testing.T) {
		p, err := client.Track(context.Background(), "PQDEMO0005ES", correos.TrackOptions{})
		if err != nil {
			t.Fatalf("Track failed: %v", err)
		}
		if p.Status != correos.StatusUnknown || p.KnownStatus {
			t.Fatalf("expected unknown status, got %+v", p)
		}
	})

	t.Run("simulated 503 returns UpstreamError", func(t *testing.T) {
		_, err := client.Track(context.Background(), "PQERROR503ES", correos.TrackOptions{})
		var ue *correos.UpstreamError
		if !errors.As(err, &ue) || ue.StatusCode != 503 {
			t.Fatalf("expected HTTP 503 UpstreamError, got %T (%v)", err, err)
		}
	})

	t.Run("unknown code returns NotFoundError", func(t *testing.T) {
		_, err := client.Track(context.Background(), "PQUNKNOWN99ES", correos.TrackOptions{})
		var nf *correos.NotFoundError
		if !errors.As(err, &nf) || nf.ErrorCode != "3" {
			t.Fatalf("expected NotFoundError codError=3, got %T (%v)", err, err)
		}
	})
}
