package wallet

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"sync"
	"testing"
)

// eachStore runs a test against the in-memory store and, when
// TEST_DATABASE_URL is set, against Postgres too.
func eachStore(t *testing.T, test func(t *testing.T, s Store)) {
	t.Run("memory", func(t *testing.T) { test(t, NewMemoryStore()) })
	t.Run("postgres", func(t *testing.T) {
		url := os.Getenv("TEST_DATABASE_URL")
		if url == "" {
			t.Skip("TEST_DATABASE_URL is not set")
		}
		s, err := OpenPostgres(context.Background(), url)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		test(t, s)
	})
}

func TestTransferMovesMoney(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		a, b := accountWith(t, s, 1000), accountWith(t, s, 0)
		if _, _, err := s.Move(t.Context(), Move{From: a, To: b, AmountPaise: 300}); err != nil {
			t.Fatal(err)
		}
		wantBalance(t, s, a, 700)
		wantBalance(t, s, b, 300)
	})
}

func TestTransferRefusedWhenBalanceTooLow(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		a, b := accountWith(t, s, 1000), accountWith(t, s, 0)
		_, _, err := s.Move(t.Context(), Move{From: a, To: b, AmountPaise: 1001})
		wantError(t, err, ErrInsufficientFunds)
		wantBalance(t, s, a, 1000)
		wantBalance(t, s, b, 0)
	})
}

func TestOtherRefusedMoves(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		a, b := accountWith(t, s, 1000), accountWith(t, s, 0)
		for name, tc := range map[string]struct {
			move Move
			want error
		}{
			"zero amount":      {Move{From: a, To: b, AmountPaise: 0}, ErrInvalidAmount},
			"negative amount":  {Move{From: a, To: b, AmountPaise: -5}, ErrInvalidAmount},
			"same account":     {Move{From: a, To: a, AmountPaise: 5}, ErrSameAccount},
			"unknown sender":   {Move{From: "nope", To: b, AmountPaise: 5}, ErrAccountNotFound},
			"unknown receiver": {Move{From: a, To: "nope", AmountPaise: 5}, ErrAccountNotFound},
			"balance limit":    {Move{To: a, AmountPaise: MaxBalance}, ErrBalanceLimit},
		} {
			t.Run(name, func(t *testing.T) {
				_, _, err := s.Move(t.Context(), tc.move)
				wantError(t, err, tc.want)
			})
		}
		wantBalance(t, s, a, 1000)
		wantBalance(t, s, b, 0)
	})
}

func TestSameKeyMovesMoneyOnce(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		a, b := accountWith(t, s, 1000), accountWith(t, s, 0)
		// The whole balance, so the retry would be refused if it were treated
		// as a new transfer.
		m := Move{From: a, To: b, AmountPaise: 1000, IdempotencyKey: newAccount().ID}

		first, replayed, err := s.Move(t.Context(), m)
		if err != nil || replayed {
			t.Fatalf("first: replayed=%v err=%v", replayed, err)
		}
		second, replayed, err := s.Move(t.Context(), m)
		if err != nil || !replayed {
			t.Fatalf("second: replayed=%v err=%v", replayed, err)
		}
		if first != second {
			t.Errorf("replay returned %+v, want %+v", second, first)
		}

		m.AmountPaise = 1
		_, _, err = s.Move(t.Context(), m)
		wantError(t, err, ErrKeyReused)

		wantBalance(t, s, a, 0)
		wantBalance(t, s, b, 1000)
	})
}

func TestSameKeyAtTheSameTimeMovesMoneyOnce(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		a, b := accountWith(t, s, 1000), accountWith(t, s, 0)
		m := Move{From: a, To: b, AmountPaise: 100, IdempotencyKey: newAccount().ID}
		inParallel(20, func() {
			if _, _, err := s.Move(t.Context(), m); err != nil {
				t.Error(err)
			}
		})
		wantBalance(t, s, a, 900)
		wantBalance(t, s, b, 100)
	})
}

// Random transfers run together in every direction. Some are refused. No
// balance may go below zero, and the total must not change.
func TestConcurrentTransfersKeepTheTotal(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		const accounts, each, workers, transfersPerWorker = 5, 1000, 20, 50
		ids := make([]string, accounts)
		for i := range ids {
			ids[i] = accountWith(t, s, each)
		}

		inParallel(workers, func() {
			for range transfersPerWorker {
				from := rand.IntN(accounts)
				to := (from + 1 + rand.IntN(accounts-1)) % accounts
				m := Move{From: ids[from], To: ids[to], AmountPaise: 1 + rand.Int64N(800)}
				_, _, err := s.Move(t.Context(), m)
				if err != nil && !errors.Is(err, ErrInsufficientFunds) {
					t.Error(err)
				}
			}
		})

		var total int64
		for _, id := range ids {
			b := balance(t, s, id)
			if b < 0 {
				t.Errorf("account %s went below zero: %d", id, b)
			}
			total += b
		}
		if total != accounts*each {
			t.Errorf("total is %d, want %d", total, accounts*each)
		}
	})
}

func TestPostgresKeepsDataAfterReopening(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	first, err := OpenPostgres(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	id := accountWith(t, first, 1234)
	first.Close()

	second, err := OpenPostgres(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	wantBalance(t, second, id, 1234)
}

func inParallel(n int, f func()) {
	var wg sync.WaitGroup
	for range n {
		wg.Go(f)
	}
	wg.Wait()
}

func accountWith(t *testing.T, s Store, paise int64) string {
	t.Helper()
	a, err := s.CreateAccount(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if paise > 0 {
		if _, _, err := s.Move(t.Context(), Move{To: a.ID, AmountPaise: paise}); err != nil {
			t.Fatal(err)
		}
	}
	return a.ID
}

func balance(t *testing.T, s Store, id string) int64 {
	t.Helper()
	a, err := s.GetAccount(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return a.BalancePaise
}

func wantBalance(t *testing.T, s Store, id string, want int64) {
	t.Helper()
	if got := balance(t, s, id); got != want {
		t.Errorf("balance is %d, want %d", got, want)
	}
}

func wantError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("error is %v, want %v", got, want)
	}
}
