package models

import "math"

type OrderStatus string

const (
	OrderPlaced    OrderStatus = "PLACED"
	OrderAccepted  OrderStatus = "ACCEPTED"
	OrderReady     OrderStatus = "READY"
	OrderPickedUp  OrderStatus = "PICKED_UP"
	OrderDelivered OrderStatus = "DELIVERED"
	OrderCancelled OrderStatus = "CANCELLED"
)

type PaymentStatus string

const (
	PaymentPending  PaymentStatus = "PENDING"
	PaymentPaid     PaymentStatus = "PAID"
	PaymentFailed   PaymentStatus = "FAILED"
	PaymentRefunded PaymentStatus = "REFUNDED"
)

const (
	DelayNone                      = "none"
	DelayAwaitingPayment           = "awaiting_payment"
	DelayRestaurantAcceptanceDelay = "restaurant_acceptance_delay"
	DelayKitchenPrepDelay          = "kitchen_prep_delay"
	DelayWaitingForRider           = "waiting_for_rider"
	DelayRiderPickupDelay          = "rider_pickup_delay"
	DelayInTransitDelay            = "in_transit_delay"
	DelayRiderOffline              = "rider_offline"
	DelayOrderCancelled            = "order_cancelled"
)

func IsValidTransition(current, next OrderStatus) bool {
	allowed := map[OrderStatus]OrderStatus{
		OrderPlaced:   OrderAccepted,
		OrderAccepted: OrderReady,
		OrderReady:    OrderPickedUp,
		OrderPickedUp: OrderDelivered,
	}
	if allowed[current] == next {
		return true
	}
	return next == OrderCancelled && (current == OrderPlaced || current == OrderAccepted)
}

func HaversineKm(lat1, lng1, lat2, lng2 float64) float64 {
	const earthRadiusKm = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLng := (lng2 - lng1) * math.Pi / 180.0
	rLat1 := lat1 * math.Pi / 180.0
	rLat2 := lat2 * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(rLat1)*math.Cos(rLat2)*math.Sin(dLng/2)*math.Sin(dLng/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusKm * c
}

func EstimateETASeconds(status OrderStatus, riderLat, riderLng *float64, restLat, restLng float64, custLat, custLng *float64, speedKmh float64) int {
	if status == OrderDelivered || status == OrderCancelled {
		return 0
	}
	if speedKmh < 10 {
		speedKmh = 25
	}
	if speedKmh > 50 {
		speedKmh = 50
	}
	kmPerSec := speedKmh / 3600.0
	targetLat, targetLng := restLat, restLng
	if custLat != nil && custLng != nil {
		targetLat, targetLng = *custLat, *custLng
	}
	tripKm := HaversineKm(restLat, restLng, targetLat, targetLng)
	switch status {
	case OrderPickedUp:
		if riderLat != nil && riderLng != nil {
			d := HaversineKm(*riderLat, *riderLng, targetLat, targetLng)
			return int(math.Ceil(d/kmPerSec)) + 60
		}
		return int(math.Ceil(tripKm/kmPerSec)) + 60
	case OrderReady:
		pickupSec := 120
		if riderLat != nil && riderLng != nil {
			dPickup := HaversineKm(*riderLat, *riderLng, restLat, restLng)
			pickupSec = int(math.Ceil(dPickup/kmPerSec)) + 120
		}
		return pickupSec + int(math.Ceil(tripKm/kmPerSec))
	case OrderAccepted:
		return 600 + int(math.Ceil(tripKm/kmPerSec))
	default:
		return 900 + int(math.Ceil(tripKm/kmPerSec))
	}
}
