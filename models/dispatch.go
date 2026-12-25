package models

import "time"

type RiderProfile struct {
	UserID       int64      `json:"user_id"`
	Capacity     int        `json:"capacity"`
	ActiveOrders int        `json:"active_orders"`
	IsOnline     bool       `json:"is_online"`
	IsAvailable  bool       `json:"is_available"`
	City         string     `json:"city"`
	LastLat      *float64   `json:"last_lat,omitempty"`
	LastLng      *float64   `json:"last_lng,omitempty"`
	Heading      float64    `json:"heading"`
	SpeedKmh     float64    `json:"speed_kmh"`
	LastSeenAt   *time.Time `json:"last_seen_at,omitempty"`
}

type DispatchOffer struct {
	OfferID                int64      `json:"offer_id"`
	OrderID                int64      `json:"order_id"`
	RiderID                int64      `json:"rider_id"`
	Status                 string     `json:"status"`
	DistanceToRestaurantKm float64    `json:"distance_to_restaurant_km"`
	DistanceToCustomerKm   float64    `json:"distance_to_customer_km"`
	Score                  float64    `json:"score"`
	IsBatched              bool       `json:"is_batched"`
	ExpiresAt              time.Time  `json:"expires_at"`
	RespondedAt            *time.Time `json:"responded_at,omitempty"`
	CreatedAt              time.Time  `json:"created_at"`
}

type DispatchJob struct {
	OrderID         int64     `json:"order_id"`
	Status          string    `json:"status"`
	Attempts        int       `json:"attempts"`
	CurrentRadiusKm float64   `json:"current_radius_km"`
	SurgeMultiplier float64   `json:"surge_multiplier"`
	LastError       string    `json:"last_error"`
	NextAttemptAt   time.Time `json:"next_attempt_at"`
}

type TrackingEvent struct {
	Type            string      `json:"type"`
	OrderID         int64       `json:"order_id"`
	Status          OrderStatus `json:"status,omitempty"`
	PaymentStatus   string      `json:"payment_status,omitempty"`
	AssignedRiderID *int64      `json:"assigned_rider_id,omitempty"`
	RiderLat        *float64    `json:"rider_lat,omitempty"`
	RiderLng        *float64    `json:"rider_lng,omitempty"`
	Heading         *float64    `json:"heading,omitempty"`
	SpeedKmh        *float64    `json:"speed_kmh,omitempty"`
	ETASeconds      int         `json:"eta_seconds"`
	DelayReason     string      `json:"delay_reason,omitempty"`
	Timestamp       time.Time   `json:"timestamp"`
}

type GeoPoint struct {
	Lat float64 `json:"lat" binding:"required,gte=-90,lte=90"`
	Lng float64 `json:"lng" binding:"required,gte=-180,lte=180"`
}
