package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"tomato/models"
	"tomato/repositories"
	"tomato/services"
)

var wsUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

type TrackingHandler struct {
	MarketRepo      *repositories.MarketplaceRepository
	LocationService *services.LocationService
	Hub             *services.TrackingHub
	DefaultSpeedKmh float64
}

func (h *TrackingHandler) buildSnapshot(c *gin.Context, o *repositories.Order) models.TrackingEvent {
	var rLat, rLng *float64
	speed := h.DefaultSpeedKmh
	if speed <= 0 {
		speed = 25
	}
	if o.AssignedRiderID != nil && h.LocationService != nil {
		var sp float64
		rLat, rLng, _, sp, _ = h.LocationService.GetLatestLocation(c.Request.Context(), *o.AssignedRiderID)
		if sp > 0 {
			speed = sp
		}
	}
	eta := models.EstimateETASeconds(o.Status, rLat, rLng, o.RestaurantLat, o.RestaurantLng, o.DeliveryLat, o.DeliveryLng, speed)
	return models.TrackingEvent{
		Type:            "snapshot",
		OrderID:         o.ID,
		Status:          o.Status,
		PaymentStatus:   string(o.PaymentStatus),
		AssignedRiderID: o.AssignedRiderID,
		RiderLat:        rLat,
		RiderLng:        rLng,
		ETASeconds:      eta,
		DelayReason:     o.DelayReason,
		Timestamp:       time.Now().UTC(),
	}
}

func (h *TrackingHandler) TrackSSE(c *gin.Context) {
	actorID, role := user(c)
	orderID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || orderID < 1 {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid order id"))
		return
	}
	order, err := h.MarketRepo.GetOrder(c.Request.Context(), orderID, actorID, role)
	if err != nil {
		fail(c, err)
		return
	}

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, models.NewErrorResponse("internal_error", "streaming unsupported"))
		return
	}

	events, unsub := h.Hub.Subscribe(orderID)
	defer unsub()

	snapshot := h.buildSnapshot(c, order)
	writeSSEEvent(c.Writer, snapshot.Type, snapshot)
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	ctx := c.Request.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(c.Writer, "event: ping\ndata: {}\n\n")
			flusher.Flush()
		case evt, open := <-events:
			if !open {
				return
			}
			writeSSEEvent(c.Writer, evt.Type, evt)
			flusher.Flush()
		}
	}
}

func (h *TrackingHandler) TrackWS(c *gin.Context) {
	actorID, role := user(c)
	orderID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || orderID < 1 {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid order id"))
		return
	}
	order, err := h.MarketRepo.GetOrder(c.Request.Context(), orderID, actorID, role)
	if err != nil {
		fail(c, err)
		return
	}

	conn, err := wsUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer func() {
		_ = conn.Close()
	}()

	events, unsub := h.Hub.Subscribe(orderID)
	defer unsub()

	snapshot := h.buildSnapshot(c, order)
	if err := conn.WriteJSON(snapshot); err != nil {
		return
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-done:
			return
		case <-c.Request.Context().Done():
			return
		case <-heartbeat.C:
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case evt, open := <-events:
			if !open {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteJSON(evt); err != nil {
				return
			}
		}
	}
}

func writeSSEEvent(w http.ResponseWriter, eventType string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventType, string(data))
}
