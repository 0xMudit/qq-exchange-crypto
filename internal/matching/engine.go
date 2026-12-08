// Package matching implements deterministic price-time matching with independent
// serialization per market. One market has one total order; unrelated markets
// do not contend on the same matching lock.
package matching

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

type Side string

const (
	Buy  Side = "BUY"
	Sell Side = "SELL"
)

type Order struct {
	ID        string `json:"id"`
	OwnerID   string `json:"owner_id,omitempty"`
	Symbol    string `json:"symbol"`
	Side      Side   `json:"side"`
	Price     int64  `json:"price_ticks"`
	Quantity  int64  `json:"quantity_atoms"`
	Remaining int64  `json:"remaining_atoms"`
	Sequence  uint64 `json:"sequence"`
	Status    string `json:"status"`
}

type Trade struct {
	ID       string `json:"id"`
	Symbol   string `json:"symbol"`
	Price    int64  `json:"price_ticks"`
	Quantity int64  `json:"quantity_atoms"`
	MakerID  string `json:"maker_order_id"`
	TakerID  string `json:"taker_order_id"`
	Sequence uint64 `json:"sequence"`
}

type Level struct {
	Price    int64 `json:"price_ticks"`
	Quantity int64 `json:"quantity_atoms"`
	Orders   int   `json:"orders"`
}

type Book struct {
	Symbol   string  `json:"symbol"`
	Sequence uint64  `json:"sequence"`
	Bids     []Level `json:"bids"`
	Asks     []Level `json:"asks"`
}

type Result struct {
	Order  Order   `json:"order"`
	Trades []Trade `json:"trades"`
}

// Snapshot is a deterministic checkpoint representation. Only resting orders
// are needed to restore the book; completed order and trade history is retained
// for the API and audit trail.
type Snapshot struct {
	Markets []MarketSnapshot `json:"markets"`
}

type MarketSnapshot struct {
	Symbol   string  `json:"symbol"`
	Sequence uint64  `json:"sequence"`
	Orders   []Order `json:"orders"`
	Trades   []Trade `json:"trades"`
}

type levelBook map[int64][]*Order

type symbolBook struct {
	mu       sync.Mutex
	sequence uint64
	bids     levelBook
	asks     levelBook
	orders   map[string]*Order
	trades   []Trade
}

type Engine struct {
	mu      sync.RWMutex
	books   map[string]*symbolBook
	orderTo map[string]string
}

func NewEngine() *Engine {
	return &Engine{books: make(map[string]*symbolBook), orderTo: make(map[string]string)}
}

func (e *Engine) Place(id, symbol string, side Side, price, quantity int64) (Result, error) {
	return e.PlaceFor(id, "", symbol, side, price, quantity)
}

func (e *Engine) PlaceFor(id, ownerID, symbol string, side Side, price, quantity int64) (Result, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if id == "" || symbol == "" || price <= 0 || quantity <= 0 {
		return Result{}, errors.New("id, symbol, positive price_ticks, and positive quantity_atoms are required")
	}
	if side != Buy && side != Sell {
		return Result{}, errors.New("side must be BUY or SELL")
	}

	// Reserve the global order ID before entering the market lock. This prevents
	// duplicate IDs even when two requests race on different market symbols.
	e.mu.Lock()
	if _, exists := e.orderTo[id]; exists {
		e.mu.Unlock()
		return Result{}, fmt.Errorf("order %q already exists", id)
	}
	book := e.books[symbol]
	if book == nil {
		book = &symbolBook{bids: make(levelBook), asks: make(levelBook), orders: make(map[string]*Order)}
		e.books[symbol] = book
	}
	e.orderTo[id] = symbol
	e.mu.Unlock()

	book.mu.Lock()
	defer book.mu.Unlock()
	book.sequence++
	order := &Order{ID: id, OwnerID: ownerID, Symbol: symbol, Side: side, Price: price, Quantity: quantity, Remaining: quantity, Sequence: book.sequence, Status: "OPEN"}
	book.orders[id] = order
	trades := match(book, order)
	if order.Remaining == 0 {
		order.Status = "FILLED"
	} else {
		levels := book.bids
		if side == Sell {
			levels = book.asks
		}
		levels[price] = append(levels[price], order)
		if len(trades) > 0 {
			order.Status = "PARTIALLY_FILLED"
		}
	}
	return Result{Order: *order, Trades: trades}, nil
}

