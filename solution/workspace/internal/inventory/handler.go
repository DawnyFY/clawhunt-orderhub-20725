package inventory

import (
	"errors"
	"net/http"

	"github.com/clawhunt-bench/orderhub-go/internal/common"
)

type Server struct {
	store *Store
	mux   *http.ServeMux
}

func NewServer(store *Store) http.Handler {
	s := &Server{
		store: store,
		mux:   http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.HandleFunc("GET /v1/skus", s.handleListSKUs)
	s.mux.HandleFunc("GET /v1/skus/{sku_id}", s.handleGetSKU)
	s.mux.HandleFunc("POST /v1/reservations", s.handleReserve)
	s.mux.HandleFunc("POST /v1/reservations/{reservation_id}/release", s.handleRelease)
	return common.EnsureRequestID(s.mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	common.WriteJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "inventory",
	})
}

func (s *Server) handleListSKUs(w http.ResponseWriter, r *http.Request) {
	common.WriteJSON(w, http.StatusOK, map[string]any{
		"skus": s.store.ListSKUs(),
	})
}

func (s *Server) handleGetSKU(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	skuID := r.PathValue("sku_id")
	sku, err := s.store.GetSKU(skuID)
	if err != nil {
		if errors.Is(err, ErrSKUNotFound) {
			common.WriteError(w, http.StatusNotFound, common.CodeSKUNotFound, "sku not found: "+skuID, reqID)
			return
		}
		common.WriteError(w, http.StatusInternalServerError, common.CodeInternalError, err.Error(), reqID)
		return
	}
	common.WriteJSON(w, http.StatusOK, sku)
}

type reserveRequest struct {
	OrderID string                   `json:"order_id"`
	Items   []ReservationItemRequest `json:"items"`
}

func (s *Server) handleReserve(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	var req reserveRequest
	if err := common.DecodeJSON(r, &req); err != nil {
		common.WriteError(w, http.StatusBadRequest, common.CodeInvalidRequest, "invalid json payload", reqID)
		return
	}
	res, err := s.store.Reserve(req.OrderID, req.Items)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidRequest):
			common.WriteError(w, http.StatusBadRequest, common.CodeInvalidRequest, err.Error(), reqID)
		case errors.Is(err, ErrSKUNotFound):
			common.WriteError(w, http.StatusNotFound, common.CodeSKUNotFound, err.Error(), reqID)
		case errors.Is(err, ErrInsufficientStock):
			common.WriteError(w, http.StatusConflict, common.CodeInsufficientStock, err.Error(), reqID)
		default:
			common.WriteError(w, http.StatusInternalServerError, common.CodeInternalError, err.Error(), reqID)
		}
		return
	}
	common.WriteJSON(w, http.StatusCreated, res)
}

func (s *Server) handleRelease(w http.ResponseWriter, r *http.Request) {
	reqID := common.RequestIDFromContext(r.Context())
	resID := r.PathValue("reservation_id")
	res, err := s.store.Release(resID)
	if err != nil {
		switch {
		case errors.Is(err, ErrReservationNotFound):
			common.WriteError(w, http.StatusNotFound, common.CodeReservationNotFound, "reservation not found: "+resID, reqID)
		case errors.Is(err, ErrReservationNotReleasable):
			common.WriteError(w, http.StatusConflict, common.CodeOrderNotCancellable, err.Error(), reqID)
		default:
			common.WriteError(w, http.StatusInternalServerError, common.CodeInternalError, err.Error(), reqID)
		}
		return
	}
	common.WriteJSON(w, http.StatusOK, res)
}
