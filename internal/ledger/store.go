// Package ledger provides ACID paper-account reservations and double-entry
// settlement. The matching engine remains the sequencer for each market; this
// store is the transactional balance source of truth.
package ledger

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/0xMudit/qq-exchange-crypto/internal/matching"
)

//go:embed schema.sql
var schemaFS embed.FS

type Store struct{ pool *pgxpool.Pool }
type Account struct {
	ID                string `json:"id"`
	StartingBalance   int64  `json:"starting_balance_atoms"`
	StartingBaseAtoms int64  `json:"starting_base_atoms"`
	Asset             string `json:"asset"`
}

const DefaultPaperUSDTAtoms int64 = 10_000_000_000 // 1,000,000 USDT at four quote decimals.

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to ledger database: %w", err)
	}
	store := &Store{pool: pool}
	if err := store.Migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) Migrate(ctx context.Context) error {
	schema, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, string(schema)); err != nil {
		return fmt.Errorf("migrate paper ledger: %w", err)
	}
	return nil
}

// CreateAccount returns a one-time API key. Only its SHA-256 hash is stored.
func (s *Store) CreateAccount(ctx context.Context, startingUSDTAtoms int64) (Account, string, error) {
	if startingUSDTAtoms <= 0 {
		startingUSDTAtoms = DefaultPaperUSDTAtoms
	}
	accountID, err := opaqueID("acct_")
	if err != nil {
		return Account{}, "", err
	}
	key, err := opaqueID("qqp_")
	if err != nil {
		return Account{}, "", err
	}
	digest := sha256.Sum256([]byte(key))
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return Account{}, "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO paper_accounts(id,api_key_sha256) VALUES($1,$2)`, accountID, digest[:]); err != nil {
		return Account{}, "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO paper_wallets(account_id,asset,available_atoms) VALUES($1,'USDT',$2)`, accountID, startingUSDTAtoms); err != nil {
		return Account{}, "", err
	}
	startingBaseAtoms := int64(10_000_000)
	holdings := []struct {
		asset string
		atoms int64
	}{{"BTC", startingBaseAtoms}, {"ETH", 100_000_000}, {"SOL", 10_000_000_000}, {"XRP", 100_000_000_000}}
	entries := []entry{{"system:paper-mint", "USDT", "SYSTEM", -startingUSDTAtoms}, {accountID, "USDT", "AVAILABLE", startingUSDTAtoms}}
	for _, holding := range holdings {
		if _, err = tx.Exec(ctx, `INSERT INTO paper_wallets(account_id,asset,available_atoms) VALUES($1,$2,$3)`, accountID, holding.asset, holding.atoms); err != nil {
			return Account{}, "", err
		}
		entries = append(entries, entry{"system:paper-mint", holding.asset, "SYSTEM", -holding.atoms}, entry{accountID, holding.asset, "AVAILABLE", holding.atoms})
	}
	if err = addLedgerTransaction(ctx, tx, "mint:"+accountID, "PAPER_MINT", accountID, entries); err != nil {
		return Account{}, "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return Account{}, "", err
	}
	return Account{ID: accountID, StartingBalance: startingUSDTAtoms, StartingBaseAtoms: startingBaseAtoms, Asset: "USDT"}, key, nil
}

