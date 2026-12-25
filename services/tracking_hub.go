package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"

	"github.com/redis/go-redis/v9"
	"tomato/models"
)

const trackingChannelPrefix = "order:track:"

type TrackingHub struct {
	redis  *redis.Client
	mu     sync.RWMutex
	subs   map[int64]map[chan models.TrackingEvent]struct{}
	ctx    context.Context
	cancel context.CancelFunc
}

func NewTrackingHub(rdb *redis.Client) *TrackingHub {
	ctx, cancel := context.WithCancel(context.Background())
	h := &TrackingHub{
		redis:  rdb,
		subs:   make(map[int64]map[chan models.TrackingEvent]struct{}),
		ctx:    ctx,
		cancel: cancel,
	}
	go h.listenRedis()
	return h
}

func (h *TrackingHub) Close() {
	h.cancel()
}

func (h *TrackingHub) Subscribe(orderID int64) (chan models.TrackingEvent, func()) {
	ch := make(chan models.TrackingEvent, 32)
	h.mu.Lock()
	if h.subs[orderID] == nil {
		h.subs[orderID] = make(map[chan models.TrackingEvent]struct{})
	}
	h.subs[orderID][ch] = struct{}{}
	h.mu.Unlock()

	unsubscribe := func() {
		h.mu.Lock()
		if set, ok := h.subs[orderID]; ok {
			delete(set, ch)
			if len(set) == 0 {
				delete(h.subs, orderID)
			}
		}
		h.mu.Unlock()
		close(ch)
	}
	return ch, unsubscribe
}

func (h *TrackingHub) Publish(ctx context.Context, evt models.TrackingEvent) {
	payload, err := json.Marshal(evt)
	if err != nil {
		return
	}
	if h.redis != nil {
		channel := fmt.Sprintf("%s%d", trackingChannelPrefix, evt.OrderID)
		if err := h.redis.Publish(ctx, channel, payload).Err(); err != nil {
			h.fanoutLocal(evt)
		}
		return
	}
	h.fanoutLocal(evt)
}

func (h *TrackingHub) fanoutLocal(evt models.TrackingEvent) {
	h.mu.RLock()
	set := h.subs[evt.OrderID]
	targets := make([]chan models.TrackingEvent, 0, len(set))
	for ch := range set {
		targets = append(targets, ch)
	}
	h.mu.RUnlock()

	for _, ch := range targets {
		select {
		case ch <- evt:
		default:
		}
	}
}

func (h *TrackingHub) listenRedis() {
	if h.redis == nil {
		return
	}
	pubsub := h.redis.PSubscribe(h.ctx, trackingChannelPrefix+"*")
	defer func() {
		_ = pubsub.Close()
	}()
	ch := pubsub.Channel()
	for {
		select {
		case <-h.ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			var evt models.TrackingEvent
			if err := json.Unmarshal([]byte(msg.Payload), &evt); err != nil {
				log.Printf("tracking hub unmarshal error: %v", err)
				continue
			}
			h.fanoutLocal(evt)
		}
	}
}
