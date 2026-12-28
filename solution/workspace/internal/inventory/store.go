package inventory

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrSKUNotFound              = errors.New("sku not found")
	ErrReservationNotFound      = errors.New("reservation not found")
	ErrInsufficientStock        = errors.New("insufficient stock")
	ErrReservationNotReleasable = errors.New("reservation is confirmed and cannot be released")
	ErrInvalidRequest           = errors.New("invalid request")
)

type SKU struct {
	SKUID          string `json:"sku_id"`
	Name           string `json:"name"`
	UnitPriceCents int64  `json:"unit_price_cents"`
	AvailableQty   int    `json:"available_qty"`
	ReservedQty    int    `json:"reserved_qty"`
}

type ReservationItemRequest struct {
	SKUID    string `json:"sku_id"`
	Quantity int    `json:"quantity"`
}

type ReservationItem struct {
	SKUID          string `json:"sku_id"`
	Quantity       int    `json:"quantity"`
	UnitPriceCents int64  `json:"unit_price_cents"`
}

type Reservation struct {
	ReservationID string            `json:"reservation_id"`
	OrderID       string            `json:"order_id"`
	Status        string            `json:"status"`
	Items         []ReservationItem `json:"items"`
	TotalCents    int64             `json:"total_cents"`
	CreatedAt     string            `json:"created_at"`
}

type seedPayload struct {
	SKUs         []SKU         `json:"skus"`
	Reservations []Reservation `json:"reservations"`
}

type Store struct {
	mu           sync.Mutex
	skus         map[string]*SKU
	reservations map[string]*Reservation
	seq          atomic.Int64
}

func NewStoreFromFile(path string) (*Store, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read seed file %s: %w", path, err)
	}
	var seed seedPayload
	if err := json.Unmarshal(raw, &seed); err != nil {
		return nil, fmt.Errorf("parse seed file %s: %w", path, err)
	}
	s := &Store{
		skus:         make(map[string]*SKU, len(seed.SKUs)),
		reservations: make(map[string]*Reservation, len(seed.Reservations)),
	}
	for _, sku := range seed.SKUs {
		cp := sku
		s.skus[cp.SKUID] = &cp
	}
	for _, res := range seed.Reservations {
		cp := cloneReservation(&res)
		s.reservations[cp.ReservationID] = &cp
	}
	s.seq.Store(2000)
	return s, nil
}

func cloneReservation(r *Reservation) Reservation {
	items := make([]ReservationItem, len(r.Items))
	copy(items, r.Items)
	return Reservation{
		ReservationID: r.ReservationID,
		OrderID:       r.OrderID,
		Status:        r.Status,
		Items:         items,
		TotalCents:    r.TotalCents,
		CreatedAt:     r.CreatedAt,
	}
}

func (s *Store) ListSKUs() []SKU {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SKU, 0, len(s.skus))
	for _, v := range s.skus {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].SKUID < out[j].SKUID
	})
	return out
}

func (s *Store) GetSKU(skuID string) (SKU, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sku, ok := s.skus[skuID]
	if !ok {
		return SKU{}, ErrSKUNotFound
	}
	return *sku, nil
}

func aggregateItems(reqItems []ReservationItemRequest) ([]ReservationItemRequest, error) {
	merged := make(map[string]int, len(reqItems))
	for _, it := range reqItems {
		if it.SKUID == "" || it.Quantity <= 0 {
			return nil, ErrInvalidRequest
		}
		merged[it.SKUID] += it.Quantity
	}
	out := make([]ReservationItemRequest, 0, len(merged))
	for skuID, qty := range merged {
		out = append(out, ReservationItemRequest{SKUID: skuID, Quantity: qty})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].SKUID < out[j].SKUID
	})
	return out, nil
}

func (s *Store) Reserve(orderID string, reqItems []ReservationItemRequest) (Reservation, error) {
	if orderID == "" || len(reqItems) == 0 {
		return Reservation{}, ErrInvalidRequest
	}
	normalized, err := aggregateItems(reqItems)
	if err != nil {
		return Reservation{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, it := range normalized {
		sku, ok := s.skus[it.SKUID]
		if !ok {
			return Reservation{}, fmt.Errorf("%w: %s", ErrSKUNotFound, it.SKUID)
		}
		if sku.AvailableQty < it.Quantity {
			return Reservation{}, fmt.Errorf("%w: %s", ErrInsufficientStock, it.SKUID)
		}
	}

	items := make([]ReservationItem, 0, len(normalized))
	var total int64
	for _, it := range normalized {
		sku := s.skus[it.SKUID]
		sku.AvailableQty -= it.Quantity
		sku.ReservedQty += it.Quantity
		items = append(items, ReservationItem{
			SKUID:          sku.SKUID,
			Quantity:       it.Quantity,
			UnitPriceCents: sku.UnitPriceCents,
		})
		total += sku.UnitPriceCents * int64(it.Quantity)
	}

	resID := fmt.Sprintf("res-%d", s.seq.Add(1))
	res := Reservation{
		ReservationID: resID,
		OrderID:       orderID,
		Status:        "RESERVED",
		Items:         items,
		TotalCents:    total,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	s.reservations[resID] = &res
	return cloneReservation(&res), nil
}

func (s *Store) Release(reservationID string) (Reservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	res, ok := s.reservations[reservationID]
	if !ok {
		return Reservation{}, ErrReservationNotFound
	}
	if res.Status == "RELEASED" {
		return cloneReservation(res), nil
	}
	if res.Status == "CONFIRMED" {
		return Reservation{}, ErrReservationNotReleasable
	}
	for _, it := range res.Items {
		if sku, exists := s.skus[it.SKUID]; exists {
			sku.AvailableQty += it.Quantity
			sku.ReservedQty -= it.Quantity
			if sku.ReservedQty < 0 {
				sku.ReservedQty = 0
			}
		}
	}
	res.Status = "RELEASED"
	return cloneReservation(res), nil
}
