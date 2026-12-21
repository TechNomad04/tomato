package models

import "github.com/golang-jwt/jwt/v5"

type Claims struct {
    UserId string `json:"sub"`
    Role   string `json:"role"`
    jwt.RegisteredClaims
}
