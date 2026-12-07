package journal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestReplayAndDiscardPartialTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exchange.wal")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	event := Event{Kind: "ORDER_CANCELED", OrderID: "order-1"}
	if err := j.Append(event); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{\"kind\":\"ORDER_PLACED\"")
	_ = f.Close()

	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	count := 0
	if err := j.Replay(func(got Event) error {
		count++
		if got.OrderID != event.OrderID {
			t.Fatalf("replayed unexpected event: %+v", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("replayed %d events, want 1", count)
	}
}

func TestAppendRejectsMalformedEvent(t *testing.T) {
	j, err := Open(filepath.Join(t.TempDir(), "exchange.wal"))
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	if err := j.Append(Event{Kind: "ORDER_PLACED", Request: json.RawMessage("{}")}); err == nil {
		t.Fatal("expected incomplete order event to be rejected")
	}
}
