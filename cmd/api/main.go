package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/0xMudit/qq-exchange-crypto/internal/httpapi"
	"github.com/0xMudit/qq-exchange-crypto/internal/matching"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	api := httpapi.New(matching.NewEngine())
	server := &http.Server{
		Addr:              ":" + port,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("paper exchange API listening on :%s", port)
	log.Fatal(server.ListenAndServe())
}
