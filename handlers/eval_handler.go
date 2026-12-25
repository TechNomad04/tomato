package handlers

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"tomato/controllers"
	"tomato/models"
	"tomato/repositories"
	"tomato/services"
)

type EvalHandler struct {
	Enabled         bool
	EvalRepo        *repositories.EvalRepository
	AuthController  *controllers.AuthController
	LocationService *services.LocationService
}

type evalActorsReq struct {
	Riders        int             `json:"riders"`
	Restaurants   int             `json:"restaurants"`
	Customers     int             `json:"customers"`
	Near          models.GeoPoint `json:"near" binding:"required"`
	City          string          `json:"city"`
	RiderCapacity int             `json:"rider_capacity"`
}

func (h *EvalHandler) CreateActors(c *gin.Context) {
	if !h.Enabled {
		c.JSON(http.StatusNotFound, models.NewErrorResponse("not_found", "eval hooks are disabled"))
		return
	}
	var req evalActorsReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "near.lat and near.lng are required"))
		return
	}
	if req.Riders < 0 || req.Restaurants < 0 || req.Customers < 0 || req.Riders > 500 || req.Restaurants > 200 || req.Customers > 500 {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "actor counts out of allowed bounds"))
		return
	}
	if req.RiderCapacity <= 0 {
		req.RiderCapacity = 2
	}

	batch, err := h.EvalRepo.CreateEvalActors(
		c.Request.Context(),
		req.Riders,
		req.Restaurants,
		req.Customers,
		req.Near.Lat,
		req.Near.Lng,
		req.City,
		req.RiderCapacity,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.NewErrorResponse("internal_error", "failed to create eval actors"))
		return
	}

	ridersOut := make([]gin.H, 0, len(batch.Riders))
	for _, r := range batch.Riders {
		token, err := h.AuthController.SignToken(r.UserID, "rider", 24*time.Hour)
		if err != nil {
			c.JSON(http.StatusInternalServerError, models.NewErrorResponse("internal_error", "failed to sign rider token"))
			return
		}
		if h.LocationService != nil {
			_ = h.LocationService.SeedInitialLocation(c.Request.Context(), r.UserID, r.Lat, r.Lng)
		}
		ridersOut = append(ridersOut, gin.H{
			"id":       r.UserID,
			"token":    token,
			"capacity": r.Capacity,
		})
	}

	restaurantsOut := make([]gin.H, 0, len(batch.Restaurants))
	for _, rest := range batch.Restaurants {
		token, err := h.AuthController.SignToken(rest.OwnerUserID, "restaurant", 24*time.Hour)
		if err != nil {
			c.JSON(http.StatusInternalServerError, models.NewErrorResponse("internal_error", "failed to sign restaurant token"))
			return
		}
		restaurantsOut = append(restaurantsOut, gin.H{
			"id":                 rest.ProfileID,
			"owner_user_id":      rest.OwnerUserID,
			"default_product_id": rest.DefaultProductID,
			"token":              token,
		})
	}

	customersOut := make([]gin.H, 0, len(batch.Customers))
	for _, cust := range batch.Customers {
		token, err := h.AuthController.SignToken(cust.UserID, "customer", 24*time.Hour)
		if err != nil {
			c.JSON(http.StatusInternalServerError, models.NewErrorResponse("internal_error", "failed to sign customer token"))
			return
		}
		customersOut = append(customersOut, gin.H{
			"id":    cust.UserID,
			"token": token,
		})
	}

	c.JSON(http.StatusCreated, gin.H{
		"riders":      ridersOut,
		"restaurants": restaurantsOut,
		"customers":   customersOut,
	})
}
