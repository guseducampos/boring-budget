package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"boring-budget/internal/cli/output"
	"github.com/spf13/cobra"
)

func executeBudgetSurfaceRaw(t *testing.T, db *sql.DB, newCmd func(*RootOptions) *cobra.Command, format string, args []string) string {
	t.Helper()
	opts := &RootOptions{Output: format, db: db}
	cmd := newCmd(opts)
	buf := &bytes.Buffer{}
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs(args)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("execute %v: %v", args, err)
	}
	return strings.TrimSpace(buf.String())
}

func executeBudgetSurfaceJSON(t *testing.T, db *sql.DB, newCmd func(*RootOptions) *cobra.Command, args []string) map[string]any {
	t.Helper()
	raw := executeBudgetSurfaceRaw(t, db, newCmd, output.FormatJSON, args)
	payload := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("unmarshal %v: %v raw=%s", args, err, raw)
	}
	return payload
}

func mustOK(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	if ok, _ := payload["ok"].(bool); !ok {
		t.Fatalf("expected ok=true payload=%v", payload)
	}
	return mustMap(t, payload["data"])
}

func mustErrorCode(t *testing.T, payload map[string]any, code string) {
	t.Helper()
	if ok, _ := payload["ok"].(bool); ok {
		t.Fatalf("expected ok=false payload=%v", payload)
	}
	errPayload := mustMap(t, payload["error"])
	if errPayload["code"] != code {
		t.Fatalf("expected error code %s, got %v (%v)", code, errPayload["code"], errPayload)
	}
}

func savingsJSON(t *testing.T, db *sql.DB, args ...string) map[string]any {
	return executeBudgetSurfaceJSON(t, db, NewSavingsCmd, args)
}

func entryJSON(t *testing.T, db *sql.DB, args ...string) map[string]any {
	return executeBudgetSurfaceJSON(t, db, NewEntryCmd, args)
}

func taxJSON(t *testing.T, db *sql.DB, args ...string) map[string]any {
	return executeBudgetSurfaceJSON(t, db, NewTaxReserveCmd, args)
}

func budgetJSON(t *testing.T, db *sql.DB, args ...string) map[string]any {
	return executeBudgetSurfaceJSON(t, db, NewBudgetCmd, args)
}

func accountBalanceByName(t *testing.T, data map[string]any, name string) map[string]any {
	t.Helper()
	for _, raw := range mustAnySlice(t, data["accounts"]) {
		account := mustMap(t, raw)
		if account["name"] == name {
			return mustMap(t, account["balance"])
		}
	}
	t.Fatalf("account %q not found in %v", name, data)
	return nil
}

