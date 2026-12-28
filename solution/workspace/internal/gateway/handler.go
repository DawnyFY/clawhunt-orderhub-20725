package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sync"

	"github.com/clawhunt-bench/orderhub-go/internal/common"
)

type Server struct {
	client *DownstreamClient
	mux    *http.ServeMux
}

func NewServer(client *DownstreamClient) http.Handler {
	s := &Server{
		client: client,
		mux:    http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/catalog", s.handleCatalog)
	s.mux.HandleFunc("GET /api/v1/orders", s.handleListOrders)
	s.mux.HandleFunc("GET /api/v1/orders/{order_id}", s.handleGetOrder)
	s.mux.HandleFunc("POST /api/v1/orders", s.handleCreateOrder)
	s.mux.HandleFunc("POST /api/v1/orders/{order_id}/cancel", s.handleCancelOrder)
	s.mux.HandleFunc("GET /api/v1/orders/{order_id}/summary", s.handleOrderSummary)
	return common.EnsureRequestID(s.mux)
}

func (s *Server) forwardHeaders(r *http.Request) http.Header {
	h := http.Header{}
	if reqID := common.RequestIDFromContext(r.Context()); reqID != "" {
		h.Set(common.RequestIDHeader, reqID)
	}
	if idemKey := r.Header.Get("Idempotency-Key"); idemKey != "" {
		h.Set("Idempotency-Key", idemKey)
	}
	return h
}

func (s *Server) writeTransportError(w http.ResponseWriter, reqID string, err error) {
	if common.IsTimeoutError(err) {
		common.WriteError(w, http.StatusGatewayTimeout, common.CodeUpstreamTimeout, "upstream service timed out", reqID)
		return
	}
	common.WriteError(w, http.StatusBadGateway, common.CodeUpstreamUnavailable, "upstream service unavailable", reqID)
}

func (s *Server) writeUpstream(w http.ResponseWriter, reqID string, status int, body []byte, err error) {
	if err != nil {
		s.writeTransportError(w, reqID, err)
		return
	}
	if status >= 400 {
		var errBody common.ErrorBody
		if json.Unmarshal(body, &errBody) == nil && errBody.Code != "" {
			if errBody.RequestID == "" {
				errBody.RequestID = reqID
			}
			common.WriteJSON(w, status, errBody)
			return
		}
		common.WriteError(w, status, common.CodeUpstreamUnavailable, "upstream request failed", reqID)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	hdr := s.forwardHeaders(r)
	deps := map[string]string{
		"order":     "down",
		"inventory": "down",
	}
	var wg sync.WaitGroup
	var mu sync.Mutex

	probe := func(name, target string) {
		defer wg.Done()
		status, _, err := s.client.Do(r.Context(), http.MethodGet, target+"/health", hdr, nil)
		if err == nil && status == http.StatusOK {
			mu.Lock()
			deps[name] = "ok"
			mu.Unlock()
		}
	}

	wg.Add(2)
	go probe("order", s.client.orderURL)
	go probe("inventory", s.client.inventoryURL)
	wg.Wait()

	if deps["order"] == "ok" && deps["inventory"] == "ok" {
		common.WriteJSON(w, http.StatusOK, map[string]any{
			"status":       "ok",
			"service":      "gateway",
			"dependencies": deps,
		})
		return
	}
	common.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{
		"status":       "degraded",
		"service":      "gateway",
		"dependencies": deps,
	})
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	status, body, err := s.client.Do(r.Context(), http.MethodGet, s.client.inventoryURL+"/v1/skus", s.forwardHeaders(r), nil)
	s.writeUpstream(w, reqID, status, body, err)
}

func (s *Server) handleListOrders(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	target := s.client.orderURL + "/v1/orders"
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	status, body, err := s.client.Do(r.Context(), http.MethodGet, target, s.forwardHeaders(r), nil)
	s.writeUpstream(w, reqID, status, body, err)
}

func (s *Server) handleGetOrder(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	orderID := url.PathEscape(r.PathValue("order_id"))
	status, body, err := s.client.Do(r.Context(), http.MethodGet, s.client.orderURL+"/v1/orders/"+orderID, s.forwardHeaders(r), nil)
	s.writeUpstream(w, reqID, status, body, err)
}

func (s *Server) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	defer r.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		common.WriteError(w, http.StatusBadRequest, common.CodeInvalidRequest, "invalid request body", reqID)
		return
	}
	status, body, err := s.client.Do(r.Context(), http.MethodPost, s.client.orderURL+"/v1/orders", s.forwardHeaders(r), payload)
	s.writeUpstream(w, reqID, status, body, err)
}