// CreateAccountForUser creates exactly one paper account per verified Supabase
// user and idempotently returns it on later requests. Its key is the Auth UUID.
func (s *Store) CreateAccountForUser(ctx context.Context, userID string) (Account, error) {
	if strings.TrimSpace(userID) == "" {
		return Account{}, errors.New("verified user id is required")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback(ctx)
	result, err := tx.Exec(ctx, `INSERT INTO paper_accounts(id,api_key_sha256) VALUES($1,NULL) ON CONFLICT(id) DO NOTHING`, userID)
	if err != nil {
		return Account{}, err
	}
	if result.RowsAffected() == 0 {
		if err = tx.Commit(ctx); err != nil {
			return Account{}, err
		}
		return Account{ID: userID, StartingBalance: DefaultPaperUSDTAtoms, StartingBaseAtoms: 10_000_000, Asset: "USDT"}, nil
	}
	starting := DefaultPaperUSDTAtoms
	if _, err = tx.Exec(ctx, `INSERT INTO paper_wallets(account_id,asset,available_atoms) VALUES($1,'USDT',$2)`, userID, starting); err != nil {
		return Account{}, err
	}
	startingBase := int64(10_000_000)
	holdings := []struct {
		asset string
		atoms int64
	}{{"BTC", startingBase}, {"ETH", 100_000_000}, {"SOL", 10_000_000_000}, {"XRP", 100_000_000_000}}
	entries := []entry{{"system:paper-mint", "USDT", "SYSTEM", -starting}, {userID, "USDT", "AVAILABLE", starting}}
	for _, holding := range holdings {
		if _, err = tx.Exec(ctx, `INSERT INTO paper_wallets(account_id,asset,available_atoms) VALUES($1,$2,$3)`, userID, holding.asset, holding.atoms); err != nil {
			return Account{}, err
		}
		entries = append(entries, entry{"system:paper-mint", holding.asset, "SYSTEM", -holding.atoms}, entry{userID, holding.asset, "AVAILABLE", holding.atoms})
	}
	if err = addLedgerTransaction(ctx, tx, "mint:"+userID, "PAPER_MINT", userID, entries); err != nil {
		return Account{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Account{}, err
	}
	return Account{ID: userID, StartingBalance: starting, StartingBaseAtoms: startingBase, Asset: "USDT"}, nil
}

type Balance struct {
	Asset     string `json:"asset"`
	Available int64  `json:"available_atoms"`
	Reserved  int64  `json:"reserved_atoms"`
}

type Progress struct {
	Orders int64    `json:"orders_placed"`
	Trades int64    `json:"trades_filled"`
	XP     int64    `json:"xp"`
	Level  int64    `json:"level"`
	Badges []string `json:"badges"`
}

func (s *Store) Progress(ctx context.Context, accountID string) (Progress, error) {
	var p Progress
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM exchange_orders WHERE account_id=$1`, accountID).Scan(&p.Orders); err != nil {
		return p, err
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT le.transaction_id) FROM ledger_entries le JOIN ledger_transactions lt ON lt.id=le.transaction_id WHERE le.account_id=$1 AND lt.kind='TRADE_SETTLEMENT'`, accountID).Scan(&p.Trades); err != nil {
		return p, err
	}
	p.XP = p.Orders*10 + p.Trades*25
	p.Level = int64(math.Sqrt(float64(p.XP)/100)) + 1
	p.Badges = []string{}
	if p.Orders > 0 {
		p.Badges = append(p.Badges, "First order")
	}
	if p.Trades > 0 {
		p.Badges = append(p.Badges, "First fill")
	}
	if p.Trades >= 5 {
		p.Badges = append(p.Badges, "Market explorer")
	}
	if p.Trades >= 25 {
		p.Badges = append(p.Badges, "Consistent trader")
	}
	return p, nil
}

func (s *Store) Balances(ctx context.Context, accountID string) ([]Balance, error) {
	rows, err := s.pool.Query(ctx, `SELECT asset,available_atoms,reserved_atoms FROM paper_wallets WHERE account_id=$1 ORDER BY asset`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	balances := make([]Balance, 0)
	for rows.Next() {
		var b Balance
		if err := rows.Scan(&b.Asset, &b.Available, &b.Reserved); err != nil {
			return nil, err
		}
		balances = append(balances, b)
	}
	return balances, rows.Err()
}

func (s *Store) Authenticate(ctx context.Context, apiKey string) (string, error) {
	apiKey = strings.TrimSpace(apiKey)
	if len(apiKey) < 32 || len(apiKey) > 128 {
		return "", errors.New("valid X-API-Key header is required")
	}
	digest := sha256.Sum256([]byte(apiKey))
	var accountID string
	err := s.pool.QueryRow(ctx, `SELECT id FROM paper_accounts WHERE api_key_sha256=$1`, digest[:]).Scan(&accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errors.New("invalid paper account API key")
	}
	if err != nil {
		return "", err
	}
	return accountID, nil
}

func (s *Store) OwnsOrder(ctx context.Context, accountID, orderID string) (bool, error) {
	var owner string
	err := s.pool.QueryRow(ctx, `SELECT account_id FROM exchange_orders WHERE order_id=$1`, orderID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return owner == accountID, err
}

func (s *Store) ReserveOrder(ctx context.Context, ownerID string, order matching.Order) error {
	if ownerID == "" {
		return errors.New("paper account is required")
	}
	base, quote, err := splitSymbol(order.Symbol)
	if err != nil {
		return err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	inserted, err := tx.Exec(ctx, `INSERT INTO ledger_events(event_id,event_kind) VALUES($1,'ORDER_RESERVED') ON CONFLICT DO NOTHING`, "reserve:"+order.ID)
	if err != nil {
		return err
	}
	if inserted.RowsAffected() == 0 {
		return tx.Commit(ctx)
	}
	reserveAsset, reserveAmount, err := reservation(order.Side, quote, base, order.Price, order.Quantity)
	if err != nil {
		return err
	}
	updated, err := tx.Exec(ctx, `UPDATE paper_wallets SET available_atoms=available_atoms-$3,reserved_atoms=reserved_atoms+$3 WHERE account_id=$1 AND asset=$2 AND available_atoms >= $3`, ownerID, reserveAsset, reserveAmount)
	if err != nil {
		return err
	}
	if updated.RowsAffected() != 1 {
		return errors.New("insufficient available paper balance")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO exchange_orders(order_id,account_id,symbol,side,limit_price,quantity,remaining,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, order.ID, ownerID, order.Symbol, order.Side, order.Price, order.Quantity, order.Quantity, "OPEN"); err != nil {
		return err
	}
	if err = addLedgerTransaction(ctx, tx, "reserve:"+order.ID, "ORDER_RESERVE", order.ID, []entry{{ownerID, reserveAsset, "AVAILABLE", -reserveAmount}, {ownerID, reserveAsset, "RESERVED", reserveAmount}}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ApplyPlacement(ctx context.Context, result matching.Result) error {
	order := result.Order
	base, quote, err := splitSymbol(order.Symbol)
	if err != nil {
		return err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	inserted, err := tx.Exec(ctx, `INSERT INTO ledger_events(event_id,event_kind) VALUES($1,'ORDER_PLACED') ON CONFLICT DO NOTHING`, "place:"+order.ID)
	if err != nil {
		return err
	}
	if inserted.RowsAffected() == 0 {
		return tx.Commit(ctx)
	}
	var accountID string
	if err := tx.QueryRow(ctx, `SELECT account_id FROM exchange_orders WHERE order_id=$1 FOR UPDATE`, order.ID).Scan(&accountID); err != nil {
		return fmt.Errorf("find reserved order: %w", err)
	}
	if accountID != order.OwnerID {
		return errors.New("reserved order owner differs from matching order")
	}
	for _, trade := range result.Trades {
		if err = s.settleTrade(ctx, tx, trade, order, order.OwnerID, base, quote); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE exchange_orders SET remaining=$2,status=$3 WHERE order_id=$1`, order.ID, order.Remaining, order.Status); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type dbOrder struct {
	accountID  string
	side       matching.Side
	limitPrice int64
}

func (s *Store) settleTrade(ctx context.Context, tx pgx.Tx, trade matching.Trade, current matching.Order, ownerID, base, quote string) error {
	lookup := func(id string) (dbOrder, error) {
		if id == current.ID {
			return dbOrder{accountID: ownerID, side: current.Side, limitPrice: current.Price}, nil
		}
		var order dbOrder
		err := tx.QueryRow(ctx, `SELECT account_id,side,limit_price FROM exchange_orders WHERE order_id=$1 FOR UPDATE`, id).Scan(&order.accountID, &order.side, &order.limitPrice)
		return order, err
	}
	maker, err := lookup(trade.MakerID)
	if err != nil {
		return fmt.Errorf("find maker order %s: %w", trade.MakerID, err)
	}
	taker, err := lookup(trade.TakerID)
	if err != nil {
		return fmt.Errorf("find taker order %s: %w", trade.TakerID, err)
	}
	buyer, seller := maker, taker
	if maker.side == matching.Sell {
		buyer, seller = taker, maker
	}
	if buyer.side != matching.Buy || seller.side != matching.Sell {
		return errors.New("matched order sides are inconsistent")
	}
	if buyer.limitPrice < trade.Price {
		return errors.New("execution price exceeds buyer limit")
	}
	actualCost, err := mul(trade.Price, trade.Quantity)
	if err != nil {
		return err
	}
	reservedCost, err := mul(buyer.limitPrice, trade.Quantity)
	if err != nil {
		return err
	}
	priceImprovement := reservedCost - actualCost
	if err = walletMove(ctx, tx, buyer.accountID, quote, "RESERVED", -reservedCost); err != nil {
		return fmt.Errorf("debit buyer quote hold: %w", err)
	}
	if priceImprovement > 0 {
		if err = walletMove(ctx, tx, buyer.accountID, quote, "AVAILABLE", priceImprovement); err != nil {
			return err
		}
	}
	if err = ensureWallet(ctx, tx, seller.accountID, quote); err != nil {
		return err
	}
	if err = walletMove(ctx, tx, seller.accountID, quote, "AVAILABLE", actualCost); err != nil {
		return err
	}
	if err = walletMove(ctx, tx, seller.accountID, base, "RESERVED", -trade.Quantity); err != nil {
		return fmt.Errorf("debit seller base hold: %w", err)
	}
	if err = ensureWallet(ctx, tx, buyer.accountID, base); err != nil {
		return err
	}
	if err = walletMove(ctx, tx, buyer.accountID, base, "AVAILABLE", trade.Quantity); err != nil {
		return err
	}
	entries := []entry{{buyer.accountID, quote, "RESERVED", -reservedCost}, {buyer.accountID, quote, "AVAILABLE", priceImprovement}, {seller.accountID, quote, "AVAILABLE", actualCost}, {seller.accountID, base, "RESERVED", -trade.Quantity}, {buyer.accountID, base, "AVAILABLE", trade.Quantity}}
	if err = addLedgerTransaction(ctx, tx, "settle:"+trade.ID, "TRADE_SETTLEMENT", trade.ID, entries); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE exchange_orders SET remaining=GREATEST(0,remaining-$2),status=CASE WHEN remaining <= $2 THEN 'FILLED' ELSE 'PARTIALLY_FILLED' END WHERE order_id IN ($1,$3)`, trade.MakerID, trade.Quantity, trade.TakerID); err != nil {
		return err
	}
	return nil
}

func (s *Store) CancelOrder(ctx context.Context, ownerID, orderID string) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	inserted, err := tx.Exec(ctx, `INSERT INTO ledger_events(event_id,event_kind) VALUES($1,'ORDER_CANCELED') ON CONFLICT DO NOTHING`, "cancel:"+orderID)
	if err != nil {
		return err
	}
	if inserted.RowsAffected() == 0 {
		return tx.Commit(ctx)
	}
	var symbol string
	var side matching.Side
	var price, remaining int64
	var status string
	var accountID string
	err = tx.QueryRow(ctx, `SELECT account_id,symbol,side,limit_price,remaining,status FROM exchange_orders WHERE order_id=$1 FOR UPDATE`, orderID).Scan(&accountID, &symbol, &side, &price, &remaining, &status)
	if err != nil {
		return err
	}
	if accountID != ownerID {
		return errors.New("order does not belong to this paper account")
	}
	if remaining <= 0 || status == "CANCELED" {
		return errors.New("open order not found")
	}
	base, quote, err := splitSymbol(symbol)
	if err != nil {
		return err
	}
	asset, amount, err := reservation(side, quote, base, price, remaining)
	if err != nil {
		return err
	}
	if err = walletMove(ctx, tx, accountID, asset, "RESERVED", -amount); err != nil {
		return err
	}
	if err = walletMove(ctx, tx, accountID, asset, "AVAILABLE", amount); err != nil {
		return err
	}
	if err = addLedgerTransaction(ctx, tx, "release:"+orderID, "ORDER_RELEASE", orderID, []entry{{accountID, asset, "RESERVED", -amount}, {accountID, asset, "AVAILABLE", amount}}); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE exchange_orders SET status='CANCELED',remaining=0 WHERE order_id=$1`, orderID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type entry struct {
	accountID, asset, bucket string
	delta                    int64
}

func addLedgerTransaction(ctx context.Context, tx pgx.Tx, id, kind, reference string, entries []entry) error {
	sums := map[string]int64{}
	for _, e := range entries {
		if (e.delta > 0 && sums[e.asset] > math.MaxInt64-e.delta) || (e.delta < 0 && sums[e.asset] < math.MinInt64-e.delta) {
			return errors.New("ledger sum overflow")
		}
		sums[e.asset] += e.delta
	}
	for asset, sum := range sums {
		if sum != 0 {
			return fmt.Errorf("unbalanced double-entry transaction for %s", asset)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ledger_transactions(id,kind,reference_id) VALUES($1,$2,$3)`, id, kind, reference); err != nil {
		return err
	}
	for i, e := range entries {
		if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(transaction_id,line_no,account_id,asset,bucket,delta_atoms) VALUES($1,$2,$3,$4,$5,$6)`, id, i+1, e.accountID, e.asset, e.bucket, e.delta); err != nil {
			return err
		}
	}
	return nil
}
func walletMove(ctx context.Context, tx pgx.Tx, accountID, asset, bucket string, delta int64) error {
	column := "available_atoms"
	if bucket == "RESERVED" {
		column = "reserved_atoms"
	}
	operator := ">="
	amount := delta
	if delta < 0 {
		operator = ">="
		if delta == math.MinInt64 {
			return errors.New("wallet delta overflow")
		}
		amount = -delta
	}
	query := fmt.Sprintf(`UPDATE paper_wallets SET %s=%s+$3 WHERE account_id=$1 AND asset=$2 AND %s %s $4`, column, column, column, operator)
	if delta < 0 {
		result, err := tx.Exec(ctx, query, accountID, asset, delta, amount)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return errors.New("insufficient reserved paper balance")
		}
		return nil
	}
	_, err := tx.Exec(ctx, query, accountID, asset, delta, int64(0))
	return err
}
func ensureWallet(ctx context.Context, tx pgx.Tx, accountID, asset string) error {
	_, err := tx.Exec(ctx, `INSERT INTO paper_wallets(account_id,asset) VALUES($1,$2) ON CONFLICT DO NOTHING`, accountID, asset)
	return err
}
func reservation(side matching.Side, quote, base string, price, quantity int64) (string, int64, error) {
	if side == matching.Sell {
		return base, quantity, nil
	}
	amount, err := mul(price, quantity)
	return quote, amount, err
}
func mul(a, b int64) (int64, error) {
	if a < 0 || b < 0 || (a != 0 && b > math.MaxInt64/a) {
		return 0, errors.New("order notional overflows int64")
	}
	return a * b, nil
}
func splitSymbol(symbol string) (string, string, error) {
	parts := strings.Split(strings.ToUpper(strings.TrimSpace(symbol)), "-")
	if len(parts) != 2 || len(parts[0]) < 2 || len(parts[1]) < 2 || len(parts[0]) > 12 || len(parts[1]) > 12 {
		return "", "", errors.New("symbol must use BASE-QUOTE format")
	}
	return parts[0], parts[1], nil
}
func opaqueID(prefix string) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}
