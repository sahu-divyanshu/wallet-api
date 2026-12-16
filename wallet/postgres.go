package wallet

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

// PostgresStore keeps everything in Postgres, so data survives a restart and
// several copies of the service can share it.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// OpenPostgres connects and creates the tables if they are missing.
func OpenPostgres(ctx context.Context, url string) (*PostgresStore, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The parse error can quote the URL, which holds the password.
		return nil, errors.New("the database URL is not valid")
	}
	// Hosted Postgres often sits behind a pooler that hands each transaction a
	// different connection, so don't rely on statements prepared earlier.
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect to postgres: %w", err)
	}
	if err := createTables(ctx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("create tables: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

func createTables(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Two copies starting together can collide even with IF NOT EXISTS,
		// so they take turns. The number is arbitrary.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(727001)`); err != nil {
			return err
		}
		// The simple protocol allows several statements in one call.
		_, err := tx.Exec(ctx, schema, pgx.QueryExecModeSimpleProtocol)
		return err
	})
}

func (s *PostgresStore) Close() { s.pool.Close() }

func (s *PostgresStore) CreateAccount(ctx context.Context) (Account, error) {
	a := newAccount()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO accounts (id, balance_paise, created_at) VALUES ($1, $2, $3)`,
		a.ID, a.BalancePaise, a.CreatedAt)
	return a, err
}

func (s *PostgresStore) GetAccount(ctx context.Context, id string) (Account, error) {
	a := Account{ID: id}
	err := s.pool.QueryRow(ctx,
		`SELECT balance_paise, created_at FROM accounts WHERE id = $1`, id).
		Scan(&a.BalancePaise, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}
	a.CreatedAt = a.CreatedAt.UTC()
	return a, err
}

func (s *PostgresStore) Move(ctx context.Context, m Move) (t Transaction, replayed bool, err error) {
	if err := m.validate(); err != nil {
		return Transaction{}, false, err
	}
	// Any error returned from this function rolls the whole move back.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		balances, err := lockBalances(ctx, tx, m.From, m.To)
		if err != nil {
			return err
		}
		fromBalance, fromOK := balances[m.From]
		toBalance, toOK := balances[m.To]
		if !toOK || (m.From != "" && !fromOK) {
			return ErrAccountNotFound
		}

		// Claim the idempotency key before the balance check: a retry must get
		// its original answer even if the first attempt emptied the account.
		// If another request holds the same key, this insert waits for it.
		t = newTransaction(m)
		tag, err := tx.Exec(ctx, `
			INSERT INTO transactions
				(id, from_account_id, to_account_id, amount_paise, idempotency_key, created_at)
			VALUES ($1, NULLIF($2, ''), $3, $4, NULLIF($5, ''), $6)
			ON CONFLICT (idempotency_key) DO NOTHING`,
			t.ID, t.From, t.To, t.AmountPaise, m.IdempotencyKey, t.CreatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			original, err := findByKey(ctx, tx, m.IdempotencyKey)
			if err != nil {
				return err
			}
			t, replayed, err = m.replay(original)
			return err
		}

		if err := m.checkBalances(fromBalance, toBalance); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE accounts
			SET balance_paise = balance_paise + CASE WHEN id = $1 THEN -$3::bigint ELSE $3::bigint END
			WHERE id IN ($1, $2)`,
			m.From, m.To, m.AmountPaise)
		return err
	})
	if err != nil {
		return Transaction{}, false, err
	}
	return t, replayed, nil
}

// lockBalances locks the accounts until the transaction ends and returns their
// balances. Locking in id order means A->B and B->A running together wait for
// each other instead of deadlocking.
func lockBalances(ctx context.Context, tx pgx.Tx, from, to string) (map[string]int64, error) {
	rows, err := tx.Query(ctx,
		`SELECT id, balance_paise FROM accounts WHERE id IN ($1, $2) ORDER BY id FOR UPDATE`,
		from, to)
	if err != nil {
		return nil, err
	}
	balances := make(map[string]int64, 2)
	var id string
	var balance int64
	_, err = pgx.ForEachRow(rows, []any{&id, &balance}, func() error {
		balances[id] = balance
		return nil
	})
	return balances, err
}

func findByKey(ctx context.Context, tx pgx.Tx, key string) (Transaction, error) {
	var t Transaction
	err := tx.QueryRow(ctx, `
		SELECT id, COALESCE(from_account_id, ''), to_account_id, amount_paise, created_at
		FROM transactions WHERE idempotency_key = $1`, key).
		Scan(&t.ID, &t.From, &t.To, &t.AmountPaise, &t.CreatedAt)
	t.CreatedAt = t.CreatedAt.UTC()
	return t, err
}
