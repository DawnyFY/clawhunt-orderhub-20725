package main

import (
	"log"
	"net/http"
	"time"

	"github.com/clawhunt-bench/orderhub-go/internal/common"
	"github.com/clawhunt-bench/orderhub-go/internal/order"
)

func main() {
	port := common.EnvString("PORT", "18081")
	seedFile := common.EnvString("SEED_FILE", "data/orders_seed.json")
	invURL := common.EnvString("INVENTORY_BASE_URL", "http://127.0.0.1:18082")
	timeout := common.UpstreamTimeout(1500)

	store, err := order.NewStoreFromFile(seedFile)
	if err != nil {
		log.Fatalf("order init failed: %v", err)
	}
	invClient := order.NewInventoryClient(invURL, timeout)

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           order.NewServer(store, invClient),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("order service listening on :%s (inventory=%s, timeout=%s)", port, invURL, timeout)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("order server failed: %v", err)
	}
}
