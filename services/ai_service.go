package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"tomato/models"
	"tomato/repositories"
)

type SupportAnswer struct {
	OrderID             int64              `json:"order_id"`
	Answer              string             `json:"answer"`
	GroundedStatus      models.OrderStatus `json:"grounded_status"`
	DelayClassification string             `json:"delay_classification"`
	ToolsUsed           []string           `json:"tools_used"`
	Model               string             `json:"model"`
	Mode                string             `json:"mode"`
}

type AISupportService struct {
	marketRepo   *repositories.MarketplaceRepository
	dispatchRepo *repositories.DispatchRepository
	location     *LocationService
	apiKey       string
	model        string
	httpClient   *http.Client
}

func NewAISupportService(marketRepo *repositories.MarketplaceRepository, dispatchRepo *repositories.DispatchRepository, loc *LocationService, apiKey, model string) *AISupportService {
	if model == "" {
		model = "gemini-2.5-flash"
	}
	return &AISupportService{
		marketRepo:   marketRepo,
		dispatchRepo: dispatchRepo,
		location:     loc,
		apiKey:       strings.TrimSpace(apiKey),
		model:        model,
		httpClient:   &http.Client{Timeout: 20 * time.Second},
	}
}

func ClassifyDelayReason(order *repositories.Order, riderOnline bool, now time.Time) string {
	switch order.Status {
	case models.OrderDelivered:
		return models.DelayNone
	case models.OrderCancelled:
		return models.DelayOrderCancelled
	case models.OrderPlaced:
		if order.PaymentStatus != models.PaymentPaid {
			return models.DelayAwaitingPayment
		}
		if now.Sub(order.CreatedAt) > 3*time.Minute {
			return models.DelayRestaurantAcceptanceDelay
		}
		return models.DelayNone
	case models.OrderAccepted:
		ref := order.CreatedAt
		if order.AcceptedAt != nil {
			ref = *order.AcceptedAt
		}
		if now.Sub(ref) > 20*time.Minute {
			return models.DelayKitchenPrepDelay
		}
		return models.DelayNone
	case models.OrderReady:
		if order.AssignedRiderID == nil {
			return models.DelayWaitingForRider
		}
		if !riderOnline {
			return models.DelayRiderOffline
		}
		ref := order.UpdatedAt
		if order.DispatchedAt != nil {
			ref = *order.DispatchedAt
		}
		if now.Sub(ref) > 10*time.Minute {
			return models.DelayRiderPickupDelay
		}
		return models.DelayNone
	case models.OrderPickedUp:
		if !riderOnline {
			return models.DelayRiderOffline
		}
		ref := order.UpdatedAt
		if order.PickedUpAt != nil {
			ref = *order.PickedUpAt
		}
		if now.Sub(ref) > 30*time.Minute {
			return models.DelayInTransitDelay
		}
		return models.DelayNone
	default:
		return models.DelayNone
	}
}

func (s *AISupportService) Ask(ctx context.Context, orderID, actorID int64, role, question string) (*SupportAnswer, error) {
	order, err := s.marketRepo.GetOrder(ctx, orderID, actorID, role)
	if err != nil {
		return nil, err
	}

	riderOnline := false
	var rLat, rLng *float64
	speed := 25.0
	if order.AssignedRiderID != nil {
		rLat, rLng, _, speed, riderOnline = s.location.GetLatestLocation(ctx, *order.AssignedRiderID)
	}
	order.ETASeconds = models.EstimateETASeconds(order.Status, rLat, rLng, order.RestaurantLat, order.RestaurantLng, order.DeliveryLat, order.DeliveryLng, speed)
	delayClass := ClassifyDelayReason(order, riderOnline, time.Now())
	_ = s.marketRepo.UpdateOrderDelayReason(ctx, orderID, delayClass)

	if s.apiKey == "" {
		return s.buildDeterministicAnswer(ctx, order, riderOnline, delayClass), nil
	}

	toolsUsed := []string{}
	answer, err := s.callGeminiWithTools(ctx, orderID, actorID, role, question, &toolsUsed)
	if err != nil {
		fallback := s.buildDeterministicAnswer(ctx, order, riderOnline, delayClass)
		fallback.Mode = "deterministic_fallback"
		return fallback, nil
	}

	return &SupportAnswer{
		OrderID:             order.ID,
		Answer:              answer,
		GroundedStatus:      order.Status,
		DelayClassification: delayClass,
		ToolsUsed:           toolsUsed,
		Model:               s.model,
		Mode:                "gemini",
	}, nil
}

