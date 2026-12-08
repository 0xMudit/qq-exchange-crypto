package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/0xMudit/qq-exchange-crypto/internal/httpapi"
	"github.com/0xMudit/qq-exchange-crypto/internal/journal"
	"github.com/0xMudit/qq-exchange-crypto/internal/ledger"
	"github.com/0xMudit/qq-exchange-crypto/internal/matching"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	walPath := os.Getenv("WAL_PATH")
	if walPath == "" {
		walPath = "./data/exchange.wal"
	}
	wal, err := journal.Open(walPath)
	if err != nil {
		log.Fatal(err)
	}
	defer wal.Close()
	engine := matching.NewEngine()
	var api *httpapi.API
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL != "" {
		store, err := ledger.Open(context.Background(), databaseURL)
		if err != nil {
			log.Fatalf("open paper ledger: %v", err)
		}
		defer store.Close()
		api, err = httpapi.NewWithLedger(engine, wal, store, os.Getenv("CORS_ALLOWED_ORIGIN"))
	} else {
		api, err = httpapi.New(engine, wal, os.Getenv("CORS_ALLOWED_ORIGIN"))
	}
	if err != nil {
		log.Fatalf("recover exchange journal: %v", err)
	}
	server := &http.Server{
		Addr:              ":" + port,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("paper exchange API listening on :%s", port)
	log.Fatal(server.ListenAndServe())
}
