package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"tomato/models"
)

func RoleRequired(roles ...string) gin.HandlerFunc {
	allowed := make(map[string]bool, len(roles))
	for _, r := range roles {
		allowed[r] = true
	}
	return func(c *gin.Context) {
		user, exists := c.Get("user")
		if !exists {
			c.JSON(http.StatusUnauthorized, models.NewErrorResponse("unauthorized", "User not found"))
			c.Abort()
			return
		}
		claims, ok := user.(*models.Claims)
		if !ok {
			c.JSON(http.StatusUnauthorized, models.NewErrorResponse("unauthorized", "Invalid user claims"))
			c.Abort()
			return
		}
		if !allowed[claims.Role] {
			c.JSON(http.StatusForbidden, models.NewErrorResponse("forbidden", "Access denied for role: "+claims.Role))
			c.Abort()
			return
		}
		c.Next()
	}
}
