package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"tomato/models"
	"tomato/repositories"
	"tomato/services"
)

type MarketplaceHandler struct {
	Repo            *repositories.MarketplaceRepository
	UserRepo        *repositories.UserRepository
	SearchService   *services.RestaurantSearchService
	DispatchService *services.DispatchService
	LocationService *services.LocationService
	InitialRadiusKm float64
	DefaultSpeedKmh float64
}

func user(c *gin.Context) (int64, string) {
	cl := c.MustGet("user").(*models.Claims)
	return cl.UserID, cl.Role
}

func fail(c *gin.Context, e error) {
	switch {
	case errors.Is(e, repositories.ErrNotFound):
		c.JSON(http.StatusNotFound, models.NewErrorResponse("not_found", "Resource not found"))
	case errors.Is(e, repositories.ErrForbidden):
		c.JSON(http.StatusForbidden, models.NewErrorResponse("forbidden", e.Error()))
	case errors.Is(e, repositories.ErrPaymentRequired):
		c.JSON(http.StatusConflict, models.NewErrorResponse("payment_required", e.Error()))
	case errors.Is(e, repositories.ErrOfferExpired):
		c.JSON(http.StatusConflict, models.NewErrorResponse("offer_expired", e.Error()))
	case errors.Is(e, repositories.ErrOfferNotPending):
		c.JSON(http.StatusConflict, models.NewErrorResponse("offer_not_pending", e.Error()))
	case errors.Is(e, repositories.ErrOrderAlreadyAssigned):
		c.JSON(http.StatusConflict, models.NewErrorResponse("order_already_assigned", e.Error()))
	case errors.Is(e, repositories.ErrRiderAtCapacity):
		c.JSON(http.StatusConflict, models.NewErrorResponse("rider_at_capacity", e.Error()))
	case errors.Is(e, repositories.ErrInvalidTransition):
		c.JSON(http.StatusConflict, models.NewErrorResponse("invalid_transition", e.Error()))
	case errors.Is(e, repositories.ErrIdempotencyMismatch):
		c.JSON(http.StatusConflict, models.NewErrorResponse("idempotency_mismatch", e.Error()))
	case errors.Is(e, repositories.ErrConflict):
		c.JSON(http.StatusConflict, models.NewErrorResponse("conflict", e.Error()))
	case errors.Is(e, repositories.ErrUnavailable):
		c.JSON(http.StatusConflict, models.NewErrorResponse("unavailable", "Restaurant or product is unavailable"))
	default:
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("bad_request", e.Error()))
	}
}

type restaurantReq struct {
	Name        string  `json:"name" binding:"required,max=150"`
	Description string  `json:"description"`
	Address     string  `json:"address" binding:"required"`
	City        string  `json:"city" binding:"max=100"`
	Lat         float64 `json:"lat" binding:"gte=-90,lte=90"`
	Lng         float64 `json:"lng" binding:"gte=-180,lte=180"`
}

func (h *MarketplaceHandler) CreateRestaurant(c *gin.Context) {
	id, _ := user(c)
	var q restaurantReq
	if c.ShouldBindJSON(&q) != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "name and address are required and coordinates must be valid"))
		return
	}
	city := strings.TrimSpace(q.City)
	if city == "" && h.UserRepo != nil {
		if u, err := h.UserRepo.GetUserByID(c.Request.Context(), id); err == nil {
			city = u.City
		}
	}
	x, e := h.Repo.CreateRestaurant(c.Request.Context(), id, q.Name, q.Description, q.Address, city, q.Lat, q.Lng)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusCreated, x)
}

func (h *MarketplaceHandler) UpdateRestaurant(c *gin.Context) {
	id, _ := user(c)
	var q restaurantReq
	if c.ShouldBindJSON(&q) != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "name and address are required and coordinates must be valid"))
		return
	}
	x, e := h.Repo.UpdateRestaurantProfile(c.Request.Context(), id, q.Name, q.Description, q.Address, q.City, q.Lat, q.Lng)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusOK, x)
}

