-- name: CreateSavingsAccount :execresult
INSERT INTO savings_accounts (
    name,
    kind,
    currency_code,
    bank_account_id,
    opening_balance_minor,
    opening_date
) VALUES (?, ?, ?, ?, ?, ?);

-- name: GetSavingsAccountByID :one
SELECT id, name, kind, currency_code, bank_account_id, opening_balance_minor, opening_date, created_at_utc, updated_at_utc, archived_at_utc
FROM savings_accounts
WHERE id = ?;

-- name: GetActiveSavingsAccountByName :one
SELECT id, name, kind, currency_code, bank_account_id, opening_balance_minor, opening_date, created_at_utc, updated_at_utc, archived_at_utc
FROM savings_accounts
WHERE lower(name) = lower(sqlc.arg(name))
  AND archived_at_utc IS NULL;

-- name: ListSavingsAccounts :many
SELECT id, name, kind, currency_code, bank_account_id, opening_balance_minor, opening_date, created_at_utc, updated_at_utc, archived_at_utc
FROM savings_accounts
WHERE (sqlc.arg(include_archived) = 1 OR archived_at_utc IS NULL)
ORDER BY id;

-- name: ListActiveSavingsAccountsByBankAccount :many
SELECT id, name, kind, currency_code, bank_account_id, opening_balance_minor, opening_date, created_at_utc, updated_at_utc, archived_at_utc
FROM savings_accounts
WHERE bank_account_id = sqlc.arg(bank_account_id)
  AND currency_code = sqlc.arg(currency_code)
  AND kind = 'user'
  AND archived_at_utc IS NULL
ORDER BY id;

-- name: GetActiveUnassignedSavingsAccount :one
SELECT id, name, kind, currency_code, bank_account_id, opening_balance_minor, opening_date, created_at_utc, updated_at_utc, archived_at_utc
FROM savings_accounts
WHERE kind = 'unassigned'
  AND currency_code = sqlc.arg(currency_code)
  AND archived_at_utc IS NULL;

-- name: UpdateSavingsAccount :execresult
UPDATE savings_accounts
SET name = sqlc.arg(name),
    bank_account_id = sqlc.narg(bank_account_id),
    opening_balance_minor = sqlc.narg(opening_balance_minor),
    opening_date = sqlc.narg(opening_date),
    updated_at_utc = sqlc.arg(updated_at_utc)
WHERE id = sqlc.arg(id)
  AND archived_at_utc IS NULL;

-- name: ArchiveSavingsAccount :execresult
UPDATE savings_accounts
SET archived_at_utc = sqlc.arg(archived_at_utc),
    updated_at_utc = sqlc.arg(archived_at_utc)
WHERE id = sqlc.arg(id)
  AND archived_at_utc IS NULL;

-- name: CreateSavingsMovement :execresult
INSERT INTO savings_movements (
    account_id,
    movement_type,
    deposit_origin,
    amount_minor,
    currency_code,
    movement_date_utc,
    note,
    source_ref,
    general_bank_account_id
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSavingsMovementByID :one
SELECT id, account_id, movement_type, deposit_origin, amount_minor, currency_code, movement_date_utc, note, source_ref, general_bank_account_id, legacy_savings_event_id, created_at_utc, updated_at_utc, deleted_at_utc
FROM savings_movements
WHERE id = ?;

-- name: ListSavingsMovements :many
SELECT id, account_id, movement_type, deposit_origin, amount_minor, currency_code, movement_date_utc, note, source_ref, general_bank_account_id, legacy_savings_event_id, created_at_utc, updated_at_utc, deleted_at_utc
FROM savings_movements
WHERE (sqlc.arg(include_deleted) = 1 OR deleted_at_utc IS NULL)
  AND (sqlc.narg(account_id) IS NULL OR account_id = sqlc.narg(account_id))
  AND (sqlc.narg(movement_type) IS NULL OR movement_type = sqlc.narg(movement_type))
  AND (sqlc.narg(date_from_utc) IS NULL OR movement_date_utc >= sqlc.narg(date_from_utc))
  AND (sqlc.narg(date_to_utc) IS NULL OR movement_date_utc <= sqlc.narg(date_to_utc))
  AND (sqlc.narg(source_ref) IS NULL OR source_ref = sqlc.narg(source_ref))
ORDER BY movement_date_utc, id;

-- name: UpdateSavingsMovement :execresult
UPDATE savings_movements
SET account_id = sqlc.arg(account_id),
    movement_type = sqlc.arg(movement_type),
    deposit_origin = sqlc.narg(deposit_origin),
    amount_minor = sqlc.arg(amount_minor),
    currency_code = sqlc.arg(currency_code),
    movement_date_utc = sqlc.arg(movement_date_utc),
    note = sqlc.narg(note),
    source_ref = sqlc.narg(source_ref),
    general_bank_account_id = sqlc.narg(general_bank_account_id),
    updated_at_utc = sqlc.arg(updated_at_utc)
WHERE id = sqlc.arg(id)
  AND deleted_at_utc IS NULL;

-- name: SoftDeleteSavingsMovement :execresult
UPDATE savings_movements
SET deleted_at_utc = sqlc.arg(deleted_at_utc),
    updated_at_utc = sqlc.arg(deleted_at_utc)
WHERE id = sqlc.arg(id)
  AND deleted_at_utc IS NULL;

-- name: ListActiveSavingsMovementsWithBankAccount :many
SELECT m.id, m.account_id, m.movement_type, m.deposit_origin, m.amount_minor, m.currency_code, m.movement_date_utc, m.note, m.general_bank_account_id, m.created_at_utc, a.bank_account_id AS savings_bank_account_id
FROM savings_movements m
INNER JOIN savings_accounts a ON a.id = m.account_id
WHERE m.deleted_at_utc IS NULL
  AND m.movement_type IN ('deposit', 'withdrawal')
  AND (sqlc.narg(date_from_utc) IS NULL OR m.movement_date_utc >= sqlc.narg(date_from_utc))
  AND (sqlc.narg(date_to_utc) IS NULL OR m.movement_date_utc <= sqlc.narg(date_to_utc))
ORDER BY m.movement_date_utc, m.id;

-- name: ExistsActiveSavingsAccountByID :one
SELECT EXISTS(
    SELECT 1
    FROM savings_accounts
    WHERE id = ? AND archived_at_utc IS NULL
);

-- name: CreateEntrySavingsFunding :execresult
INSERT INTO entry_savings_funding (
    transaction_id,
    account_id,
    amount_minor,
    note
) VALUES (?, ?, ?, ?);

-- name: GetActiveEntrySavingsFunding :one
SELECT id, transaction_id, account_id, amount_minor, note, created_at_utc, updated_at_utc, deleted_at_utc
FROM entry_savings_funding
WHERE transaction_id = ?
  AND deleted_at_utc IS NULL;

-- name: ListActiveEntrySavingsFundings :many
SELECT id, transaction_id, account_id, amount_minor, note, created_at_utc, updated_at_utc, deleted_at_utc
FROM entry_savings_funding
WHERE deleted_at_utc IS NULL
ORDER BY transaction_id;

-- name: SoftDeleteEntrySavingsFunding :execresult
UPDATE entry_savings_funding
SET deleted_at_utc = sqlc.arg(deleted_at_utc),
    updated_at_utc = sqlc.arg(deleted_at_utc)
WHERE transaction_id = sqlc.arg(transaction_id)
  AND deleted_at_utc IS NULL;
