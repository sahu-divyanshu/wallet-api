package wallet

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
)

const maxKeyLength = 255

const index = `Wallet API. Amounts are whole numbers of paise (100 paise = 1 rupee).

POST /accounts                  create an account
GET  /accounts/{id}             read its balance
POST /accounts/{id}/deposits    {"amount_paise": 50000}
POST /transfers                 {"from_account_id": "...", "to_account_id": "...", "amount_paise": 12500}

Send an Idempotency-Key header with a deposit or transfer to make it safe to retry.

Source and examples: https://github.com/sahu-divyanshu/wallet-api
`

type server struct {
	store Store
}

// NewHandler returns the HTTP API on top of a store.
func NewHandler(store Store) http.Handler {
	s := server{store}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, index)
	})
	mux.HandleFunc("POST /accounts", s.createAccount)
	mux.HandleFunc("GET /accounts/{id}", s.getAccount)
	mux.HandleFunc("POST /accounts/{id}/deposits", s.deposit)
	mux.HandleFunc("POST /transfers", s.transfer)
	return mux
}

func (s server) createAccount(w http.ResponseWriter, r *http.Request) {
	a, err := s.store.CreateAccount(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

func (s server) getAccount(w http.ResponseWriter, r *http.Request) {
	a, err := s.store.GetAccount(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s server) deposit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AmountPaise int64 `json:"amount_paise"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	s.move(w, r, Move{To: r.PathValue("id"), AmountPaise: body.AmountPaise})
}

func (s server) transfer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		From        string `json:"from_account_id"`
		To          string `json:"to_account_id"`
		AmountPaise int64  `json:"amount_paise"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	// An empty From means "deposit" to the store, so it must never get through.
	if body.From == "" || body.To == "" {
		writeErrorCode(w, http.StatusBadRequest, "invalid_request", "from_account_id and to_account_id are required")
		return
	}
	s.move(w, r, Move{From: body.From, To: body.To, AmountPaise: body.AmountPaise})
}

func (s server) move(w http.ResponseWriter, r *http.Request, m Move) {
	m.IdempotencyKey = r.Header.Get("Idempotency-Key")
	if len(m.IdempotencyKey) > maxKeyLength {
		writeErrorCode(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key is too long")
		return
	}
	t, replayed, err := s.store.Move(r.Context(), m)
	if err != nil {
		writeError(w, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotent-Replayed", "true")
	}
	writeJSON(w, http.StatusCreated, t)
}

// readJSON decodes the body into v. If it can't, it answers 400 and returns
// false. Amounts like 10.5 or "100" fail here because the field is an int64.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("unexpected data after the JSON object")
	}
	if err != nil {
		writeErrorCode(w, http.StatusBadRequest, "invalid_request", "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, err error) {
	status, code := http.StatusUnprocessableEntity, ""
	switch {
	case errors.Is(err, ErrAccountNotFound):
		status, code = http.StatusNotFound, "account_not_found"
	case errors.Is(err, ErrInvalidAmount):
		status, code = http.StatusBadRequest, "invalid_amount"
	case errors.Is(err, ErrSameAccount):
		status, code = http.StatusBadRequest, "same_account"
	case errors.Is(err, ErrInsufficientFunds):
		code = "insufficient_funds"
	case errors.Is(err, ErrBalanceLimit):
		code = "balance_limit"
	case errors.Is(err, ErrKeyReused):
		code = "idempotency_key_reused"
	default:
		log.Printf("internal error: %v", err)
		writeErrorCode(w, http.StatusInternalServerError, "internal", "something went wrong")
		return
	}
	writeErrorCode(w, status, code, err.Error())
}

func writeErrorCode(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
