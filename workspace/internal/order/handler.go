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
	if req.CustomerID == "" || len(req.Items) == 0 {
		common.WriteError(w, http.StatusBadRequest, common.CodeInvalidRequest, "customer_id and items are required", reqID)
		return
	}

	orderID := s.store.NextOrderID()
	res, err := s.inventory.Reserve(orderID, req.Items)
	if err != nil {
		common.WriteError(w, http.StatusInternalServerError, common.CodeInternalError, err.Error(), reqID)
		return
	}

	created := s.store.SaveOrder(Order{
		OrderID:       orderID,
		CustomerID:    req.CustomerID,
		Status:        "CONFIRMED",
		ReservationID: res.ReservationID,
		Items:         res.Items,
		TotalCents:    res.AmountCents,
		Currency:      "USD",
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	})
	common.WriteJSON(w, http.StatusCreated, created)
}

func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	orderID := r.PathValue("order_id")
	o, err := s.store.MarkCancelled(orderID)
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
