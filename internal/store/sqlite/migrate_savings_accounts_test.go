package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"boring-budget/internal/domain"
	"boring-budget/migrations"
	"github.com/pressly/goose/v3"
)

func gooseTo(t *testing.T, ctx context.Context, db *sql.DB, up bool, version int64) {
	t.Helper()
	gooseMu.Lock()
	defer gooseMu.Unlock()
	goose.SetLogger(goose.NopLogger())
	goose.SetBaseFS(migrations.FS)
	defer goose.SetBaseFS(nil)
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatalf("set dialect: %v", err)
	}
	var err error
	if up {
		err = goose.UpToContext(ctx, db, ".", version)
	} else {
		err = goose.DownToContext(ctx, db, ".", version)
	}
	if err != nil {
		t.Fatalf("goose to %d (up=%v): %v", version, up, err)
	}
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func TestMigration0007MapsLegacySavingsEventsLosslessly(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	gooseTo(t, ctx, db, true, 6)

	mustExec(t, db, `INSERT INTO bank_accounts (id, alias, last4) VALUES (1, 'Checking', '1111'), (2, 'Savings Bank', '2222')`)
	mustExec(t, db, `INSERT INTO savings_events (id, event_type, amount_minor, currency_code, event_date_utc, note, source_bank_account_id, destination_bank_account_id, created_at_utc) VALUES
		(1, 'transfer_to_savings', 10000, 'EUR', '2026-01-05T00:00:00Z', 'first', 1, 2, '2026-01-05T08:00:00.000Z'),
		(2, 'independent_add', 2500, 'EUR', '2026-01-06T00:00:00Z', NULL, NULL, NULL, '2026-01-06T08:00:00.000Z'),
		(3, 'transfer_to_savings', 700, 'USD', '2026-01-07T00:00:00Z', NULL, 1, NULL, '2026-01-07T08:00:00.000Z'),
		(4, 'transfer_to_savings', 3000, 'EUR', '2026-01-08T00:00:00Z', 'second', NULL, 2, '2026-01-08T08:00:00.000Z')`)

	gooseTo(t, ctx, db, true, 7)

	type accountRow struct {
		id       int64
		name     string
		kind     string
		currency string
		bankID   sql.NullInt64
	}
	rows, err := db.Query(`SELECT id, name, kind, currency_code, bank_account_id FROM savings_accounts ORDER BY id`)
	if err != nil {
		t.Fatalf("query accounts: %v", err)
	}
	accounts := map[string]accountRow{}
	for rows.Next() {
		var row accountRow
		if err := rows.Scan(&row.id, &row.name, &row.kind, &row.currency, &row.bankID); err != nil {
			t.Fatalf("scan account: %v", err)
		}
		accounts[row.name] = row
	}
	_ = rows.Close()

	if len(accounts) != 3 {
		t.Fatalf("expected 3 migrated accounts, got %+v", accounts)
	}
	unassignedEUR, ok := accounts["Unassigned savings EUR"]
	if !ok || unassignedEUR.kind != "unassigned" || unassignedEUR.bankID.Valid {
		t.Fatalf("missing unassigned EUR account: %+v", accounts)
	}
	if _, ok := accounts["Unassigned savings USD"]; !ok {
		t.Fatalf("missing unassigned USD account: %+v", accounts)
	}
	linked, ok := accounts["Savings Bank savings EUR #2"]
	if !ok || linked.kind != "user" || !linked.bankID.Valid || linked.bankID.Int64 != 2 {
		t.Fatalf("missing bank-linked account: %+v", accounts)
	}

	type movementRow struct {
		accountID int64
		mtype     string
		origin    string
		amount    int64
		currency  string
		date      string
		note      sql.NullString
		general   sql.NullInt64
		createdAt string
	}
	byLegacyID := map[int64]movementRow{}
	mrows, err := db.Query(`SELECT legacy_savings_event_id, account_id, movement_type, deposit_origin, amount_minor, currency_code, movement_date_utc, note, general_bank_account_id, created_at_utc FROM savings_movements ORDER BY id`)
	if err != nil {
		t.Fatalf("query movements: %v", err)
	}
	for mrows.Next() {
		var legacyID int64
		var row movementRow
		if err := mrows.Scan(&legacyID, &row.accountID, &row.mtype, &row.origin, &row.amount, &row.currency, &row.date, &row.note, &row.general, &row.createdAt); err != nil {
			t.Fatalf("scan movement: %v", err)
		}
		byLegacyID[legacyID] = row
	}
	_ = mrows.Close()

	if len(byLegacyID) != 4 {
		t.Fatalf("expected 4 migrated movements, got %d", len(byLegacyID))
	}
	first := byLegacyID[1]
	if first.accountID != linked.id || first.mtype != "deposit" || first.origin != "transfer" || first.amount != 10000 ||
		first.note.String != "first" || first.general.Int64 != 1 || first.createdAt != "2026-01-05T08:00:00.000Z" || first.date != "2026-01-05T00:00:00Z" {
		t.Fatalf("event 1 not migrated losslessly: %+v", first)
	}
	if second := byLegacyID[2]; second.accountID != unassignedEUR.id || second.origin != "external" || second.general.Valid {
		t.Fatalf("event 2 not mapped to unassigned/external: %+v", second)
	}
	if third := byLegacyID[3]; third.accountID != accounts["Unassigned savings USD"].id || third.currency != "USD" {
		t.Fatalf("event 3 not mapped to unassigned USD: %+v", third)
	}
	if fourth := byLegacyID[4]; fourth.accountID != linked.id || fourth.amount != 3000 {
		t.Fatalf("event 4 not mapped to linked account: %+v", fourth)
	}

	var auditCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE entity_type IN ('savings_account', 'savings_movement')`).Scan(&auditCount); err != nil {
		t.Fatalf("count audit: %v", err)
	}
	if auditCount != 0 {
		t.Fatalf("migration copy should not emit audit rows, got %d", auditCount)
	}

	// Reversibility: Down removes the new model and leaves legacy rows intact.
	gooseTo(t, ctx, db, false, 6)
	var legacyCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM savings_events`).Scan(&legacyCount); err != nil {
		t.Fatalf("count legacy events: %v", err)
	}
	if legacyCount != 4 {
		t.Fatalf("expected legacy events intact after down, got %d", legacyCount)
	}
	var tableCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('savings_accounts', 'savings_movements', 'entry_savings_funding', 'tax_reserve_settings', 'tax_reserve_payments', 'budget_settings')`).Scan(&tableCount); err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tableCount != 0 {
		t.Fatalf("expected new tables dropped after down, got %d", tableCount)
	}

	// Re-applying Up produces the same mapping again.
	gooseTo(t, ctx, db, true, 7)
	var movementCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM savings_movements`).Scan(&movementCount); err != nil {
		t.Fatalf("count movements: %v", err)
	}
	if movementCount != 4 {
		t.Fatalf("expected 4 movements after re-up, got %d", movementCount)
	}
}

