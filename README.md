# Tomato Delivery Backend

A Go, Gin, PostgreSQL, and Redis backend built for high-concurrency food delivery (50,000+ orders/day): idempotent order creation, strict state machine enforcement, high-frequency Redis GEO rider tracking with 60s offline detection, async queue-driven dispatch with combined restaurant + customer location scoring, batching, surge-aware radius expansion, live SSE/WebSocket tracking with ETA, HMAC + Razorpay payment webhooks, city-filtered restaurant discovery with a pluggable search algorithm hook, rate limiting, OpenAPI docs at `/docs`, and Gemini AI grounded order support via function/tool calling.

## Architecture

```
Client / Eval / Simulator
   │
   ├─► Gin HTTP API (JWT Auth, Roles, Consistent Errors, Rate Limiting)
   │      ├─► Orders & Marketplace (PostgreSQL + Idempotency Key + Outbox)
   │      ├─► Payments Webhook (HMAC X-Signature & Razorpay X-Razorpay-Signature)
   │      ├─► Rider Locations (Redis GEO + 60s TTL Heartbeat + Async DB Snapshot)
   │      ├─► Realtime Gateway (SSE /api/orders/:id/track & WS /api/orders/:id/ws)
   │      ├─► City Restaurants & Search Hook (GET /api/restaurants, /search)
   │      ├─► AI Support (Gemini Function Calling + Grounded Tools + Delay Classifier)
   │      └─► Eval Hooks (POST /api/eval/actors, guarded by ENABLE_EVAL_HOOKS)
   │
   ├─► Redis
   │      ├─► riders:geo (GEOADD / GEOSEARCH nearest riders)
   │      ├─► rider:alive:<id> (60s TTL offline detection)
   │      ├─► dispatch:queue (LPUSH / BRPOP async dispatch queue)
   │      ├─► order:track:<orderID> (Pub/Sub fanout for SSE & WebSocket)
   │      └─► rl:* (Sliding/fixed window rate limits)
   │
   └─► Background Workers
          ├─► Async Dispatch Workers (scored on restaurant + customer location + batch detour)
          ├─► Offer Timeout Sweeper (30s TTL expiry & re-dispatch)
          ├─► Outbox Poller (durable recovery if Redis restarts)
          ├─► Location DB Write-Behind Flusher
          └─► Rider Offline Reaper (marks riders silent > 60s offline)
```

## Project Layout

```text
tomato/
├── cmd/simulator/main.go                200-order, 100-moving-rider simulator
├── config/config.go                     Environment configuration loader
├── controllers/auth_controller.go       JWT signing, register, login
├── database/
│   ├── postgres.go                      PostgreSQL pgx pool
│   ├── redis.go                         Redis client
│   └── migrate.go                       Auto-applies embedded SQL migrations
├── migrations/
│   └── 001_marketplace_and_orders.sql   Complete schema, indexes, CHECK constraints
├── models/                              Claims, user, order state machine, ETA, errors
├── middleware/                          JWT auth, multi-role guard, Redis rate limiter
├── repositories/                        User, marketplace, dispatch, payment, eval repos
├── services/
│   ├── location_service.go              Redis GEO ingestion, TTL heartbeat, reaper
│   ├── dispatch_service.go              Async queue worker, combined scoring, batching, surge
│   ├── tracking_hub.go                  Redis Pub/Sub fanout to SSE/WebSocket clients
│   ├── payment_service.go               HMAC X-Signature + Razorpay API & webhook verification
│   ├── ai_service.go                    Gemini REST tool-calling + delay classifier
│   └── search_service.go                Pluggable restaurant search interface & stub
├── handlers/                            HTTP handlers & Swagger/OpenAPI spec (/docs)
├── routes/routes.go                     Route registration
├── tests/dispatch_integration_test.go   Concurrent dispatch race, capacity, timeout & webhook tests
├── docker-compose.yml                   PostgreSQL 17 + Redis 7
├── .env.example                         Environment variable template
└── main.go                              App wiring & graceful shutdown
```

