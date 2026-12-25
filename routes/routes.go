package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"tomato/handlers"
	"tomato/middleware"
	"tomato/models"
)

type RouterDeps struct {
	Auth          *handlers.AuthHandler
	Market        *handlers.MarketplaceHandler
	Rider         *handlers.RiderHandler
	Tracking      *handlers.TrackingHandler
	Payment       *handlers.PaymentHandler
	Support       *handlers.SupportHandler
	Eval          *handlers.EvalHandler
	JWTSecret     []byte
	GlobalLimiter *middleware.RateLimiter
	AuthLimiter   *middleware.RateLimiter
	SupportLimit  *middleware.RateLimiter
}

func SetupRoutes(r *gin.Engine, d RouterDeps) {
	r.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, models.NewErrorResponse("not_found", "Route not found"))
	})
	r.NoMethod(func(c *gin.Context) {
		c.JSON(http.StatusMethodNotAllowed, models.NewErrorResponse("method_not_allowed", "Method not allowed"))
	})

	if d.GlobalLimiter != nil {
		r.Use(d.GlobalLimiter.Middleware())
	}

	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/docs", handlers.SwaggerUI)
	r.GET("/openapi.json", handlers.OpenAPISpec)

	authGroup := r.Group("")
	if d.AuthLimiter != nil {
		authGroup.Use(d.AuthLimiter.Middleware())
	}
	authGroup.POST("/register", d.Auth.Register)
	authGroup.POST("/login", d.Auth.Login)

	r.POST("/api/payments/webhook", d.Payment.Webhook)
	r.POST("/api/payments/razorpay/webhook", d.Payment.RazorpayWebhook)
	r.POST("/api/eval/actors", d.Eval.CreateActors)

	api := r.Group("/api")
	api.Use(middleware.AuthMiddleware(d.JWTSecret))

	api.GET("/user", d.Auth.Me)
	api.PATCH("/user/location", d.Auth.UpdateLocation)
	api.GET("/admin", middleware.RoleRequired("admin"), func(c *gin.Context) {
		u := c.MustGet("user").(*models.Claims)
		c.JSON(http.StatusOK, gin.H{"message": "Admin access granted", "user_id": u.UserID})
	})

	ops := api.Group("/ops")
	ops.GET("/surge", d.Support.SurgeStatus)
	ops.GET("/delays", middleware.RoleRequired("admin"), d.Support.DelayedOrders)

	rest := api.Group("/restaurant")
	rest.Use(middleware.RoleRequired("restaurant"))
	rest.POST("/profile", d.Market.CreateRestaurant)
	rest.PUT("/profile", d.Market.UpdateRestaurant)
	rest.GET("/profile", d.Market.MyRestaurant)
	rest.PATCH("/availability", d.Market.RestaurantAvailability)
	rest.POST("/products", d.Market.AddProduct)
	rest.GET("/products", d.Market.MyProducts)
	rest.PUT("/products/:id", d.Market.UpdateProduct)
	rest.PATCH("/products/:id/availability", d.Market.ProductAvailability)
	rest.DELETE("/products/:id", d.Market.DeleteProduct)

	api.GET("/restaurants", d.Market.Restaurants)
	api.GET("/restaurants/search", d.Market.SearchRestaurants)
	api.GET("/restaurants/:id/products", d.Market.Products)

	cart := api.Group("/cart")
	cart.Use(middleware.RoleRequired("customer"))
	cart.GET("", d.Market.Cart)
	cart.POST("/items", d.Market.AddCartItem)
	cart.PATCH("/items/:id", d.Market.UpdateCartItem)
	cart.DELETE("/items/:id", d.Market.RemoveCartItem)

	orders := api.Group("/orders")
	orders.POST("", middleware.RoleRequired("customer"), d.Market.Checkout)
	orders.GET("/:id", d.Market.GetOrder)
	orders.POST("/:id/status", d.Market.UpdateOrderStatus)
	orders.PATCH("/:id/status", d.Market.UpdateOrderStatus)
	orders.PATCH("/:id/assign-rider", middleware.RoleRequired("restaurant", "admin"), d.Market.AssignRider)
	orders.GET("/:id/track", d.Tracking.TrackSSE)
	orders.GET("/:id/ws", d.Tracking.TrackWS)
	orders.POST("/:id/payment/razorpay", middleware.RoleRequired("customer", "admin"), d.Payment.CreateRazorpayOrder)

	riders := api.Group("/riders")
	riders.POST("/:id/location", d.Rider.UpdateLocation)
	riders.GET("/:id/offers", d.Rider.ListOffers)
	riders.POST("/:id/offers/:offerId/accept", d.Rider.AcceptOffer)
	riders.POST("/:id/offers/:offerId/decline", d.Rider.DeclineOffer)
	riders.GET("/:id/profile", d.Rider.GetProfile)
	riders.PATCH("/:id/availability", d.Rider.UpdateAvailability)
	riders.PATCH("/:id/capacity", d.Rider.UpdateCapacity)

	support := api.Group("/support")
	if d.SupportLimit != nil {
		support.Use(d.SupportLimit.Middleware())
	}
	support.POST("/ask", d.Support.Ask)
}
