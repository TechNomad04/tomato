package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func OpenAPISpec(c *gin.Context) {
	spec := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "Tomato Delivery Backend API",
			"version":     "1.0.0",
			"description": "High-concurrency food delivery backend with async dispatch, Redis GEO tracking, SSE/WebSocket live ETA, Razorpay + HMAC webhooks, city filtering, and Gemini AI grounded support.",
		},
		"servers": []map[string]any{{"url": "/"}},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "JWT",
				},
			},
			"schemas": map[string]any{
				"ErrorResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"error": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"code":    map[string]any{"type": "string"},
								"message": map[string]any{"type": "string"},
							},
						},
					},
				},
				"Order": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":                map[string]any{"type": "integer"},
						"customer_id":       map[string]any{"type": "integer"},
						"restaurant_id":     map[string]any{"type": "integer"},
						"assigned_rider_id": map[string]any{"type": "integer", "nullable": true},
						"status":            map[string]any{"type": "string", "enum": []string{"PLACED", "ACCEPTED", "READY", "PICKED_UP", "DELIVERED", "CANCELLED"}},
						"payment_status":    map[string]any{"type": "string", "enum": []string{"PENDING", "PAID", "FAILED", "REFUNDED"}},
						"total":             map[string]any{"type": "string"},
						"surge_multiplier":  map[string]any{"type": "number"},
						"eta_seconds":       map[string]any{"type": "integer"},
						"delay_reason":      map[string]any{"type": "string"},
						"delivery_lat":      map[string]any{"type": "number"},
						"delivery_lng":      map[string]any{"type": "number"},
					},
				},
			},
		},
		"paths": map[string]any{
			"/health": map[string]any{
				"get": map[string]any{"summary": "Health check", "responses": map[string]any{"200": map[string]any{"description": "OK"}}},
			},
			"/register": map[string]any{
				"post": map[string]any{"summary": "Register user", "responses": map[string]any{"201": map[string]any{"description": "Created"}}},
			},
			"/login": map[string]any{
				"post": map[string]any{"summary": "Login and receive JWT", "responses": map[string]any{"200": map[string]any{"description": "OK"}}},
			},
			"/api/user": map[string]any{
				"get": map[string]any{"summary": "Get current user profile", "security": []map[string]any{{"bearerAuth": []string{}}}, "responses": map[string]any{"200": map[string]any{"description": "OK"}}},
			},
			"/api/user/location": map[string]any{
				"patch": map[string]any{"summary": "Update user city and coordinates", "security": []map[string]any{{"bearerAuth": []string{}}}, "responses": map[string]any{"200": map[string]any{"description": "OK"}}},
			},
			"/api/restaurants": map[string]any{
				"get": map[string]any{
					"summary":  "List open restaurants filtered by city",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"parameters": []map[string]any{
						{"name": "city", "in": "query", "schema": map[string]any{"type": "string"}},
					},
					"responses": map[string]any{"200": map[string]any{"description": "OK"}},
				},
			},
			"/api/restaurants/search": map[string]any{
				"get": map[string]any{
					"summary":  "Search restaurants (pluggable algorithm hook)",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"parameters": []map[string]any{
						{"name": "city", "in": "query", "schema": map[string]any{"type": "string"}},
						{"name": "q", "in": "query", "schema": map[string]any{"type": "string"}},
					},
					"responses": map[string]any{"200": map[string]any{"description": "OK"}},
				},
			},
			"/api/orders": map[string]any{
				"post": map[string]any{
					"summary":  "Create order idempotently",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"parameters": []map[string]any{
						{"name": "Idempotency-Key", "in": "header", "required": true, "schema": map[string]any{"type": "string"}},
					},
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": map[string]any{
									"type":     "object",
									"required": []string{"items"},
									"properties": map[string]any{
										"items": map[string]any{
											"type": "array",
											"items": map[string]any{
												"type": "object",
												"properties": map[string]any{
													"product_id": map[string]any{"type": "integer"},
													"quantity":   map[string]any{"type": "integer"},
												},
											},
										},
										"delivery_address": map[string]any{"type": "string"},
										"delivery_city":    map[string]any{"type": "string"},
										"delivery_lat":     map[string]any{"type": "number"},
										"delivery_lng":     map[string]any{"type": "number"},
									},
								},
							},
						},
					},
					"responses": map[string]any{"201": map[string]any{"description": "Created"}, "200": map[string]any{"description": "Idempotent replay"}},
				},
			},
			"/api/orders/{id}": map[string]any{
				"get": map[string]any{
					"summary":  "Get order details with ETA and delay reason",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "OK"}},
				},
			},
			"/api/orders/{id}/status": map[string]any{
				"post": map[string]any{
					"summary":  "Transition order status",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "OK"}, "409": map[string]any{"description": "Invalid transition or unpaid order"}},
				},
				"patch": map[string]any{
					"summary":  "Transition order status (alias)",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "OK"}},
				},
			},
			"/api/orders/{id}/track": map[string]any{
				"get": map[string]any{
					"summary":  "Subscribe to live order tracking via SSE",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "text/event-stream"}},
				},
			},
			"/api/orders/{id}/ws": map[string]any{
				"get": map[string]any{
					"summary":  "Subscribe to live order tracking via WebSocket",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"101": map[string]any{"description": "Switching Protocols"}},
				},
			},
			"/api/orders/{id}/payment/razorpay": map[string]any{
				"post": map[string]any{
					"summary":  "Create Razorpay order for checkout",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"201": map[string]any{"description": "Created"}},
				},
			},
			"/api/riders/{id}/location": map[string]any{
				"post": map[string]any{
					"summary":  "Ingest rider GPS ping",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "OK"}},
				},
			},
			"/api/riders/{id}/offers": map[string]any{
				"get": map[string]any{
					"summary":  "List pending dispatch offers for rider",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "OK"}},
				},
			},
			"/api/riders/{id}/offers/{offerId}/accept": map[string]any{
				"post": map[string]any{
					"summary":  "Atomically accept dispatch offer",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "Accepted"}, "409": map[string]any{"description": "Expired, already assigned, or at capacity"}},
				},
			},
			"/api/riders/{id}/offers/{offerId}/decline": map[string]any{
				"post": map[string]any{
					"summary":  "Decline dispatch offer and re-queue order",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "Declined"}},
				},
			},
			"/api/payments/webhook": map[string]any{
				"post": map[string]any{
					"summary": "Process signed payment webhook (HMAC X-Signature or X-Razorpay-Signature)",
					"responses": map[string]any{"200": map[string]any{"description": "Processed or duplicate"}, "401": map[string]any{"description": "Invalid or replayed signature"}},
				},
			},
			"/api/payments/razorpay/webhook": map[string]any{
				"post": map[string]any{
					"summary": "Process Razorpay webhook",
					"responses": map[string]any{"200": map[string]any{"description": "Processed or duplicate"}, "401": map[string]any{"description": "Invalid signature"}},
				},
			},
			"/api/support/ask": map[string]any{
				"post": map[string]any{
					"summary":  "Ask AI support grounded in live order data via Gemini tool calls",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "OK"}},
				},
			},
			"/api/ops/delays": map[string]any{
				"get": map[string]any{
					"summary":  "List delayed orders grouped by delay reason (admin only)",
					"security": []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{"200": map[string]any{"description": "OK"}},
				},
			},
			"/api/eval/actors": map[string]any{
				"post": map[string]any{
					"summary": "Seed evaluation riders, restaurants, and customers (requires ENABLE_EVAL_HOOKS=true)",
					"responses": map[string]any{"201": map[string]any{"description": "Created"}},
				},
			},
		},
	}
	c.JSON(http.StatusOK, spec)
}

func SwaggerUI(c *gin.Context) {
	html := `<!doctype html>
<html>
<head>
  <meta charset="utf-8" />
  <title>Tomato API Docs</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css" />
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.ui = SwaggerUIBundle({
      url: '/openapi.json',
      dom_id: '#swagger-ui',
      presets: [SwaggerUIBundle.presets.apis]
    });
  </script>
</body>
</html>`
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(html))
}
