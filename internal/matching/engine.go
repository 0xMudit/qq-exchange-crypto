// Package matching implements a deterministic, single-process price-time book.
// It is a paper-trading prototype: all state is volatile and no real funds move.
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

type levelBook map[int64][]*Order

type symbolBook struct {
	bids levelBook
	asks levelBook
}

type Engine struct {
	mu       sync.Mutex
	sequence uint64
	books    map[string]*symbolBook
	orders   map[string]*Order
	trades   []Trade
}

func NewEngine() *Engine {
	return &Engine{
		books:  make(map[string]*symbolBook),
		orders: make(map[string]*Order),
	}
}

func (e *Engine) Place(id, symbol string, side Side, price, quantity int64) (Result, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if id == "" || symbol == "" || price <= 0 || quantity <= 0 {
		return Result{}, errors.New("id, symbol, positive price_ticks, and positive quantity_atoms are required")
	}
	if side != Buy && side != Sell {
		return Result{}, errors.New("side must be BUY or SELL")
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.orders[id]; exists {
		return Result{}, fmt.Errorf("order %q already exists", id)
	}
	e.sequence++
	order := &Order{
		ID: id, Symbol: symbol, Side: side, Price: price, Quantity: quantity,
		Remaining: quantity, Sequence: e.sequence, Status: "OPEN",
	}
	e.orders[id] = order
	book := e.bookFor(symbol)
	trades := e.match(book, order)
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

func (e *Engine) match(book *symbolBook, taker *Order) []Trade {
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
			e.sequence++
			trade := Trade{
				ID: fmt.Sprintf("trade-%d", e.sequence), Symbol: taker.Symbol,
				Price: price, Quantity: fill, MakerID: maker.ID,
				TakerID: taker.ID, Sequence: e.sequence,
			}
			maker.Remaining -= fill
			taker.Remaining -= fill
			if maker.Remaining == 0 {
				maker.Status = "FILLED"
				queue = queue[1:]
			} else {
				maker.Status = "PARTIALLY_FILLED"
			}
			created = append(created, trade)
			e.trades = append(e.trades, trade)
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
	e.mu.Lock()
	defer e.mu.Unlock()
	order, exists := e.orders[id]
	if !exists || order.Remaining == 0 || order.Status == "CANCELED" {
		return Order{}, errors.New("open order not found")
	}
	book := e.books[order.Symbol]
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
	order.Status = "CANCELED"
	return *order, nil
}

func (e *Engine) Book(symbol string) Book {
	e.mu.Lock()
	defer e.mu.Unlock()
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	book := Book{Symbol: symbol, Sequence: e.sequence, Bids: []Level{}, Asks: []Level{}}
	if state := e.books[symbol]; state != nil {
		book.Bids = aggregate(state.bids, true)
		book.Asks = aggregate(state.asks, false)
	}
	return book
}

func (e *Engine) RecentTrades(symbol string, limit int) []Trade {
	e.mu.Lock()
	defer e.mu.Unlock()
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	result := make([]Trade, 0, limit)
	for i := len(e.trades) - 1; i >= 0 && len(result) < limit; i-- {
		if symbol == "" || e.trades[i].Symbol == symbol {
			result = append(result, e.trades[i])
		}
	}
	return result
}

func (e *Engine) bookFor(symbol string) *symbolBook {
	book := e.books[symbol]
	if book == nil {
		book = &symbolBook{bids: make(levelBook), asks: make(levelBook)}
		e.books[symbol] = book
	}
	return book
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