func match(book *symbolBook, taker *Order) []Trade {
	levels := book.asks
	if taker.Side == Sell {
		levels = book.bids
	}
	prices := make([]int64, 0, len(levels))
	for price := range levels {
		if (taker.Side == Buy && price <= taker.Price) || (taker.Side == Sell && price >= taker.Price) {
			prices = append(prices, price)
		}
	}
	sort.Slice(prices, func(i, j int) bool {
		if taker.Side == Buy {
			return prices[i] < prices[j]
		}
		return prices[i] > prices[j]
	})
	var created []Trade
	for _, price := range prices {
		queue := levels[price]
		for len(queue) > 0 && taker.Remaining > 0 {
			maker := queue[0]
			fill := taker.Remaining
			if maker.Remaining < fill {
				fill = maker.Remaining
			}
			book.sequence++
			trade := Trade{ID: fmt.Sprintf("trade-%s-%d", taker.Symbol, book.sequence), Symbol: taker.Symbol, Price: price, Quantity: fill, MakerID: maker.ID, TakerID: taker.ID, Sequence: book.sequence}
			maker.Remaining -= fill
			taker.Remaining -= fill
			if maker.Remaining == 0 {
				maker.Status = "FILLED"
				queue = queue[1:]
			} else {
				maker.Status = "PARTIALLY_FILLED"
			}
			created = append(created, trade)
			book.trades = append(book.trades, trade)
		}
		if len(queue) == 0 {
			delete(levels, price)
		} else {
			levels[price] = queue
		}
		if taker.Remaining == 0 {
			break
		}
	}
	return created
}

func (e *Engine) Cancel(id string) (Order, error) {
	e.mu.RLock()
	symbol, exists := e.orderTo[id]
	book := e.books[symbol]
	e.mu.RUnlock()
	if !exists || book == nil {
		return Order{}, errors.New("open order not found")
	}
	book.mu.Lock()
	defer book.mu.Unlock()
	order := book.orders[id]
	if order == nil || order.Remaining == 0 || order.Status == "CANCELED" {
		return Order{}, errors.New("open order not found")
	}
	levels := book.bids
	if order.Side == Sell {
		levels = book.asks
	}
	queue := levels[order.Price]
	for i, candidate := range queue {
		if candidate.ID == id {
			queue = append(queue[:i], queue[i+1:]...)
			break
		}
	}
	if len(queue) == 0 {
		delete(levels, order.Price)
	} else {
		levels[order.Price] = queue
	}
	book.sequence++
	order.Status = "CANCELED"
	order.Sequence = book.sequence
	return *order, nil
}

func (e *Engine) Order(id string) (Order, error) {
	e.mu.RLock()
	symbol, exists := e.orderTo[id]
	book := e.books[symbol]
	e.mu.RUnlock()
	if !exists || book == nil {
		return Order{}, errors.New("order not found")
	}
	book.mu.Lock()
	defer book.mu.Unlock()
	order := book.orders[id]
	if order == nil {
		return Order{}, errors.New("order not found")
	}
	return *order, nil
}

