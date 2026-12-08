package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"

	"github.com/0xMudit/qq-exchange-crypto/internal/journal"
	"github.com/0xMudit/qq-exchange-crypto/internal/ledger"
	"github.com/0xMudit/qq-exchange-crypto/internal/matching"
	"github.com/0xMudit/qq-exchange-crypto/internal/supabaseauth"
)

type API struct {
	engine           *matching.Engine
	mu               sync.Mutex
	lockMu           sync.Mutex
	idempotencyLocks map[string]*sync.Mutex
	marketLocks      map[string]*sync.Mutex
	keys             map[string]idempotentResult
	wal              *journal.Journal
	ledger           *ledger.Store
	supabase         *supabaseauth.Verifier
	poisoned         bool
	allowedOrigin    string
}

type idempotentResult struct {
	fingerprint string
	body        []byte
	status      int
}

type placeRequest struct {
	OwnerID  string        `json:"owner_id,omitempty"`
	Symbol   string        `json:"symbol"`
	Side     matching.Side `json:"side"`
	Price    int64         `json:"price_ticks"`
	Quantity int64         `json:"quantity_atoms"`
}

const maxOrderNotional int64 = 1_000_000_000_000

func validatePaperRisk(request placeRequest) error {
	markets := map[string]bool{"BTC-USDT": true, "ETH-USDT": true, "SOL-USDT": true, "XRP-USDT": true}
	request.Symbol = strings.ToUpper(strings.TrimSpace(request.Symbol))
	if !markets[request.Symbol] {
		return errors.New("unsupported paper market")
	}
	if request.Side != matching.Buy && request.Side != matching.Sell {
		return errors.New("side must be BUY or SELL")
	}
	if request.Price <= 0 || request.Quantity <= 0 {
		return errors.New("price_ticks and quantity_atoms must be positive")
	}
	if request.Price > math.MaxInt64/request.Quantity || request.Price*request.Quantity > maxOrderNotional {
		return errors.New("paper order exceeds the maximum notional")
	}
	return nil
}

func New(engine *matching.Engine, wal *journal.Journal, allowedOrigins ...string) (*API, error) {
	return newAPI(engine, wal, nil, nil, allowedOrigins...)
}

func NewWithLedger(engine *matching.Engine, wal *journal.Journal, store *ledger.Store, allowedOrigins ...string) (*API, error) {
	return newAPI(engine, wal, store, nil, allowedOrigins...)
}

func NewWithSupabase(engine *matching.Engine, wal *journal.Journal, store *ledger.Store, verifier *supabaseauth.Verifier, allowedOrigins ...string) (*API, error) {
	return newAPI(engine, wal, store, verifier, allowedOrigins...)
}

