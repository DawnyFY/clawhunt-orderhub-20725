package main

import (
	"log"
	"net/http"
	"time"

	"github.com/clawhunt-bench/orderhub-go/internal/common"
	"github.com/clawhunt-bench/orderhub-go/internal/inventory"
)

func main() {
	port := common.EnvString("PORT", "18082")
	seedFile := common.EnvString("SEED_FILE", "data/inventory_seed.json")

	store, err := inventory.NewStoreFromFile(seedFile)
	if err != nil {
		log.Fatalf("inventory init failed: %v", err)
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           inventory.NewServer(store),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("inventory service listening on :%s", port)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("inventory server failed: %v", err)
	}
}
