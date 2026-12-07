package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/0xMudit/qq-exchange-crypto/internal/journal"
	"github.com/0xMudit/qq-exchange-crypto/internal/matching"
)

func TestOrderIsIdempotentAcrossRestart(t *testing.T) {
	path := t.TempDir() + "/exchange.wal"
	wal, err := journal.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	api, err := New(matching.NewEngine(), wal)
	if err != nil {
		t.Fatal(err)
	}
	first := postOrder(api.Handler(), `{"symbol":"BTC-USDT","side":"BUY","price_ticks":100,"quantity_atoms":2}`, "key-1")
	if first.Code != http.StatusAccepted {
		t.Fatalf("first placement status = %d, body = %s", first.Code, first.Body.String())
	}
	if err := wal.Close(); err != nil {
		t.Fatal(err)
	}

	wal, err = journal.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer wal.Close()
	api, err = New(matching.NewEngine(), wal)
	if err != nil {
		t.Fatal(err)
	}
	second := postOrder(api.Handler(), `{"symbol":"BTC-USDT","side":"BUY","price_ticks":100,"quantity_atoms":2}`, "key-1")
	if second.Code != http.StatusAccepted || second.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("retry was not replayed: status=%d headers=%v body=%s", second.Code, second.Header(), second.Body.String())
	}
	book := httptest.NewRecorder()
	api.Handler().ServeHTTP(book, httptest.NewRequest(http.MethodGet, "/api/book?symbol=BTC-USDT", nil))
	if !strings.Contains(book.Body.String(), `"quantity_atoms":2`) {
		t.Fatalf("recovered book is missing the order: %s", book.Body.String())
	}
}

func TestIdempotencyKeyRejectsDifferentPayload(t *testing.T) {
	api, err := New(matching.NewEngine(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = postOrder(api.Handler(), `{"symbol":"BTC-USDT","side":"BUY","price_ticks":100,"quantity_atoms":2}`, "same-key")
	response := postOrder(api.Handler(), `{"symbol":"BTC-USDT","side":"BUY","price_ticks":101,"quantity_atoms":2}`, "same-key")
	if response.Code != http.StatusConflict {
		t.Fatalf("different payload status = %d, want %d", response.Code, http.StatusConflict)
	}
}

func postOrder(handler http.Handler, body, key string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/orders", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", key)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
