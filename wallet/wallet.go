// Package wallet holds accounts with a balance in paise and moves money
// between them.
package wallet

import (
	"context"
	"crypto/rand"
	"errors"
	"time"
)

// MaxBalance is 2^53-1, the largest integer every JSON client reads exactly.
const MaxBalance = 1<<53 - 1

var (
	ErrAccountNotFound   = errors.New("account not found")
	ErrInvalidAmount     = errors.New("amount_paise must be a whole number greater than zero")
	ErrSameAccount       = errors.New("cannot transfer to the same account")
	ErrInsufficientFunds = errors.New("the account does not have enough money for this transfer")
	ErrBalanceLimit      = errors.New("this would take the receiving account over the maximum balance")
	ErrKeyReused         = errors.New("this idempotency key was already used for a different request")
)

type Account struct {
	ID           string    `json:"id"`
	BalancePaise int64     `json:"balance_paise"`
	CreatedAt    time.Time `json:"created_at"`
}

// Move is a request to move money. A deposit is a move with no From account.
type Move struct {
	From           string
	To             string
	AmountPaise    int64
	IdempotencyKey string // optional
}

// Transaction is the record of a move that happened. Refused moves leave none.
type Transaction struct {
	ID          string    `json:"id"`
	From        string    `json:"from_account_id,omitempty"`
	To          string    `json:"to_account_id"`
	AmountPaise int64     `json:"amount_paise"`
	CreatedAt   time.Time `json:"created_at"`
}

// Store keeps accounts and transactions. Move must be atomic: it either
// changes both balances and records a transaction, or changes nothing.
type Store interface {
	CreateAccount(ctx context.Context) (Account, error)
	GetAccount(ctx context.Context, id string) (Account, error)

	// Move returns replayed=true when the idempotency key has been seen before.
	// The transaction is then the original one, and no money moves.
	Move(ctx context.Context, m Move) (t Transaction, replayed bool, err error)
}

// validate covers the rules that need no stored data.
func (m Move) validate() error {
	if m.AmountPaise <= 0 {
		return ErrInvalidAmount
	}
	if m.From == m.To {
		return ErrSameAccount
	}
	return nil
}

// checkBalances covers the rules that depend on current balances. Stores call
// it while holding their lock, so the balances cannot change underneath it.
func (m Move) checkBalances(fromBalance, toBalance int64) error {
	if m.From != "" && fromBalance < m.AmountPaise {
		return ErrInsufficientFunds
	}
	if m.AmountPaise > MaxBalance-toBalance {
		return ErrBalanceLimit
	}
	return nil
}

// replay answers a repeated idempotency key: the original transaction if the
// request is the same, an error if the key is being reused for something else.
func (m Move) replay(original Transaction) (Transaction, bool, error) {
	if original.From != m.From || original.To != m.To || original.AmountPaise != m.AmountPaise {
		return Transaction{}, false, ErrKeyReused
	}
	return original, true, nil
}

func newAccount() Account {
	return Account{ID: "acc_" + rand.Text(), CreatedAt: now()}
}

func newTransaction(m Move) Transaction {
	return Transaction{
		ID:          "txn_" + rand.Text(),
		From:        m.From,
		To:          m.To,
		AmountPaise: m.AmountPaise,
		CreatedAt:   now(),
	}
}

// now is rounded to what Postgres can store, so a replay matches exactly.
func now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}