func (h *MarketplaceHandler) MyRestaurant(c *gin.Context) {
	id, _ := user(c)
	x, e := h.Repo.OwnRestaurant(c.Request.Context(), id)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusOK, x)
}

func (h *MarketplaceHandler) RestaurantAvailability(c *gin.Context) {
	id, _ := user(c)
	var q struct {
		IsOpen *bool `json:"is_open"`
	}
	if c.ShouldBindJSON(&q) != nil || q.IsOpen == nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "is_open boolean is required"))
		return
	}
	if e := h.Repo.SetRestaurantOpen(c.Request.Context(), id, *q.IsOpen); e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusOK, gin.H{"is_open": *q.IsOpen})
}

type productReq struct {
	Name        string `json:"name" binding:"required,max=150"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Price       string `json:"price" binding:"required"`
	ImageURL    string `json:"image_url"`
}

func (h *MarketplaceHandler) AddProduct(c *gin.Context) {
	id, _ := user(c)
	var q productReq
	if c.ShouldBindJSON(&q) != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid product fields"))
		return
	}
	p, e := h.Repo.AddProduct(c.Request.Context(), id, repositories.Product{
		Name: q.Name, Description: q.Description, Category: q.Category, Price: q.Price, ImageURL: q.ImageURL,
	})
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusCreated, p)
}

func (h *MarketplaceHandler) MyProducts(c *gin.Context) {
	id, _ := user(c)
	p, e := h.Repo.ListOwnProducts(c.Request.Context(), id)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusOK, gin.H{"products": p})
}

func (h *MarketplaceHandler) UpdateProduct(c *gin.Context) {
	id, _ := user(c)
	pid, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil || pid < 1 {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid product id"))
		return
	}
	var q productReq
	if c.ShouldBindJSON(&q) != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid product fields"))
		return
	}
	if e = h.Repo.UpdateProduct(c.Request.Context(), id, pid, repositories.Product{
		Name: q.Name, Description: q.Description, Category: q.Category, Price: q.Price, ImageURL: q.ImageURL,
	}); e != nil {
		fail(c, e)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *MarketplaceHandler) ProductAvailability(c *gin.Context) {
	id, _ := user(c)
	pid, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid product id"))
		return
	}
	var q struct {
		IsAvailable *bool `json:"is_available"`
	}
	if c.ShouldBindJSON(&q) != nil || q.IsAvailable == nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "is_available boolean is required"))
		return
	}
	if e = h.Repo.SetProductAvailable(c.Request.Context(), id, pid, *q.IsAvailable); e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusOK, gin.H{"is_available": *q.IsAvailable})
}

func (h *MarketplaceHandler) DeleteProduct(c *gin.Context) {
	id, _ := user(c)
	pid, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid product id"))
		return
	}
	if e = h.Repo.DeleteProduct(c.Request.Context(), id, pid); e != nil {
		fail(c, e)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *MarketplaceHandler) resolveCity(c *gin.Context) string {
	city := strings.TrimSpace(c.Query("city"))
	if city != "" {
		return city
	}
	if h.UserRepo != nil {
		if uVal, exists := c.Get("user"); exists {
			claims := uVal.(*models.Claims)
			if u, err := h.UserRepo.GetUserByID(c.Request.Context(), claims.UserID); err == nil {
				return strings.TrimSpace(u.City)
			}
		}
	}
	return ""
}

func (h *MarketplaceHandler) Restaurants(c *gin.Context) {
	city := h.resolveCity(c)
	x, e := h.Repo.ListRestaurants(c.Request.Context(), city)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusOK, gin.H{"city": city, "restaurants": x})
}

func (h *MarketplaceHandler) SearchRestaurants(c *gin.Context) {
	city := h.resolveCity(c)
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	var lat, lng *float64
	if raw := c.Query("lat"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			lat = &v
		}
	}
	if raw := c.Query("lng"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			lng = &v
		}
	}
	results, err := h.SearchService.Search(c.Request.Context(), services.SearchQuery{
		City:     city,
		Query:    strings.TrimSpace(c.Query("q")),
		Category: strings.TrimSpace(c.Query("category")),
		Lat:      lat,
		Lng:      lng,
		Limit:    limit,
		Offset:   offset,
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"city": city, "query": strings.TrimSpace(c.Query("q")), "restaurants": results})
}

func (h *MarketplaceHandler) Products(c *gin.Context) {
	rid, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid restaurant id"))
		return
	}
	x, e := h.Repo.ListProducts(c.Request.Context(), rid)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusOK, gin.H{"products": x})
}

func (h *MarketplaceHandler) AddCartItem(c *gin.Context) {
	id, _ := user(c)
	var q struct {
		ProductID int64 `json:"product_id" binding:"required,gt=0"`
		Quantity  int   `json:"quantity" binding:"required,gt=0,lte=99"`
	}
	if c.ShouldBindJSON(&q) != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "valid product_id and quantity are required"))
		return
	}
	if e := h.Repo.AddCartItem(c.Request.Context(), id, q.ProductID, q.Quantity); e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "item added to cart"})
}

func (h *MarketplaceHandler) Cart(c *gin.Context) {
	id, _ := user(c)
	x, e := h.Repo.GetCart(c.Request.Context(), id)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": x})
}

func (h *MarketplaceHandler) UpdateCartItem(c *gin.Context) {
	id, _ := user(c)
	item, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid cart item id"))
		return
	}
	var q struct {
		Quantity int `json:"quantity" binding:"required,gt=0,lte=99"`
	}
	if c.ShouldBindJSON(&q) != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "quantity must be between 1 and 99"))
		return
	}
	if e = h.Repo.UpdateCartQty(c.Request.Context(), id, item, q.Quantity); e != nil {
		fail(c, e)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *MarketplaceHandler) RemoveCartItem(c *gin.Context) {
	id, _ := user(c)
	item, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid cart item id"))
		return
	}
	if e = h.Repo.RemoveCartItem(c.Request.Context(), id, item); e != nil {
		fail(c, e)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *MarketplaceHandler) Checkout(c *gin.Context) {
	id, _ := user(c)
	key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if key == "" || len(key) > 100 {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "Idempotency-Key header is required (1-100 characters)"))
		return
	}
	var q struct {
		Items           []repositories.CheckoutItem `json:"items" binding:"required,min=1"`
		DeliveryAddress string                      `json:"delivery_address"`
		DeliveryCity    string                      `json:"delivery_city"`
		DeliveryLat     *float64                    `json:"delivery_lat" binding:"omitempty,gte=-90,lte=90"`
		DeliveryLng     *float64                    `json:"delivery_lng" binding:"omitempty,gte=-180,lte=180"`
	}
	if c.ShouldBindJSON(&q) != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "items with product_id and positive quantity are required"))
		return
	}
	seen := map[int64]bool{}
	for _, it := range q.Items {
		if it.ProductID < 1 || it.Quantity < 1 || seen[it.ProductID] {
			c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "product_id and quantity must be positive and unique"))
			return
		}
		seen[it.ProductID] = true
	}
	o, replay, e := h.Repo.Checkout(c.Request.Context(), id, key, repositories.CheckoutInput{
		Items:           q.Items,
		DeliveryAddress: q.DeliveryAddress,
		DeliveryCity:    q.DeliveryCity,
		DeliveryLat:     q.DeliveryLat,
		DeliveryLng:     q.DeliveryLng,
	})
	if e != nil {
		fail(c, e)
		return
	}
	h.populateETA(c, o)
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	}
	c.JSON(status, gin.H{
		"id":                o.ID,
		"status":            o.Status,
		"total":             o.Total,
		"payment_status":    o.PaymentStatus,
		"customer_id":       o.CustomerID,
		"restaurant_id":     o.RestaurantID,
		"assigned_rider_id": o.AssignedRiderID,
		"surge_multiplier":  o.SurgeMultiplier,
		"delivery_address":  o.DeliveryAddress,
		"delivery_city":     o.DeliveryCity,
		"delivery_lat":      o.DeliveryLat,
		"delivery_lng":      o.DeliveryLng,
		"eta_seconds":       o.ETASeconds,
		"delay_reason":      o.DelayReason,
		"created_at":        o.CreatedAt,
		"updated_at":        o.UpdatedAt,
		"idempotent_replay": replay,
	})
}

func (h *MarketplaceHandler) UpdateOrderStatus(c *gin.Context) {
	id, role := user(c)
	oid, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid order id"))
		return
	}
	var q struct {
		Status models.OrderStatus `json:"status" binding:"required"`
		Reason string             `json:"reason"`
	}
	if c.ShouldBindJSON(&q) != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "status is required"))
		return
	}
	next := models.OrderStatus(strings.ToUpper(strings.TrimSpace(string(q.Status))))
	order, shouldDispatch, e := h.Repo.ChangeOrderStatus(c.Request.Context(), oid, id, role, next, q.Reason, h.InitialRadiusKm)
	if e != nil {
		fail(c, e)
		return
	}
	if shouldDispatch && h.DispatchService != nil {
		_ = h.DispatchService.Enqueue(c.Request.Context(), oid)
	}
	if h.DispatchService != nil {
		h.DispatchService.PublishOrderEvent(c.Request.Context(), order, "status_update")
	}
	h.populateETA(c, order)
	c.JSON(http.StatusOK, order)
}

func (h *MarketplaceHandler) GetOrder(c *gin.Context) {
	id, role := user(c)
	oid, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid order id"))
		return
	}
	o, e := h.Repo.GetOrder(c.Request.Context(), oid, id, role)
	if e != nil {
		fail(c, e)
		return
	}
	h.populateETA(c, o)
	c.JSON(http.StatusOK, o)
}

func (h *MarketplaceHandler) AssignRider(c *gin.Context) {
	id, role := user(c)
	oid, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "invalid order id"))
		return
	}
	var q struct {
		RiderID int64 `json:"rider_id" binding:"required,gt=0"`
	}
	if c.ShouldBindJSON(&q) != nil {
		c.JSON(http.StatusBadRequest, models.NewErrorResponse("validation_error", "rider_id is required"))
		return
	}
	if e = h.Repo.AssignRider(c.Request.Context(), oid, id, q.RiderID, role); e != nil {
		fail(c, e)
		return
	}
	if o, err := h.Repo.GetOrder(c.Request.Context(), oid, id, role); err == nil && h.DispatchService != nil {
		h.DispatchService.PublishOrderEvent(c.Request.Context(), o, "rider_assigned")
	}
	c.JSON(http.StatusOK, gin.H{"message": "rider assigned", "rider_id": q.RiderID})
}

func (h *MarketplaceHandler) populateETA(c *gin.Context, o *repositories.Order) {
	var rLat, rLng *float64
	speed := h.DefaultSpeedKmh
	if speed <= 0 {
		speed = 25
	}
	online := false
	if o.AssignedRiderID != nil && h.LocationService != nil {
		var sp float64
		rLat, rLng, _, sp, online = h.LocationService.GetLatestLocation(c.Request.Context(), *o.AssignedRiderID)
		if sp > 0 {
			speed = sp
		}
	}
	o.ETASeconds = models.EstimateETASeconds(o.Status, rLat, rLng, o.RestaurantLat, o.RestaurantLng, o.DeliveryLat, o.DeliveryLng, speed)
	if o.DelayReason == "" || o.DelayReason == models.DelayNone {
		o.DelayReason = services.ClassifyDelayReason(o, online, time.Now())
	}
}