func TestSavingsAccountAndMovementCommands(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })

	mustOK(t, savingsJSON(t, db, "account", "add", "--name", "Savings A", "--currency", "EUR", "--opening-balance", "1000.00", "--opening-date", "2026-01-31"))
	mustOK(t, savingsJSON(t, db, "account", "add", "--name", "Broker B", "--currency", "EUR"))
	mustErrorCode(t, savingsJSON(t, db, "account", "add", "--name", "savings a", "--currency", "EUR"), "CONFLICT")
	mustErrorCode(t, savingsJSON(t, db, "account", "add", "--name", "Half", "--currency", "EUR", "--opening-balance", "10.00"), "INVALID_ARGUMENT")

	mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "Savings A", "--type", "deposit", "--amount", "50.00", "--date", "2026-01-31"))
	mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "Savings A", "--type", "deposit", "--amount", "200.00", "--date", "2026-02-01", "--source-ref", "bank:d1"))
	withdrawal := mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "1", "--type", "withdrawal", "--amount", "350.00", "--date", "2026-02-10"))
	mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "Savings A", "--type", "valuation", "--amount", "955.10", "--date", "2026-02-20"))
	mustErrorCode(t, savingsJSON(t, db, "movement", "add", "--account", "Savings A", "--type", "deposit", "--amount", "1.00", "--date", "2026-02-11", "--source-ref", "bank:d1"), "CONFLICT")
	mustErrorCode(t, savingsJSON(t, db, "movement", "add", "--account", "Savings A", "--type", "deposit", "--amount", "1.00", "--currency", "USD", "--date", "2026-02-11"), "INVALID_ARGUMENT")
	mustErrorCode(t, savingsJSON(t, db, "movement", "add", "--account", "Savings A", "--type", "withdrawal", "--origin", "external", "--amount", "1.00", "--date", "2026-02-11"), "INVALID_ARGUMENT")

	list := mustOK(t, savingsJSON(t, db, "account", "list", "--as-of", "2026-02-28"))
	balance := accountBalanceByName(t, list, "Savings A")
	// 1000 opening + 200 - 350; the deposit on the opening date is inside the opening.
	if balance["balance_minor"].(float64) != 85000 || balance["movements_before_opening"].(float64) != 1 {
		t.Fatalf("unexpected balance %v", balance)
	}
	valuation := mustMap(t, balance["last_valuation"])
	if valuation["amount_minor"].(float64) != 95510 {
		t.Fatalf("valuation must be reported separately, got %v", valuation)
	}

	movementID := int64ToString(int64(mustMap(t, withdrawal["movement"])["id"].(float64)))
	updated := mustOK(t, savingsJSON(t, db, "movement", "update", "--id", movementID, "--amount", "250.00", "--note", "corrected"))
	if mustMap(t, updated["movement"])["amount_minor"].(float64) != 25000 {
		t.Fatalf("unexpected updated movement %v", updated)
	}
	mustOK(t, savingsJSON(t, db, "movement", "update", "--id", movementID, "--account", "Broker B"))
	mustOK(t, savingsJSON(t, db, "movement", "delete", "--id", movementID))
	mustErrorCode(t, savingsJSON(t, db, "movement", "delete", "--id", movementID), "NOT_FOUND")

	active := mustOK(t, savingsJSON(t, db, "movement", "list", "--account", "Savings A"))
	if len(mustAnySlice(t, active["movements"])) != 3 {
		t.Fatalf("expected 3 active movements on Savings A, got %v", active)
	}
	all := mustOK(t, savingsJSON(t, db, "movement", "list", "--include-deleted"))
	if len(mustAnySlice(t, all["movements"])) != 4 {
		t.Fatalf("expected 4 movements including deleted, got %v", all)
	}

	mustOK(t, savingsJSON(t, db, "account", "rename", "--account", "Broker B", "--name", "Broker C"))
	mustOK(t, savingsJSON(t, db, "account", "update", "--account", "Broker C", "--opening-balance", "10.00", "--opening-date", "2026-02-01"))
	mustOK(t, savingsJSON(t, db, "account", "archive", "--account", "Broker C"))
	mustErrorCode(t, savingsJSON(t, db, "movement", "add", "--account", "2", "--type", "deposit", "--amount", "1.00", "--date", "2026-03-01"), "SAVINGS_ACCOUNT_ARCHIVED")
	mustErrorCode(t, savingsJSON(t, db, "movement", "add", "--account", "Broker C", "--type", "deposit", "--amount", "1.00", "--date", "2026-03-01"), "NOT_FOUND")

	activeAccounts := mustOK(t, savingsJSON(t, db, "account", "list"))
	if len(mustAnySlice(t, activeAccounts["accounts"])) != 1 {
		t.Fatalf("archived account should be hidden by default, got %v", activeAccounts)
	}
}

