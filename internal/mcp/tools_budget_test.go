package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSavingsAccountAndMovementTools(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	s.mustCall("savings_account_add", map[string]any{"name": "Savings A", "currency": "EUR", "opening_balance": "1000.00", "opening_date": "2026-01-31"})
	s.mustCall("savings_account_add", map[string]any{"name": "Broker B", "currency": "EUR"})
	s.mustFail("savings_account_add", map[string]any{"name": "savings a", "currency": "EUR"}, "CONFLICT")
	s.mustFail("savings_account_add", map[string]any{"name": "Half", "currency": "EUR", "opening_balance": "10.00"}, "INVALID_ARGUMENT")
	s.mustFail("savings_account_add", map[string]any{"name": strings.Repeat("x", nameMaxLength+1), "currency": "EUR"}, "INVALID_ARGUMENT")

	s.mustCall("savings_movement_add", map[string]any{"account": "Savings A", "type": "deposit", "amount": "200.00", "date": "2026-02-01", "source_ref": "bank:d1"})
	withdrawal := mustObject(t, s.mustCall("savings_movement_add", map[string]any{"account": "1", "type": "withdrawal", "amount": "350.00", "date": "2026-02-10"})["movement"])
	s.mustCall("savings_movement_add", map[string]any{"account": "Savings A", "type": "valuation", "amount": "860.00", "date": "2026-02-20"})
	s.mustFail("savings_movement_add", map[string]any{"account": "Savings A", "type": "deposit", "amount": "1.00", "date": "2026-02-11", "source_ref": "bank:d1"}, "CONFLICT")
	s.mustFail("savings_movement_add", map[string]any{"account": "Savings A", "type": "deposit", "amount": "1.00", "currency": "USD", "date": "2026-02-11"}, "INVALID_ARGUMENT")
	s.mustFail("savings_movement_add", map[string]any{"account": "Nope", "type": "deposit", "amount": "1.00", "date": "2026-02-11"}, "NOT_FOUND")
	s.mustFail("savings_movement_add", map[string]any{"account": "Savings A", "type": "deposit", "amount": "1.00", "date": "2026-02-11", "note": strings.Repeat("n", noteMaxLength+1)}, "INVALID_ARGUMENT")

	show := s.mustCall("savings_account_show", map[string]any{"account": "Savings A", "as_of": "2026-02-28"})
	balance := mustObject(t, mustObject(t, show["account"])["balance"])
	if balance["balance_minor"].(float64) != 85000 || mustObject(t, balance["last_valuation"])["amount_minor"].(float64) != 86000 {
		t.Fatalf("unexpected balance %v", balance)
	}
	if len(show["movements"].([]any)) != 3 {
		t.Fatalf("expected 3 movements, got %v", show["movements"])
	}

	id := withdrawal["id"]
	s.mustFail("savings_movement_update", map[string]any{"id": id, "confirm": false, "amount": "300.00"}, "INVALID_ARGUMENT")
	updated := mustObject(t, s.mustCall("savings_movement_update", map[string]any{"id": id, "confirm": true, "amount": "300.00", "note": "corrected", "account": "Broker B"})["movement"])
	if updated["amount_minor"].(float64) != 30000 || updated["account_id"].(float64) != 2 || updated["note"] != "corrected" {
		t.Fatalf("unexpected update %v", updated)
	}
	cleared := mustObject(t, s.mustCall("savings_movement_update", map[string]any{"id": id, "confirm": true, "note": nil})["movement"])
	if cleared["note"] != nil {
		t.Fatalf("note should be cleared: %v", cleared)
	}
	s.mustCall("savings_movement_delete", map[string]any{"id": id, "confirm": true})
	s.mustFail("savings_movement_delete", map[string]any{"id": id, "confirm": true}, "NOT_FOUND")
	if all := s.mustCall("savings_movement_list", map[string]any{"include_deleted": true}); len(all["movements"].([]any)) != 3 {
		t.Fatalf("expected 3 movements incl. deleted: %v", all)
	}

	s.mustCall("savings_account_update", map[string]any{"account": "Broker B", "name": "Broker C", "opening_balance": "10.00", "opening_date": "2026-02-01"})
	s.mustCall("savings_account_update", map[string]any{"account": "Broker C", "opening_balance": nil, "opening_date": nil})
	s.mustFail("savings_account_archive", map[string]any{"account": "Broker C", "confirm": false}, "INVALID_ARGUMENT")
	s.mustCall("savings_account_archive", map[string]any{"account": "Broker C", "confirm": true})
	s.mustFail("savings_movement_add", map[string]any{"account": "2", "type": "deposit", "amount": "1.00", "date": "2026-03-01"}, "SAVINGS_ACCOUNT_ARCHIVED")
	if list := s.mustCall("savings_account_list", map[string]any{}); len(list["accounts"].([]any)) != 1 {
		t.Fatalf("archived account should be hidden: %v", list)
	}
}

