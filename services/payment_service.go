package services

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tomato/models"
	"tomato/repositories"
)

var (
	ErrInvalidWebhookSignature = errors.New("invalid webhook signature")
	ErrWebhookTimestampExpired = errors.New("webhook timestamp outside allowed tolerance")
	ErrRazorpayNotConfigured   = errors.New("razorpay credentials are not configured")
)

type PaymentService struct {
	repo                  *repositories.PaymentRepository
	webhookSecret         string
	toleranceSec          int64
	razorpayKeyID         string
	razorpayKeySecret     string
	razorpayWebhookSecret string
	httpClient            *http.Client
}

func NewPaymentService(repo *repositories.PaymentRepository, webhookSecret string, toleranceSec int64, rzpKeyID, rzpKeySecret, rzpWebhookSecret string) *PaymentService {
	if toleranceSec <= 0 {
		toleranceSec = 300
	}
	if rzpWebhookSecret == "" {
		rzpWebhookSecret = webhookSecret
	}
	return &PaymentService{
		repo:                  repo,
		webhookSecret:         webhookSecret,
		toleranceSec:          toleranceSec,
		razorpayKeyID:         rzpKeyID,
		razorpayKeySecret:     rzpKeySecret,
		razorpayWebhookSecret: rzpWebhookSecret,
		httpClient:            &http.Client{Timeout: 10 * time.Second},
	}
}

func ComputeStandardSignature(secret string, timestamp int64, rawBody []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10) + "."))
	mac.Write(rawBody)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *PaymentService) VerifyStandardSignature(sigHeader string, rawBody []byte, now time.Time) error {
	if strings.TrimSpace(sigHeader) == "" {
		return ErrInvalidWebhookSignature
	}
	var tsStr, v1Hex string
	for _, part := range strings.Split(sigHeader, ",") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "t=") {
			tsStr = strings.TrimPrefix(part, "t=")
		} else if strings.HasPrefix(part, "v1=") {
			v1Hex = strings.TrimPrefix(part, "v1=")
		}
	}
	if tsStr == "" || v1Hex == "" {
		return ErrInvalidWebhookSignature
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return ErrInvalidWebhookSignature
	}
	diff := int64(math.Abs(float64(now.Unix() - ts)))
	if diff > s.toleranceSec {
		return ErrWebhookTimestampExpired
	}
	expected := ComputeStandardSignature(s.webhookSecret, ts, rawBody)
	expectedBytes, err := hex.DecodeString(expected)
	if err != nil {
		return ErrInvalidWebhookSignature
	}
	providedBytes, err := hex.DecodeString(strings.ToLower(v1Hex))
	if err != nil {
		return ErrInvalidWebhookSignature
	}
	if !hmac.Equal(expectedBytes, providedBytes) {
		return ErrInvalidWebhookSignature
	}
	return nil
}

func (s *PaymentService) VerifyRazorpaySignature(sigHeader string, rawBody []byte) error {
	sigHeader = strings.TrimSpace(sigHeader)
	if sigHeader == "" {
		return ErrInvalidWebhookSignature
	}
	mac := hmac.New(sha256.New, []byte(s.razorpayWebhookSecret))
	mac.Write(rawBody)
	expected := mac.Sum(nil)
	provided, err := hex.DecodeString(strings.ToLower(sigHeader))
	if err != nil {
		return ErrInvalidWebhookSignature
	}
	if !hmac.Equal(expected, provided) {
		return ErrInvalidWebhookSignature
	}
	return nil
}

type standardWebhookPayload struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		OrderID json.RawMessage `json:"order_id"`
		Amount  json.RawMessage `json:"amount"`
	} `json:"data"`
}

func (s *PaymentService) HandleStandardWebhook(ctx context.Context, sigHeader string, rawBody []byte) (duplicate bool, order *repositories.Order, err error) {
	if err := s.VerifyStandardSignature(sigHeader, rawBody, time.Now()); err != nil {
		return false, nil, err
	}
	var payload standardWebhookPayload
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return false, nil, fmt.Errorf("invalid webhook json: %w", err)
	}
	if strings.TrimSpace(payload.ID) == "" || strings.TrimSpace(payload.Type) == "" {
		return false, nil, fmt.Errorf("webhook id and type are required")
	}

	orderID, err := parseFlexibleOrderID(payload.Data.OrderID)
	if err != nil {
		return false, nil, fmt.Errorf("invalid order_id in webhook payload")
	}
	amount := parseFlexibleAmount(payload.Data.Amount)

	var target models.PaymentStatus
	switch strings.ToLower(strings.TrimSpace(payload.Type)) {
	case "payment.succeeded", "payment.captured", "order.paid":
		target = models.PaymentPaid
	case "payment.failed":
		target = models.PaymentFailed
	case "payment.refunded":
		target = models.PaymentRefunded
	}

	return s.repo.ProcessPaymentEvent(ctx, repositories.PaymentEventInput{
		Provider:     "webhook",
		EventID:      payload.ID,
		EventType:    payload.Type,
		OrderID:      orderID,
		Amount:       amount,
		Signature:    sigHeader,
		RawPayload:   rawBody,
		TargetStatus: target,
	})
}

type razorpayWebhookPayload struct {
	Event   string `json:"event"`
	Account string `json:"account_id"`
	Payload struct {
		Payment struct {
			Entity struct {
				ID      string            `json:"id"`
				OrderID string            `json:"order_id"`
				Amount  int64             `json:"amount"`
				Status  string            `json:"status"`
				Notes   map[string]string `json:"notes"`
			} `json:"entity"`
		} `json:"payment"`
		Order struct {
			Entity struct {
				ID      string            `json:"id"`
				Receipt string            `json:"receipt"`
				Amount  int64             `json:"amount"`
				Status  string            `json:"status"`
				Notes   map[string]string `json:"notes"`
			} `json:"entity"`
		} `json:"order"`
	} `json:"payload"`
}

