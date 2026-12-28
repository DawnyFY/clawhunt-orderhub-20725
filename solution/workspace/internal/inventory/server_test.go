package inventory

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestHealthAndListSKUs(t *testing.T) {
	store, err := NewStoreFromFile(filepath.Join("..", "..", "data", "inventory_seed.json"))
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	h := NewServer(store)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/skus", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var body struct {
		SKUs []SKU `json:"skus"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.SKUs) != 4 {
		t.Fatalf("expected 4 skus, got %d", len(body.SKUs))
	}
}

func TestGetSKUNotFound(t *testing.T) {
	store, err := NewStoreFromFile(filepath.Join("..", "..", "data", "inventory_seed.json"))
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	h := NewServer(store)

	req := httptest.NewRequest(http.MethodGet, "/v1/skus/SKU-MISSING", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}
