package cli

import (
	"database/sql"
	"regexp"
	"testing"

	"boring-budget/internal/cli/output"
)

// seedExtraCategoryScenario adds an extra payment category ("Contributions",
// counted from 2026-04) on top of seedBudgetScenario, with one entry before
// from_month, one payment and one refund after it.
func seedExtraCategoryScenario(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	seedBudgetScenario(t, db)
	extra := insertTestCategory(t, db, "Contributions")
	id := int64ToString(extra)
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "310.00", "--currency", "EUR", "--date", "2026-03-29", "--category-id", id))
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "310.00", "--currency", "EUR", "--date", "2026-04-29", "--category-id", id))
	mustOK(t, entryJSON(t, db, "add", "--type", "income", "--amount", "25.00", "--currency", "EUR", "--date", "2026-04-30", "--category-id", id))
	return extra
}

// TestTaxReserveOutputsUnchangedWithoutExtraCategories: a database without
// extra payment categories, and one whose list was set and then cleared,
// produce the exact pre-existing tax-reserve show and budget report goldens.
func TestTaxReserveOutputsUnchangedWithoutExtraCategories(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	seedBudgetScenario(t, db)

	check := func(stage string) {
		t.Helper()
		assertJSONContractGolden(t, "tax_reserve_show.golden.json", executeBudgetSurfaceRaw(t, db, NewTaxReserveCmd, output.FormatJSON, []string{"show", "--as-of", "2026-03-31"}))
		assertJSONContractGolden(t, "budget_report.golden.json", executeBudgetSurfaceRaw(t, db, NewBudgetCmd, output.FormatJSON, []string{"report", "--month", "2026-03"}))
		config := mustMap(t, mustOK(t, taxJSON(t, db, "config", "show"))["tax_reserve"])
		if _, ok := config["extra_payment_categories"]; ok {
			t.Fatalf("%s: config show must omit extra_payment_categories when there are none: %v", stage, config)
		}
	}
	check("never configured")

	other := insertTestCategory(t, db, "Other levy")
	mustOK(t, taxJSON(t, db, "config", "set", "--extra-payment-category", int64ToString(other)+"@2026-01"))
	mustOK(t, taxJSON(t, db, "config", "set", "--clear-extra-payment-categories"))
	check("set then cleared")
}

func TestTaxReserveExtraPaymentCategoryFromMonth(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	extra := seedExtraCategoryScenario(t, db)
	id := int64ToString(extra)

	// Before configuring the extra category, the March status is the golden one.
	marchArgs := []string{"show", "--as-of", "2026-03-31"}
	assertJSONContractGolden(t, "tax_reserve_show.golden.json", executeBudgetSurfaceRaw(t, db, NewTaxReserveCmd, output.FormatJSON, marchArgs))
	golden := mustMap(t, mustOK(t, taxJSON(t, db, marchArgs...))["status"])

	config := mustMap(t, mustOK(t, taxJSON(t, db, "config", "set", "--extra-payment-category", id+"@2026-04"))["tax_reserve"])
	extras := mustAnySlice(t, config["extra_payment_categories"])
	if len(extras) != 1 || mustMap(t, extras[0])["from_month"] != "2026-04" || mustMap(t, extras[0])["category_id"].(float64) != float64(extra) {
		t.Fatalf("unexpected extra categories %v", config["extra_payment_categories"])
	}

	// March: the March entry in the extra category is before from_month.
	march := mustMap(t, mustOK(t, taxJSON(t, db, marchArgs...))["status"])
	if march["payments_total_minor"] != golden["payments_total_minor"] || march["balance_minor"] != golden["balance_minor"] {
		t.Fatalf("March totals must not change: got %v / %v, golden %v / %v", march["payments_total_minor"], march["balance_minor"], golden["payments_total_minor"], golden["balance_minor"])
	}

	// April: payment 310.00 less refund 25.00 counts.
	raw := executeBudgetSurfaceRaw(t, db, NewTaxReserveCmd, output.FormatJSON, []string{"show", "--as-of", "2026-04-30"})
	assertJSONContractGolden(t, "tax_reserve_show_extra_categories.golden.json", raw)
	april := mustMap(t, mustOK(t, taxJSON(t, db, "show", "--as-of", "2026-04-30"))["status"])
	if delta := april["payments_total_minor"].(float64) - march["payments_total_minor"].(float64); delta != 31000-2500 {
		t.Fatalf("April payments should add 285.00 from the extra category, added %v", delta)
	}

	// Monthly report: before from_month the extra entry is an expense, after it a tax payment.
	marchReport := mustMap(t, mustOK(t, budgetJSON(t, db, "report", "--month", "2026-03"))["summary"])
	if marchReport["expenses_major"] != "910.00" {
		t.Fatalf("March expenses should include the 310.00 extra-category entry, got %v", marchReport["expenses_major"])
	}
	aprilData := mustOK(t, budgetJSON(t, db, "report", "--month", "2026-04"))
	aprilReport := mustMap(t, aprilData["summary"])
	if aprilReport["expenses_major"] != "0.00" || aprilReport["income_major"] != "0.00" {
		t.Fatalf("April extra-category entries are tax payments, not expenses/income: %v", aprilReport)
	}
	if aprilDetails := mustMap(t, aprilData["details"]); aprilDetails["tax_payments_major"] != "285.00" {
		t.Fatalf("April tax payments should be 285.00, got %v", aprilDetails["tax_payments_major"])
	}
	reserve := mustMap(t, aprilData["tax_reserve"])
	if _, ok := reserve["extra_payment_categories"]; ok {
		t.Fatalf("the report never echoes the categories (tax-reserve show does): %v", reserve)
	}
}

