package handlers

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"tomato/models"
	"tomato/repositories"
	"tomato/services"
)

type PaymentHandler struct {
	PaymentService  *services.PaymentService
	MarketRepo      *repositories.MarketplaceRepository
	DispatchService *services.DispatchService
}

func (h *PaymentHandler) Webhook(c *gin.Context) {
	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("bad_request", "failed to read request body"))
		return
	}
	if rzpSig := c.GetHeader("X-Razorpay-Signature"); rzpSig != "" {
		h.processRazorpay(c, rzpSig, rawBody)
		return
	}
	sig := c.GetHeader("X-Signature")
	dup, order, err := h.PaymentService.HandleStandardWebhook(c.Request.Context(), sig, rawBody)
	if err != nil {
		h.handleWebhookError(c, err)
		return
	}
	if dup {
		c.JSON(http.StatusOK, gin.H{"status": "duplicate"})
		return
	}
	if order != nil && h.DispatchService != nil {
		h.DispatchService.PublishOrderEvent(c.Request.Context(), order, "payment_update")
	}
	c.JSON(http.StatusOK, gin.H{"status": "processed", "order": order})
}

func (h *PaymentHandler) RazorpayWebhook(c *gin.Context) {
	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("bad_request", "failed to read request body"))
		return
	}
	h.processRazorpay(c, c.GetHeader("X-Razorpay-Signature"), rawBody)
}

func (h *PaymentHandler) processRazorpay(c *gin.Context, sig string, rawBody []byte) {
	dup, order, err := h.PaymentService.HandleRazorpayWebhook(c.Request.Context(), sig, c.GetHeader("X-Razorpay-Event-Id"), rawBody)
	if err != nil {
		h.handleWebhookError(c, err)
		return
	}
	if dup {
		c.JSON(http.StatusOK, gin.H{"status": "duplicate"})
		return
	}
	if order != nil && h.DispatchService != nil {
		h.DispatchService.PublishOrderEvent(c.Request.Context(), order, "payment_update")
	}
	c.JSON(http.StatusOK, gin.H{"status": "processed", "order": order})
}

func (h *PaymentHandler) CreateRazorpayOrder(c *gin.Context) {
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
	if order.PaymentStatus == models.PaymentPaid {
		c.JSON(http.StatusConflict, models.NewErrorResponse("already_paid", "order is already paid"))
		return
	}
	resp, err := h.PaymentService.CreateRazorpayOrder(c.Request.Context(), order)
	if err != nil {
		if errors.Is(err, services.ErrRazorpayNotConfigured) {
			c.JSON(http.StatusServiceUnavailable, models.NewErrorResponse("razorpay_not_configured", err.Error()))
			return
		}
		c.JSON(http.StatusBadGateway, models.NewErrorResponse("payment_provider_error", err.Error()))
		return
	}
	c.JSON(http.StatusCreated, resp)
}

func (h *PaymentHandler) handleWebhookError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, services.ErrInvalidWebhookSignature), errors.Is(err, services.ErrWebhookTimestampExpired):
		c.JSON(http.StatusUnauthorized, models.NewErrorResponse("invalid_signature", err.Error()))
	case errors.Is(err, repositories.ErrNotFound):
		c.JSON(http.StatusNotFound, models.NewErrorResponse("not_found", "referenced order not found"))
	default:
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("bad_request", err.Error()))
	}
}
