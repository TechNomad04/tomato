package middleware

import (
    "net/http"

    "github.com/gin-gonic/gin"

    "tomato/models"
)

func RoleRequired(requiredRole string) gin.HandlerFunc {
    return func(c *gin.Context) {
        user, exists := c.Get("user")

        if !exists {
            c.JSON(http.StatusUnauthorized, gin.H{
                "error": "User not found",
            })
            c.Abort()
            return
        }

        claims, ok := user.(*models.Claims)
        if !ok {
            c.JSON(http.StatusUnauthorized, gin.H{
                "error": "Invalid user claims",
            })
            c.Abort()
            return
        }

        if claims.Role != requiredRole {
            c.JSON(http.StatusForbidden, gin.H{
                "error": "Access denied. Required role: " + requiredRole,
            })
            c.Abort()
            return
        }

        c.Next()
    }
}
