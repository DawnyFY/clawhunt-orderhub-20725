package order

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
)

var (
	ErrOrderNotFound       = errors.New("order not found")
	ErrOrderNotCancellable = errors.New("order status does not allow cancellation")
	ErrInvalidRequest      = errors.New("invalid request")
	ErrIdempotencyConflict = errors.New("idempotency key reused with different request payload")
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

type idempotencyEntry struct {
	fingerprint string
	done        chan struct{}
	order       Order
	ok          bool
}

type Store struct {
	mu          sync.Mutex
	orders      map[string]*Order
	idempotency map[string]*idempotencyEntry
	cancelLocks map[string]*sync.Mutex
	seq         atomic.Int64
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
		orders:      make(map[string]*Order, len(seed.Orders)),
		idempotency: make(map[string]*idempotencyEntry),
		cancelLocks: make(map[string]*sync.Mutex),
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

func NormalizeItems(items []OrderItem) ([]OrderItem, error) {
	if len(items) == 0 {
		return nil, ErrInvalidRequest
	}
	merged := make(map[string]int, len(items))
	for _, it := range items {
		if it.SKUID == "" || it.Quantity <= 0 {
			return nil, ErrInvalidRequest
		}
		merged[it.SKUID] += it.Quantity
	}
	out := make([]OrderItem, 0, len(merged))
	for skuID, qty := range merged {
		out = append(out, OrderItem{SKUID: skuID, Quantity: qty})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].SKUID < out[j].SKUID
	})
	return out, nil
}

func RequestFingerprint(customerID string, items []OrderItem) string {
	type fpItem struct {
		SKUID    string `json:"sku_id"`
		Quantity int    `json:"quantity"`
	}
	payload := struct {
		CustomerID string   `json:"customer_id"`
		Items      []fpItem `json:"items"`
	}{
		CustomerID: customerID,
		Items:      make([]fpItem, 0, len(items)),
	}
	for _, it := range items {
		payload.Items = append(payload.Items, fpItem{SKUID: it.SKUID, Quantity: it.Quantity})
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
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

func (s *Store) BeginIdempotent(key, fingerprint string) (existing Order, replayed bool, entry *idempotencyEntry, err error) {
	for {
		s.mu.Lock()
		cur, exists := s.idempotency[key]
		if !exists {
			e := &idempotencyEntry{
				fingerprint: fingerprint,
				done:        make(chan struct{}),
			}
			s.idempotency[key] = e
			s.mu.Unlock()
			return Order{}, false, e, nil
		}
		if cur.fingerprint != fingerprint {
			s.mu.Unlock()
			return Order{}, false, nil, ErrIdempotencyConflict
		}
		done := cur.done
		s.mu.Unlock()

		<-done

		s.mu.Lock()
		if cur.ok {
			ord := cloneOrder(&cur.order)
			s.mu.Unlock()
			return ord, true, nil, nil
		}
		s.mu.Unlock()
	}
}

func (s *Store) FinishIdempotent(key string, entry *idempotencyEntry, ord Order, success bool) {
	s.mu.Lock()
	if success {
		entry.order = cloneOrder(&ord)
		entry.ok = true
	} else {
		if s.idempotency[key] == entry {
			delete(s.idempotency, key)
		}
	}
	close(entry.done)
	s.mu.Unlock()
}

func (s *Store) CancelLock(orderID string) func() {
	s.mu.Lock()
	m, ok := s.cancelLocks[orderID]
	if !ok {
		m = &sync.Mutex{}
		s.cancelLocks[orderID] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func (s *Store) MarkCancelled(orderID string) (Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[orderID]
	if !ok {
		return Order{}, ErrOrderNotFound
	}
	if o.Status == "SHIPPED" {
		return Order{}, ErrOrderNotCancellable
	}
	o.Status = "CANCELLED"
	return cloneOrder(o), nil
}