// TestBudgetReportUnchangedByExtraCategoryBeforeFromMonth: the report JSON of
// a month before from_month is byte-identical before and after an extra
// payment category is configured (the report never echoes the categories).
func TestBudgetReportUnchangedByExtraCategoryBeforeFromMonth(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	extra := seedExtraCategoryScenario(t, db)
	args := []string{"report", "--month", "2026-03"}
	before := stripTimestamp(executeBudgetSurfaceRaw(t, db, NewBudgetCmd, output.FormatJSON, args))
	mustOK(t, taxJSON(t, db, "config", "set", "--extra-payment-category", int64ToString(extra)+"@2026-04"))
	after := stripTimestamp(executeBudgetSurfaceRaw(t, db, NewBudgetCmd, output.FormatJSON, args))
	if before != after {
		t.Fatalf("March report changed after configuring an April extra category:\nbefore %s\nafter  %s", before, after)
	}
}

func stripTimestamp(raw string) string {
	return timestampRE.ReplaceAllString(raw, `"timestamp_utc": "<ts>"`)
}

var timestampRE = regexp.MustCompile(`"timestamp_utc":\s*"[^"]*"`)

func TestTaxReserveExtraPaymentCategoryValidation(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	seedBudgetScenario(t, db)
	main := mustMap(t, mustOK(t, taxJSON(t, db, "config", "show"))["tax_reserve"])
	mainID := int64ToString(int64(main["payment_category_id"].(float64)))
	extra := int64ToString(insertTestCategory(t, db, "Contributions"))

	mustErrorCode(t, taxJSON(t, db, "config", "set", "--extra-payment-category", mainID), "INVALID_ARGUMENT")
	mustErrorCode(t, taxJSON(t, db, "config", "set", "--extra-payment-category", extra, "--extra-payment-category", extra+"@2026-05"), "INVALID_ARGUMENT")
	mustErrorCode(t, taxJSON(t, db, "config", "set", "--extra-payment-category", extra+"@2026-13"), "INVALID_ARGUMENT")
	mustErrorCode(t, taxJSON(t, db, "config", "set", "--extra-payment-category", extra, "--clear-extra-payment-categories"), "INVALID_ARGUMENT")
	mustErrorCode(t, taxJSON(t, db, "config", "set", "--extra-payment-category", "999"), "NOT_FOUND")

	// Moving the main category onto an extra one is rejected too.
	mustOK(t, taxJSON(t, db, "config", "set", "--extra-payment-category", extra+"@2026-05"))
	mustErrorCode(t, taxJSON(t, db, "config", "set", "--category-id", extra), "INVALID_ARGUMENT")

	// Other config changes keep the list.
	config := mustMap(t, mustOK(t, taxJSON(t, db, "config", "set", "--due-dates", "01-30"))["tax_reserve"])
	if len(mustAnySlice(t, config["extra_payment_categories"])) != 1 {
		t.Fatalf("an unrelated config change must keep the extra categories: %v", config)
	}
}
