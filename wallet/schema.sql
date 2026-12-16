CREATE TABLE IF NOT EXISTS accounts (
    id            text PRIMARY KEY,
    balance_paise bigint NOT NULL DEFAULT 0 CHECK (balance_paise >= 0),
    created_at    timestamptz NOT NULL
);

-- One row per move that happened. from_account_id is NULL for a deposit.
CREATE TABLE IF NOT EXISTS transactions (
    id              text PRIMARY KEY,
    from_account_id text REFERENCES accounts (id),
    to_account_id   text NOT NULL REFERENCES accounts (id),
    amount_paise    bigint NOT NULL CHECK (amount_paise > 0),
    idempotency_key text UNIQUE,
    created_at      timestamptz NOT NULL
);