func TestSavingsLegacyToolsUseSavingsAccounts(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	s.mustCall("savings_account_add", map[string]any{"name": "Savings A", "currency": "EUR"})
	explicit := mustObject(t, s.mustCall("savings_transfer_add", map[string]any{"amount": "40.00", "currency": "EUR", "date": "2026-01-02", "savings_account": "Savings A"})["event"])
	if explicit["savings_account_id"].(float64) != 1 {
		t.Fatalf("explicit savings account ignored: %v", explicit)
	}
	implicit := mustObject(t, s.mustCall("savings_entry_add", map[string]any{"amount": "5.50", "currency": "EUR", "date": "2026-01-03"})["event"])
	if implicit["event_type"] != "independent_add" || implicit["savings_account_id"].(float64) != 2 {
		t.Fatalf("implicit add should land on the unassigned account: %v", implicit)
	}
	accounts := s.mustCall("savings_account_list", map[string]any{})["accounts"].([]any)
	if len(accounts) != 2 || mustObject(t, accounts[1])["name"] != "Unassigned savings EUR" {
		t.Fatalf("unexpected accounts %v", accounts)
	}
}

func TestFundingTaxReserveAndBudgetReportTools(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	category := mustObject(t, s.mustCall("category_add", map[string]any{"name": "Taxes"})["category"])["id"]
	label := mustObject(t, s.mustCall("label_add", map[string]any{"name": "own-transfer"})["label"])["id"]

	s.mustFail("tax_reserve_show", map[string]any{}, "TAX_RESERVE_NOT_CONFIGURED")
	s.mustFail("tax_reserve_config_set", map[string]any{"currency": "EUR", "monthly_set_aside": "500.00"}, "INVALID_ARGUMENT")
	s.mustFail("tax_reserve_config_set", map[string]any{"currency": "EUR", "monthly_set_aside": "500.00", "start_month": "2026-01", "due_dates": []any{"02-30"}}, "INVALID_ARGUMENT")
	config := mustObject(t, s.mustCall("tax_reserve_config_set", map[string]any{
		"currency": "EUR", "monthly_set_aside": "500.00", "start_month": "2026-01",
		"opening_balance": "900.00", "opening_date": "2026-02-28", "category_id": category,
		"due_dates": []any{"10-20", "01-20", "04-20", "07-20"},
	})["tax_reserve"])
	if len(config["due_dates"].([]any)) != 4 || config["due_dates"].([]any)[0] != "01-20" {
		t.Fatalf("unexpected config %v", config)
	}
	s.mustCall("budget_config_set", map[string]any{"own_transfer_label_id": label})

	s.mustCall("savings_account_add", map[string]any{"name": "Savings A", "currency": "EUR"})
	s.mustCall("entry_add", map[string]any{"type": "income", "amount": "3000.00", "currency": "EUR", "date": "2026-03-01"})
	funded := mustObject(t, s.mustCall("entry_add", map[string]any{"type": "expense", "amount": "1000.00", "currency": "EUR", "date": "2026-03-05"})["entry"])["id"]
	income := mustObject(t, s.mustCall("entry_add", map[string]any{"type": "income", "amount": "1.00", "currency": "EUR", "date": "2026-03-05"})["entry"])["id"]
	s.mustCall("savings_movement_add", map[string]any{"account": "Savings A", "type": "withdrawal", "amount": "800.00", "date": "2026-03-04"})
	s.mustFail("entry_savings_funding_set", map[string]any{"entry_id": income, "account": "Savings A"}, "INVALID_ARGUMENT")
	s.mustFail("entry_savings_funding_set", map[string]any{"entry_id": funded, "account": "Savings A", "amount": "1000.01"}, "INVALID_ARGUMENT")
	s.mustCall("entry_savings_funding_set", map[string]any{"entry_id": funded, "account": "Savings A", "amount": "800.00"})
	s.mustCall("entry_add", map[string]any{"type": "expense", "amount": "1100.00", "currency": "EUR", "date": "2026-03-20", "category_id": category})
	s.mustCall("entry_add", map[string]any{"type": "expense", "amount": "250.00", "currency": "EUR", "date": "2026-03-10", "label_ids": []any{label}})
	s.mustCall("savings_movement_add", map[string]any{"account": "Savings A", "type": "deposit", "amount": "350.00", "date": "2026-03-15"})
	refund := mustObject(t, s.mustCall("tax_payment_add", map[string]any{"amount": "20.00", "refund": true, "date": "2026-03-28"})["payment"])
	if refund["amount_minor"].(float64) != -2000 {
		t.Fatalf("refund should be negative: %v", refund)
	}

	isError, envelope := s.call("report_budget", map[string]any{"month": "2026-03"})
	if isError {
		t.Fatalf("report_budget failed: %v", envelope["error"])
	}
	data := mustObject(t, envelope["data"])
	summary := mustObject(t, data["summary"])
	if summary["income_major"] != "3001.00" || summary["expenses_major"] != "200.00" || summary["tax_set_aside_major"] != "500.00" ||
		summary["to_savings_major"] != "350.00" || summary["free_major"] != "1951.00" {
		t.Fatalf("unexpected summary %v", summary)
	}
	reserve := mustObject(t, data["tax_reserve"])
	if reserve["balance_major"] != "320.00" || reserve["shortfall"] != true {
		t.Fatalf("unexpected reserve %v", reserve)
	}
	warnings := envelope["warnings"].([]any)
	if len(warnings) != 1 || mustObject(t, warnings[0])["code"] != "TAX_RESERVE_SHORTFALL" {
		t.Fatalf("expected shortfall warning: %v", warnings)
	}
	raw, _ := json.Marshal(data)
	if strings.Contains(string(raw), "_minor") {
		t.Fatalf("report_budget must not expose *_minor: %s", raw)
	}

	status := mustObject(t, s.mustCall("tax_reserve_show", map[string]any{"as_of": "2026-03-31"})["status"])
	if status["balance_minor"].(float64) != 32000 {
		t.Fatalf("unexpected status %v", status)
	}
	s.mustCall("tax_reserve_config_set", map[string]any{"next_payment_estimate": "100.00"})
	if status := mustObject(t, s.mustCall("tax_reserve_show", map[string]any{"as_of": "2026-03-31"})["status"]); status["shortfall"] != false {
		t.Fatalf("estimate should remove the shortfall: %v", status)
	}
	payments := s.mustCall("tax_payment_list", map[string]any{})["payments"].([]any)
	paymentID := mustObject(t, payments[0])["id"]
	s.mustFail("tax_payment_delete", map[string]any{"id": paymentID, "confirm": false}, "INVALID_ARGUMENT")
	s.mustCall("tax_payment_delete", map[string]any{"id": paymentID, "confirm": true})

	s.mustFail("entry_savings_funding_clear", map[string]any{"entry_id": funded, "confirm": false}, "INVALID_ARGUMENT")
	s.mustCall("entry_savings_funding_clear", map[string]any{"entry_id": funded, "confirm": true})
	s.mustFail("entry_savings_funding_clear", map[string]any{"entry_id": funded, "confirm": true}, "NOT_FOUND")
	if settings := mustObject(t, s.mustCall("budget_config_show", map[string]any{})["budget_settings"]); settings["own_transfer_label_id"] != label {
		t.Fatalf("unexpected budget settings %v", settings)
	}
	s.mustCall("budget_config_set", map[string]any{"own_transfer_label_id": nil})
}