func TestEntrySavingsFundingCommands(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })

	mustOK(t, savingsJSON(t, db, "account", "add", "--name", "Savings A", "--currency", "EUR"))
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "100.00", "--currency", "EUR", "--date", "2026-02-05"))
	mustOK(t, entryJSON(t, db, "add", "--type", "income", "--amount", "100.00", "--currency", "EUR", "--date", "2026-02-05"))
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "100.00", "--currency", "USD", "--date", "2026-02-05"))

	mustErrorCode(t, entryJSON(t, db, "savings-funding", "set", "--entry-id", "2", "--account", "Savings A"), "INVALID_ARGUMENT")
	mustErrorCode(t, entryJSON(t, db, "savings-funding", "set", "--entry-id", "1", "--account", "Savings A", "--amount", "100.01"), "INVALID_ARGUMENT")
	mustErrorCode(t, entryJSON(t, db, "savings-funding", "set", "--entry-id", "3", "--account", "Savings A"), "INVALID_ARGUMENT")
	mustErrorCode(t, entryJSON(t, db, "savings-funding", "set", "--entry-id", "99", "--account", "Savings A"), "NOT_FOUND")

	set := mustOK(t, entryJSON(t, db, "savings-funding", "set", "--entry-id", "1", "--account", "Savings A", "--amount", "60.00"))
	if mustMap(t, set["funding"])["amount_minor"].(float64) != 6000 {
		t.Fatalf("unexpected funding %v", set)
	}

	list := mustOK(t, entryJSON(t, db, "list"))
	var funded map[string]any
	for _, raw := range mustAnySlice(t, list["entries"]) {
		entry := mustMap(t, raw)
		if entry["id"].(float64) == 1 {
			funded = mustMap(t, entry["funded_by_savings"])
		} else if _, ok := entry["funded_by_savings"]; ok {
			t.Fatalf("only entry 1 should carry funded_by_savings: %v", entry)
		}
	}
	if funded == nil || funded["account_id"].(float64) != 1 {
		t.Fatalf("entry list should expose funded_by_savings, got %v", list)
	}

	mustOK(t, entryJSON(t, db, "savings-funding", "clear", "--entry-id", "1"))
	mustErrorCode(t, entryJSON(t, db, "savings-funding", "clear", "--entry-id", "1"), "NOT_FOUND")
}

func TestLegacySavingsCommandsUseSavingsAccounts(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })

	mustOK(t, entryJSON(t, db, "add", "--type", "income", "--amount", "1000.00", "--currency", "EUR", "--date", "2026-01-01"))
	mustOK(t, savingsJSON(t, db, "account", "add", "--name", "Savings A", "--currency", "EUR"))

	explicit := mustOK(t, savingsJSON(t, db, "transfer", "add", "--amount", "400.00", "--currency", "EUR", "--date", "2026-01-02", "--savings-account", "Savings A"))
	if mustMap(t, explicit["event"])["savings_account_id"].(float64) != 1 {
		t.Fatalf("explicit savings account not used: %v", explicit)
	}
	implicit := mustOK(t, savingsJSON(t, db, "entry", "add", "--amount", "20.00", "--currency", "EUR", "--date", "2026-01-03"))
	if mustMap(t, implicit["event"])["event_type"] != "independent_add" {
		t.Fatalf("legacy event type must be preserved: %v", implicit)
	}

	accounts := mustOK(t, savingsJSON(t, db, "account", "list"))
	if accountBalanceByName(t, accounts, "Unassigned savings EUR")["balance_minor"].(float64) != 2000 {
		t.Fatalf("implicit legacy add should land on the unassigned account: %v", accounts)
	}

	mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "Savings A", "--type", "withdrawal", "--amount", "100.00", "--date", "2026-01-04"))
	show := mustOK(t, savingsJSON(t, db, "show", "--scope", "lifetime"))
	row := savingsBalanceForCurrency(t, mustAnySlice(t, mustMap(t, show["lifetime"])["by_currency"]), "EUR")
	// general: 1000 - 400 + 100 = 700; savings: 400 + 20 - 100 = 320
	if row.general != 70000 || row.savings != 32000 {
		t.Fatalf("withdrawal should move money back to general, got %+v", row)
	}
}

