package domain

import (
	"errors"
	"reflect"
	"testing"
)

// extraSettings: main payment category 7 with label filter 3; extra category
// 9 counted from 2026-04.
func extraSettings() TaxReserveSettings {
	settings := taxSettings()
	settings.PaymentLabelID = i64Ptr(3)
	settings.ExtraPaymentCategories = []TaxPaymentCategory{{CategoryID: 9, FromMonth: strPtr("2026-04")}}
	return settings
}

func dated(date string) func(*Entry) { return func(e *Entry) { e.TransactionDateUTC = date } }

func TestIsTaxPaymentEntryExtraCategoryFromMonth(t *testing.T) {
	t.Parallel()

	settings := extraSettings()
	cases := []struct {
		name  string
		entry Entry
		want  bool
	}{
		{"extra before from_month", budgetEntry(1, EntryTypeExpense, 1000, inCategory(9), dated("2026-03-31T23:59:59Z")), false},
		{"extra on first day of from_month", budgetEntry(2, EntryTypeExpense, 1000, inCategory(9), dated("2026-04-01T00:00:00Z")), true},
		{"extra later month", budgetEntry(3, EntryTypeExpense, 1000, inCategory(9), dated("2026-09-15T10:00:00Z")), true},
		{"extra ignores the main label filter", budgetEntry(4, EntryTypeExpense, 1000, inCategory(9), dated("2026-05-01T00:00:00Z")), true},
		{"extra other currency", func() Entry {
			e := budgetEntry(5, EntryTypeExpense, 1000, inCategory(9), dated("2026-05-01T00:00:00Z"))
			e.CurrencyCode = "USD"
			return e
		}(), false},
		{"main keeps its label filter", budgetEntry(6, EntryTypeExpense, 1000, inCategory(7), dated("2026-05-01T00:00:00Z")), false},
		{"main with label, any month", budgetEntry(7, EntryTypeExpense, 1000, inCategory(7), withLabel(3), dated("2026-01-05T00:00:00Z")), true},
		{"unrelated category", budgetEntry(8, EntryTypeExpense, 1000, inCategory(11), dated("2026-05-01T00:00:00Z")), false},
	}
	for _, tc := range cases {
		if got := IsTaxPaymentEntry(tc.entry, settings); got != tc.want {
			t.Errorf("%s: IsTaxPaymentEntry = %v, want %v", tc.name, got, tc.want)
		}
	}

	// Without from_month the extra category counts in every month.
	settings.ExtraPaymentCategories = []TaxPaymentCategory{{CategoryID: 9}}
	if !IsTaxPaymentEntry(budgetEntry(9, EntryTypeExpense, 1000, inCategory(9), dated("2025-01-01T00:00:00Z")), settings) {
		t.Fatalf("extra category without from_month should always count")
	}
}

func TestComputeTaxReserveExtraCategoryCountedFromMonthWithRefund(t *testing.T) {
	t.Parallel()

	settings := extraSettings()
	entries := []Entry{
		budgetEntry(1, EntryTypeExpense, 30000, inCategory(7), withLabel(3), dated("2026-01-20T00:00:00Z")), // main payment
		budgetEntry(2, EntryTypeExpense, 7000, inCategory(9), dated("2026-03-28T00:00:00Z")),                // extra, before from_month: not counted
		budgetEntry(3, EntryTypeExpense, 7000, inCategory(9), dated("2026-04-28T00:00:00Z")),                // extra, counted
		budgetEntry(4, EntryTypeIncome, 1500, inCategory(9), dated("2026-05-03T00:00:00Z")),                 // extra refund, adds back
		budgetEntry(5, EntryTypeExpense, 7000, inCategory(9), dated("2026-05-28T00:00:00Z")),                // extra, counted (latest positive payment)
	}
	items := TaxPaymentItemsFromEntries(entries, settings)
	status, err := ComputeTaxReserveStatus(settings, items, mustTime(t, "2026-05-31T23:59:59Z"))
	if err != nil {
		t.Fatalf("compute: %v", err)
	}
	// 5 months x 500.00 - (300.00 + 70.00 - 15.00 + 70.00)
	if status.SetAsideTotalMinor != 250000 || status.PaymentsTotalMinor != 30000+7000-1500+7000 {
		t.Fatalf("unexpected totals %+v", status)
	}
	if status.BalanceMinor == nil || *status.BalanceMinor != 250000-42500 {
		t.Fatalf("unexpected balance %v", status.BalanceMinor)
	}
	gotIDs := []int64{}
	for _, item := range status.Payments {
		if item.CategoryID == nil {
			t.Fatalf("entry items carry category_id when extras are configured: %+v", item)
		}
		gotIDs = append(gotIDs, item.ID)
	}
	if !reflect.DeepEqual(gotIDs, []int64{1, 3, 4, 5}) {
		t.Fatalf("unexpected counted payments %v", gotIDs)
	}
	// The projection ignores extra-category payments: last main payment.
	if status.ProjectedNextPaymentMinor == nil || *status.ProjectedNextPaymentMinor != 30000 {
		t.Fatalf("projection should follow the main category, got %v", status.ProjectedNextPaymentMinor)
	}
	if status.PaymentCategoryID == nil || *status.PaymentCategoryID != 7 || len(status.ExtraPaymentCategories) != 1 {
		t.Fatalf("status should echo the payment categories: %+v", status)
	}

	// Before from_month the extra category changes nothing.
	march, err := ComputeTaxReserveStatus(settings, items, mustTime(t, "2026-03-31T23:59:59Z"))
	if err != nil {
		t.Fatalf("compute march: %v", err)
	}
	if march.PaymentsTotalMinor != 30000 {
		t.Fatalf("extra payment before from_month must not count, got %d", march.PaymentsTotalMinor)
	}
}