func TestTaxReserveCurrencyChangeRequiresRestatedAmounts(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	s.mustCall("tax_reserve_config_set", map[string]any{"currency": "EUR", "monthly_set_aside": "500.00", "start_month": "2026-01", "opening_balance": "900.00", "opening_date": "2026-02-28"})
	s.mustCall("tax_payment_add", map[string]any{"amount": "100.00", "date": "2026-03-20"})
	s.mustFail("tax_reserve_config_set", map[string]any{"currency": "USD", "monthly_set_aside": "500.00"}, "INVALID_ARGUMENT")
	isError, envelope := s.call("tax_reserve_config_set", map[string]any{"currency": "USD", "monthly_set_aside": "600.00", "opening_balance": nil, "opening_date": nil})
	if isError {
		t.Fatalf("restated currency change failed: %v", envelope["error"])
	}
	warnings := envelope["warnings"].([]any)
	if len(warnings) != 1 || mustObject(t, warnings[0])["code"] != "TAX_RESERVE_CURRENCY_CHANGED" {
		t.Fatalf("expected currency change warning for the EUR payment: %v", warnings)
	}
}

func TestBudgetReportToolBeforeTaxReserveOpening(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	category := mustObject(t, s.mustCall("category_add", map[string]any{"name": "Taxes"})["category"])["id"]
	s.mustCall("tax_reserve_config_set", map[string]any{
		"currency": "EUR", "monthly_set_aside": "500.00", "start_month": "2026-01",
		"opening_balance": "300.00", "opening_date": "2026-03-15", "category_id": category,
	})
	s.mustCall("entry_add", map[string]any{"type": "expense", "amount": "1100.00", "currency": "EUR", "date": "2026-02-10", "category_id": category})

	isError, envelope := s.call("report_budget", map[string]any{"month": "2026-02"})
	if isError {
		t.Fatalf("report_budget failed: %v", envelope["error"])
	}
	reserve := mustObject(t, mustObject(t, envelope["data"])["tax_reserve"])
	if reserve["status"] != "not_tracked" || reserve["tracked"] != false || reserve["tracked_from"] != "2026-03-15" || reserve["balance_major"] != nil || reserve["shortfall"] != false {
		t.Fatalf("expected not_tracked reserve: %v", reserve)
	}
	if warnings := envelope["warnings"].([]any); len(warnings) != 0 {
		t.Fatalf("pre-opening month must not warn: %v", warnings)
	}

	status := mustObject(t, s.mustCall("tax_reserve_show", map[string]any{"as_of": "2026-03-14"})["status"])
	if status["status"] != "not_tracked" || status["balance_minor"] != nil {
		t.Fatalf("expected not_tracked status: %v", status)
	}
	status = mustObject(t, s.mustCall("tax_reserve_show", map[string]any{"as_of": "2026-03-15"})["status"])
	if status["status"] != "tracked" || status["balance_minor"].(float64) != 30000 || status["shortfall"] != true {
		t.Fatalf("expected tracked status with a real shortfall on the opening day: %v", status)
	}
}