// seedBudgetScenario builds a synthetic month exercising the double-counting
// cases: a withdrawal plus a savings-funded expense, a tax payment drawn from
// the reserve, a tax refund, an own transfer and an opening cut-off.
func seedBudgetScenario(t *testing.T, db *sql.DB) {
	t.Helper()
	taxCategory := insertTestCategory(t, db, "Taxes")
	ownLabel := insertTestLabel(t, db, "own-transfer")

	mustOK(t, savingsJSON(t, db, "account", "add", "--name", "Savings A", "--currency", "EUR", "--opening-balance", "2500.00", "--opening-date", "2026-02-28"))
	mustOK(t, savingsJSON(t, db, "account", "add", "--name", "Broker B", "--currency", "EUR"))

	mustOK(t, taxJSON(t, db, "config", "set",
		"--currency", "EUR",
		"--monthly-set-aside", "500.00",
		"--start-month", "2026-01",
		"--opening-balance", "900.00",
		"--opening-date", "2026-02-28",
		"--category-id", int64ToString(taxCategory),
		"--due-dates", "01-20,04-20,07-20,10-20",
	))
	mustOK(t, budgetJSON(t, db, "config", "set", "--own-transfer-label-id", int64ToString(ownLabel)))

	// February: before both openings.
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "700.00", "--currency", "EUR", "--date", "2026-02-15", "--category-id", int64ToString(taxCategory)))
	mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "Savings A", "--type", "deposit", "--amount", "100.00", "--date", "2026-02-20"))

	// March.
	mustOK(t, entryJSON(t, db, "add", "--type", "income", "--amount", "3000.00", "--currency", "EUR", "--date", "2026-03-01"))
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "400.00", "--currency", "EUR", "--date", "2026-03-03"))
	funded := mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "1000.00", "--currency", "EUR", "--date", "2026-03-05"))
	fundedID := int64ToString(int64(mustMap(t, funded["entry"])["id"].(float64)))
	mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "Savings A", "--type", "withdrawal", "--amount", "800.00", "--date", "2026-03-04", "--source-ref", "bank:w1"))
	mustOK(t, entryJSON(t, db, "savings-funding", "set", "--entry-id", fundedID, "--account", "Savings A", "--amount", "800.00"))
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "1100.00", "--currency", "EUR", "--date", "2026-03-20", "--category-id", int64ToString(taxCategory)))
	mustOK(t, entryJSON(t, db, "add", "--type", "income", "--amount", "50.00", "--currency", "EUR", "--date", "2026-03-25", "--category-id", int64ToString(taxCategory)))
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "250.00", "--currency", "EUR", "--date", "2026-03-10", "--label-id", int64ToString(ownLabel)))
	mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "Broker B", "--type", "deposit", "--amount", "350.00", "--date", "2026-03-15"))
	mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "Broker B", "--type", "deposit", "--origin", "external", "--amount", "7.50", "--date", "2026-03-31"))
	mustOK(t, savingsJSON(t, db, "movement", "add", "--account", "Broker B", "--type", "valuation", "--amount", "360.00", "--date", "2026-03-31"))
	mustOK(t, taxJSON(t, db, "payment", "add", "--amount", "20.00", "--refund", "--date", "2026-03-28", "--note", "year-end correction"))
}

