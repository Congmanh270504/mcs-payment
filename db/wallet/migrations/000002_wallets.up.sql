BEGIN;
CREATE TYPE account_kind as ENUM('wallet', 'system');
-- Existing accounts without an owner become system accounts.
ALTER TABLE accounts
ADD COLUMN kind account_kind NOT NULL DEFAULT 'wallet';
UPDATE accounts
set kind = 'system'
WHERE owner_id IS NULL;
ALTER Table accounts
ALTER COLUMN kind DROP DEFAULT;
-- Wallets always have an owner, and system accounts never do.
ALTER Table accounts
ADD CONSTRAINT account_kind_owner_check check ((kind = 'wallet') = (owner_id IS NOT NULL));
-- One wallet per owner and currency, and one system account per name and 
--currency, so code can look a system account up by its name.
CREATE UNIQUE INDEX accounts_wallet_owner_currency_idx on accounts(owner_id, currency)
where kind = 'wallet';
CREATE UNIQUE INDEX accounts_system_owner_currency_idx on accounts(name, currency)
where kind = 'system';
-- Deposits are funded from a settlement account: the money we hold at our
-- bank. One per supported currency; a new currency is a new migration.
INSERT INTO accounts (kind, name, currency, normal_balance)
VALUES ('system', 'settlement', 'USD', 'debit'),
    ('system', 'settlement', 'EUR', 'debit'),
    ('system', 'settlement', 'GBP', 'debit'),
    ('system', 'settlement', 'JPY', 'debit') on conflict(name, currency)
where kind = 'system' do nothing;
-- Listing a wallet's entries reads them in id order. This index serves that
-- directly, and replaces the index on account_id alone.
CREATE UNIQUE INDEX entries_account_id_id_idx on entries(account_id, id);
DROP INDEX entries_account_id_idx;
COMMIT;