func (s *AISupportService) buildDeterministicAnswer(ctx context.Context, order *repositories.Order, riderOnline bool, delayClass string) *SupportAnswer {
	toolsUsed := []string{"get_order_details", "get_rider_tracking", "get_dispatch_status"}
	var b strings.Builder
	fmt.Fprintf(&b, "Order #%d is currently %s (payment: %s, total: %s). ", order.ID, order.Status, order.PaymentStatus, order.Total)
	if order.AssignedRiderID != nil {
		onlineText := "offline"
		if riderOnline {
			onlineText = "online"
		}
		fmt.Fprintf(&b, "Rider #%d is assigned and currently %s. ", *order.AssignedRiderID, onlineText)
	} else if order.Status == models.OrderReady {
		totalOffers, expiredOffers, declinedOffers, _ := s.dispatchRepo.CountOffersByOrder(ctx, order.ID)
		fmt.Fprintf(&b, "No rider is assigned yet (offers sent: %d, expired: %d, declined: %d). ", totalOffers, expiredOffers, declinedOffers)
	}
	if order.ETASeconds > 0 {
		fmt.Fprintf(&b, "Estimated arrival time is %d minutes (%d seconds). ", (order.ETASeconds+59)/60, order.ETASeconds)
	}
	switch delayClass {
	case models.DelayNone:
		b.WriteString("No active delay detected.")
	case models.DelayAwaitingPayment:
		b.WriteString("Delay reason: awaiting_payment — payment has not succeeded yet, so the restaurant cannot accept the order.")
	case models.DelayRestaurantAcceptanceDelay:
		b.WriteString("Delay reason: restaurant_acceptance_delay — the restaurant has not accepted the paid order yet.")
	case models.DelayKitchenPrepDelay:
		b.WriteString("Delay reason: kitchen_prep_delay — food preparation is taking longer than expected.")
	case models.DelayWaitingForRider:
		b.WriteString("Delay reason: waiting_for_rider — order is ready and dispatch is searching for an available nearby rider.")
	case models.DelayRiderPickupDelay:
		b.WriteString("Delay reason: rider_pickup_delay — rider is assigned but has not picked up the order yet.")
	case models.DelayInTransitDelay:
		b.WriteString("Delay reason: in_transit_delay — delivery transit is taking longer than usual.")
	case models.DelayRiderOffline:
		b.WriteString("Delay reason: rider_offline — the assigned rider has stopped sending location updates.")
	case models.DelayOrderCancelled:
		b.WriteString("Order has been cancelled.")
	}
	return &SupportAnswer{
		OrderID:             order.ID,
		Answer:              b.String(),
		GroundedStatus:      order.Status,
		DelayClassification: delayClass,
		ToolsUsed:           toolsUsed,
		Model:               "deterministic",
		Mode:                "deterministic_fallback",
	}
}

func (s *AISupportService) executeTool(ctx context.Context, name string, orderID, actorID int64, role string) map[string]any {
	order, err := s.marketRepo.GetOrder(ctx, orderID, actorID, role)
	if err != nil {
		return map[string]any{"error": "order not found or access denied"}
	}
	switch name {
	case "get_order_details":
		var rLat, rLng *float64
		speed := 25.0
		online := false
		if order.AssignedRiderID != nil {
			rLat, rLng, _, speed, online = s.location.GetLatestLocation(ctx, *order.AssignedRiderID)
		}
		eta := models.EstimateETASeconds(order.Status, rLat, rLng, order.RestaurantLat, order.RestaurantLng, order.DeliveryLat, order.DeliveryLng, speed)
		return map[string]any{
			"order_id":             order.ID,
			"status":               order.Status,
			"payment_status":       order.PaymentStatus,
			"total":                order.Total,
			"assigned_rider_id":    order.AssignedRiderID,
			"rider_online":         online,
			"eta_seconds":          eta,
			"delay_classification": ClassifyDelayReason(order, online, time.Now()),
			"created_at":           order.CreatedAt,
			"accepted_at":          order.AcceptedAt,
			"ready_at":             order.ReadyAt,
			"dispatched_at":        order.DispatchedAt,
			"picked_up_at":         order.PickedUpAt,
			"delivered_at":         order.DeliveredAt,
			"cancelled_at":         order.CancelledAt,
		}
	case "get_order_status_history":
		hist, err := s.marketRepo.GetOrderHistory(ctx, orderID)
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return map[string]any{"order_id": orderID, "history": hist}
	case "get_rider_tracking":
		if order.AssignedRiderID == nil {
			return map[string]any{"order_id": orderID, "assigned": false, "message": "No rider assigned yet"}
		}
		rLat, rLng, heading, speed, online := s.location.GetLatestLocation(ctx, *order.AssignedRiderID)
		eta := models.EstimateETASeconds(order.Status, rLat, rLng, order.RestaurantLat, order.RestaurantLng, order.DeliveryLat, order.DeliveryLng, speed)
		return map[string]any{
			"order_id":    orderID,
			"assigned":    true,
			"rider_id":    *order.AssignedRiderID,
			"online":      online,
			"rider_lat":   rLat,
			"rider_lng":   rLng,
			"heading":     heading,
			"speed_kmh":   speed,
			"eta_seconds": eta,
		}
	case "get_dispatch_status":
		job, _ := s.dispatchRepo.GetDispatchJob(ctx, orderID)
		totalOffers, expiredOffers, declinedOffers, _ := s.dispatchRepo.CountOffersByOrder(ctx, orderID)
		return map[string]any{
			"order_id":        orderID,
			"job":             job,
			"total_offers":    totalOffers,
			"expired_offers":  expiredOffers,
			"declined_offers": declinedOffers,
		}
	default:
		return map[string]any{"error": "unknown tool"}
	}
}

