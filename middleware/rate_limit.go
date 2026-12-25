package middleware

import (
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"tomato/models"
)

type RateLimiter struct {
	redis  *redis.Client
	mu     sync.Mutex
	local  map[string]localBucket
	prefix string
	limit  int
	window time.Duration
}

type localBucket struct {
	count   int
	resetAt time.Time
}

func NewRateLimiter(rdb *redis.Client, prefix string, limit int, window time.Duration) *RateLimiter {
	if limit <= 0 {
		limit = 600
	}
	if window <= 0 {
		window = time.Minute
	}
	return &RateLimiter{
		redis:  rdb,
		local:  make(map[string]localBucket),
		prefix: prefix,
		limit:  limit,
		window: window,
	}
}

func (rl *RateLimiter) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.ClientIP()
		if u, ok := c.Get("user"); ok {
			if claims, ok := u.(*models.Claims); ok {
				id = fmt.Sprintf("user:%d", claims.UserID)
			}
		}
		key := fmt.Sprintf("rl:%s:%s:%d", rl.prefix, id, time.Now().Unix()/int64(rl.window.Seconds()))

		var count int64
		if rl.redis != nil {
			pipe := rl.redis.Pipeline()
			incr := pipe.Incr(c.Request.Context(), key)
			pipe.Expire(c.Request.Context(), key, rl.window*2)
			if _, err := pipe.Exec(c.Request.Context()); err == nil {
				count = incr.Val()
			} else {
				count = rl.allowLocal(key)
			}
		} else {
			count = rl.allowLocal(key)
		}

		remaining := int64(rl.limit) - count
		if remaining < 0 {
			remaining = 0
		}
		c.Header("X-RateLimit-Limit", fmt.Sprintf("%d", rl.limit))
		c.Header("X-RateLimit-Remaining", fmt.Sprintf("%d", remaining))

		if count > int64(rl.limit) {
			c.JSON(http.StatusTooManyRequests, models.NewErrorResponse("rate_limit_exceeded", "Too many requests, please slow down"))
			c.Abort()
			return
		}
		c.Next()
	}
}

func (rl *RateLimiter) allowLocal(key string) int64 {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()
	b, ok := rl.local[key]
	if !ok || now.After(b.resetAt) {
		b = localBucket{count: 1, resetAt: now.Add(rl.window)}
		rl.local[key] = b
		return 1
	}
	b.count++
	rl.local[key] = b
	return int64(b.count)
}