## Environment Variables (`.env`)

Copy `.env.example` to `.env` and fill in your credentials:

```bash
cp .env.example .env
```

| Variable | Required | Default | Description |
| --- | --- | --- | --- |
| `PORT` | No | `8080` | HTTP server port |
| `POSTGRES_USER` | Yes (Docker) | — | PostgreSQL username |
| `POSTGRES_PASSWORD` | Yes (Docker) | — | PostgreSQL password |
| `POSTGRES_DB` | Yes (Docker) | — | PostgreSQL database name |
| `POSTGRES_PORT` | Yes (Docker) | `5434` | Host port mapped to Postgres container |
| `DATABASE_URL` | Yes | — | `postgres://user:pass@127.0.0.1:5434/db?sslmode=disable` |
| `REDIS_URL` | Yes | `redis://127.0.0.1:6379/0` | Redis connection URL |
| `JWT_SECRET` | Yes | — | Secret key, minimum 32 characters |
| `ENABLE_EVAL_HOOKS` | No | `false` | Set `true` to enable `POST /api/eval/actors` |
| `PAYMENT_WEBHOOK_SECRET` | Yes | `whsec_aiopen_r2_test` | Secret for `X-Signature` HMAC webhook verification |
| `PAYMENT_WEBHOOK_TOLERANCE_SECONDS` | No | `300` | Max allowed clock skew / replay window in seconds |
| `RAZORPAY_KEY_ID` | For Razorpay | — | Razorpay Key ID (e.g., `rzp_test_...`) |
| `RAZORPAY_KEY_SECRET` | For Razorpay | — | Razorpay Key Secret |
| `RAZORPAY_WEBHOOK_SECRET` | For Razorpay | falls back to `PAYMENT_WEBHOOK_SECRET` | Secret configured on Razorpay webhook dashboard |
| `GEMINI_API_KEY` | For Gemini AI | — | Google AI Studio Gemini API key |
| `GEMINI_MODEL` | No | `gemini-2.5-flash` | Gemini model supporting function calling |
| `DISPATCH_WORKERS` | No | `4` | Async dispatch worker goroutines |
| `DISPATCH_OFFER_TTL_SECONDS` | No | `30` | Seconds before an unaccepted offer expires |
| `DISPATCH_INITIAL_RADIUS_KM` | No | `5` | Initial rider search radius (km) |
| `DISPATCH_MAX_RADIUS_KM` | No | `20` | Maximum expanded rider search radius (km) |
| `RIDER_OFFLINE_THRESHOLD_SECONDS` | No | `60` | Silence duration before rider goes offline |
| `DEFAULT_SPEED_KMH` | No | `25` | Default speed for ETA estimation |
| `BATCH_DETOUR_MAX_KM` | No | `3` | Maximum extra detour (km) to allow 2-order batching |
| `RATE_LIMIT_PER_MINUTE` | No | `600` | Global per-user/IP requests per minute |
| `AUTH_RATE_LIMIT_PER_MINUTE` | No | `60` | Auth routes requests per minute |
| `SUPPORT_RATE_LIMIT_PER_MINUTE` | No | `30` | AI support requests per minute |

> Note: When `GEMINI_API_KEY` is empty, `POST /api/support/ask` still returns a 100% grounded answer directly from the same live database tool functions (`"mode": "deterministic_fallback"`). When `GEMINI_API_KEY` is set, it executes Gemini multi-turn tool calling (`"mode": "gemini"`).

## Setting Up External Services

### 1. PostgreSQL & Redis (Docker Compose)

```bash
docker compose up -d
```

Database migrations are embedded in the Go binary and run automatically and idempotently on server startup. You can also apply `migrations/001_marketplace_and_orders.sql` manually with `psql "$DATABASE_URL" -f migrations/001_marketplace_and_orders.sql`.

### 2. Google Gemini API Key

1. Open Google AI Studio (`https://aistudio.google.com/apikey`).
2. Sign in and click **Create API key**.
3. Copy the generated key into `.env`:
   ```dotenv
   GEMINI_API_KEY=your_key_here
   GEMINI_MODEL=gemini-2.5-flash
   ```
