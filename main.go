package main

import (
    "log"

    "github.com/gin-gonic/gin"

    "tomato/config"
    "tomato/controllers"
    "tomato/database"
    "tomato/handlers"
    "tomato/routes"
)

func main() {
    cfg := config.LoadConfig()

    db := database.Connect(cfg.DatabaseURL)
    defer db.Close()

    authController := &controllers.AuthController{
        JWTSecret: cfg.JWTSecret,
    }

    authHandler := &handlers.AuthHandler{
        AuthController: authController,
    }

    r := gin.Default()

    routes.SetupRoutes(
        r,
        authHandler,
        cfg.JWTSecret,
    )

    if err := r.Run(":8080"); err != nil {
        log.Fatal(err)
    }
}
