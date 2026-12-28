package order

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestListAndFilterSeededOrders(t *testing.T) {
	store, err := NewStoreFromFile(filepath.Join("..", "..", "data", "orders_seed.json"))
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	h := NewServer(store, NewInventoryClient("http://127.0.0.1:1", time.Second))

	req := httptest.NewRequest(http.MethodGet, "/v1/orders?customer_id=cust-alice", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var body struct {
		Orders []Order `json:"orders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Orders) != 2 {
		t.Fatalf("expected 2 orders for cust-alice, got %d", len(body.Orders))
	}
}

func TestGetSeededOrder(t *testing.T) {
	store, err := NewStoreFromFile(filepath.Join("..", "..", "data", "orders_seed.json"))
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	h := NewServer(store, NewInventoryClient("http://127.0.0.1:1", time.Second))

	req := httptest.NewRequest(http.MethodGet, "/v1/orders/ord-1002", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}