func TestBudgetReportCountsEachAmountOnce(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	seedBudgetScenario(t, db)

	payload := budgetJSON(t, db, "report", "--month", "2026-03")
	data := mustOK(t, payload)
	summary := mustMap(t, data["summary"])
	expect := map[string]string{
		"income_major":        "3000.00",
		"expenses_major":      "600.00",
		"tax_set_aside_major": "500.00",
		"to_savings_major":    "350.00",
		"free_major":          "1550.00",
	}
	for key, value := range expect {
		if summary[key] != value {
			t.Fatalf("summary %s expected %s, got %v (%v)", key, value, summary[key], summary)
		}
	}
	details := mustMap(t, data["details"])
	if details["total_spend_major"] != "1400.00" || details["savings_funded_expenses_major"] != "800.00" ||
		details["savings_withdrawals_major"] != "800.00" || details["tax_payments_major"] != "1030.00" ||
		details["savings_external_deposits_major"] != "7.50" {
		t.Fatalf("unexpected details %v", details)
	}
	reserve := mustMap(t, data["tax_reserve"])
	// 900 opening (Feb payment inside it) + 500 (March) - 1100 + 50 + 20 refunds.
	if reserve["balance_major"] != "370.00" || reserve["shortfall"] != true || reserve["next_due_date"] != "2026-04-20" {
		t.Fatalf("unexpected reserve %v", reserve)
	}
	warnings := mustAnySlice(t, payload["warnings"])
	if len(warnings) != 1 || mustMap(t, warnings[0])["code"] != "TAX_RESERVE_SHORTFALL" {
		t.Fatalf("expected shortfall warning, got %v", warnings)
	}
	accounts := mustAnySlice(t, data["savings_accounts"])
	savingsA := mustMap(t, accounts[0])
	// 2500 opening; the February deposit is before the cut-off; March withdrawal 800.
	if savingsA["balance_major"] != "1700.00" {
		t.Fatalf("unexpected Savings A balance %v", savingsA)
	}
	brokerB := mustMap(t, accounts[1])
	if brokerB["balance_major"] != "357.50" || mustMap(t, brokerB["last_valuation"])["amount_major"] != "360.00" {
		t.Fatalf("unexpected Broker B line %v", brokerB)
	}
	if strings.Contains(executeBudgetSurfaceRaw(t, db, NewBudgetCmd, output.FormatJSON, []string{"report", "--month", "2026-03"}), "_minor") {
		t.Fatalf("budget report must not expose *_minor fields")
	}

	text := executeBudgetSurfaceRaw(t, db, NewBudgetCmd, output.FormatHuman, []string{"report", "--month", "2026-03"})
	for _, needle := range []string{"Budget 2026-03 (EUR)", "Free", "1550.00", "SHORTFALL", "Savings A", "warning[TAX_RESERVE_SHORTFALL]"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("text report missing %q:\n%s", needle, text)
		}
	}

	mustErrorCode(t, budgetJSON(t, db, "report"), "INVALID_ARGUMENT")
	mustErrorCode(t, budgetJSON(t, db, "report", "--month", "2026-13"), "INVALID_ARGUMENT")
}

