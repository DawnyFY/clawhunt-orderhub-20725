package order

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
)

var (
	ErrOrderNotFound = errors.New("order not found")
)

type OrderItem struct {
	SKUID          string `json:"sku_id"`
	Quantity       int    `json:"quantity"`
	UnitPriceCents int64  `json:"unit_price_cents"`
}

type Order struct {
	OrderID       string      `json:"order_id"`
	CustomerID    string      `json:"customer_id"`
	Status        string      `json:"status"`
	ReservationID string      `json:"reservation_id"`
	Items         []OrderItem `json:"items"`
	TotalCents    int64       `json:"total_cents"`
	Currency      string      `json:"currency"`
	CreatedAt     string      `json:"created_at"`
}

type seedPayload struct {
	Orders []Order `json:"orders"`
}

type Store struct {
	mu     sync.Mutex
	orders map[string]*Order
	seq    atomic.Int64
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
		orders: make(map[string]*Order, len(seed.Orders)),
	}
	for _, o := range seed.Orders {
		cp := cloneOrder(&o)
		s.orders[cp.OrderID] = &cp
	}
	s.seq.Store(2000)
	return s, nil
}

func cloneOrder(o *Order) Order {
	items := make([]OrderItem, len(o.Items))
	copy(items, o.Items)
	return Order{
		OrderID:       o.OrderID,
		CustomerID:    o.CustomerID,
		Status:        o.Status,
		ReservationID: o.ReservationID,
		Items:         items,
		TotalCents:    o.TotalCents,
		Currency:      o.Currency,
		CreatedAt:     o.CreatedAt,
	}
}

func (s *Store) NextOrderID() string {
	return fmt.Sprintf("ord-%d", s.seq.Add(1))
}

func (s *Store) ListOrders(statusFilter, customerFilter string) []Order {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Order, 0, len(s.orders))
	for _, o := range s.orders {
		if statusFilter != "" && o.Status != statusFilter {
			continue
		}
		if customerFilter != "" && o.CustomerID != customerFilter {
			continue
		}
		out = append(out, cloneOrder(o))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].OrderID < out[j].OrderID
	})
	return out
}

func (s *Store) GetOrder(orderID string) (Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[orderID]
	if !ok {
		return Order{}, ErrOrderNotFound
	}
	return cloneOrder(o), nil
}

func (s *Store) SaveOrder(o Order) Order {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := cloneOrder(&o)
	s.orders[cp.OrderID] = &cp
	return cloneOrder(&cp)
}

func (s *Store) MarkCancelled(orderID string) (Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[orderID]
	if !ok {
		return Order{}, ErrOrderNotFound
	}
	o.Status = "CANCELLED"
	return cloneOrder(o), nil
}
