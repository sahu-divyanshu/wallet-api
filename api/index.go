// Package handler runs the wallet API as a Vercel function. vercel.json sends
// every path here.
package handler

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"sync"

	"github.com/sahu-divyanshu/wallet-api/wallet"
)

var (
	mu  sync.Mutex
	api http.Handler // kept while this copy of the function stays warm
)

func Handler(w http.ResponseWriter, r *http.Request) {
	h, err := load()
	if err != nil {
		log.Printf("cannot start: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":{"code":"unavailable","message":"the database is not reachable"}}`+"\n")
		return
	}
	h.ServeHTTP(w, r)
}

// load connects on the first request, and tries again if that failed.
func load() (http.Handler, error) {
	mu.Lock()
	defer mu.Unlock()
	if api != nil {
		return api, nil
	}
	// Vercel runs many short-lived copies, so falling back to memory here
	// would lose money. Refuse to start instead.
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	// Not the request's context: the pool outlives this request.
	store, err := wallet.OpenPostgres(context.Background(), url)
	if err != nil {
		return nil, err
	}
	api = wallet.NewHandler(store)
	return api, nil
}
