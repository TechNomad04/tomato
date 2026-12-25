package handlers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"tomato/models"
	"tomato/repositories"
	"tomato/services"
)

type RiderHandler struct {
	DispatchRepo    *repositories.DispatchRepository
	LocationService *services.LocationService
	DispatchService *services.DispatchService
}

func (h *RiderHandler) checkRiderAccess(c *gin.Context) (int64, bool) {
	actorID, role := user(c)
	riderID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || riderID < 1 {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid rider id"))
		return 0, false
	}
	if role != "admin" && (role != "rider" || actorID != riderID) {
		c.JSON(http.StatusForbidden, models.NewErrorResponse("forbidden", "cannot access another rider's resources"))
		return 0, false
	}
	return riderID, true
}

func (h *RiderHandler) UpdateLocation(c *gin.Context) {
	riderID, ok := h.checkRiderAccess(c)
	if !ok {
		return
	}
	var req struct {
		Lat      *float64 `json:"lat" binding:"required,gte=-90,lte=90"`
		Lng      *float64 `json:"lng" binding:"required,gte=-180,lte=180"`
		Heading  float64  `json:"heading" binding:"gte=0,lte=360"`
		SpeedKmh float64  `json:"speed_kmh" binding:"gte=0,lte=150"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "valid lat and lng are required"))
		return
	}
	if err := h.LocationService.RecordLocation(c.Request.Context(), services.RiderLocationUpdate{
		RiderID:  riderID,
		Lat:      *req.Lat,
		Lng:      *req.Lng,
		Heading:  req.Heading,
		SpeedKmh: req.SpeedKmh,
	}); err != nil {
		c.JSON(http.StatusInternalServerError, models.NewErrorResponse("internal_error", "failed to record location"))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"rider_id": riderID,
		"lat":      *req.Lat,
		"lng":      *req.Lng,
		"online":   true,
	})
}

func (h *RiderHandler) ListOffers(c *gin.Context) {
	riderID, ok := h.checkRiderAccess(c)
	if !ok {
		return
	}
	offers, err := h.DispatchRepo.ListRiderOffers(c.Request.Context(), riderID)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"offers": offers})
}

func (h *RiderHandler) AcceptOffer(c *gin.Context) {
	riderID, ok := h.checkRiderAccess(c)
	if !ok {
		return
	}
	offerID, err := strconv.ParseInt(c.Param("offerId"), 10, 64)
	if err != nil || offerID < 1 {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid offer id"))
		return
	}
	order, err := h.DispatchRepo.AcceptOffer(c.Request.Context(), riderID, offerID)
	if err != nil {
		fail(c, err)
		return
	}
	if h.DispatchService != nil {
		h.DispatchService.PublishOrderEvent(c.Request.Context(), order, "rider_assigned")
	}
	c.JSON(http.StatusOK, gin.H{
		"message":  "offer accepted",
		"offer_id": offerID,
		"order_id": order.ID,
		"rider_id": riderID,
		"order":    order,
	})
}

func (h *RiderHandler) DeclineOffer(c *gin.Context) {
	riderID, ok := h.checkRiderAccess(c)
	if !ok {
		return
	}
	offerID, err := strconv.ParseInt(c.Param("offerId"), 10, 64)
	if err != nil || offerID < 1 {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid offer id"))
		return
	}
	orderID, err := h.DispatchRepo.DeclineOffer(c.Request.Context(), riderID, offerID)
	if err != nil {
		fail(c, err)
		return
	}
	if h.DispatchService != nil {
		_ = h.DispatchService.Enqueue(c.Request.Context(), orderID)
	}
	c.JSON(http.StatusOK, gin.H{"message": "offer declined", "offer_id": offerID, "order_id": orderID})
}

func (h *RiderHandler) GetProfile(c *gin.Context) {
	riderID, ok := h.checkRiderAccess(c)
	if !ok {
		return
	}
	p, err := h.DispatchRepo.GetRiderProfile(c.Request.Context(), riderID)
	if err != nil {
		fail(c, err)
		return
	}
	rLat, rLng, heading, speed, online := h.LocationService.GetLatestLocation(c.Request.Context(), riderID)
	if rLat != nil && rLng != nil {
		p.LastLat = rLat
		p.LastLng = rLng
		p.Heading = heading
		p.SpeedKmh = speed
	}
	p.IsOnline = online
	c.JSON(http.StatusOK, p)
}

func (h *RiderHandler) UpdateAvailability(c *gin.Context) {
	riderID, ok := h.checkRiderAccess(c)
	if !ok {
		return
	}
	var req struct {
		IsAvailable *bool `json:"is_available" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "is_available boolean is required"))
		return
	}
	if err := h.DispatchRepo.SetRiderAvailability(c.Request.Context(), riderID, *req.IsAvailable); err != nil {
		fail(c, err)
		return
	}
	if !*req.IsAvailable {
		h.LocationService.RemoveOfflineRider(c.Request.Context(), riderID)
	}
	c.JSON(http.StatusOK, gin.H{"rider_id": riderID, "is_available": *req.IsAvailable})
}

func (h *RiderHandler) UpdateCapacity(c *gin.Context) {
	riderID, ok := h.checkRiderAccess(c)
	if !ok {
		return
	}
	var req struct {
		Capacity int `json:"capacity" binding:"required,gte=1,lte=10"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "capacity must be between 1 and 10"))
		return
	}
	if err := h.DispatchRepo.SetRiderCapacity(c.Request.Context(), riderID, req.Capacity); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"rider_id": riderID, "capacity": req.Capacity})
}
