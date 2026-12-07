package matching

import "testing"

func TestPriceTimePriorityAndPartialFill(t *testing.T) {
	e := NewEngine()
	if _, err := e.Place("ask-1", "BTC-USDT", Sell, 100, 4); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Place("ask-2", "BTC-USDT", Sell, 100, 5); err != nil {
		t.Fatal(err)
	}
	result, err := e.Place("buy-1", "BTC-USDT", Buy, 100, 6)
	if err != nil {
		t.Fatal(err)
	}
	if result.Order.Status != "FILLED" || len(result.Trades) != 2 {
		t.Fatalf("unexpected taker result: %+v", result)
	}
	if result.Trades[0].MakerID != "ask-1" || result.Trades[0].Quantity != 4 {
		t.Fatalf("first trade did not respect queue priority: %+v", result.Trades[0])
	}
	if result.Trades[1].MakerID != "ask-2" || result.Trades[1].Quantity != 2 {
		t.Fatalf("second trade did not respect queue priority: %+v", result.Trades[1])
	}
	book := e.Book("btc-usdt")
	if len(book.Asks) != 1 || book.Asks[0].Quantity != 3 || book.Asks[0].Orders != 1 {
		t.Fatalf("unexpected remaining ask depth: %+v", book.Asks)
	}
}

func TestMatchesBestPriceBeforeWorsePrice(t *testing.T) {
	e := NewEngine()
	_, _ = e.Place("ask-high", "ETH-USDT", Sell, 105, 1)
	_, _ = e.Place("ask-low", "ETH-USDT", Sell, 99, 1)
	result, err := e.Place("buy", "ETH-USDT", Buy, 110, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Trades) != 2 || result.Trades[0].MakerID != "ask-low" || result.Trades[0].Price != 99 || result.Trades[1].MakerID != "ask-high" {
		t.Fatalf("matching did not take the best ask first: %+v", result.Trades)
	}
}

func TestCancelRemovesRestingOrder(t *testing.T) {
	e := NewEngine()
	_, err := e.Place("bid", "SOL-USDT", Buy, 20, 7)
	if err != nil {
		t.Fatal(err)
	}
	order, err := e.Cancel("bid")
	if err != nil || order.Status != "CANCELED" {
		t.Fatalf("cancel result = %+v, err = %v", order, err)
	}
	if got := e.Book("SOL-USDT").Bids; len(got) != 0 {
		t.Fatalf("canceled order remains in book: %+v", got)
	}
}