func TestTaxReserveCommands(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })

	mustErrorCode(t, taxJSON(t, db, "show"), "TAX_RESERVE_NOT_CONFIGURED")
	mustErrorCode(t, taxJSON(t, db, "config", "set", "--currency", "EUR", "--monthly-set-aside", "500.00"), "INVALID_ARGUMENT")
	mustErrorCode(t, taxJSON(t, db, "config", "set", "--currency", "EUR", "--monthly-set-aside", "500.00", "--start-month", "2026-01", "--due-dates", "02-30"), "INVALID_ARGUMENT")
	mustOK(t, taxJSON(t, db, "config", "set", "--currency", "EUR", "--monthly-set-aside", "500.00", "--start-month", "2026-01"))
	mustOK(t, taxJSON(t, db, "config", "set", "--due-dates", "01-20,04-20,07-20,10-20", "--next-payment-estimate", "1000.00"))

	mustOK(t, taxJSON(t, db, "payment", "add", "--amount", "800.00", "--date", "2026-01-20", "--source-ref", "bank:t1"))
	mustErrorCode(t, taxJSON(t, db, "payment", "add", "--amount", "1.00", "--date", "2026-01-21", "--source-ref", "bank:t1"), "CONFLICT")
	mustErrorCode(t, taxJSON(t, db, "payment", "add", "--amount", "1.00", "--currency", "USD", "--date", "2026-01-21"), "INVALID_ARGUMENT")
	refund := mustOK(t, taxJSON(t, db, "payment", "add", "--amount", "100.00", "--refund", "--date", "2026-02-10"))
	if mustMap(t, refund["payment"])["amount_minor"].(float64) != -10000 {
		t.Fatalf("refund should be stored negative: %v", refund)
	}

	show := taxJSON(t, db, "show", "--as-of", "2026-03-31")
	status := mustMap(t, mustOK(t, show)["status"])
	// 3 x 500 - 800 + 100 = 800 < estimate 1000 => shortfall 200.
	if status["balance_minor"].(float64) != 80000 || status["shortfall_minor"].(float64) != 20000 || status["projection_source"] != "estimate" {
		t.Fatalf("unexpected status %v", status)
	}
	if len(mustAnySlice(t, show["warnings"])) != 1 {
		t.Fatalf("expected shortfall warning: %v", show)
	}

	mustErrorCode(t, taxJSON(t, db, "config", "set", "--currency", "USD"), "INVALID_ARGUMENT")
	mustErrorCode(t, taxJSON(t, db, "config", "set", "--currency", "USD", "--monthly-set-aside", "500.00"), "INVALID_ARGUMENT")
	changed := taxJSON(t, db, "config", "set", "--currency", "USD", "--monthly-set-aside", "500.00", "--next-payment-estimate", "1000.00")
	mustOK(t, changed)
	changeWarnings := mustAnySlice(t, changed["warnings"])
	if len(changeWarnings) != 1 || mustMap(t, changeWarnings[0])["code"] != "TAX_RESERVE_CURRENCY_CHANGED" {
		t.Fatalf("expected currency change warning: %v", changed)
	}
	mustOK(t, taxJSON(t, db, "config", "set", "--currency", "EUR", "--monthly-set-aside", "500.00", "--next-payment-estimate", "1000.00"))

	mustOK(t, taxJSON(t, db, "config", "set", "--clear-estimate"))
	status = mustMap(t, mustOK(t, taxJSON(t, db, "show", "--as-of", "2026-03-31"))["status"])
	if status["projection_source"] != "last_payment" || status["shortfall"] != false {
		t.Fatalf("expected last payment projection without shortfall: %v", status)
	}

	list := mustOK(t, taxJSON(t, db, "payment", "list"))
	if len(mustAnySlice(t, list["payments"])) != 2 {
		t.Fatalf("expected 2 payments: %v", list)
	}
	mustOK(t, taxJSON(t, db, "payment", "delete", "--id", "1"))
	status = mustMap(t, mustOK(t, taxJSON(t, db, "show", "--as-of", "2026-03-31"))["status"])
	if status["balance_minor"].(float64) != 160000 {
		t.Fatalf("deleted payment should no longer count: %v", status)
	}
}

// seedPreOpeningScenario: synthetic reserve opening on 2026-03-15 with a
// tax payment in February, before the reserve existed.
func seedPreOpeningScenario(t *testing.T, db *sql.DB) {
	t.Helper()
	taxCategory := insertTestCategory(t, db, "Taxes")
	mustOK(t, taxJSON(t, db, "config", "set",
		"--currency", "EUR",
		"--monthly-set-aside", "500.00",
		"--start-month", "2026-01",
		"--opening-balance", "300.00",
		"--opening-date", "2026-03-15",
		"--category-id", int64ToString(taxCategory),
		"--due-dates", "01-20,04-20,07-20,10-20",
	))
	mustOK(t, entryJSON(t, db, "add", "--type", "income", "--amount", "2000.00", "--currency", "EUR", "--date", "2026-02-01"))
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "1200.00", "--currency", "EUR", "--date", "2026-02-10", "--category-id", int64ToString(taxCategory)))
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "1000.00", "--currency", "EUR", "--date", "2026-04-20", "--category-id", int64ToString(taxCategory)))
}

