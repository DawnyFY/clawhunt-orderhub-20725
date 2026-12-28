package gateway

import (
	"io"
	"net/http"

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
	return s.mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	common.WriteJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "gateway",
	})
}

func (s *Server) writeUpstream(w http.ResponseWriter, status int, body []byte, err error) {
	if err != nil {
		common.WriteJSON(w, http.StatusInternalServerError, map[string]string{
			"error": "upstream call failed",
		})
		return
	}
	if status >= 400 {
		common.WriteJSON(w, status, map[string]string{
			"error": "request rejected",
		})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	status, body, err := s.client.Do(http.MethodGet, s.client.inventoryURL+"/v1/skus", nil)
	s.writeUpstream(w, status, body, err)
}

func (s *Server) handleListOrders(w http.ResponseWriter, r *http.Request) {
	target := s.client.orderURL + "/v1/orders"
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	status, body, err := s.client.Do(http.MethodGet, target, nil)
	s.writeUpstream(w, status, body, err)
}

func (s *Server) handleGetOrder(w http.ResponseWriter, r *http.Request) {
	orderID := r.PathValue("order_id")
	status, body, err := s.client.Do(http.MethodGet, s.client.orderURL+"/v1/orders/"+orderID, nil)
	s.writeUpstream(w, status, body, err)
}

func (s *Server) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		common.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	status, body, err := s.client.Do(http.MethodPost, s.client.orderURL+"/v1/orders", payload)
	s.writeUpstream(w, status, body, err)
}

func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	orderID := r.PathValue("order_id")
	status, body, err := s.client.Do(http.MethodPost, s.client.orderURL+"/v1/orders/"+orderID+"/cancel", nil)
	s.writeUpstream(w, status, body, err)
}

func (s *Server) handleOrderSummary(w http.ResponseWriter, r *http.Request) {
	common.WriteError(w, http.StatusNotImplemented, common.CodeNotImplemented, "order summary endpoint not implemented", "")
}
