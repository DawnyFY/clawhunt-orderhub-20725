package order

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/clawhunt-bench/orderhub-go/internal/common"
)

type UpstreamError struct {
	Status  int
	Code    string
	Message string
}

func (e *UpstreamError) Error() string {
	return e.Message
}

type InventoryClient struct {
	baseURL    string
	timeout    time.Duration
	httpClient *http.Client
}

func NewInventoryClient(baseURL string, timeout time.Duration) *InventoryClient {
	return &InventoryClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		timeout: timeout,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

type reserveItemRequest struct {
	SKUID    string `json:"sku_id"`
	Quantity int    `json:"quantity"`
}

type reserveRequest struct {
	OrderID string               `json:"order_id"`
	Items   []reserveItemRequest `json:"items"`
}

type ReserveResponse struct {
	ReservationID string      `json:"reservation_id"`
	OrderID       string      `json:"order_id"`
	Status        string      `json:"status"`
	Items         []OrderItem `json:"items"`
	TotalCents    int64       `json:"total_cents"`
	CreatedAt     string      `json:"created_at"`
}

func (c *InventoryClient) doJSON(ctx context.Context, method, path, requestID string, body any, dst any) error {
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if requestID != "" {
		req.Header.Set(common.RequestIDHeader, requestID)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if common.IsTimeoutError(err) {
			return &UpstreamError{
				Status:  http.StatusGatewayTimeout,
				Code:    common.CodeUpstreamTimeout,
				Message: "inventory service timed out",
			}
		}
		return &UpstreamError{
			Status:  http.StatusBadGateway,
			Code:    common.CodeUpstreamUnavailable,
			Message: fmt.Sprintf("inventory service unavailable: %v", err),
		}
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return &UpstreamError{
			Status:  http.StatusBadGateway,
			Code:    common.CodeUpstreamUnavailable,
			Message: "failed to read inventory response",
		}
	}

	if resp.StatusCode >= 300 {
		var errBody common.ErrorBody
		if json.Unmarshal(respBody, &errBody) == nil && errBody.Code != "" {
			msg := errBody.Message
			if msg == "" {
				msg = errBody.Code
			}
			return &UpstreamError{
				Status:  resp.StatusCode,
				Code:    errBody.Code,
				Message: msg,
			}
		}
		return &UpstreamError{
			Status:  resp.StatusCode,
			Code:    common.CodeUpstreamUnavailable,
			Message: fmt.Sprintf("inventory returned status %d", resp.StatusCode),
		}
	}

	if dst != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, dst); err != nil {
			return &UpstreamError{
				Status:  http.StatusBadGateway,
				Code:    common.CodeUpstreamUnavailable,
				Message: "invalid json from inventory service",
			}
		}
	}
	return nil
}

func (c *InventoryClient) Reserve(ctx context.Context, requestID, orderID string, items []OrderItem) (ReserveResponse, error) {
	payload := reserveRequest{
		OrderID: orderID,
		Items:   make([]reserveItemRequest, 0, len(items)),
	}
	for _, it := range items {
		payload.Items = append(payload.Items, reserveItemRequest{
			SKUID:    it.SKUID,
			Quantity: it.Quantity,
		})
	}
	var out ReserveResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/reservations", requestID, payload, &out); err != nil {
		return ReserveResponse{}, err
	}
	return out, nil
}

func (c *InventoryClient) Release(ctx context.Context, requestID, reservationID string) error {
	path := "/v1/reservations/" + url.PathEscape(reservationID) + "/release"
	return c.doJSON(ctx, http.MethodPost, path, requestID, nil, nil)
}