func (s *PaymentService) HandleRazorpayWebhook(ctx context.Context, sigHeader, eventIDHeader string, rawBody []byte) (duplicate bool, order *repositories.Order, err error) {
	if err := s.VerifyRazorpaySignature(sigHeader, rawBody); err != nil {
		return false, nil, err
	}
	var payload razorpayWebhookPayload
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return false, nil, fmt.Errorf("invalid razorpay webhook json: %w", err)
	}
	eventType := strings.ToLower(strings.TrimSpace(payload.Event))
	if eventType == "" {
		return false, nil, fmt.Errorf("missing razorpay event type")
	}

	rzpOrderID := payload.Payload.Payment.Entity.OrderID
	if rzpOrderID == "" {
		rzpOrderID = payload.Payload.Order.Entity.ID
	}
	rzpPaymentID := payload.Payload.Payment.Entity.ID

	eventID := strings.TrimSpace(eventIDHeader)
	if eventID == "" {
		if rzpPaymentID != "" {
			eventID = eventType + ":" + rzpPaymentID
		} else if rzpOrderID != "" {
			eventID = eventType + ":" + rzpOrderID
		} else {
			sum := sha256.Sum256(rawBody)
			eventID = hex.EncodeToString(sum[:])
		}
	}

	var orderID *int64
	if raw := payload.Payload.Payment.Entity.Notes["order_id"]; raw != "" {
		if id, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil && id > 0 {
			orderID = &id
		}
	}
	if orderID == nil {
		if raw := payload.Payload.Order.Entity.Notes["order_id"]; raw != "" {
			if id, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil && id > 0 {
				orderID = &id
			}
		}
	}
	if orderID == nil && strings.HasPrefix(payload.Payload.Order.Entity.Receipt, "tomato_") {
		if id, parseErr := strconv.ParseInt(strings.TrimPrefix(payload.Payload.Order.Entity.Receipt, "tomato_"), 10, 64); parseErr == nil && id > 0 {
			orderID = &id
		}
	}

	paise := payload.Payload.Payment.Entity.Amount
	if paise == 0 {
		paise = payload.Payload.Order.Entity.Amount
	}
	var amount *string
	if paise > 0 {
		formatted := fmt.Sprintf("%.2f", float64(paise)/100.0)
		amount = &formatted
	}

	var target models.PaymentStatus
	switch eventType {
	case "payment.captured", "order.paid", "payment.authorized":
		target = models.PaymentPaid
	case "payment.failed":
		target = models.PaymentFailed
	case "refund.processed", "refund.created":
		target = models.PaymentRefunded
	}

	return s.repo.ProcessPaymentEvent(ctx, repositories.PaymentEventInput{
		Provider:          "razorpay",
		EventID:           eventID,
		EventType:         eventType,
		OrderID:           orderID,
		Amount:            amount,
		Signature:         sigHeader,
		RawPayload:        rawBody,
		RazorpayOrderID:   rzpOrderID,
		RazorpayPaymentID: rzpPaymentID,
		TargetStatus:      target,
	})
}

type RazorpayOrderResponse struct {
	OrderID         int64  `json:"order_id"`
	RazorpayOrderID string `json:"razorpay_order_id"`
	AmountPaise     int64  `json:"amount_paise"`
	Currency        string `json:"currency"`
	KeyID           string `json:"key_id"`
}

func (s *PaymentService) CreateRazorpayOrder(ctx context.Context, order *repositories.Order) (*RazorpayOrderResponse, error) {
	if s.razorpayKeyID == "" || s.razorpayKeySecret == "" {
		return nil, ErrRazorpayNotConfigured
	}
	totalFloat, err := strconv.ParseFloat(order.Total, 64)
	if err != nil || totalFloat < 0 {
		return nil, fmt.Errorf("invalid order total")
	}
	amountPaise := int64(math.Round(totalFloat * 100))
	if amountPaise < 100 {
		amountPaise = 100
	}

	body := map[string]any{
		"amount":   amountPaise,
		"currency": "INR",
		"receipt":  fmt.Sprintf("tomato_%d", order.ID),
		"notes": map[string]string{
			"order_id": strconv.FormatInt(order.ID, 10),
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.razorpay.com/v1/orders", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(s.razorpayKeyID, s.razorpayKeySecret)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("razorpay api error (%d): %s", resp.StatusCode, string(respBody))
	}
	var parsed struct {
		ID       string `json:"id"`
		Amount   int64  `json:"amount"`
		Currency string `json:"currency"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, err
	}
	if err := s.repo.SetRazorpayOrderID(ctx, order.ID, parsed.ID); err != nil {
		return nil, err
	}
	return &RazorpayOrderResponse{
		OrderID:         order.ID,
		RazorpayOrderID: parsed.ID,
		AmountPaise:     parsed.Amount,
		Currency:        parsed.Currency,
		KeyID:           s.razorpayKeyID,
	}, nil
}

func parseFlexibleOrderID(raw json.RawMessage) (*int64, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var num int64
	if err := json.Unmarshal(raw, &num); err == nil {
		return &num, nil
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		id, err := strconv.ParseInt(strings.TrimSpace(str), 10, 64)
		if err != nil {
			return nil, err
		}
		return &id, nil
	}
	return nil, fmt.Errorf("unsupported order_id type")
}

func parseFlexibleAmount(raw json.RawMessage) *string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var num float64
	if err := json.Unmarshal(raw, &num); err == nil {
		s := fmt.Sprintf("%.2f", num)
		return &s
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		str = strings.TrimSpace(str)
		if str != "" {
			return &str
		}
	}
	return nil
}
