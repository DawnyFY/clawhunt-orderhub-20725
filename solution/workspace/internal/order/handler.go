package order

import (
	"errors"
	"net/http"
	"time"

	"github.com/clawhunt-bench/orderhub-go/internal/common"
)

type Server struct {
	store     *Store
	inventory *InventoryClient
	mux       *http.ServeMux
}

func NewServer(store *Store, inv *InventoryClient) http.Handler {
	s := &Server{
		store:     store,
		inventory: inv,
		mux:       http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.HandleFunc("GET /v1/orders", s.handleListOrders)
	s.mux.HandleFunc("GET /v1/orders/{order_id}", s.handleGetOrder)
	s.mux.HandleFunc("POST /v1/orders", s.handleCreateOrder)
	s.mux.HandleFunc("POST /v1/orders/{order_id}/cancel", s.handleCancelOrder)
	return common.EnsureRequestID(s.mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	common.WriteJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "order",
	})
}

func (s *Server) handleListOrders(w http.ResponseWriter, r *http.Request) {
	statusFilter := r.URL.Query().Get("status")
	customerFilter := r.URL.Query().Get("customer_id")
	common.WriteJSON(w, http.StatusOK, map[string]any{
		"orders": s.store.ListOrders(statusFilter, customerFilter),
	})
}

func (s *Server) handleGetOrder(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	orderID := r.PathValue("order_id")
	o, err := s.store.GetOrder(orderID)
	if err != nil {
		if errors.Is(err, ErrOrderNotFound) {
			common.WriteError(w, http.StatusNotFound, common.CodeOrderNotFound, "order not found: "+orderID, reqID)
			return
		}
		common.WriteError(w, http.StatusInternalServerError, common.CodeInternalError, err.Error(), reqID)
		return
	}
	common.WriteJSON(w, http.StatusOK, o)
}

type createOrderRequest struct {
	CustomerID string      `json:"customer_id"`
	Items      []OrderItem `json:"items"`
	TotalCents int64       `json:"total_cents,omitempty"`
}

func (s *Server) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	var req createOrderRequest
	if err := common.DecodeJSON(r, &req); err != nil {
		common.WriteError(w, http.StatusBadRequest, common.CodeInvalidRequest, "invalid json payload", reqID)
		return
	}
	if req.CustomerID == "" {
		common.WriteError(w, http.StatusBadRequest, common.CodeInvalidRequest, "customer_id is required", reqID)
		return
	}
	normalizedItems, err := NormalizeItems(req.Items)
	if err != nil {
		common.WriteError(w, http.StatusBadRequest, common.CodeInvalidRequest, "items must be non-empty with valid sku_id and positive quantity", reqID)
		return
	}

	idemKey := r.Header.Get("Idempotency-Key")
	var entry *idempotencyEntry
	if idemKey != "" {
		fp := RequestFingerprint(req.CustomerID, normalizedItems)
		existing, replayed, e, err := s.store.BeginIdempotent(idemKey, fp)
		if err != nil {
			if errors.Is(err, ErrIdempotencyConflict) {
				common.WriteError(w, http.StatusConflict, common.CodeIdempotencyConflict, err.Error(), reqID)
				return
			}
			common.WriteError(w, http.StatusInternalServerError, common.CodeInternalError, err.Error(), reqID)
			return
		}
		if replayed {
			common.WriteJSON(w, http.StatusOK, existing)
			return
		}
		entry = e
	}

	orderID := s.store.NextOrderID()
	res, err := s.inventory.Reserve(r.Context(), reqID, orderID, normalizedItems)
	if err != nil {
		if entry != nil {
			s.store.FinishIdempotent(idemKey, entry, Order{}, false)
		}
		var upErr *UpstreamError
		if errors.As(err, &upErr) {
			common.WriteError(w, upErr.Status, upErr.Code, upErr.Message, reqID)
			return
		}
		common.WriteError(w, http.StatusInternalServerError, common.CodeInternalError, err.Error(), reqID)
		return
	}

	created := s.store.SaveOrder(Order{
		OrderID:       orderID,
		CustomerID:    req.CustomerID,
		Status:        "CONFIRMED",
		ReservationID: res.ReservationID,
		Items:         res.Items,
		TotalCents:    res.TotalCents,
		Currency:      "USD",
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	})
	if entry != nil {
		s.store.FinishIdempotent(idemKey, entry, created, true)
	}
	common.WriteJSON(w, http.StatusCreated, created)
}

func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	orderID := r.PathValue("order_id")

	unlock := s.store.CancelLock(orderID)
	defer unlock()

	o, err := s.store.GetOrder(orderID)
	if err != nil {
		if errors.Is(err, ErrOrderNotFound) {
			common.WriteError(w, http.StatusNotFound, common.CodeOrderNotFound, "order not found: "+orderID, reqID)
			return
		}
		common.WriteError(w, http.StatusInternalServerError, common.CodeInternalError, err.Error(), reqID)
		return
	}

	if o.Status == "CANCELLED" {
		common.WriteJSON(w, http.StatusOK, o)
		return
	}
	if o.Status == "SHIPPED" {
		common.WriteError(w, http.StatusConflict, common.CodeOrderNotCancellable, "shipped order cannot be cancelled", reqID)
		return
	}

	if o.ReservationID != "" {
		if err := s.inventory.Release(r.Context(), reqID, o.ReservationID); err != nil {
			var upErr *UpstreamError
			if errors.As(err, &upErr) {
				common.WriteError(w, upErr.Status, upErr.Code, upErr.Message, reqID)
				return
			}
			common.WriteError(w, http.StatusBadGateway, common.CodeUpstreamUnavailable, err.Error(), reqID)
			return
		}
	}

	cancelled, err := s.store.MarkCancelled(orderID)
	if err != nil {
		if errors.Is(err, ErrOrderNotCancellable) {
			common.WriteError(w, http.StatusConflict, common.CodeOrderNotCancellable, err.Error(), reqID)
			return
		}
		common.WriteError(w, http.StatusInternalServerError, common.CodeInternalError, err.Error(), reqID)
		return
	}
	common.WriteJSON(w, http.StatusOK, cancelled)
}
