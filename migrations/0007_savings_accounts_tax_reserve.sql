-- +goose Up
-- +goose StatementBegin

-- Named savings accounts. Balance = opening + deposits - withdrawals dated after
-- the opening date. kind='unassigned' accounts hold movements whose real account
-- is unknown (legacy data or legacy commands without an account).
CREATE TABLE IF NOT EXISTS savings_accounts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    kind TEXT NOT NULL DEFAULT 'user' CHECK (kind IN ('user', 'unassigned')),
    currency_code TEXT NOT NULL CHECK (length(currency_code) = 3),
    bank_account_id INTEGER REFERENCES bank_accounts(id) ON DELETE SET NULL,
    opening_balance_minor INTEGER CHECK (opening_balance_minor IS NULL OR opening_balance_minor >= 0),
    opening_date TEXT,
    created_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    archived_at_utc TEXT,
    CHECK ((opening_balance_minor IS NULL) = (opening_date IS NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_savings_accounts_name_active
    ON savings_accounts (lower(name))
    WHERE archived_at_utc IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_savings_accounts_unassigned_currency
    ON savings_accounts (currency_code)
    WHERE kind = 'unassigned' AND archived_at_utc IS NULL;

CREATE INDEX IF NOT EXISTS idx_savings_accounts_bank_account
    ON savings_accounts (bank_account_id, currency_code, id)
    WHERE bank_account_id IS NOT NULL;

-- Movements on a savings account. deposit/withdrawal change the balance;
-- valuation is a manual market/statement value reported separately.
-- general_bank_account_id is the non-savings bank account on the other side
-- (source of a deposit, destination of a withdrawal).
CREATE TABLE IF NOT EXISTS savings_movements (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id INTEGER NOT NULL REFERENCES savings_accounts(id),
    movement_type TEXT NOT NULL CHECK (movement_type IN ('deposit', 'withdrawal', 'valuation')),
    deposit_origin TEXT CHECK (deposit_origin IS NULL OR deposit_origin IN ('transfer', 'external')),
    amount_minor INTEGER NOT NULL CHECK (amount_minor >= 0),
    currency_code TEXT NOT NULL CHECK (length(currency_code) = 3),
    movement_date_utc TEXT NOT NULL,
    note TEXT,
    source_ref TEXT,
    general_bank_account_id INTEGER REFERENCES bank_accounts(id) ON DELETE SET NULL,
    legacy_savings_event_id INTEGER UNIQUE,
    created_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    deleted_at_utc TEXT,
    CHECK (movement_type = 'valuation' OR amount_minor > 0),
    CHECK ((movement_type = 'deposit') = (deposit_origin IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS idx_savings_movements_account_date
    ON savings_movements (account_id, movement_date_utc, id)
    WHERE deleted_at_utc IS NULL;

CREATE INDEX IF NOT EXISTS idx_savings_movements_date
    ON savings_movements (movement_date_utc, id)
    WHERE deleted_at_utc IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_savings_movements_source_ref_active
    ON savings_movements (source_ref)
    WHERE source_ref IS NOT NULL AND deleted_at_utc IS NULL;

-- Legacy data migration: every savings_events row becomes a deposit movement.
-- Events with a destination bank account map to one savings account per
-- (bank account, currency); events without one map to the per-currency
-- 'Unassigned savings <CUR>' account. Operators reassign with
-- `savings movement update --id <id> --account <account>`.
INSERT INTO savings_accounts (name, kind, currency_code, bank_account_id, created_at_utc, updated_at_utc)
SELECT 'Unassigned savings ' || e.currency_code,
       'unassigned',
       e.currency_code,
       NULL,
       MIN(e.created_at_utc),
       MIN(e.created_at_utc)
FROM savings_events e
WHERE e.destination_bank_account_id IS NULL
GROUP BY e.currency_code
ORDER BY e.currency_code;

INSERT INTO savings_accounts (name, kind, currency_code, bank_account_id, created_at_utc, updated_at_utc)
SELECT b.alias || ' savings ' || e.currency_code || ' #' || b.id,
       'user',
       e.currency_code,
       b.id,
       MIN(e.created_at_utc),
       MIN(e.created_at_utc)
FROM savings_events e
INNER JOIN bank_accounts b ON b.id = e.destination_bank_account_id
GROUP BY b.id, e.currency_code
ORDER BY b.id, e.currency_code;

INSERT INTO savings_movements (
    account_id,
    movement_type,
    deposit_origin,
    amount_minor,
    currency_code,
    movement_date_utc,
    note,
    general_bank_account_id,
    legacy_savings_event_id,
    created_at_utc,
    updated_at_utc
)
SELECT a.id,
       'deposit',
       CASE e.event_type WHEN 'transfer_to_savings' THEN 'transfer' ELSE 'external' END,
       e.amount_minor,
       e.currency_code,
       e.event_date_utc,
       e.note,
       e.source_bank_account_id,
       e.id,
       e.created_at_utc,
       e.created_at_utc
FROM savings_events e
INNER JOIN savings_accounts a
    ON a.currency_code = e.currency_code
   AND (
        (e.destination_bank_account_id IS NULL AND a.kind = 'unassigned')
        OR (a.kind = 'user' AND a.bank_account_id = e.destination_bank_account_id)
   )
ORDER BY e.id;

-- Expense entries (partly) paid from a savings account. amount_minor NULL means
-- the full entry amount. The funding never changes the account balance; the
-- matching withdrawal movement does.
CREATE TABLE IF NOT EXISTS entry_savings_funding (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    transaction_id INTEGER NOT NULL REFERENCES transactions(id) ON DELETE CASCADE,
    account_id INTEGER NOT NULL REFERENCES savings_accounts(id),
    amount_minor INTEGER CHECK (amount_minor IS NULL OR amount_minor > 0),
    note TEXT,
    created_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    deleted_at_utc TEXT
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_entry_savings_funding_transaction_active
    ON entry_savings_funding (transaction_id)
    WHERE deleted_at_utc IS NULL;

-- Tax reserve configuration (single row).
CREATE TABLE IF NOT EXISTS tax_reserve_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    currency_code TEXT NOT NULL CHECK (length(currency_code) = 3),
    monthly_set_aside_minor INTEGER NOT NULL CHECK (monthly_set_aside_minor >= 0),
    start_month_key TEXT NOT NULL,
    opening_date TEXT,
    opening_balance_minor INTEGER,
    payment_category_id INTEGER REFERENCES categories(id) ON DELETE SET NULL,
    payment_label_id INTEGER REFERENCES labels(id) ON DELETE SET NULL,
    due_dates TEXT NOT NULL DEFAULT '',
    next_payment_estimate_minor INTEGER CHECK (next_payment_estimate_minor IS NULL OR next_payment_estimate_minor > 0),
    created_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    CHECK ((opening_balance_minor IS NULL) = (opening_date IS NULL))
);

-- Manual tax reserve payment records (corrections, year-end). Negative amounts
-- are refunds/credits and add back to the reserve.
CREATE TABLE IF NOT EXISTS tax_reserve_payments (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    amount_minor INTEGER NOT NULL CHECK (amount_minor <> 0),
    currency_code TEXT NOT NULL CHECK (length(currency_code) = 3),
    payment_date_utc TEXT NOT NULL,
    note TEXT,
    source_ref TEXT,
    created_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    deleted_at_utc TEXT
);

CREATE INDEX IF NOT EXISTS idx_tax_reserve_payments_date
    ON tax_reserve_payments (payment_date_utc, id)
    WHERE deleted_at_utc IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_tax_reserve_payments_source_ref_active
    ON tax_reserve_payments (source_ref)
    WHERE source_ref IS NOT NULL AND deleted_at_utc IS NULL;

-- Budget model settings (single row).
CREATE TABLE IF NOT EXISTS budget_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    own_transfer_label_id INTEGER REFERENCES labels(id) ON DELETE SET NULL,
    created_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at_utc TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

-- Audit triggers (created after the legacy copy so the migration itself does
-- not emit audit rows).
CREATE TRIGGER IF NOT EXISTS trg_audit_savings_accounts_insert
AFTER INSERT ON savings_accounts
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'create',
        'savings_account',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object(
            'name', NEW.name,
            'kind', NEW.kind,
            'currency_code', NEW.currency_code,
            'bank_account_id', NEW.bank_account_id,
            'opening_balance_minor', NEW.opening_balance_minor,
            'opening_date', NEW.opening_date
        ),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_savings_accounts_update
AFTER UPDATE ON savings_accounts
WHEN OLD.archived_at_utc IS NULL AND NEW.archived_at_utc IS NULL
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'update',
        'savings_account',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object(
            'old_name', OLD.name,
            'new_name', NEW.name,
            'old_bank_account_id', OLD.bank_account_id,
            'new_bank_account_id', NEW.bank_account_id,
            'old_opening_balance_minor', OLD.opening_balance_minor,
            'new_opening_balance_minor', NEW.opening_balance_minor,
            'old_opening_date', OLD.opening_date,
            'new_opening_date', NEW.opening_date
        ),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_savings_accounts_archive
AFTER UPDATE ON savings_accounts
WHEN OLD.archived_at_utc IS NULL AND NEW.archived_at_utc IS NOT NULL
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'archive',
        'savings_account',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object('name', NEW.name, 'archived_at_utc', NEW.archived_at_utc),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_savings_movements_insert
AFTER INSERT ON savings_movements
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'create',
        'savings_movement',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object(
            'account_id', NEW.account_id,
            'movement_type', NEW.movement_type,
            'deposit_origin', NEW.deposit_origin,
            'amount_minor', NEW.amount_minor,
            'currency_code', NEW.currency_code,
            'movement_date_utc', NEW.movement_date_utc,
            'source_ref', NEW.source_ref
        ),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_savings_movements_update
AFTER UPDATE ON savings_movements
WHEN OLD.deleted_at_utc IS NULL AND NEW.deleted_at_utc IS NULL
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'update',
        'savings_movement',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object(
            'old', json_object(
                'account_id', OLD.account_id,
                'movement_type', OLD.movement_type,
                'deposit_origin', OLD.deposit_origin,
                'amount_minor', OLD.amount_minor,
                'currency_code', OLD.currency_code,
                'movement_date_utc', OLD.movement_date_utc,
                'note', OLD.note,
                'source_ref', OLD.source_ref,
                'general_bank_account_id', OLD.general_bank_account_id
            ),
            'new', json_object(
                'account_id', NEW.account_id,
                'movement_type', NEW.movement_type,
                'deposit_origin', NEW.deposit_origin,
                'amount_minor', NEW.amount_minor,
                'currency_code', NEW.currency_code,
                'movement_date_utc', NEW.movement_date_utc,
                'note', NEW.note,
                'source_ref', NEW.source_ref,
                'general_bank_account_id', NEW.general_bank_account_id
            )
        ),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_savings_movements_soft_delete
AFTER UPDATE ON savings_movements
WHEN OLD.deleted_at_utc IS NULL AND NEW.deleted_at_utc IS NOT NULL
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'delete',
        'savings_movement',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object(
            'account_id', OLD.account_id,
            'movement_type', OLD.movement_type,
            'amount_minor', OLD.amount_minor,
            'currency_code', OLD.currency_code,
            'movement_date_utc', OLD.movement_date_utc,
            'deleted_at_utc', NEW.deleted_at_utc
        ),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_entry_savings_funding_insert
AFTER INSERT ON entry_savings_funding
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'create',
        'entry_savings_funding',
        CAST(NEW.transaction_id AS TEXT),
        'db_trigger',
        json_object('account_id', NEW.account_id, 'amount_minor', NEW.amount_minor, 'note', NEW.note),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_entry_savings_funding_soft_delete
AFTER UPDATE ON entry_savings_funding
WHEN OLD.deleted_at_utc IS NULL AND NEW.deleted_at_utc IS NOT NULL
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'delete',
        'entry_savings_funding',
        CAST(NEW.transaction_id AS TEXT),
        'db_trigger',
        json_object('account_id', OLD.account_id, 'amount_minor', OLD.amount_minor, 'deleted_at_utc', NEW.deleted_at_utc),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_tax_reserve_settings_insert
AFTER INSERT ON tax_reserve_settings
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'create',
        'tax_reserve_settings',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object(
            'currency_code', NEW.currency_code,
            'monthly_set_aside_minor', NEW.monthly_set_aside_minor,
            'start_month_key', NEW.start_month_key,
            'opening_date', NEW.opening_date,
            'opening_balance_minor', NEW.opening_balance_minor,
            'payment_category_id', NEW.payment_category_id,
            'payment_label_id', NEW.payment_label_id,
            'due_dates', NEW.due_dates,
            'next_payment_estimate_minor', NEW.next_payment_estimate_minor
        ),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_tax_reserve_settings_update
AFTER UPDATE ON tax_reserve_settings
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'update',
        'tax_reserve_settings',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object(
            'currency_code', NEW.currency_code,
            'monthly_set_aside_minor', NEW.monthly_set_aside_minor,
            'start_month_key', NEW.start_month_key,
            'opening_date', NEW.opening_date,
            'opening_balance_minor', NEW.opening_balance_minor,
            'payment_category_id', NEW.payment_category_id,
            'payment_label_id', NEW.payment_label_id,
            'due_dates', NEW.due_dates,
            'next_payment_estimate_minor', NEW.next_payment_estimate_minor
        ),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_tax_reserve_payments_insert
AFTER INSERT ON tax_reserve_payments
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'create',
        'tax_reserve_payment',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object(
            'amount_minor', NEW.amount_minor,
            'currency_code', NEW.currency_code,
            'payment_date_utc', NEW.payment_date_utc,
            'source_ref', NEW.source_ref
        ),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_tax_reserve_payments_soft_delete
AFTER UPDATE ON tax_reserve_payments
WHEN OLD.deleted_at_utc IS NULL AND NEW.deleted_at_utc IS NOT NULL
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'delete',
        'tax_reserve_payment',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object('amount_minor', OLD.amount_minor, 'deleted_at_utc', NEW.deleted_at_utc),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_budget_settings_upsert
AFTER INSERT ON budget_settings
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'create',
        'budget_settings',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object('own_transfer_label_id', NEW.own_transfer_label_id),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_budget_settings_update
AFTER UPDATE ON budget_settings
BEGIN
    INSERT INTO audit_events (action, entity_type, entity_id, source, payload_json, created_at_utc)
    VALUES (
        'update',
        'budget_settings',
        CAST(NEW.id AS TEXT),
        'db_trigger',
        json_object('own_transfer_label_id', NEW.own_transfer_label_id),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

-- Since Up, deposits live only in savings_movements (savings_events is no
-- longer written). Before dropping the new model, Down writes the current
-- deposits back into savings_events so the legacy model sees them:
--   * migrated rows (legacy_savings_event_id set) are replaced by their current
--     values; deleted movements, or movements changed to withdrawal/valuation,
--     are removed from savings_events;
--   * deposits recorded after Up are inserted (origin transfer ->
--     transfer_to_savings, external -> independent_add; the savings account's
--     bank account becomes destination_bank_account_id).
-- Withdrawals, valuations, account names/opening balances, movement
-- source_ref values, savings funding, tax reserve data and budget settings
-- have no legacy equivalent and are lost.
DELETE FROM savings_events
WHERE id IN (
    SELECT legacy_savings_event_id
    FROM savings_movements
    WHERE legacy_savings_event_id IS NOT NULL
);

INSERT INTO savings_events (
    id,
    event_type,
    amount_minor,
    currency_code,
    event_date_utc,
    note,
    source_bank_account_id,
    destination_bank_account_id,
    created_at_utc
)
SELECT m.legacy_savings_event_id,
       CASE m.deposit_origin WHEN 'external' THEN 'independent_add' ELSE 'transfer_to_savings' END,
       m.amount_minor,
       m.currency_code,
       m.movement_date_utc,
       m.note,
       m.general_bank_account_id,
       a.bank_account_id,
       m.created_at_utc
FROM savings_movements m
INNER JOIN savings_accounts a ON a.id = m.account_id
WHERE m.movement_type = 'deposit'
  AND m.deleted_at_utc IS NULL
ORDER BY m.id;

DROP TRIGGER IF EXISTS trg_audit_budget_settings_update;
DROP TRIGGER IF EXISTS trg_audit_budget_settings_upsert;
DROP TRIGGER IF EXISTS trg_audit_tax_reserve_payments_soft_delete;
DROP TRIGGER IF EXISTS trg_audit_tax_reserve_payments_insert;
DROP TRIGGER IF EXISTS trg_audit_tax_reserve_settings_update;
DROP TRIGGER IF EXISTS trg_audit_tax_reserve_settings_insert;
DROP TRIGGER IF EXISTS trg_audit_entry_savings_funding_soft_delete;
DROP TRIGGER IF EXISTS trg_audit_entry_savings_funding_insert;
DROP TRIGGER IF EXISTS trg_audit_savings_movements_soft_delete;
DROP TRIGGER IF EXISTS trg_audit_savings_movements_update;
DROP TRIGGER IF EXISTS trg_audit_savings_movements_insert;
DROP TRIGGER IF EXISTS trg_audit_savings_accounts_archive;
DROP TRIGGER IF EXISTS trg_audit_savings_accounts_update;
DROP TRIGGER IF EXISTS trg_audit_savings_accounts_insert;

DROP TABLE IF EXISTS budget_settings;
DROP INDEX IF EXISTS idx_tax_reserve_payments_source_ref_active;
DROP INDEX IF EXISTS idx_tax_reserve_payments_date;
DROP TABLE IF EXISTS tax_reserve_payments;
DROP TABLE IF EXISTS tax_reserve_settings;
DROP INDEX IF EXISTS idx_entry_savings_funding_transaction_active;
DROP TABLE IF EXISTS entry_savings_funding;
DROP INDEX IF EXISTS idx_savings_movements_source_ref_active;
DROP INDEX IF EXISTS idx_savings_movements_date;
DROP INDEX IF EXISTS idx_savings_movements_account_date;
DROP TABLE IF EXISTS savings_movements;
DROP INDEX IF EXISTS idx_savings_accounts_bank_account;
DROP INDEX IF EXISTS idx_savings_accounts_unassigned_currency;
DROP INDEX IF EXISTS idx_savings_accounts_name_active;
DROP TABLE IF EXISTS savings_accounts;

-- +goose StatementEnd