func TestBudgetReportBeforeTaxReserveOpening(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	seedPreOpeningScenario(t, db)

	payload := budgetJSON(t, db, "report", "--month", "2026-02")
	data := mustOK(t, payload)
	if warnings := mustAnySlice(t, payload["warnings"]); len(warnings) != 0 {
		t.Fatalf("pre-opening month must not warn, got %v", warnings)
	}
	reserve := mustMap(t, data["tax_reserve"])
	if reserve["tracked"] != false || reserve["status"] != "not_tracked" || reserve["tracked_from"] != "2026-03-15" {
		t.Fatalf("expected not_tracked reserve, got %v", reserve)
	}
	if value, ok := reserve["balance_major"]; !ok || value != nil {
		t.Fatalf("balance_major must be present and null, got %v", reserve)
	}
	if reserve["shortfall"] != false {
		t.Fatalf("no shortfall before the opening, got %v", reserve)
	}
	// The payment still shows in the month, as before.
	if details := mustMap(t, data["details"]); details["tax_payments_major"] != "1200.00" {
		t.Fatalf("tax payment should still be reported, got %v", details)
	}

	text := executeBudgetSurfaceRaw(t, db, NewBudgetCmd, output.FormatHuman, []string{"report", "--month", "2026-02"})
	if !strings.Contains(text, "not tracked (reserve opens 2026-03-15)") || strings.Contains(text, "SHORTFALL") || strings.Contains(text, "warning[") {
		t.Fatalf("unexpected text output:\n%s", text)
	}

	// Opening month: tracked from the opening balance; the earlier payment
	// still drives the projection, so a real shortfall warns.
	payload = budgetJSON(t, db, "report", "--month", "2026-03")
	reserve = mustMap(t, mustOK(t, payload)["tax_reserve"])
	if reserve["tracked"] != true || reserve["status"] != "tracked" || reserve["balance_major"] != "300.00" || reserve["shortfall_major"] != "900.00" {
		t.Fatalf("unexpected opening-month reserve %v", reserve)
	}
	if warnings := mustAnySlice(t, payload["warnings"]); len(warnings) != 1 {
		t.Fatalf("expected the shortfall warning in the opening month, got %v", warnings)
	}

	// tax-reserve show: the day before the opening is not tracked, the opening day is.
	show := mustOK(t, taxJSON(t, db, "show", "--as-of", "2026-03-14"))
	status := mustMap(t, show["status"])
	if status["tracked"] != false || status["balance_minor"] != nil || status["shortfall"] != false {
		t.Fatalf("expected not_tracked status, got %v", status)
	}
	show = mustOK(t, taxJSON(t, db, "show", "--as-of", "2026-03-15"))
	status = mustMap(t, show["status"])
	if status["tracked"] != true || status["balance_minor"] != float64(30000) {
		t.Fatalf("expected tracked status on the opening day, got %v", status)
	}
}

func TestBudgetReportBeforeStartMonthWithoutOpening(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	taxCategory := insertTestCategory(t, db, "Taxes")
	mustOK(t, taxJSON(t, db, "config", "set", "--currency", "EUR", "--monthly-set-aside", "500.00", "--start-month", "2026-03", "--category-id", int64ToString(taxCategory)))
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "800.00", "--currency", "EUR", "--date", "2026-02-10", "--category-id", int64ToString(taxCategory)))

	payload := budgetJSON(t, db, "report", "--month", "2026-02")
	reserve := mustMap(t, mustOK(t, payload)["tax_reserve"])
	if reserve["status"] != "not_tracked" || reserve["tracked_from"] != "2026-03-01" || reserve["balance_major"] != nil {
		t.Fatalf("expected not_tracked before start_month, got %v", reserve)
	}
	if warnings := mustAnySlice(t, payload["warnings"]); len(warnings) != 0 {
		t.Fatalf("no warning before start_month, got %v", warnings)
	}

	payload = budgetJSON(t, db, "report", "--month", "2026-03")
	reserve = mustMap(t, mustOK(t, payload)["tax_reserve"])
	if reserve["status"] != "tracked" || reserve["balance_major"] != "500.00" || reserve["shortfall_major"] != "300.00" {
		t.Fatalf("unexpected start-month reserve %v", reserve)
	}
}
