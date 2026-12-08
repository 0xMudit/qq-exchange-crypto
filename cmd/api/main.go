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
	"github.com/0xMudit/qq-exchange-crypto/internal/supabaseauth"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	engine := matching.NewEngine()
	var api *httpapi.API
	databaseURL := os.Getenv("DATABASE_URL")
	supabaseURL, supabaseAnonKey := os.Getenv("SUPABASE_URL"), os.Getenv("SUPABASE_ANON_KEY")
	if (supabaseURL != "" || supabaseAnonKey != "") && databaseURL == "" {
		log.Fatal("DATABASE_URL is required when Supabase Auth is enabled")
	}
	var store *ledger.Store
	var err error
	if databaseURL != "" {
		store, err = ledger.Open(context.Background(), databaseURL)
		if err != nil {
			log.Fatalf("open paper ledger: %v", err)
		}
		defer store.Close()
	}
	var wal *journal.Journal
	if databaseURL != "" {
		wal, err = journal.OpenPostgres(context.Background(), databaseURL)
	} else {
		walPath := os.Getenv("WAL_PATH")
		if walPath == "" {
			walPath = "./data/exchange.wal"
		}
		wal, err = journal.Open(walPath)
	}
	if err != nil {
		log.Fatal(err)
	}
	defer wal.Close()
	if databaseURL != "" {
		if supabaseURL != "" || supabaseAnonKey != "" {
			verifier, verifyErr := supabaseauth.New(supabaseURL, supabaseAnonKey)
			if verifyErr != nil {
				log.Fatalf("configure Supabase Auth: %v", verifyErr)
			}
			api, err = httpapi.NewWithSupabase(engine, wal, store, verifier, os.Getenv("CORS_ALLOWED_ORIGIN"))
		} else {
			api, err = httpapi.NewWithLedger(engine, wal, store, os.Getenv("CORS_ALLOWED_ORIGIN"))
		}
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
