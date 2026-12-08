// Package journal stores the exchange command log. A command is acknowledged
// only after its complete record has been written and fsynced.
package journal

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Event struct {
	Kind        string          `json:"kind"`
	OrderID     string          `json:"order_id"`
	Idempotency string          `json:"idempotency_key,omitempty"`
	Fingerprint string          `json:"fingerprint,omitempty"`
	Request     json.RawMessage `json:"request,omitempty"`
	Response    json.RawMessage `json:"response,omitempty"`
}

type Journal struct {
	file   *os.File
	pool   *pgxpool.Pool
	events []Event
}

// OpenPostgres stores the ordered command log in the same managed Postgres
// service as the ledger, making API instances stateless across restarts.
func OpenPostgres(ctx context.Context, databaseURL string) (*Journal, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse command-log database URL: %w", err)
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect command log: %w", err)
	}
	for _, migration := range []string{
		`CREATE TABLE IF NOT EXISTS exchange_command_log(seq BIGSERIAL PRIMARY KEY,event JSONB NOT NULL,created_at TIMESTAMPTZ NOT NULL DEFAULT now())`,
		`CREATE UNIQUE INDEX IF NOT EXISTS exchange_command_log_idempotency_idx ON exchange_command_log((event->>'idempotency_key')) WHERE event->>'kind'='ORDER_PLACED'`,
		`ALTER TABLE exchange_command_log ENABLE ROW LEVEL SECURITY`,
	} {
		if _, err = pool.Exec(ctx, migration); err != nil {
			pool.Close()
			return nil, fmt.Errorf("migrate command log: %w", err)
		}
	}
	j := &Journal{pool: pool}
	rows, err := pool.Query(ctx, `SELECT event FROM exchange_command_log ORDER BY seq`)
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("read command log: %w", err)
	}
	for rows.Next() {
		var raw []byte
		var event Event
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			pool.Close()
			return nil, err
		}
		if err = json.Unmarshal(raw, &event); err != nil {
			rows.Close()
			pool.Close()
			return nil, fmt.Errorf("decode command log event: %w", err)
		}
		if err = validate(event); err != nil {
			rows.Close()
			pool.Close()
			return nil, fmt.Errorf("invalid command log event: %w", err)
		}
		j.events = append(j.events, event)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		pool.Close()
		return nil, err
	}
	rows.Close()
	return j, nil
}

func Open(path string) (*Journal, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create WAL directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open WAL: %w", err)
	}
	j := &Journal{file: file}
	reader := bufio.NewReader(file)
	var validOffset int64
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) == 0 && readErr == io.EOF {
			break
		}
		if readErr == io.EOF {
			// A crash can leave a partial final append. It was never acknowledged;
			// discard only that incomplete tail and keep all earlier records.
			if err := file.Truncate(validOffset); err != nil {
				_ = file.Close()
				return nil, fmt.Errorf("truncate partial WAL record: %w", err)
			}
			if err := file.Sync(); err != nil {
				_ = file.Close()
				return nil, fmt.Errorf("sync repaired WAL: %w", err)
			}
			break
		}
		if readErr != nil {
			_ = file.Close()
			return nil, fmt.Errorf("read WAL: %w", readErr)
		}
		var event Event
		if err := json.Unmarshal(line, &event); err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("invalid WAL record at byte %d: %w", validOffset, err)
		}
		if err := validate(event); err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("invalid WAL record at byte %d: %w", validOffset, err)
		}
		j.events = append(j.events, event)
		validOffset += int64(len(line))
	}
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("seek WAL: %w", err)
	}
	return j, nil
}

func (j *Journal) Replay(apply func(Event) error) error {
	for i, event := range j.events {
		if err := apply(event); err != nil {
			return fmt.Errorf("replay WAL event %d: %w", i+1, err)
		}
	}
	return nil
}

func (j *Journal) Append(event Event) error {
	if err := validate(event); err != nil {
		return err
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode WAL record: %w", err)
	}
	encoded = append(encoded, '\n')
	if j.pool != nil {
		if _, err := j.pool.Exec(context.Background(), `INSERT INTO exchange_command_log(event) VALUES($1::jsonb)`, string(encoded[:len(encoded)-1])); err != nil {
			return fmt.Errorf("commit command-log event: %w", err)
		}
		j.events = append(j.events, event)
		return nil
	}
	n, err := j.file.Write(encoded)
	if err != nil {
		return fmt.Errorf("append WAL record: %w", err)
	}
	if n != len(encoded) {
		return io.ErrShortWrite
	}
	if err := j.file.Sync(); err != nil {
		return fmt.Errorf("fsync WAL record: %w", err)
	}
	j.events = append(j.events, event)
	return nil
}

func (j *Journal) Close() error {
	if j != nil && j.pool != nil {
		j.pool.Close()
		return nil
	}
	if j == nil || j.file == nil {
		return nil
	}
	return j.file.Close()
}

func validate(event Event) error {
	switch event.Kind {
	case "ORDER_PLACED":
		if event.OrderID == "" || event.Idempotency == "" || event.Fingerprint == "" || len(event.Request) == 0 || len(event.Response) == 0 {
			return errors.New("ORDER_PLACED requires id, idempotency key, fingerprint, request, and response")
		}
	case "ORDER_CANCELED":
		if event.OrderID == "" {
			return errors.New("ORDER_CANCELED requires order id")
		}
	default:
		return fmt.Errorf("unknown event kind %q", event.Kind)
	}
	return nil
}
