package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/0xMudit/qq-exchange-crypto/internal/matching"
)

type API struct {
	engine *matching.Engine
	mu     sync.Mutex
	keys   map[string]idempotentResult
}

type idempotentResult struct {
	fingerprint string
	body        []byte
	status      int
}

type placeRequest struct {
	Symbol   string        `json:"symbol"`
	Side     matching.Side `json:"side"`
	Price    int64         `json:"price_ticks"`
	Quantity int64         `json:"quantity_atoms"`
}

func New(engine *matching.Engine) *API {
	return &API{engine: engine, keys: make(map[string]idempotentResult)}
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "mode": "paper-trading"})
	})
	mux.HandleFunc("POST /api/orders", a.placeOrder)
	mux.HandleFunc("DELETE /api/orders/{id}", a.cancelOrder)
	mux.HandleFunc("GET /api/book", a.getBook)
	mux.HandleFunc("GET /api/trades", a.getTrades)
	return mux
}

func (a *API) placeOrder(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" || len(key) > 200 {
		writeError(w, http.StatusBadRequest, "Idempotency-Key header is required (max 200 characters)")
		return
	}
	defer r.Body.Close()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "request body must be under 1 MiB")
		return
	}
	var request placeRequest
	if err := json.Unmarshal(body, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON order")
		return
	}
	fingerprint := sha256.Sum256(body)
	fingerprintHex := hex.EncodeToString(fingerprint[:])

	// Serialize key checks and placement together. This prevents concurrent retries
	// from placing the same order twice within this process.
	a.mu.Lock()
	defer a.mu.Unlock()
	if previous, exists := a.keys[key]; exists {
		if previous.fingerprint != fingerprintHex {
			writeError(w, http.StatusConflict, "idempotency key was already used with a different request")
			return
		}
		w.Header().Set("Idempotency-Replayed", "true")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(previous.status)
		_, _ = w.Write(previous.body)
		return
	}

	result, err := a.engine.Place(key, request.Symbol, request.Side, request.Price, request.Quantity)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	response, err := json.Marshal(result)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encode order result")
		return
	}
	a.keys[key] = idempotentResult{fingerprint: fingerprintHex, body: response, status: http.StatusAccepted}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write(response)
}

func (a *API) cancelOrder(w http.ResponseWriter, r *http.Request) {
	order, err := a.engine.Cancel(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, order)
}

func (a *API) getBook(w http.ResponseWriter, r *http.Request) {
	symbol := strings.TrimSpace(r.URL.Query().Get("symbol"))
	if symbol == "" {
		writeError(w, http.StatusBadRequest, "symbol query parameter is required")
		return
	}
	writeJSON(w, http.StatusOK, a.engine.Book(symbol))
}

func (a *API) getTrades(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.engine.RecentTrades(r.URL.Query().Get("symbol"), 100))
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
