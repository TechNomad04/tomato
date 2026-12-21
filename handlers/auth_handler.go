package handlers

import (
    "net/http"

    "github.com/gin-gonic/gin"
    "github.com/go-playground/validator/v10"

    "tomato/controllers"
)

type AuthHandler struct {
    AuthController *controllers.AuthController
}

var validate = validator.New()

type LoginRequest struct {
    Username string `json:"username" validate:"required,min=3,max=30"`
    Password string `json:"password" validate:"required"`
}

func (h *AuthHandler) Login(c *gin.Context) {
    var req LoginRequest

    if err := c.ShouldBindJSON(&req); err != nil {
        c.JSON(http.StatusBadRequest, gin.H{
            "error": "Invalid request",
        })
        return
    }

    if err := validate.Struct(req); err != nil {
        c.JSON(http.StatusBadRequest, gin.H{
            "error": "Input validation failed",
        })
        return
    }

    token, err := h.AuthController.Login(
        req.Username,
        req.Password,
    )

    if err != nil {
        c.JSON(http.StatusUnauthorized, gin.H{
            "error": "Invalid username or password",
        })
        return
    }

    c.JSON(http.StatusOK, gin.H{
        "token": token,
    })
}