func newAPI(engine *matching.Engine, wal *journal.Journal, store *ledger.Store, verifier *supabaseauth.Verifier, allowedOrigins ...string) (*API, error) {
	a := &API{engine: engine, keys: make(map[string]idempotentResult), wal: wal, ledger: store, supabase: verifier, idempotencyLocks: make(map[string]*sync.Mutex), marketLocks: make(map[string]*sync.Mutex)}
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
				if store != nil {
					if err := store.ReserveOrder(context.Background(), request.OwnerID, matching.Order{ID: event.OrderID, OwnerID: request.OwnerID, Symbol: request.Symbol, Side: request.Side, Price: request.Price, Quantity: request.Quantity}); err != nil {
						return err
					}
				}
				result, err := engine.PlaceFor(event.OrderID, request.OwnerID, request.Symbol, request.Side, request.Price, request.Quantity)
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
				if store != nil {
					if err := store.ApplyPlacement(context.Background(), result); err != nil {
						return err
					}
				}
				a.keys[event.Idempotency] = idempotentResult{fingerprint: event.Fingerprint, body: response, status: http.StatusAccepted}
			case "ORDER_CANCELED":
				canceled, err := engine.Cancel(event.OrderID)
				if err != nil {
					return err
				}
				if store != nil {
					if err := store.CancelOrder(context.Background(), canceled.OwnerID, canceled.ID); err != nil {
						return err
					}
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

func (a *API) keyLock(key string) *sync.Mutex {
	a.lockMu.Lock()
	defer a.lockMu.Unlock()
	lock := a.idempotencyLocks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		a.idempotencyLocks[key] = lock
	}
	return lock
}
func (a *API) marketLock(symbol string) *sync.Mutex {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	a.lockMu.Lock()
	defer a.lockMu.Unlock()
	lock := a.marketLocks[symbol]
	if lock == nil {
		lock = &sync.Mutex{}
		a.marketLocks[symbol] = lock
	}
	return lock
}
func (a *API) isPoisoned() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.poisoned }
func (a *API) setPoisoned()     { a.mu.Lock(); a.poisoned = true; a.mu.Unlock() }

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
	mux.HandleFunc("POST /api/accounts", a.createAccount)
	mux.HandleFunc("GET /api/accounts/me/balances", a.getBalances)
	mux.HandleFunc("GET /api/accounts/me/progress", a.getProgress)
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
	request.Symbol = strings.ToUpper(strings.TrimSpace(request.Symbol))
	ownerID := ""
	if a.ledger != nil {
		ownerID, err = a.authenticate(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		request.OwnerID = ownerID
	}
	if err := validatePaperRisk(request); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	canonicalBody, err := json.Marshal(request)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid order request")
		return
	}
	fingerprint := sha256.Sum256(canonicalBody)
	fingerprintHex := hex.EncodeToString(fingerprint[:])

	keyLock := a.keyLock(key)
	keyLock.Lock()
	defer keyLock.Unlock()
	a.mu.Lock()
	if a.poisoned {
		a.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "WAL error; restart the service and replay its journal")
		return
	}
	if previous, exists := a.keys[key]; exists {
		a.mu.Unlock()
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
	a.mu.Unlock()
	marketLock := a.marketLock(request.Symbol)
	marketLock.Lock()
	defer marketLock.Unlock()

	orderID, err := newOrderID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not allocate order id")
		return
	}
	if a.ledger != nil {
		reservation := matching.Order{ID: orderID, OwnerID: ownerID, Symbol: request.Symbol, Side: request.Side, Price: request.Price, Quantity: request.Quantity}
		if err := a.ledger.ReserveOrder(r.Context(), ownerID, reservation); err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
	}
	result, err := a.engine.PlaceFor(orderID, ownerID, request.Symbol, request.Side, request.Price, request.Quantity)
	if err != nil {
		if a.ledger != nil {
			_ = a.ledger.CancelOrder(r.Context(), ownerID, orderID)
		}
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
			Fingerprint: fingerprintHex, Request: json.RawMessage(canonicalBody), Response: response,
		}); err != nil {
			if a.ledger != nil {
				_ = a.ledger.CancelOrder(r.Context(), ownerID, orderID)
			}
			a.setPoisoned()
			writeError(w, http.StatusServiceUnavailable, "order was not acknowledged because the journal could not be synced; restart before continuing")
			return
		}
	}
	if a.ledger != nil {
		if err := a.ledger.ApplyPlacement(r.Context(), result); err != nil {
			a.setPoisoned()
			writeError(w, http.StatusServiceUnavailable, "order is journaled and will be recovered on restart")
			return
		}
	}
	a.mu.Lock()
	a.keys[key] = idempotentResult{fingerprint: fingerprintHex, body: response, status: http.StatusAccepted}
	a.mu.Unlock()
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
	if a.isPoisoned() {
		writeError(w, http.StatusServiceUnavailable, "WAL error; restart the service and replay its journal")
		return
	}
	ownerID := ""
	if a.ledger != nil {
		var err error
		ownerID, err = a.authenticate(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
	}
	if a.ledger != nil {
		owns, err := a.ledger.OwnsOrder(r.Context(), ownerID, r.PathValue("id"))
		if err != nil || !owns {
			writeError(w, http.StatusNotFound, "open order not found")
			return
		}
	}
	current, err := a.engine.Order(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	marketLock := a.marketLock(current.Symbol)
	marketLock.Lock()
	defer marketLock.Unlock()
	if a.isPoisoned() {
		writeError(w, http.StatusServiceUnavailable, "WAL error; restart the service and replay its journal")
		return
	}
	order, err := a.engine.Cancel(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if a.ledger != nil && order.OwnerID != ownerID {
		writeError(w, http.StatusNotFound, "open order not found")
		return
	}
	if a.wal != nil {
		if err := a.wal.Append(journal.Event{Kind: "ORDER_CANCELED", OrderID: order.ID}); err != nil {
			a.setPoisoned()
			writeError(w, http.StatusServiceUnavailable, "cancel was not acknowledged because the journal could not be synced; restart before continuing")
			return
		}
	}
	if a.ledger != nil {
		if err := a.ledger.CancelOrder(r.Context(), ownerID, order.ID); err != nil {
			a.setPoisoned()
			writeError(w, http.StatusServiceUnavailable, "cancel journaled; recovery will retry settlement")
			return
		}
	}
	writeJSON(w, http.StatusOK, order)
}

func (a *API) createAccount(w http.ResponseWriter, r *http.Request) {
	if a.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "paper ledger is not configured")
		return
	}
	if a.supabase != nil {
		ownerID, err := a.authenticate(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		account, err := a.ledger.CreateAccountForUser(r.Context(), ownerID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not initialize paper account")
			return
		}
		balances, err := a.ledger.Balances(r.Context(), ownerID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read initial balances")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"account": account, "balances": balances, "paper_only": true})
		return
	}
	account, key, err := a.ledger.CreateAccount(r.Context(), 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create paper account")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"account": account, "api_key": key, "warning": "Save this key now; it cannot be retrieved later."})
}
func (a *API) getBalances(w http.ResponseWriter, r *http.Request) {
	if a.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "paper ledger is not configured")
		return
	}
	ownerID, err := a.authenticate(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	balances, err := a.ledger.Balances(r.Context(), ownerID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read balances")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account_id": ownerID, "balances": balances})
}

func (a *API) getProgress(w http.ResponseWriter, r *http.Request) {
	if a.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "paper ledger is not configured")
		return
	}
	ownerID, err := a.authenticate(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	progress, err := a.ledger.Progress(r.Context(), ownerID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read trader progress")
		return
	}
	writeJSON(w, http.StatusOK, progress)
}
func (a *API) authenticate(r *http.Request) (string, error) {
	if a.supabase != nil {
		value := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(strings.ToLower(value), "bearer ") {
			return "", errors.New("Supabase bearer token is required")
		}
		return a.supabase.UserID(r.Context(), strings.TrimSpace(value[len("Bearer "):]))
	}
	return a.ledger.Authenticate(r.Context(), r.Header.Get("X-API-Key"))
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
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Idempotency-Key, X-API-Key, Authorization")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
