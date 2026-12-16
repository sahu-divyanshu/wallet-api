package wallet

import (
	"context"
	"sync"
)

// MemoryStore keeps everything in maps behind one lock. Data is lost on exit.
type MemoryStore struct {
	mu       sync.Mutex
	accounts map[string]Account
	byKey    map[string]Transaction // idempotency key -> transaction
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		accounts: make(map[string]Account),
		byKey:    make(map[string]Transaction),
	}
}

func (s *MemoryStore) CreateAccount(context.Context) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := newAccount()
	s.accounts[a.ID] = a
	return a, nil
}

func (s *MemoryStore) GetAccount(_ context.Context, id string) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return Account{}, ErrAccountNotFound
	}
	return a, nil
}

func (s *MemoryStore) Move(_ context.Context, m Move) (Transaction, bool, error) {
	if err := m.validate(); err != nil {
		return Transaction{}, false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	from, fromOK := s.accounts[m.From]
	to, toOK := s.accounts[m.To]
	if !toOK || (m.From != "" && !fromOK) {
		return Transaction{}, false, ErrAccountNotFound
	}

	// Before the balance check: a retry must get its original answer even if
	// the first attempt emptied the account.
	if original, seen := s.byKey[m.IdempotencyKey]; seen {
		return m.replay(original)
	}
	if err := m.checkBalances(from.BalancePaise, to.BalancePaise); err != nil {
		return Transaction{}, false, err
	}

	if m.From != "" {
		from.BalancePaise -= m.AmountPaise
		s.accounts[m.From] = from
	}
	to.BalancePaise += m.AmountPaise
	s.accounts[m.To] = to

	t := newTransaction(m)
	if m.IdempotencyKey != "" {
		s.byKey[m.IdempotencyKey] = t
	}
	return t, false, nil
}
