package order

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type InventoryClient struct {
	baseURL string
	timeout time.Duration
}

func NewInventoryClient(baseURL string, timeout time.Duration) *InventoryClient {
	return &InventoryClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		timeout: timeout,
	}
}

type legacyReserveItem struct {
	SKU string `json:"sku"`
	Qty int    `json:"qty"`
}

type legacyReserveRequest struct {
	OrderID string              `json:"order_id"`
	Items   []legacyReserveItem `json:"items"`
}

type ReserveResponse struct {
	ReservationID string      `json:"reservation_id"`
	OrderID       string      `json:"order_id"`
	Status        string      `json:"status"`
	Items         []OrderItem `json:"items"`
	AmountCents   int64       `json:"amount_cents"`
}

func (c *InventoryClient) Reserve(orderID string, items []OrderItem) (ReserveResponse, error) {
	payload := legacyReserveRequest{
		OrderID: orderID,
		Items:   make([]legacyReserveItem, 0, len(items)),
	}
	for _, it := range items {
		payload.Items = append(payload.Items, legacyReserveItem{
			SKU: it.SKUID,
			Qty: it.Quantity,
		})
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ReserveResponse{}, err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, c.baseURL+"/v1/reservations", bytes.NewReader(body))
	if err != nil {
		return ReserveResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ReserveResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return ReserveResponse{}, fmt.Errorf("inventory returned status %d", resp.StatusCode)
	}
	var out ReserveResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return ReserveResponse{}, err
	}
	return out, nil
}