// TestMigration0007DownKeepsDepositsWrittenAfterUp: after the upgrade the
// legacy commands write only savings_movements; rolling back must carry those
// deposits (and edits/deletes of migrated ones) back into savings_events.
func TestMigration0007DownKeepsDepositsWrittenAfterUp(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "down.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	gooseTo(t, ctx, db, true, 6)
	mustExec(t, db, `INSERT INTO bank_accounts (id, alias, last4) VALUES (1, 'Checking', '1111'), (2, 'Savings Bank', '2222')`)
	mustExec(t, db, `INSERT INTO savings_events (id, event_type, amount_minor, currency_code, event_date_utc, note, destination_bank_account_id) VALUES
		(1, 'transfer_to_savings', 10000, 'EUR', '2026-01-05T00:00:00Z', 'kept', 2),
		(2, 'independent_add', 2500, 'EUR', '2026-01-06T00:00:00Z', 'edited', NULL),
		(3, 'transfer_to_savings', 700, 'EUR', '2026-01-07T00:00:00Z', 'deleted', NULL)`)
	gooseTo(t, ctx, db, true, 7)

	repo := NewSavingsRepo(db)
	linked, err := repo.FindActiveAccountByBankAccount(ctx, 2, "EUR")
	if err != nil || linked == nil {
		t.Fatalf("migrated linked account missing: %v", err)
	}
	// Old-style transfer add after the upgrade (what `savings transfer add` does).
	src := int64(1)
	dst := int64(2)
	added, err := repo.AddEvent(ctx, domainSavingsEventAdd(linked.ID, &src, &dst))
	if err != nil {
		t.Fatalf("legacy add after upgrade: %v", err)
	}
	// Edit migrated event 2, delete migrated event 3, add a withdrawal and a valuation.
	movements, err := repo.ListMovements(ctx, domainFilterAll())
	if err != nil {
		t.Fatalf("list movements: %v", err)
	}
	for _, movement := range movements {
		if movement.LegacySavingsEventID == nil {
			continue
		}
		switch *movement.LegacySavingsEventID {
		case 2:
			movement.AmountMinor = 3000
			if _, err := repo.SaveMovement(ctx, movement); err != nil {
				t.Fatalf("edit movement: %v", err)
			}
		case 3:
			if _, err := repo.DeleteMovement(ctx, movement.ID); err != nil {
				t.Fatalf("delete movement: %v", err)
			}
		}
	}
	mustExec(t, db, `INSERT INTO savings_movements (account_id, movement_type, amount_minor, currency_code, movement_date_utc) VALUES (?, 'withdrawal', 100, 'EUR', '2026-03-01T00:00:00Z'), (?, 'valuation', 99999, 'EUR', '2026-03-02T00:00:00Z')`, linked.ID, linked.ID)

	gooseTo(t, ctx, db, false, 6)

	type legacyRow struct {
		id          int64
		eventType   string
		amount      int64
		note        string
		source      *int64
		destination *int64
	}
	rows, err := db.Query(`SELECT id, event_type, amount_minor, COALESCE(note, ''), source_bank_account_id, destination_bank_account_id FROM savings_events ORDER BY id`)
	if err != nil {
		t.Fatalf("query legacy: %v", err)
	}
	defer rows.Close()
	got := []legacyRow{}
	for rows.Next() {
		var row legacyRow
		if err := rows.Scan(&row.id, &row.eventType, &row.amount, &row.note, &row.source, &row.destination); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, row)
	}
	if len(got) != 3 {
		t.Fatalf("expected events 1, 2 (edited) and the new transfer; withdrawal/valuation/deleted dropped; got %+v", got)
	}
	if got[0].id != 1 || got[0].amount != 10000 || got[0].destination == nil || *got[0].destination != 2 {
		t.Fatalf("event 1 changed: %+v", got[0])
	}
	if got[1].id != 2 || got[1].amount != 3000 || got[1].eventType != "independent_add" {
		t.Fatalf("event 2 should carry the edit: %+v", got[1])
	}
	newRow := got[2]
	if newRow.eventType != "transfer_to_savings" || newRow.amount != added.AmountMinor || newRow.note != "after upgrade" ||
		newRow.source == nil || *newRow.source != 1 || newRow.destination == nil || *newRow.destination != 2 {
		t.Fatalf("post-upgrade transfer not written back: %+v", newRow)
	}
}

