package routes

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"tomato/handlers"
	"tomato/middleware"
	"tomato/models"
)

func SetupRoutes(r *gin.Engine, authHandler *handlers.AuthHandler, jwtSecret []byte) {
	r.POST("/register", authHandler.Register)
	r.POST("/login", authHandler.Login)

	protected := r.Group("/api")
	protected.Use(middleware.AuthMiddleware(jwtSecret))

	protected.GET("/user", func(c *gin.Context) {
		user := c.MustGet("user").(*models.Claims)
		c.JSON(http.StatusOK, gin.H{
			"message": fmt.Sprintf("Welcome, user %d!", user.UserID),
		})
	})

	protected.GET("/admin", middleware.RoleRequired("admin"), func(c *gin.Context) {
		user := c.MustGet("user").(*models.Claims)
		c.JSON(http.StatusOK, gin.H{"message": fmt.Sprintf("Admin access granted, user %d!", user.UserID)})
	})

	protected.GET("/customer", middleware.RoleRequired("customer"), func(c *gin.Context) {
		user := c.MustGet("user").(*models.Claims)
		c.JSON(http.StatusOK, gin.H{"message": fmt.Sprintf("Customer access granted, user %d!", user.UserID)})
	})

	protected.GET("/restaurant", middleware.RoleRequired("restaurant"), func(c *gin.Context) {
		user := c.MustGet("user").(*models.Claims)
		c.JSON(http.StatusOK, gin.H{"message": fmt.Sprintf("Restaurant access granted, user %d!", user.UserID)})
	})

	protected.GET("/rider", middleware.RoleRequired("rider"), func(c *gin.Context) {
		user := c.MustGet("user").(*models.Claims)
		c.JSON(http.StatusOK, gin.H{"message": fmt.Sprintf("Rider access granted, user %d!", user.UserID)})
	})
}
