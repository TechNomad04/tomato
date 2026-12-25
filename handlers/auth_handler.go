package handlers

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"

	"tomato/controllers"
	"tomato/models"
	"tomato/repositories"
)

type AuthHandler struct {
	AuthController *controllers.AuthController
}

type RegisterRequest struct {
	Username string   `json:"username" validate:"required,min=3,max=30"`
	Email    string   `json:"email" validate:"required,email,max=255"`
	Password string   `json:"password" validate:"required,min=8"`
	Role     string   `json:"role" validate:"required,oneof=customer restaurant rider"`
	City     string   `json:"city" validate:"max=100"`
	Lat      *float64 `json:"lat" validate:"omitempty,gte=-90,lte=90"`
	Lng      *float64 `json:"lng" validate:"omitempty,gte=-180,lte=180"`
}

type LoginRequest struct {
	Email    string `json:"email" validate:"required,email,max=255"`
	Password string `json:"password" validate:"required"`
}

type UpdateLocationRequest struct {
	City string   `json:"city" binding:"required,max=100"`
	Lat  *float64 `json:"lat" binding:"omitempty,gte=-90,lte=90"`
	Lng  *float64 `json:"lng" binding:"omitempty,gte=-180,lte=180"`
}

var validate = validator.New()

func (h *AuthHandler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("bad_request", "Invalid request body"))
		return
	}
	if err := validate.Struct(req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "Input validation failed"))
		return
	}
	token, err := h.AuthController.Login(c.Request.Context(), req.Email, req.Password)
	if err != nil {
		if errors.Is(err, controllers.ErrInvalidCredentials) {
			c.JSON(http.StatusUnauthorized, models.NewErrorResponse("invalid_credentials", "Invalid email or password"))
			return
		}
		c.JSON(http.StatusInternalServerError, models.NewErrorResponse("internal_error", "Could not log in"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token})
}

func (h *AuthHandler) Register(c *gin.Context) {
	var req RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("bad_request", "Invalid request body"))
		return
	}
	if err := validate.Struct(req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "Invalid input"))
		return
	}
	user, err := h.AuthController.Register(c.Request.Context(), req.Username, req.Email, req.Password, req.Role, req.City, req.Lat, req.Lng)
	if err != nil {
		switch {
		case errors.Is(err, controllers.ErrInvalidRole), errors.Is(err, controllers.ErrPasswordTooLong):
			c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", err.Error()))
		case errors.Is(err, repositories.ErrEmailTaken):
			c.JSON(http.StatusConflict, models.NewErrorResponse("email_taken", "Email already exists"))
		default:
			c.JSON(http.StatusInternalServerError, models.NewErrorResponse("internal_error", "Could not register user"))
		}
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"message": "Registration successful",
		"user":    user,
	})
}

func (h *AuthHandler) Me(c *gin.Context) {
	claims := c.MustGet("user").(*models.Claims)
	u, err := h.AuthController.UserRepo.GetUserByID(c.Request.Context(), claims.UserID)
	if err != nil {
		c.JSON(http.StatusNotFound, models.NewErrorResponse("not_found", "User not found"))
		return
	}
	c.JSON(http.StatusOK, u)
}

func (h *AuthHandler) UpdateLocation(c *gin.Context) {
	claims := c.MustGet("user").(*models.Claims)
	var req UpdateLocationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "city is required and coordinates must be valid"))
		return
	}
	if err := h.AuthController.UserRepo.UpdateUserLocation(c.Request.Context(), claims.UserID, req.City, req.Lat, req.Lng); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"city": req.City, "lat": req.Lat, "lng": req.Lng})
}
