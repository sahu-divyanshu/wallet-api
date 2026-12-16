# Wallet API

A small wallet service in Go. Accounts hold a balance in paise, and money moves between them.

Live: https://wallet-api-murex.vercel.app (the page lists the endpoints)

## Run it

```sh
go run ./cmd/server
```

This needs Go 1.25 or newer and nothing else. It listens on http://localhost:8080 and keeps data in memory.

To keep data across restarts, give it a Postgres database:

```sh
docker compose up -d --wait
DATABASE_URL=postgres://postgres:wallet@localhost:54329/postgres go run ./cmd/server
```

## Try it

```sh
URL=http://localhost:8080   # or https://wallet-api-murex.vercel.app

curl -X POST $URL/accounts        # run twice, and copy the two ids
A=acc_...
B=acc_...

curl -X POST $URL/accounts/$A/deposits -H 'Idempotency-Key: deposit-1' -d '{"amount_paise": 50000}'
curl -X POST $URL/transfers -d "{\"from_account_id\": \"$A\", \"to_account_id\": \"$B\", \"amount_paise\": 12500}"
curl $URL/accounts/$A             # balance_paise is 37500
```

| Request | Body | Success |
|---|---|---|
| `POST /accounts` | none | 201 |
| `GET /accounts/{id}` | none | 200 |
| `POST /accounts/{id}/deposits` | `amount_paise` | 201 |
| `POST /transfers` | `from_account_id`, `to_account_id`, `amount_paise` | 201 |

Errors look like `{"error": {"code": "insufficient_funds", "message": "..."}}`. A malformed request gets 400, an unknown account 404, and a move the wallet refuses 422.

## Test it

```sh
go test -race ./...
```

Without a database this tests the in-memory store. To run the same tests against Postgres as well:

```sh
docker compose up -d --wait
TEST_DATABASE_URL=postgres://postgres:wallet@localhost:54329/postgres go test -race ./...
```

GitHub Actions runs both on every push. The tests to look at first are in [wallet/wallet_test.go](wallet/wallet_test.go):

- a transfer that works, and one that is refused
- the same request sent twice, one after the other and 20 at once, moves money once
- 1,000 random transfers across 20 goroutines leave the total unchanged and no balance below zero

## How it works

- `wallet/wallet.go`: the types and the rules
- `wallet/memory.go`, `wallet/postgres.go`: the two stores
- `wallet/http.go`: the API
- `cmd/server` runs it on a port, and `api` runs it on Vercel

**Money is an integer.** Amounts are whole paise in an `int64`. A request with `10.5` is rejected, not rounded.

**Deposits and transfers are the same operation.** A deposit is a move with no sender, so there is one code path to get right.

**A move is one database transaction.** It locks both accounts, checks the balance, then changes both. Accounts are locked in id order, so A→B and B→A at the same time wait for each other instead of deadlocking. A `CHECK (balance_paise >= 0)` in the schema backs up the check in the code.

**Idempotency keys live on the transaction row,** under a unique constraint, so the key and the money commit together. A repeat returns the original transaction with an `Idempotent-Replayed: true` header. Using a key again for a different request is an error. A refused transfer does not use up its key, so it can be retried after a deposit.

## What I'd change

There is no authentication: anyone who knows an account id can move its money. I'd add that first, and then scope idempotency keys to the caller, because today they are shared by everyone.

## How it was built

I used Claude Code, not Codex, to write the code, tests and this README.
