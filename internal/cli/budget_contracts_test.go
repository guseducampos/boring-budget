package cli

import (
	"testing"

	"boring-budget/internal/cli/output"
)

func TestJSONContractsGoldenBudgetModel(t *testing.T) {
	t.Parallel()

	t.Run("savings_account_list", func(t *testing.T) {
		db := newCLITestDB(t)
		t.Cleanup(func() { _ = db.Close() })
		seedBudgetScenario(t, db)
		raw := executeBudgetSurfaceRaw(t, db, NewSavingsCmd, output.FormatJSON, []string{"account", "list", "--as-of", "2026-03-31"})
		assertJSONContractGolden(t, "savings_account_list.golden.json", raw)
	})

	t.Run("savings_movement_add", func(t *testing.T) {
		db := newCLITestDB(t)
		t.Cleanup(func() { _ = db.Close() })
		mustOK(t, savingsJSON(t, db, "account", "add", "--name", "Savings A", "--currency", "EUR"))
		raw := executeBudgetSurfaceRaw(t, db, NewSavingsCmd, output.FormatJSON, []string{
			"movement", "add",
			"--account", "Savings A",
			"--type", "withdrawal",
			"--amount", "800.00",
			"--date", "2026-03-04",
			"--note", "appliance",
			"--source-ref", "bank:w1",
		})
		assertJSONContractGolden(t, "savings_movement_add.golden.json", raw)
	})

	t.Run("entry_savings_funding_set", func(t *testing.T) {
		db := newCLITestDB(t)
		t.Cleanup(func() { _ = db.Close() })
		mustOK(t, savingsJSON(t, db, "account", "add", "--name", "Savings A", "--currency", "EUR"))
		mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "1000.00", "--currency", "EUR", "--date", "2026-03-05"))
		raw := executeBudgetSurfaceRaw(t, db, NewEntryCmd, output.FormatJSON, []string{
			"savings-funding", "set", "--entry-id", "1", "--account", "Savings A", "--amount", "800.00", "--note", "paid from savings",
		})
		assertJSONContractGolden(t, "entry_savings_funding_set.golden.json", raw)
	})

	t.Run("tax_reserve_show", func(t *testing.T) {
		db := newCLITestDB(t)
		t.Cleanup(func() { _ = db.Close() })
		seedBudgetScenario(t, db)
		raw := executeBudgetSurfaceRaw(t, db, NewTaxReserveCmd, output.FormatJSON, []string{"show", "--as-of", "2026-03-31"})
		assertJSONContractGolden(t, "tax_reserve_show.golden.json", raw)
	})

	t.Run("budget_report", func(t *testing.T) {
		db := newCLITestDB(t)
		t.Cleanup(func() { _ = db.Close() })
		seedBudgetScenario(t, db)
		raw := executeBudgetSurfaceRaw(t, db, NewBudgetCmd, output.FormatJSON, []string{"report", "--month", "2026-03"})
		assertJSONContractGolden(t, "budget_report.golden.json", raw)
	})

	t.Run("budget_report_pre_opening", func(t *testing.T) {
		db := newCLITestDB(t)
		t.Cleanup(func() { _ = db.Close() })
		seedPreOpeningScenario(t, db)
		raw := executeBudgetSurfaceRaw(t, db, NewBudgetCmd, output.FormatJSON, []string{"report", "--month", "2026-02"})
		assertJSONContractGolden(t, "budget_report_pre_opening.golden.json", raw)
	})
}