type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

type geminiFunctionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiRequest struct {
	SystemInstruction *geminiContent `json:"system_instruction,omitempty"`
	Contents          []geminiContent `json:"contents"`
	Tools             []map[string]any `json:"tools,omitempty"`
}

type geminiResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
}

func geminiToolDeclarations() []map[string]any {
	orderIDSchema := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"order_id": map[string]any{
				"type":        "INTEGER",
				"description": "The ID of the order to inspect",
			},
		},
		"required": []string{"order_id"},
	}
	return []map[string]any{
		{
			"function_declarations": []map[string]any{
				{
					"name":        "get_order_details",
					"description": "Get live authoritative order status, payment status, timestamps, ETA, and delay classification.",
					"parameters":  orderIDSchema,
				},
				{
					"name":        "get_order_status_history",
					"description": "Get the timestamped state transition history for the order.",
					"parameters":  orderIDSchema,
				},
				{
					"name":        "get_rider_tracking",
					"description": "Get assigned rider location, online status, speed, and ETA.",
					"parameters":  orderIDSchema,
				},
				{
					"name":        "get_dispatch_status",
					"description": "Get async dispatch job status and offer attempt counts.",
					"parameters":  orderIDSchema,
				},
			},
		},
	}
}

func (s *AISupportService) callGeminiWithTools(ctx context.Context, orderID, actorID int64, role, question string, toolsUsed *[]string) (string, error) {
	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", s.model, s.apiKey)
	systemPrompt := "You are Tomato's grounded order support assistant. You MUST call tools to inspect the real order before answering. Never invent, guess, or fabricate an order status, rider location, ETA, or delay reason. Quote only exact facts returned by tools. If a delay exists, clearly explain the delay classification returned by get_order_details."
	contents := []geminiContent{
		{
			Role: "user",
			Parts: []geminiPart{
				{Text: fmt.Sprintf("Order ID: %d\nCustomer question: %s", orderID, question)},
			},
		},
	}

	for step := 0; step < 5; step++ {
		reqPayload := geminiRequest{
			SystemInstruction: &geminiContent{Parts: []geminiPart{{Text: systemPrompt}}},
			Contents:          contents,
			Tools:             geminiToolDeclarations(),
		}
		raw, err := json.Marshal(reqPayload)
		if err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := s.httpClient.Do(req)
		if err != nil {
			return "", err
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return "", err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("gemini api error (%d): %s", resp.StatusCode, string(body))
		}
		var gResp geminiResponse
		if err := json.Unmarshal(body, &gResp); err != nil {
			return "", err
		}
		if len(gResp.Candidates) == 0 || len(gResp.Candidates[0].Content.Parts) == 0 {
			return "", fmt.Errorf("empty gemini response")
		}
		modelContent := gResp.Candidates[0].Content
		if modelContent.Role == "" {
			modelContent.Role = "model"
		}
		contents = append(contents, modelContent)

		var responseParts []geminiPart
		var textParts []string
		for _, part := range modelContent.Parts {
			if part.FunctionCall != nil {
				*toolsUsed = append(*toolsUsed, part.FunctionCall.Name)
				result := s.executeTool(ctx, part.FunctionCall.Name, orderID, actorID, role)
				responseParts = append(responseParts, geminiPart{
					FunctionResponse: &geminiFunctionResponse{
						Name:     part.FunctionCall.Name,
						Response: result,
					},
				})
			} else if strings.TrimSpace(part.Text) != "" {
				textParts = append(textParts, strings.TrimSpace(part.Text))
			}
		}

		if len(responseParts) == 0 {
			if len(textParts) == 0 {
				return "", fmt.Errorf("gemini returned no text answer")
			}
			return strings.Join(textParts, "\n"), nil
		}
		contents = append(contents, geminiContent{
			Role:  "user",
			Parts: responseParts,
		})
	}
	return "", fmt.Errorf("gemini tool loop exceeded max steps")
}
