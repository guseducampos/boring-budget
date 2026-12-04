-- name: UpsertTaxReserveSettings :execresult
INSERT INTO tax_reserve_settings (
    id,
    currency_code,
    monthly_set_aside_minor,
    start_month_key,
    opening_date,
    opening_balance_minor,
    payment_category_id,
    payment_label_id,
    due_dates,
    next_payment_estimate_minor,
    extra_payment_categories,
    updated_at_utc
) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
    currency_code = excluded.currency_code,
    monthly_set_aside_minor = excluded.monthly_set_aside_minor,
    start_month_key = excluded.start_month_key,
    opening_date = excluded.opening_date,
    opening_balance_minor = excluded.opening_balance_minor,
    payment_category_id = excluded.payment_category_id,
    payment_label_id = excluded.payment_label_id,
    due_dates = excluded.due_dates,
    next_payment_estimate_minor = excluded.next_payment_estimate_minor,
    extra_payment_categories = excluded.extra_payment_categories,
    updated_at_utc = excluded.updated_at_utc;

-- name: GetTaxReserveSettings :one
SELECT id, currency_code, monthly_set_aside_minor, start_month_key, opening_date, opening_balance_minor, payment_category_id, payment_label_id, due_dates, next_payment_estimate_minor, extra_payment_categories, created_at_utc, updated_at_utc
FROM tax_reserve_settings
WHERE id = 1;

-- name: CreateTaxReservePayment :execresult
INSERT INTO tax_reserve_payments (
    amount_minor,
    currency_code,
    payment_date_utc,
    note,
    source_ref
) VALUES (?, ?, ?, ?, ?);

-- name: GetTaxReservePaymentByID :one
SELECT id, amount_minor, currency_code, payment_date_utc, note, source_ref, created_at_utc, updated_at_utc, deleted_at_utc
FROM tax_reserve_payments
WHERE id = ?;

-- name: ListTaxReservePayments :many
SELECT id, amount_minor, currency_code, payment_date_utc, note, source_ref, created_at_utc, updated_at_utc, deleted_at_utc
FROM tax_reserve_payments
WHERE (sqlc.arg(include_deleted) = 1 OR deleted_at_utc IS NULL)
  AND (sqlc.narg(date_from_utc) IS NULL OR payment_date_utc >= sqlc.narg(date_from_utc))
  AND (sqlc.narg(date_to_utc) IS NULL OR payment_date_utc <= sqlc.narg(date_to_utc))
ORDER BY payment_date_utc, id;

-- name: SoftDeleteTaxReservePayment :execresult
UPDATE tax_reserve_payments
SET deleted_at_utc = sqlc.arg(deleted_at_utc),
    updated_at_utc = sqlc.arg(deleted_at_utc)
WHERE id = sqlc.arg(id)
  AND deleted_at_utc IS NULL;

-- name: UpsertBudgetSettings :execresult
INSERT INTO budget_settings (
    id,
    own_transfer_label_id,
    updated_at_utc
) VALUES (1, ?, ?)
ON CONFLICT(id) DO UPDATE SET
    own_transfer_label_id = excluded.own_transfer_label_id,
    updated_at_utc = excluded.updated_at_utc;

-- name: GetBudgetSettings :one
SELECT id, own_transfer_label_id, created_at_utc, updated_at_utc
FROM budget_settings
WHERE id = 1;
