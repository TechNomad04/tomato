package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type evalResponse struct {
	Riders []struct {
		ID       int64  `json:"id"`
		Token    string `json:"token"`
		Capacity int    `json:"capacity"`
	} `json:"riders"`
	Restaurants []struct {
		ID               int64  `json:"id"`
		OwnerUserID      int64  `json:"owner_user_id"`
		DefaultProductID int64  `json:"default_product_id"`
		Token            string `json:"token"`
	} `json:"restaurants"`
	Customers []struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	} `json:"customers"`
}

func main() {
	baseURL := flag.String("url", "http://127.0.0.1:8080", "Tomato API base URL")
	riderCount := flag.Int("riders", 100, "Number of moving riders")
	orderCount := flag.Int("orders", 200, "Number of orders to create")
	restCount := flag.Int("restaurants", 10, "Number of restaurants")
	secret := flag.String("secret", envOr("PAYMENT_WEBHOOK_SECRET", "whsec_aiopen_r2_test"), "Payment webhook secret")
	city := flag.String("city", "SimCity", "Simulation city")
	flag.Parse()

	client := &http.Client{Timeout: 15 * time.Second}
	centerLat, centerLng := 12.9716, 77.5946

	log.Printf("Seeding %d riders, %d restaurants, %d customers...", *riderCount, *restCount, *orderCount)
	evalBody := map[string]any{
		"riders":         *riderCount,
		"restaurants":    *restCount,
		"customers":      *orderCount,
		"near":           map[string]float64{"lat": centerLat, "lng": centerLng},
		"city":           *city,
		"rider_capacity": 2,
	}
	var actors evalResponse
	if err := postJSON(client, *baseURL+"/api/eval/actors", "", nil, evalBody, &actors); err != nil {
		log.Fatalf("seed actors failed: %v", err)
	}

	stopCh := make(chan struct{})
	var riderWG sync.WaitGroup
	var acceptedOffers atomic.Int64
	var pingsSent atomic.Int64

	for i, r := range actors.Riders {
		riderWG.Add(1)
		go func(idx int, id int64, token string) {
			defer riderWG.Done()
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			offerTicker := time.NewTicker(1 * time.Second)
			defer offerTicker.Stop()
			step := 0
			for {
				select {
				case <-stopCh:
					return
				case <-ticker.C:
					step++
					angle := float64(idx)*0.2 + float64(step)*0.15
					lat := centerLat + 0.008*math.Sin(angle)
					lng := centerLng + 0.008*math.Cos(angle)
					_ = postJSON(client, fmt.Sprintf("%s/api/riders/%d/location", *baseURL, id), token, nil, map[string]any{
						"lat": lat, "lng": lng, "speed_kmh": 28,
					}, nil)
					pingsSent.Add(1)
				case <-offerTicker.C:
					var res struct {
						Offers []struct {
							OfferID int64 `json:"offer_id"`
							OrderID int64 `json:"order_id"`
						} `json:"offers"`
					}
					if err := getJSON(client, fmt.Sprintf("%s/api/riders/%d/offers", *baseURL, id), token, &res); err != nil {
						continue
					}
					for _, off := range res.Offers {
						if err := postJSON(client, fmt.Sprintf("%s/api/riders/%d/offers/%d/accept", *baseURL, id, off.OfferID), token, nil, map[string]any{}, nil); err == nil {
							acceptedOffers.Add(1)
							_ = postJSON(client, fmt.Sprintf("%s/api/orders/%d/status", *baseURL, off.OrderID), token, nil, map[string]any{"status": "PICKED_UP"}, nil)
							_ = postJSON(client, fmt.Sprintf("%s/api/orders/%d/status", *baseURL, off.OrderID), token, nil, map[string]any{"status": "DELIVERED"}, nil)
						}
					}
				}
			}
		}(i, r.ID, r.Token)
	}

	start := time.Now()
	var ordersCreated atomic.Int64
	var orderErrors atomic.Int64
	orderIDs := make([]int64, *orderCount)
	var orderWG sync.WaitGroup
	sem := make(chan struct{}, 20)

	for i := 0; i < *orderCount; i++ {
		orderWG.Add(1)
		go func(idx int) {
			defer orderWG.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			cust := actors.Customers[idx]
			rest := actors.Restaurants[idx%len(actors.Restaurants)]
			var created struct {
				ID    int64  `json:"id"`
				Total string `json:"total"`
			}
			headers := map[string]string{
				"Idempotency-Key": fmt.Sprintf("sim-%d-%d", start.UnixNano(), idx),
			}
			body := map[string]any{
				"items":            []map[string]any{{"product_id": rest.DefaultProductID, "quantity": 1}},
				"delivery_address": "Sim Street",
				"delivery_city":    *city,
				"delivery_lat":     centerLat + 0.01*math.Sin(float64(idx)),
				"delivery_lng":     centerLng + 0.01*math.Cos(float64(idx)),
			}
			if err := postJSON(client, *baseURL+"/api/orders", cust.Token, headers, body, &created); err != nil {
				orderErrors.Add(1)
				return
			}
			orderIDs[idx] = created.ID

			whPayload, _ := json.Marshal(map[string]any{
				"id":   fmt.Sprintf("sim_evt_%d_%d", start.UnixNano(), idx),
				"type": "payment.succeeded",
				"data": map[string]any{"order_id": created.ID, "amount": created.Total},
			})
			ts := time.Now().Unix()
			sig := signWebhook(*secret, ts, whPayload)
			whHeaders := map[string]string{"X-Signature": fmt.Sprintf("t=%d,v1=%s", ts, sig)}
			if err := postRawJSON(client, *baseURL+"/api/payments/webhook", whHeaders, whPayload); err != nil {
				orderErrors.Add(1)
				return
			}
			if err := postJSON(client, fmt.Sprintf("%s/api/orders/%d/status", *baseURL, created.ID), rest.Token, nil, map[string]any{"status": "ACCEPTED"}, nil); err != nil {
				orderErrors.Add(1)
				return
			}
			if err := postJSON(client, fmt.Sprintf("%s/api/orders/%d/status", *baseURL, created.ID), rest.Token, nil, map[string]any{"status": "READY"}, nil); err != nil {
				orderErrors.Add(1)
				return
			}
			ordersCreated.Add(1)
		}(i)
	}
	orderWG.Wait()

	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		if acceptedOffers.Load() >= ordersCreated.Load() {
			break
		}
		time.Sleep(1 * time.Second)
	}
	close(stopCh)
	riderWG.Wait()

	log.Printf("Simulation complete in %v", time.Since(start).Round(time.Millisecond))
	log.Printf("Orders created+ready: %d, errors: %d", ordersCreated.Load(), orderErrors.Load())
	log.Printf("Accepted offers: %d, location pings sent: %d", acceptedOffers.Load(), pingsSent.Load())
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func signWebhook(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10) + "."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func postJSON(client *http.Client, url, token string, headers map[string]string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s status %d: %s", url, resp.StatusCode, string(data))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func postRawJSON(client *http.Client, url string, headers map[string]string, raw []byte) error {
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s status %d: %s", url, resp.StatusCode, string(data))
	}
	return nil
}

func getJSON(client *http.Client, url, token string, out any) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s status %d: %s", url, resp.StatusCode, string(data))
	}
	return json.Unmarshal(data, out)
}