4. No extra SDK setup is needed; the server calls the official Gemini REST `generateContent` endpoint with `function_declarations`.

### 3. Razorpay Payments & Webhooks

1. Sign up / log in to the Razorpay Dashboard (`https://dashboard.razorpay.com`).
2. Switch to **Test Mode** while developing.
3. Go to **Account & Settings → API Keys → Generate Key**. Copy into `.env`:
   ```dotenv
   RAZORPAY_KEY_ID=rzp_test_xxxxxxxxxxxxx
   RAZORPAY_KEY_SECRET=your_secret_here
   ```
4. Expose your local server with a tunnel (for example, `ngrok http 8080` or `cloudflared tunnel --url http://127.0.0.1:8080`).
5. Go to **Account & Settings → Webhooks → Add New Webhook**:
   - **Webhook URL**: `https://<your-public-host>/api/payments/razorpay/webhook` (or `/api/payments/webhook`, both verify `X-Razorpay-Signature`)
   - **Secret**: set the exact same value as `RAZORPAY_WEBHOOK_SECRET` in `.env`
   - **Active Events**: select `payment.captured`, `order.paid`, `payment.failed`, `refund.processed`
6. For automated evaluation tests, keep `PAYMENT_WEBHOOK_SECRET=whsec_aiopen_r2_test`. The `/api/payments/webhook` endpoint accepts:
   - `X-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<t>.<raw body>")>` (eval/mock webhook)
   - `X-Razorpay-Signature: <hex HMAC-SHA256(RAZORPAY_WEBHOOK_SECRET, <raw body>)>` (Razorpay webhook)

## Running the Server

```bash
go mod tidy
go run main.go
```

- Health check: `GET http://127.0.0.1:8080/health`
- Interactive OpenAPI docs (Swagger UI): `GET http://127.0.0.1:8080/docs`
- Raw OpenAPI 3.0.3 JSON spec: `GET http://127.0.0.1:8080/openapi.json`

## Consistent Error Format

Every error response (including 401, 403, 404, 409, 429, and validation errors) uses the same structure:

```json
{
  "error": {
    "code": "invalid_transition",
    "message": "invalid order transition"
  }
}
```

## Exact Automated Evaluation Hooks

### 1. Seed Eval Actors
Requires `ENABLE_EVAL_HOOKS=true`:

```bash
curl -s -X POST http://127.0.0.1:8080/api/eval/actors \
  -H "Content-Type: application/json" \
  -d '{"riders": 3, "restaurants": 1, "customers": 1, "near": {"lat": 12.9716, "lng": 77.5946}, "city": "Bengaluru", "rider_capacity": 2}'
```

Returns:
```json
{
  "riders": [{"id": 1, "token": "...", "capacity": 2}],
  "restaurants": [{"id": 1, "owner_user_id": 4, "default_product_id": 1, "token": "..."}],
  "customers": [{"id": 5, "token": "..."}]
}
```

### 2. List Rider Offers
```bash
curl -s http://127.0.0.1:8080/api/riders/1/offers \
  -H "Authorization: Bearer $RIDER_TOKEN"
```

Returns:
```json
{
  "offers": [
    {
      "offer_id": 10,
      "order_id": 42,
      "rider_id": 1,
      "status": "PENDING",
      "distance_to_restaurant_km": 0.42,
      "distance_to_customer_km": 1.15,
      "score": 0.64,
      "is_batched": false,
      "expires_at": "2026-12-21T18:00:30Z"
    }
  ]
}
```

### 3. Payment Webhook (Signed HMAC + Replay Protection)
```bash
BODY='{"id":"evt_test_1","type":"payment.succeeded","data":{"order_id":1,"amount":250.00}}'
TS=$(date +%s)
SIG=$(printf "%s.%s" "$TS" "$BODY" | openssl dgst -sha256 -hmac "whsec_aiopen_r2_test" -hex | awk '{print $2}')

curl -s -X POST http://127.0.0.1:8080/api/payments/webhook \
  -H "Content-Type: application/json" \
  -H "X-Signature: t=${TS},v1=${SIG}" \
  -d "$BODY"
```

