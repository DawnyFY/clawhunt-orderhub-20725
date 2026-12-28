package inventory

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func TestReserveAggregatesDuplicateSKUs(t *testing.T) {
	store, err := NewStoreFromFile(filepath.Join("..", "..", "data", "inventory_seed.json"))
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	_, err = store.Reserve("ord-dup", []ReservationItemRequest{
		{SKUID: "SKU-MN-003", Quantity: 3},
		{SKUID: "SKU-MN-003", Quantity: 3},
	})
	if !errors.Is(err, ErrInsufficientStock) {
		t.Fatalf("expected ErrInsufficientStock, got %v", err)
	}
	sku, _ := store.GetSKU("SKU-MN-003")
	if sku.AvailableQty != 5 {
		t.Fatalf("expected unchanged stock 5, got %d", sku.AvailableQty)
	}
}

func TestReserveConcurrencyNoOversell(t *testing.T) {
	store, err := NewStoreFromFile(filepath.Join("..", "..", "data", "inventory_seed.json"))
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount := 0
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, rerr := store.Reserve("ord-race-"+string(rune('a'+idx)), []ReservationItemRequest{
				{SKUID: "SKU-MN-003", Quantity: 1},
			})
			if rerr == nil {
				mu.Lock()
				okCount++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if okCount != 5 {
		t.Fatalf("expected exactly 5 successes, got %d", okCount)
	}
	sku, _ := store.GetSKU("SKU-MN-003")
	if sku.AvailableQty != 0 || sku.ReservedQty != 5 {
		t.Fatalf("unexpected stock state: available=%d reserved=%d", sku.AvailableQty, sku.ReservedQty)
	}
}

func TestReleaseIdempotentAndRejectsConfirmed(t *testing.T) {
	store, err := NewStoreFromFile(filepath.Join("..", "..", "data", "inventory_seed.json"))
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	if _, err := store.Release("res-1001"); !errors.Is(err, ErrReservationNotReleasable) {
		t.Fatalf("expected ErrReservationNotReleasable, got %v", err)
	}
	res, err := store.Release("res-1002")
	if err != nil || res.Status != "RELEASED" {
		t.Fatalf("first release failed: res=%+v err=%v", res, err)
	}
	if _, err := store.Release("res-1002"); err != nil {
		t.Fatalf("second release should be idempotent, got %v", err)
	}
	sku, _ := store.GetSKU("SKU-KB-001")
	if sku.AvailableQty != 21 || sku.ReservedQty != 0 {
		t.Fatalf("double-restored stock detected: available=%d reserved=%d", sku.AvailableQty, sku.ReservedQty)
	}
}
