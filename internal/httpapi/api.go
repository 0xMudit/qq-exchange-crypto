package httpapi

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/0xMudit/qq-exchange-crypto/internal/journal"
	"github.com/0xMudit/qq-exchange-crypto/internal/matching"
)

type API struct {
	engine        *matching.Engine
	mu            sync.Mutex
	keys          map[string]idempotentResult
	wal           *journal.Journal
	poisoned      bool
	allowedOrigin string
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

func New(engine *matching.Engine, wal *journal.Journal, allowedOrigins ...string) (*API, error) {
	a := &API{engine: engine, keys: make(map[string]idempotentResult), wal: wal}
	if len(allowedOrigins) > 0 {
		a.allowedOrigin = strings.TrimSpace(allowedOrigins[0])
	}
	if wal != nil {
		err := wal.Replay(func(event journal.Event) error {
			switch event.Kind {
			case "ORDER_PLACED":
				var request placeRequest
				if err := json.Unmarshal(event.Request, &request); err != nil {
					return err
				}
				result, err := engine.Place(event.OrderID, request.Symbol, request.Side, request.Price, request.Quantity)
				if err != nil {
					return err
				}
				response, err := json.Marshal(result)
				if err != nil {
					return err
				}
				if !bytes.Equal(response, event.Response) {
					return errors.New("replayed order response differs from WAL")
				}
				a.keys[event.Idempotency] = idempotentResult{fingerprint: event.Fingerprint, body: response, status: http.StatusAccepted}
			case "ORDER_CANCELED":
				if _, err := engine.Cancel(event.OrderID); err != nil {
					return err
				}
			default:
				return errors.New("unsupported WAL event")
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		status := http.StatusOK
		state := "ok"
		if a.poisoned {
			status = http.StatusServiceUnavailable
			state = "degraded"
		}
		writeJSON(w, status, map[string]string{"status": state, "mode": "paper-trading"})
	})
	mux.HandleFunc("POST /api/orders", a.placeOrder)
	mux.HandleFunc("DELETE /api/orders/{id}", a.cancelOrder)
	mux.HandleFunc("GET /api/book", a.getBook)
	mux.HandleFunc("GET /api/trades", a.getTrades)
	return cors(a.allowedOrigin, mux)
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
	if a.poisoned {
		writeError(w, http.StatusServiceUnavailable, "WAL error; restart the service and replay its journal")
		return
	}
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

	orderID, err := newOrderID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not allocate order id")
		return
	}
	result, err := a.engine.Place(orderID, request.Symbol, request.Side, request.Price, request.Quantity)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	response, err := json.Marshal(result)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encode order result")
		return
	}
	if a.wal != nil {
		if err := a.wal.Append(journal.Event{
			Kind: "ORDER_PLACED", OrderID: orderID, Idempotency: key,
			Fingerprint: fingerprintHex, Request: json.RawMessage(body), Response: response,
		}); err != nil {
			a.poisoned = true
			writeError(w, http.StatusServiceUnavailable, "order was not acknowledged because the journal could not be synced; restart before continuing")
			return
		}
	}
	a.keys[key] = idempotentResult{fingerprint: fingerprintHex, body: response, status: http.StatusAccepted}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write(response)
}

func newOrderID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return "ord_" + hex.EncodeToString(id[:]), nil
}

func (a *API) cancelOrder(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.poisoned {
		writeError(w, http.StatusServiceUnavailable, "WAL error; restart the service and replay its journal")
		return
	}
	order, err := a.engine.Cancel(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if a.wal != nil {
		if err := a.wal.Append(journal.Event{Kind: "ORDER_CANCELED", OrderID: order.ID}); err != nil {
			a.poisoned = true
			writeError(w, http.StatusServiceUnavailable, "cancel was not acknowledged because the journal could not be synced; restart before continuing")
			return
		}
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

func cors(allowedOrigin string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && origin == allowedOrigin {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Idempotency-Key")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
