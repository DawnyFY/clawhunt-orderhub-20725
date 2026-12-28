package main

import (
	"log"
	"net/http"
	"time"

	"github.com/clawhunt-bench/orderhub-go/internal/common"
	"github.com/clawhunt-bench/orderhub-go/internal/gateway"
)

func main() {
	port := common.EnvString("PORT", "18080")
	orderURL := common.EnvString("ORDER_BASE_URL", "http://127.0.0.1:18081")
	invURL := common.EnvString("INVENTORY_BASE_URL", "http://127.0.0.1:18082")
	timeout := common.UpstreamTimeout(1500)

	client := gateway.NewDownstreamClient(orderURL, invURL, timeout)

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           gateway.NewServer(client),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("gateway service listening on :%s (order=%s, inventory=%s, timeout=%s)", port, orderURL, invURL, timeout)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("gateway server failed: %v", err)
	}
}
