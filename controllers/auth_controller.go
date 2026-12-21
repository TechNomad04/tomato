package controllers

import (
    "errors"
    "time"

    "github.com/golang-jwt/jwt/v5"
    "golang.org/x/crypto/bcrypt"

    "tomato/models"
)

type AuthController struct {
    JWTSecret []byte
}

var users = map[string]models.User{
    "alice": {
        Username: "alice",
        PasswordHash: mustHash("password123"),
        Role: "admin",
    },
    "bob": {
        Username: "bob",
        PasswordHash: mustHash("password456"),
        Role: "customer",
    },
}

func mustHash(password string) string {
    hash, err := bcrypt.GenerateFromPassword(
        []byte(password),
        bcrypt.DefaultCost,
    )
    if err != nil {
        panic(err)
    }
    return string(hash)
}

func (a *AuthController) Login(username, password string) (string, error) {
    user, exists := users[username]
    if !exists {
        return "", errors.New("invalid credentials")
    }

    err := bcrypt.CompareHashAndPassword(
        []byte(user.PasswordHash),
        []byte(password),
    )
    if err != nil {
        return "", errors.New("invalid credentials")
    }

    claims := &models.Claims{
        UserId: username,
        Role: user.Role,
        RegisteredClaims: jwt.RegisteredClaims{
            ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
            IssuedAt: jwt.NewNumericDate(time.Now()),
        },
    }

    token := jwt.NewWithClaims(
        jwt.SigningMethodHS256,
        claims,
    )

    return token.SignedString(a.JWTSecret)
}
