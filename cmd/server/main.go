// Command server runs the wallet API on a normal port.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/sahu-divyanshu/wallet-api/wallet"
)

func main() {
	var store wallet.Store = wallet.NewMemoryStore()
	if url := os.Getenv("DATABASE_URL"); url != "" {
		pg, err := wallet.OpenPostgres(context.Background(), url)
		if err != nil {
			log.Fatal(err)
		}
		store = pg
		log.Print("storing data in Postgres")
	} else {
		log.Print("DATABASE_URL is not set: storing data in memory, it is lost on exit")
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           wallet.NewHandler(store),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("listening on http://localhost:%s", port)
	log.Fatal(srv.ListenAndServe())
}
