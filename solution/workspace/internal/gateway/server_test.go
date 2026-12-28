package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCatalogProxy(t *testing.T) {
	inv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/skus" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"skus":[{"sku_id":"SKU-KB-001"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer inv.Close()

	h := NewServer(NewDownstreamClient("http://127.0.0.1:1", inv.URL, time.Second))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/catalog", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}
