package services

import (
	"testing"
	"time"

	"tomato/models"
	"tomato/repositories"
)

func TestEstimateETASeconds(t *testing.T) {
	rLat, rLng := 12.9716, 77.5946
	cLat, cLng := 12.9816, 77.6046
	riderLat, riderLng := 12.9680, 77.5900

	etaReady := models.EstimateETASeconds(models.OrderReady, &riderLat, &riderLng, rLat, rLng, &cLat, &cLng, 25)
	etaPicked := models.EstimateETASeconds(models.OrderPickedUp, &riderLat, &riderLng, rLat, rLng, &cLat, &cLng, 25)
	etaDone := models.EstimateETASeconds(models.OrderDelivered, &riderLat, &riderLng, rLat, rLng, &cLat, &cLng, 25)

	if etaReady <= 0 {
		t.Fatalf("expected positive eta for READY, got %d", etaReady)
	}
	if etaPicked <= 0 {
		t.Fatalf("expected positive eta for PICKED_UP, got %d", etaPicked)
	}
	if etaDone != 0 {
		t.Fatalf("expected 0 eta for DELIVERED, got %d", etaDone)
	}
}

func TestClassifyDelayReason(t *testing.T) {
	now := time.Now()
	unpaid := &repositories.Order{Status: models.OrderPlaced, PaymentStatus: models.PaymentPending, CreatedAt: now}
	if got := ClassifyDelayReason(unpaid, false, now); got != models.DelayAwaitingPayment {
		t.Fatalf("expected awaiting_payment, got %s", got)
	}
	waiting := &repositories.Order{Status: models.OrderReady, PaymentStatus: models.PaymentPaid, AssignedRiderID: nil, UpdatedAt: now}
	if got := ClassifyDelayReason(waiting, false, now); got != models.DelayWaitingForRider {
		t.Fatalf("expected waiting_for_rider, got %s", got)
	}
	riderID := int64(42)
	offline := &repositories.Order{Status: models.OrderPickedUp, PaymentStatus: models.PaymentPaid, AssignedRiderID: &riderID, UpdatedAt: now}
	if got := ClassifyDelayReason(offline, false, now); got != models.DelayRiderOffline {
		t.Fatalf("expected rider_offline, got %s", got)
	}
}
