package domain

import (
	"errors"
	"reflect"
	"testing"
)

func taxSettings() TaxReserveSettings {
	return TaxReserveSettings{
		CurrencyCode:         "EUR",
		MonthlySetAsideMinor: 50000,
		StartMonth:           "2026-01",
		PaymentCategoryID:    i64Ptr(7),
		DueDates:             []string{"01-20", "04-20", "07-20", "10-20"},
	}
}

func TestNormalizeDueDates(t *testing.T) {
	t.Parallel()

	got, err := NormalizeDueDates(" 10-20,01-20, 04-20,07-20,01-20 ")
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"01-20", "04-20", "07-20", "10-20"}) {
		t.Fatalf("unexpected due dates %v", got)
	}
	if _, err := NormalizeDueDates("02-29"); !errors.Is(err, ErrInvalidDueDates) {
		t.Fatalf("02-29 should be rejected, got %v", err)
	}
	if _, err := NormalizeDueDates("13-01"); !errors.Is(err, ErrInvalidDueDates) {
		t.Fatalf("13-01 should be rejected, got %v", err)
	}
}

func TestNextDueDate(t *testing.T) {
	t.Parallel()

	dueDates := []string{"01-20", "04-20", "07-20", "10-20"}
	cases := map[string]string{
		"2026-04-20T10:00:00Z": "2026-04-20",
		"2026-04-21T00:00:00Z": "2026-07-20",
		"2026-11-25T00:00:00Z": "2027-01-20",
	}
	for asOf, expected := range cases {
		got, ok := NextDueDate(dueDates, mustTime(t, asOf))
		if !ok || got != expected {
			t.Fatalf("as of %s expected %s, got %s (%v)", asOf, expected, got, ok)
		}
	}
	if _, ok := NextDueDate(nil, mustTime(t, "2026-01-01T00:00:00Z")); ok {
		t.Fatalf("no due dates should return ok=false")
	}
}

func TestComputeTaxReserveWithoutOpening(t *testing.T) {
	t.Parallel()

	settings := taxSettings()
	items := []TaxPaymentItem{
		{Source: TaxPaymentSourceEntry, ID: 1, AmountMinor: 90000, DateUTC: "2025-12-20T00:00:00Z"}, // before start month: ignored
		{Source: TaxPaymentSourceEntry, ID: 2, AmountMinor: 110000, DateUTC: "2026-04-20T00:00:00Z"},
		{Source: TaxPaymentSourceManual, ID: 1, AmountMinor: -20000, DateUTC: "2026-05-02T00:00:00Z"}, // refund adds back
	}
	status, err := ComputeTaxReserveStatus(settings, items, mustTime(t, "2026-05-31T23:59:59Z"))
	if err != nil {
		t.Fatalf("compute: %v", err)
	}
	if status.MonthsAccrued != 5 || status.SetAsideTotalMinor != 250000 {
		t.Fatalf("unexpected accrual %+v", status)
	}
	if status.PaymentsTotalMinor != 90000 || status.BalanceMinor != 160000 {
		t.Fatalf("unexpected balance %+v", status)
	}
	if status.ProjectedNextPaymentMinor == nil || *status.ProjectedNextPaymentMinor != 110000 || *status.ProjectionSource != TaxProjectionSourceLastPayment {
		t.Fatalf("expected last positive payment projection, got %+v", status)
	}
	if status.NextDueDate == nil || *status.NextDueDate != "2026-07-20" {
		t.Fatalf("unexpected next due date %v", status.NextDueDate)
	}
	if status.Shortfall {
		t.Fatalf("no shortfall expected")
	}
}

func TestComputeTaxReserveOpeningCutOffAndShortfall(t *testing.T) {
	t.Parallel()

	settings := taxSettings()
	settings.OpeningDate = strPtr("2026-03-31")
	settings.OpeningBalanceMinor = i64Ptr(30000)
	items := []TaxPaymentItem{
		{Source: TaxPaymentSourceEntry, ID: 1, AmountMinor: 80000, DateUTC: "2026-01-20T00:00:00Z"}, // inside opening
		{Source: TaxPaymentSourceEntry, ID: 2, AmountMinor: 10000, DateUTC: "2026-03-31T12:00:00Z"}, // on opening date: inside opening
		{Source: TaxPaymentSourceEntry, ID: 3, AmountMinor: 70000, DateUTC: "2026-04-20T00:00:00Z"}, // counts
	}

	status, err := ComputeTaxReserveStatus(settings, items, mustTime(t, "2026-04-30T23:59:59Z"))
	if err != nil {
		t.Fatalf("compute: %v", err)
	}
	// Months accrue from the month after the opening month: only April.
	if status.FirstAccrualMonth != "2026-04" || status.MonthsAccrued != 1 {
		t.Fatalf("unexpected accrual window %+v", status)
	}
	if status.PaymentsTotalMinor != 70000 || len(status.Payments) != 1 {
		t.Fatalf("only the payment after the opening date should count, got %+v", status)
	}
	if status.BalanceMinor != 30000+50000-70000 {
		t.Fatalf("unexpected balance %d", status.BalanceMinor)
	}
	// Last payment (70000) > balance (10000): shortfall.
	if !status.Shortfall || status.ShortfallMinor != 60000 {
		t.Fatalf("expected shortfall of 60000, got %+v", status)
	}
	warning, ok := TaxReserveShortfallWarning(status)
	if !ok || warning.Code != WarningCodeTaxReserveShortfall {
		t.Fatalf("expected shortfall warning, got %+v %v", warning, ok)
	}
	details := warning.Details.(map[string]any)
	if details["shortfall_major"] != "600.00" || details["next_due_date"] == nil {
		t.Fatalf("unexpected warning details %+v", details)
	}

	settings.NextPaymentEstimateMinor = i64Ptr(5000)
	status, err = ComputeTaxReserveStatus(settings, items, mustTime(t, "2026-04-30T23:59:59Z"))
	if err != nil {
		t.Fatalf("compute with estimate: %v", err)
	}
	if status.Shortfall || *status.ProjectionSource != TaxProjectionSourceEstimate {
		t.Fatalf("configured estimate should drive the projection, got %+v", status)
	}
}

func TestTaxPaymentItemsFromEntriesLabelFilterAndRefunds(t *testing.T) {
	t.Parallel()

	settings := taxSettings()
	settings.PaymentLabelID = i64Ptr(3)
	entries := []Entry{
		{ID: 1, Type: EntryTypeExpense, AmountMinor: 10000, CurrencyCode: "EUR", CategoryID: i64Ptr(7), LabelIDs: []int64{3}},
		{ID: 2, Type: EntryTypeExpense, AmountMinor: 20000, CurrencyCode: "EUR", CategoryID: i64Ptr(7)},                      // missing label
		{ID: 3, Type: EntryTypeIncome, AmountMinor: 4000, CurrencyCode: "EUR", CategoryID: i64Ptr(7), LabelIDs: []int64{3}},  // refund
		{ID: 4, Type: EntryTypeExpense, AmountMinor: 5000, CurrencyCode: "USD", CategoryID: i64Ptr(7), LabelIDs: []int64{3}}, // other currency
		{ID: 5, Type: EntryTypeExpense, AmountMinor: 6000, CurrencyCode: "EUR", CategoryID: i64Ptr(8), LabelIDs: []int64{3}}, // other category
	}
	items := TaxPaymentItemsFromEntries(entries, settings)
	if len(items) != 2 || items[0].AmountMinor != 10000 || items[1].AmountMinor != -4000 {
		t.Fatalf("unexpected items %+v", items)
	}
}