Sending the same `id` again returns `200 {"status": "duplicate"}`. Tampered payloads, wrong secrets, or timestamps older than `PAYMENT_WEBHOOK_TOLERANCE_SECONDS` (300s) return `401`.

## Complete Route Testing Guide

### Auth & User Location
```bash
curl -s -X POST http://127.0.0.1:8080/register \
  -H "Content-Type: application/json" \
  -d '{"username":"alice","email":"alice@example.com","password":"password123","role":"customer","city":"Bengaluru","lat":12.975,"lng":77.599}'

CUSTOMER_TOKEN=$(curl -s -X POST http://127.0.0.1:8080/login \
  -H "Content-Type: application/json" \
  -d '{"email":"alice@example.com","password":"password123"}' | jq -r .token)

curl -s http://127.0.0.1:8080/api/user \
  -H "Authorization: Bearer $CUSTOMER_TOKEN"

curl -s -X PATCH http://127.0.0.1:8080/api/user/location \
  -H "Authorization: Bearer $CUSTOMER_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"city":"Mumbai","lat":19.0760,"lng":72.8777}'
```

### Restaurant Profile & Menu (`restaurant` role)
```bash
curl -s -X POST http://127.0.0.1:8080/api/restaurant/profile \
  -H "Authorization: Bearer $REST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"Spice Hub","description":"Fresh Indian food","address":"MG Road","city":"Bengaluru","lat":12.9716,"lng":77.5946}'

curl -s -X PUT http://127.0.0.1:8080/api/restaurant/profile \
  -H "Authorization: Bearer $REST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"Spice Hub","description":"Updated","address":"MG Road","city":"Bengaluru","lat":12.9716,"lng":77.5946}'

curl -s http://127.0.0.1:8080/api/restaurant/profile \
  -H "Authorization: Bearer $REST_TOKEN"

curl -s -X PATCH http://127.0.0.1:8080/api/restaurant/availability \
  -H "Authorization: Bearer $REST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"is_open":true}'

curl -s -X POST http://127.0.0.1:8080/api/restaurant/products \
  -H "Authorization: Bearer $REST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"Paneer Bowl","description":"Creamy paneer","category":"Mains","price":"250.00"}'

curl -s http://127.0.0.1:8080/api/restaurant/products \
  -H "Authorization: Bearer $REST_TOKEN"

curl -s -X PUT http://127.0.0.1:8080/api/restaurant/products/1 \
  -H "Authorization: Bearer $REST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"Paneer Bowl","description":"Updated","category":"Mains","price":"260.00"}'

curl -s -X PATCH http://127.0.0.1:8080/api/restaurant/products/1/availability \
  -H "Authorization: Bearer $REST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"is_available":true}'

curl -s -X DELETE http://127.0.0.1:8080/api/restaurant/products/1 \
  -H "Authorization: Bearer $REST_TOKEN"
```

### City Filtering & Search Hook
`GET /api/restaurants` filters strictly by the `?city=` query param, falling back to the logged-in user's saved `city`. `GET /api/restaurants/search` delegates to `services.RestaurantSearchService` (`SetAlgorithm(...)`), leaving a clean pluggable hook to drop in ranking/fuzzy/BM25/vector search later without touching handlers or routes.

```bash
curl -s "http://127.0.0.1:8080/api/restaurants?city=Bengaluru" \
  -H "Authorization: Bearer $CUSTOMER_TOKEN"

curl -s "http://127.0.0.1:8080/api/restaurants/search?city=Bengaluru&q=spice&limit=10" \
  -H "Authorization: Bearer $CUSTOMER_TOKEN"

curl -s http://127.0.0.1:8080/api/restaurants/1/products \
  -H "Authorization: Bearer $CUSTOMER_TOKEN"
```