func domainSavingsEventAdd(accountID int64, source, destination *int64) domain.SavingsEventAddInput {
	return domain.SavingsEventAddInput{
		SavingsAccountID:         accountID,
		EventType:                domain.SavingsEventTypeTransferToSavings,
		AmountMinor:              4200,
		CurrencyCode:             "EUR",
		EventDateUTC:             "2026-02-10T00:00:00Z",
		SourceBankAccountID:      source,
		DestinationBankAccountID: destination,
		Note:                     "after upgrade",
	}
}

func domainFilterAll() domain.SavingsMovementListFilter {
	return domain.SavingsMovementListFilter{IncludeDeleted: true}
}

// TestMigration0008ExtraPaymentCategories: existing settings get an empty
// list, the column rejects non-arrays, and Down drops it keeping the row.
func TestMigration0008ExtraPaymentCategories(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m8.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	gooseTo(t, ctx, db, true, 7)
	mustExec(t, db, `INSERT INTO tax_reserve_settings (id, currency_code, monthly_set_aside_minor, start_month_key) VALUES (1, 'EUR', 50000, '2026-01')`)
	gooseTo(t, ctx, db, true, 8)

	settings, err := NewBudgetRepo(db).GetTaxReserveSettings(ctx)
	if err != nil {
		t.Fatalf("get settings: %v", err)
	}
	if settings.ExtraPaymentCategories != nil || settings.MonthlySetAsideMinor != 50000 {
		t.Fatalf("unexpected settings after 0008: %+v", settings)
	}
	if _, err := db.Exec(`UPDATE tax_reserve_settings SET extra_payment_categories = '{}' WHERE id = 1`); err == nil {
		t.Fatalf("non-array extra_payment_categories must be rejected")
	}
	mustExec(t, db, `UPDATE tax_reserve_settings SET extra_payment_categories = '[{"category_id":3,"from_month":"2027-01"}]' WHERE id = 1`)
	var payload string
	if err := db.QueryRow(`SELECT payload_json FROM audit_events WHERE entity_type = 'tax_reserve_settings' ORDER BY id DESC LIMIT 1`).Scan(&payload); err != nil {
		t.Fatalf("audit: %v", err)
	}
	if want := `"extra_payment_categories":[{"category_id":3,"from_month":"2027-01"}]`; !strings.Contains(payload, want) {
		t.Fatalf("audit payload should carry the list: %s", payload)
	}

	gooseTo(t, ctx, db, false, 7)
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tax_reserve_settings WHERE monthly_set_aside_minor = 50000`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("settings row should survive down: %d %v", count, err)
	}
	mustExec(t, db, `UPDATE tax_reserve_settings SET monthly_set_aside_minor = 40000 WHERE id = 1`)
	gooseTo(t, ctx, db, true, 8)
}
