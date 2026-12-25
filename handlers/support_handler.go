package handlers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"tomato/models"
	"tomato/repositories"
	"tomato/services"
)

type SupportHandler struct {
	AIService    *services.AISupportService
	MarketRepo   *repositories.MarketplaceRepository
	DispatchRepo *repositories.DispatchRepository
}

func (h *SupportHandler) Ask(c *gin.Context) {
	actorID, role := user(c)
	var req struct {
		OrderID  int64  `json:"order_id" binding:"required,gt=0"`
		Question string `json:"question" binding:"required,min=2,max=500"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "order_id and question are required"))
		return
	}
	ans, err := h.AIService.Ask(c.Request.Context(), req.OrderID, actorID, role, req.Question)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, ans)
}

func (h *SupportHandler) DelayedOrders(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	orders, err := h.MarketRepo.ListDelayedOrders(c.Request.Context(), limit)
	if err != nil {
		fail(c, err)
		return
	}
	counts := map[string]int{}
	for _, o := range orders {
		counts[o.DelayReason]++
	}
	c.JSON(http.StatusOK, gin.H{
		"total":  len(orders),
		"counts": counts,
		"orders": orders,
	})
}

func (h *SupportHandler) SurgeStatus(c *gin.Context) {
	surge, err := h.DispatchRepo.ComputeSurgeMultiplier(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.NewErrorResponse("internal_error", "failed to compute surge"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"surge_multiplier": surge})
}
