package models

import "testing"

func TestValidOrderTransitions(t *testing.T) {
	tests := []struct {
		from, to OrderStatus
		want     bool
	}{
		{OrderPlaced, OrderAccepted, true},
		{OrderAccepted, OrderReady, true},
		{OrderReady, OrderPickedUp, true},
		{OrderPickedUp, OrderDelivered, true},
		{OrderPlaced, OrderCancelled, true},
		{OrderAccepted, OrderCancelled, true},
		{OrderReady, OrderCancelled, false},
		{OrderPickedUp, OrderCancelled, false},
		{OrderDelivered, OrderCancelled, false},
		{OrderPlaced, OrderReady, false},
		{OrderAccepted, OrderDelivered, false},
		{OrderDelivered, OrderPlaced, false},
		{OrderCancelled, OrderAccepted, false},
	}
	for _, tt := range tests {
		if got := IsValidTransition(tt.from, tt.to); got != tt.want {
			t.Errorf("IsValidTransition(%s,%s)=%v, want %v", tt.from, tt.to, got, tt.want)
		}
	}
}