func (e *Engine) Book(symbol string) Book {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	e.mu.RLock()
	state := e.books[symbol]
	e.mu.RUnlock()
	book := Book{Symbol: symbol, Bids: []Level{}, Asks: []Level{}}
	if state == nil {
		return book
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	book.Sequence = state.sequence
	book.Bids = aggregate(state.bids, true)
	book.Asks = aggregate(state.asks, false)
	return book
}

func (e *Engine) RecentTrades(symbol string, limit int) []Trade {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	if symbol == "" {
		e.mu.RLock()
		books := make([]*symbolBook, 0, len(e.books))
		for _, b := range e.books {
			books = append(books, b)
		}
		e.mu.RUnlock()
		all := make([]Trade, 0)
		for _, b := range books {
			b.mu.Lock()
			all = append(all, b.trades...)
			b.mu.Unlock()
		}
		sort.Slice(all, func(i, j int) bool {
			if all[i].Symbol == all[j].Symbol {
				return all[i].Sequence > all[j].Sequence
			}
			return all[i].Symbol < all[j].Symbol
		})
		if len(all) > limit {
			all = all[:limit]
		}
		return all
	}
	e.mu.RLock()
	b := e.books[strings.ToUpper(strings.TrimSpace(symbol))]
	e.mu.RUnlock()
	if b == nil {
		return []Trade{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	result := make([]Trade, 0, limit)
	for i := len(b.trades) - 1; i >= 0 && len(result) < limit; i-- {
		result = append(result, b.trades[i])
	}
	return result
}

func (e *Engine) Snapshot() Snapshot {
	e.mu.RLock()
	markets := make([]struct {
		symbol string
		book   *symbolBook
	}, 0, len(e.books))
	for symbol, b := range e.books {
		markets = append(markets, struct {
			symbol string
			book   *symbolBook
		}{symbol, b})
	}
	e.mu.RUnlock()
	sort.Slice(markets, func(i, j int) bool { return markets[i].symbol < markets[j].symbol })
	snapshot := Snapshot{Markets: make([]MarketSnapshot, 0, len(markets))}
	for _, market := range markets {
		b := market.book
		b.mu.Lock()
		entry := MarketSnapshot{Symbol: market.symbol, Sequence: b.sequence, Trades: append([]Trade(nil), b.trades...), Orders: make([]Order, 0, len(b.orders))}
		for _, order := range b.orders {
			entry.Orders = append(entry.Orders, *order)
		}
		b.mu.Unlock()
		sort.Slice(entry.Orders, func(i, j int) bool { return entry.Orders[i].Sequence < entry.Orders[j].Sequence })
		snapshot.Markets = append(snapshot.Markets, entry)
	}
	return snapshot
}

func (e *Engine) Restore(snapshot Snapshot) error {
	if len(snapshot.Markets) > 100000 {
		return errors.New("snapshot has too many markets")
	}
	for _, market := range snapshot.Markets {
		symbol := strings.ToUpper(strings.TrimSpace(market.Symbol))
		if symbol == "" {
			return errors.New("snapshot market symbol is empty")
		}
		book := &symbolBook{sequence: market.Sequence, bids: make(levelBook), asks: make(levelBook), orders: make(map[string]*Order), trades: append([]Trade(nil), market.Trades...)}
		for i := range market.Orders {
			order := market.Orders[i]
			if order.ID == "" || order.Symbol != symbol || order.Price <= 0 || order.Remaining < 0 {
				return fmt.Errorf("invalid order %q in snapshot", order.ID)
			}
			copy := order
			book.orders[copy.ID] = &copy
			if copy.Remaining > 0 && copy.Status != "CANCELED" {
				levels := book.bids
				if copy.Side == Sell {
					levels = book.asks
				}
				levels[copy.Price] = append(levels[copy.Price], &copy)
			}
			e.mu.Lock()
			if _, exists := e.orderTo[copy.ID]; exists {
				e.mu.Unlock()
				return fmt.Errorf("duplicate order %q in snapshot", copy.ID)
			}
			e.orderTo[copy.ID] = symbol
			e.mu.Unlock()
		}
		e.mu.Lock()
		if _, exists := e.books[symbol]; exists {
			e.mu.Unlock()
			return fmt.Errorf("duplicate market %q in snapshot", symbol)
		}
		e.books[symbol] = book
		e.mu.Unlock()
	}
	return nil
}

func aggregate(levels levelBook, descending bool) []Level {
	prices := make([]int64, 0, len(levels))
	for price := range levels {
		prices = append(prices, price)
	}
	sort.Slice(prices, func(i, j int) bool {
		if descending {
			return prices[i] > prices[j]
		}
		return prices[i] < prices[j]
	})
	result := make([]Level, 0, len(prices))
	for _, price := range prices {
		level := Level{Price: price, Orders: len(levels[price])}
		for _, order := range levels[price] {
			level.Quantity += order.Remaining
		}
		result = append(result, level)
	}
	return result
}