func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	orderID := url.PathEscape(r.PathValue("order_id"))
	status, body, err := s.client.Do(r.Context(), http.MethodPost, s.client.orderURL+"/v1/orders/"+orderID+"/cancel", s.forwardHeaders(r), nil)
	s.writeUpstream(w, reqID, status, body, err)
}

type orderDTO struct {
	OrderID       string `json:"order_id"`
	CustomerID    string `json:"customer_id"`
	Status        string `json:"status"`
	ReservationID string `json:"reservation_id"`
	Currency      string `json:"currency"`
	TotalCents    int64  `json:"total_cents"`
	Items         []struct {
		SKUID          string `json:"sku_id"`
		Quantity       int    `json:"quantity"`
		UnitPriceCents int64  `json:"unit_price_cents"`
	} `json:"items"`
}

type skuDTO struct {
	SKUID        string `json:"sku_id"`
	Name         string `json:"name"`
	AvailableQty int    `json:"available_qty"`
}

type summaryItem struct {
	SKUID               string `json:"sku_id"`
	SKUName             string `json:"sku_name"`
	Quantity            int    `json:"quantity"`
	UnitPriceCents      int64  `json:"unit_price_cents"`
	LineTotalCents      int64  `json:"line_total_cents"`
	CurrentAvailableQty int    `json:"current_available_qty"`
}

func (s *Server) handleOrderSummary(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	hdr := s.forwardHeaders(r)
	orderID := url.PathEscape(r.PathValue("order_id"))

	status, body, err := s.client.Do(r.Context(), http.MethodGet, s.client.orderURL+"/v1/orders/"+orderID, hdr, nil)
	if err != nil {
		s.writeTransportError(w, reqID, err)
		return
	}
	if status >= 400 {
		s.writeUpstream(w, reqID, status, body, nil)
		return
	}

	var ord orderDTO
	if err := json.Unmarshal(body, &ord); err != nil {
		common.WriteError(w, http.StatusBadGateway, common.CodeUpstreamUnavailable, "invalid order response", reqID)
		return
	}

	skuCache := make(map[string]skuDTO, len(ord.Items))
	for _, it := range ord.Items {
		if _, exists := skuCache[it.SKUID]; exists {
			continue
		}
		skuStatus, skuBody, skuErr := s.client.Do(r.Context(), http.MethodGet, s.client.inventoryURL+"/v1/skus/"+url.PathEscape(it.SKUID), hdr, nil)
		if skuErr != nil {
			s.writeTransportError(w, reqID, skuErr)
			return
		}
		if skuStatus >= 400 {
			s.writeUpstream(w, reqID, skuStatus, skuBody, nil)
			return
		}
		var sku skuDTO
		if err := json.Unmarshal(skuBody, &sku); err != nil {
			common.WriteError(w, http.StatusBadGateway, common.CodeUpstreamUnavailable, "invalid inventory response", reqID)
			return
		}
		skuCache[it.SKUID] = sku
	}

	summaryItems := make([]summaryItem, 0, len(ord.Items))
	for _, it := range ord.Items {
		sku := skuCache[it.SKUID]
		summaryItems = append(summaryItems, summaryItem{
			SKUID:               it.SKUID,
			SKUName:             sku.Name,
			Quantity:            it.Quantity,
			UnitPriceCents:      it.UnitPriceCents,
			LineTotalCents:      it.UnitPriceCents * int64(it.Quantity),
			CurrentAvailableQty: sku.AvailableQty,
		})
	}

	common.WriteJSON(w, http.StatusOK, map[string]any{
		"order_id":       ord.OrderID,
		"customer_id":    ord.CustomerID,
		"status":         ord.Status,
		"reservation_id": ord.ReservationID,
		"currency":       ord.Currency,
		"total_cents":    ord.TotalCents,
		"items":          summaryItems,
		"request_id":     reqID,
	})
}