### Cart (`customer` role)
```bash
curl -s -X POST http://127.0.0.1:8080/api/cart/items \
  -H "Authorization: Bearer $CUSTOMER_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"product_id":1,"quantity":2}'

curl -s http://127.0.0.1:8080/api/cart \
  -H "Authorization: Bearer $CUSTOMER_TOKEN"

curl -s -X PATCH http://127.0.0.1:8080/api/cart/items/1 \
  -H "Authorization: Bearer $CUSTOMER_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"quantity":3}'

curl -s -X DELETE http://127.0.0.1:8080/api/cart/items/1 \
  -H "Authorization: Bearer $CUSTOMER_TOKEN"
```

### Orders & State Machine
```bash
curl -s -X POST http://127.0.0.1:8080/api/orders \
  -H "Authorization: Bearer $CUSTOMER_TOKEN" \
  -H "Idempotency-Key: order-key-001" \
  -H "Content-Type: application/json" \
  -d '{"items":[{"product_id":1,"quantity":1}],"delivery_address":"Indiranagar","delivery_city":"Bengaluru","delivery_lat":12.9784,"delivery_lng":77.6408}'

curl -s http://127.0.0.1:8080/api/orders/1 \
  -H "Authorization: Bearer $CUSTOMER_TOKEN"

curl -s -X POST http://127.0.0.1:8080/api/orders/1/status \
  -H "Authorization: Bearer $REST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"status":"ACCEPTED"}'

curl -s -X POST http://127.0.0.1:8080/api/orders/1/status \
  -H "Authorization: Bearer $REST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"status":"READY"}'
```

Legal transitions: `PLACED → ACCEPTED → READY → PICKED_UP → DELIVERED`. Cancellation (`CANCELLED`) is allowed only from `PLACED` or `ACCEPTED`. `PLACED → ACCEPTED` is rejected with `409 payment_required` until payment succeeds.

`PATCH /api/orders/:id/status` is also supported as an alias. Manual assignment is available for `restaurant`/`admin` via `PATCH /api/orders/:id/assign-rider`.

### Razorpay Order Creation & Webhook
```bash
curl -s -X POST http://127.0.0.1:8080/api/orders/1/payment/razorpay \
  -H "Authorization: Bearer $CUSTOMER_TOKEN"

RZP_BODY='{"event":"payment.captured","payload":{"payment":{"entity":{"id":"pay_123","order_id":"order_123","amount":25000,"notes":{"order_id":"1"}}}}}'
RZP_SIG=$(printf "%s" "$RZP_BODY" | openssl dgst -sha256 -hmac "$RAZORPAY_WEBHOOK_SECRET" -hex | awk '{print $2}')

curl -s -X POST http://127.0.0.1:8080/api/payments/razorpay/webhook \
  -H "Content-Type: application/json" \
  -H "X-Razorpay-Signature: $RZP_SIG" \
  -d "$RZP_BODY"
```

### Rider Location, Dispatch Offers & Delivery
```bash
curl -s -X POST http://127.0.0.1:8080/api/riders/1/location \
  -H "Authorization: Bearer $RIDER_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"lat":12.9720,"lng":77.5950,"heading":90,"speed_kmh":28}'

curl -s http://127.0.0.1:8080/api/riders/1/profile \
  -H "Authorization: Bearer $RIDER_TOKEN"

curl -s -X PATCH http://127.0.0.1:8080/api/riders/1/availability \
  -H "Authorization: Bearer $RIDER_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"is_available":true}'

curl -s -X PATCH http://127.0.0.1:8080/api/riders/1/capacity \
  -H "Authorization: Bearer $RIDER_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"capacity":2}'

curl -s http://127.0.0.1:8080/api/riders/1/offers \
  -H "Authorization: Bearer $RIDER_TOKEN"

curl -s -X POST http://127.0.0.1:8080/api/riders/1/offers/1/accept \
  -H "Authorization: Bearer $RIDER_TOKEN"

curl -s -X POST http://127.0.0.1:8080/api/riders/1/offers/1/decline \
  -H "Authorization: Bearer $RIDER_TOKEN"

curl -s -X POST http://127.0.0.1:8080/api/orders/1/status \
  -H "Authorization: Bearer $RIDER_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"status":"PICKED_UP"}'

curl -s -X POST http://127.0.0.1:8080/api/orders/1/status \
  -H "Authorization: Bearer $RIDER_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"status":"DELIVERED"}'
```

