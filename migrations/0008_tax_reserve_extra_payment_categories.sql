-- +goose Up
-- +goose StatementBegin

-- Extra tax reserve payment categories: a JSON array of
-- {"category_id": <id>, "from_month": "YYYY-MM" | null}. Entries in an extra
-- category count as reserve payments (income = refund) from from_month on
-- (null = whenever the reserve counts payments). '[]' = none, the reserve
-- behaves exactly as before.
ALTER TABLE tax_reserve_settings
    ADD COLUMN extra_payment_categories TEXT NOT NULL DEFAULT '[]'
    CHECK (json_valid(extra_payment_categories) AND json_type(extra_payment_categories) = 'array');

DROP TRIGGER IF EXISTS trg_audit_tax_reserve_settings_insert;
DROP TRIGGER IF EXISTS trg_audit_tax_reserve_settings_update;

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
            'next_payment_estimate_minor', NEW.next_payment_estimate_minor,
            'extra_payment_categories', json(NEW.extra_payment_categories)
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
            'next_payment_estimate_minor', NEW.next_payment_estimate_minor,
            'extra_payment_categories', json(NEW.extra_payment_categories)
        ),
        strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    );
END;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

-- The extra payment categories have no earlier equivalent and are lost.
DROP TRIGGER IF EXISTS trg_audit_tax_reserve_settings_insert;
DROP TRIGGER IF EXISTS trg_audit_tax_reserve_settings_update;

ALTER TABLE tax_reserve_settings DROP COLUMN extra_payment_categories;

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

-- +goose StatementEnd