func TestComputeTaxReserveWithoutExtrasUnchanged(t *testing.T) {
	t.Parallel()

	settings := taxSettings()
	entries := []Entry{
		budgetEntry(1, EntryTypeExpense, 30000, inCategory(7), dated("2026-01-20T00:00:00Z")),
		budgetEntry(2, EntryTypeExpense, 7000, inCategory(9), dated("2026-04-28T00:00:00Z")),
	}
	items := TaxPaymentItemsFromEntries(entries, settings)
	if len(items) != 1 || items[0].CategoryID != nil {
		t.Fatalf("without extras only the main category counts and items carry no category_id: %+v", items)
	}
	status, err := ComputeTaxReserveStatus(settings, items, mustTime(t, "2026-05-31T23:59:59Z"))
	if err != nil {
		t.Fatalf("compute: %v", err)
	}
	if status.PaymentCategoryID != nil || status.ExtraPaymentCategories != nil {
		t.Fatalf("status must not echo categories without extras: %+v", status)
	}
}

func TestComputeBudgetMonthExtraCategoryIsNotAnExpenseFromMonth(t *testing.T) {
	t.Parallel()

	tax := extraSettings()
	march := ComputeBudgetMonth(BudgetMonthInput{
		MonthKey: "2026-03", CurrencyCode: "EUR", TaxSettings: &tax,
		Entries: []Entry{budgetEntry(1, EntryTypeExpense, 7000, inCategory(9), dated("2026-03-28T00:00:00Z"))},
	})
	if march.ExpensesMinor != 7000 || march.TaxPaymentsMinor != 0 {
		t.Fatalf("before from_month the extra category is an expense: %+v", march)
	}
	april := ComputeBudgetMonth(BudgetMonthInput{
		MonthKey: "2026-04", CurrencyCode: "EUR", TaxSettings: &tax,
		Entries: []Entry{
			budgetEntry(1, EntryTypeExpense, 7000, inCategory(9), dated("2026-04-28T00:00:00Z")),
			budgetEntry(2, EntryTypeIncome, 1500, inCategory(9), dated("2026-04-29T00:00:00Z")),
		},
	})
	if april.ExpensesMinor != 0 || april.IncomeMinor != 0 || april.TaxPaymentsMinor != 5500 {
		t.Fatalf("from from_month the extra category is a tax payment (refund nets): %+v", april)
	}
}

func TestNormalizeExtraPaymentCategories(t *testing.T) {
	t.Parallel()

	got, err := NormalizeExtraPaymentCategories([]TaxPaymentCategory{
		{CategoryID: 12, FromMonth: strPtr("2027-01")},
		{CategoryID: 9},
	}, i64Ptr(7))
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(got) != 2 || got[0].CategoryID != 9 || got[0].FromMonth != nil || got[1].CategoryID != 12 || *got[1].FromMonth != "2027-01" {
		t.Fatalf("unexpected normalized list %+v", got)
	}
	bad := [][]TaxPaymentCategory{
		{{CategoryID: 0}},
		{{CategoryID: 7}}, // the main category
		{{CategoryID: 9}, {CategoryID: 9, FromMonth: strPtr("2027-01")}},
		{{CategoryID: 9, FromMonth: strPtr("2027-13")}},
		{{CategoryID: 9, FromMonth: strPtr("2027")}},
	}
	for _, extras := range bad {
		if _, err := NormalizeExtraPaymentCategories(extras, i64Ptr(7)); !errors.Is(err, ErrInvalidExtraPaymentCategories) {
			t.Errorf("%+v: expected ErrInvalidExtraPaymentCategories, got %v", extras, err)
		}
	}
	if empty, err := NormalizeExtraPaymentCategories(nil, nil); err != nil || len(empty) != 0 {
		t.Fatalf("empty list: %v %v", empty, err)
	}
}

func TestParseExtraPaymentCategory(t *testing.T) {
	t.Parallel()

	got, err := ParseExtraPaymentCategory("9@2027-01")
	if err != nil || got.CategoryID != 9 || got.FromMonth == nil || *got.FromMonth != "2027-01" {
		t.Fatalf("unexpected %+v %v", got, err)
	}
	got, err = ParseExtraPaymentCategory(" 9 ")
	if err != nil || got.CategoryID != 9 || got.FromMonth != nil {
		t.Fatalf("unexpected %+v %v", got, err)
	}
	for _, raw := range []string{"", "x", "-1", "9@", "9@2027-1x"} {
		if _, err := ParseExtraPaymentCategory(raw); !errors.Is(err, ErrInvalidExtraPaymentCategories) {
			t.Errorf("%q: expected error, got %v", raw, err)
		}
	}
}