### Live Tracking (SSE & WebSocket)
SSE (supports `Authorization: Bearer <token>` or `?token=<jwt>`):
```bash
curl -N "http://127.0.0.1:8080/api/orders/1/track?token=$CUSTOMER_TOKEN"
```

WebSocket channel:
```text
ws://127.0.0.1:8080/api/orders/1/ws?token=<JWT>
```

Events emitted: `snapshot`, `status_update`, `payment_update`, `rider_assigned`, `rider_location` (with updated `eta_seconds`), and periodic `ping`.

### AI Support & Ops Delays
```bash
curl -s -X POST http://127.0.0.1:8080/api/support/ask \
  -H "Authorization: Bearer $CUSTOMER_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"order_id":1,"question":"Where is my order and why is it late?"}'

curl -s http://127.0.0.1:8080/api/ops/surge \
  -H "Authorization: Bearer $CUSTOMER_TOKEN"

curl -s http://127.0.0.1:8080/api/ops/delays \
  -H "Authorization: Bearer $ADMIN_TOKEN"
```

Delay classifications stored on `orders.delay_reason`: `none`, `awaiting_payment`, `restaurant_acceptance_delay`, `kitchen_prep_delay`, `waiting_for_rider`, `rider_pickup_delay`, `in_transit_delay`, `rider_offline`, `order_cancelled`.

## Testing & Simulator

Unit tests:
```bash
go test ./models ./services -v
```

Integration tests (dispatch race conditions, capacity limit, expired offer rejection, webhook idempotency, city filtering — requires Postgres & Redis):
```bash
go test ./tests -v
```

Simulator (100 moving riders pinging every 5s + 200 orders via HTTP API):
```bash
go run ./cmd/simulator -url http://127.0.0.1:8080 -riders 100 -orders 200 -restaurants 10
```

## Walkthrough Notes

- **How double assignment is prevented**: Every offer acceptance runs in a single PostgreSQL transaction with deterministic row lock ordering (`orders` → `rider_profiles` → `dispatch_offers`), atomic conditional updates (`WHERE assigned_rider_id IS NULL`, `WHERE active_orders < capacity`, `WHERE status = 'PENDING' AND expires_at > NOW()`), plus database-level invariants (`CHECK (active_orders <= capacity)` and partial unique indexes `idx_one_pending_offer_per_order` and `idx_one_accepted_offer_per_order`).
- **What happens when a rider accepts after the 30s timeout**: `AcceptOffer` checks `status == 'PENDING' AND expires_at > NOW()` under lock. If expired, it marks the offer `EXPIRED`, re-queues the `dispatch_jobs` row, commits that state change, and returns `409 offer_expired`. The background timeout sweeper also sweeps expired offers every second and pushes the order back onto `dispatch:queue` to offer the next rider.
- **How location writes scale**: Every 5-second ping writes to Redis using a single pipelined round trip (`GEOADD riders:geo`, `SETEX rider:alive:<id> 60`, `HSET rider:meta:<id>`). Database updates are flushed asynchronously via a buffered write-behind channel (`flushCh`) so HTTP ingestion latency stays sub-millisecond, and riders silent for 60 seconds automatically expire from Redis and are reaped offline in PostgreSQL.
- **How riders are scored using both restaurant and customer location**: Idle riders are scored with `score = 0.70 * dist(rider, restaurant) + 0.30 * dist(rider, customer)` so the dispatcher prefers riders who are both close to pickup and already aligned toward the delivery drop-off. Riders carrying 1 order (when `capacity >= 2`) are eligible for 2-order batching if the computed multi-stop detour is within `BATCH_DETOUR_MAX_KM` (default `3.0 km`).