func TestTaxReserveExtraPaymentCategoriesTool(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	mainCategory := mustObject(t, s.mustCall("category_add", map[string]any{"name": "Taxes"})["category"])["id"]
	extra := mustObject(t, s.mustCall("category_add", map[string]any{"name": "Contributions"})["category"])["id"]
	config := mustObject(t, s.mustCall("tax_reserve_config_set", map[string]any{
		"currency": "EUR", "monthly_set_aside": "500.00", "start_month": "2026-01", "category_id": mainCategory,
	})["tax_reserve"])
	if _, ok := config["extra_payment_categories"]; ok {
		t.Fatalf("no extra categories: key must be omitted: %v", config)
	}

	s.mustFail("tax_reserve_config_set", map[string]any{"extra_payment_categories": []any{map[string]any{"category_id": mainCategory}}}, "INVALID_ARGUMENT")
	s.mustFail("tax_reserve_config_set", map[string]any{"extra_payment_categories": []any{map[string]any{"category_id": extra, "from_month": "2026-4"}}}, "INVALID_ARGUMENT")
	s.mustFail("tax_reserve_config_set", map[string]any{"extra_payment_categories": []any{map[string]any{"from_month": "2026-04"}}}, "INVALID_ARGUMENT")
	s.mustFail("tax_reserve_config_set", map[string]any{"extra_payment_categories": []any{map[string]any{"category_id": extra, "label_id": 1}}}, "INVALID_ARGUMENT")

	config = mustObject(t, s.mustCall("tax_reserve_config_set", map[string]any{
		"extra_payment_categories": []any{map[string]any{"category_id": extra, "from_month": "2026-04"}},
	})["tax_reserve"])
	extras := config["extra_payment_categories"].([]any)
	if len(extras) != 1 || mustObject(t, extras[0])["from_month"] != "2026-04" {
		t.Fatalf("unexpected extra categories %v", config)
	}

	s.mustCall("entry_add", map[string]any{"type": "expense", "amount": "40.00", "currency": "EUR", "date": "2026-03-28", "category_id": extra})
	s.mustCall("entry_add", map[string]any{"type": "expense", "amount": "40.00", "currency": "EUR", "date": "2026-04-28", "category_id": extra})
	status := mustObject(t, s.mustCall("tax_reserve_show", map[string]any{"as_of": "2026-04-30"})["status"])
	if status["payments_total_minor"].(float64) != 4000 {
		t.Fatalf("only the April extra entry counts: %v", status)
	}

	// null from_month counts every month; [] clears.
	s.mustCall("tax_reserve_config_set", map[string]any{"extra_payment_categories": []any{map[string]any{"category_id": extra, "from_month": nil}}})
	if status := mustObject(t, s.mustCall("tax_reserve_show", map[string]any{"as_of": "2026-04-30"})["status"]); status["payments_total_minor"].(float64) != 8000 {
		t.Fatalf("null from_month counts both entries: %v", status)
	}
	config = mustObject(t, s.mustCall("tax_reserve_config_set", map[string]any{"extra_payment_categories": []any{}})["tax_reserve"])
	if _, ok := config["extra_payment_categories"]; ok {
		t.Fatalf("[] clears the list: %v", config)
	}
	if status := mustObject(t, s.mustCall("tax_reserve_show", map[string]any{"as_of": "2026-04-30"})["status"]); status["payments_total_minor"].(float64) != 0 {
		t.Fatalf("cleared: nothing counts: %v", status)
	}
}
