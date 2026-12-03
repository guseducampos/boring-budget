package domain

import "testing"

func budgetEntry(id int64, entryType string, amount int64, opts ...func(*Entry)) Entry {
	entry := Entry{ID: id, Type: entryType, AmountMinor: amount, CurrencyCode: "EUR", TransactionDateUTC: "2026-03-10T00:00:00Z", LabelIDs: []int64{}}
	for _, opt := range opts {
		opt(&entry)
	}
	return entry
}

func inCategory(id int64) func(*Entry) { return func(e *Entry) { e.CategoryID = i64Ptr(id) } }
func withLabel(id int64) func(*Entry)  { return func(e *Entry) { e.LabelIDs = append(e.LabelIDs, id) } }

func TestComputeBudgetMonthCountsEachAmountOnce(t *testing.T) {
	t.Parallel()

	tax := taxSettings()
	input := BudgetMonthInput{
		MonthKey:     "2026-03",
		CurrencyCode: "EUR",
		Entries: []Entry{
			budgetEntry(1, EntryTypeIncome, 300000),
			budgetEntry(2, EntryTypeExpense, 50000),                 // normal expense
			budgetEntry(3, EntryTypeExpense, 100000),                // paid 80000 from savings
			budgetEntry(4, EntryTypeExpense, 110000, inCategory(7)), // tax payment, drawn from reserve
			budgetEntry(5, EntryTypeIncome, 10000, inCategory(7)),   // tax refund: back to reserve, not income
			budgetEntry(6, EntryTypeExpense, 70000, withLabel(9)),   // own transfer out
			budgetEntry(7, EntryTypeIncome, 70000, withLabel(9)),    // own transfer in
			budgetEntry(8, EntryTypeExpense, 9900, func(e *Entry) { e.CurrencyCode = "USD" }),
		},
		Fundings: map[int64]EntrySavingsFunding{
			3: {EntryID: 3, AccountID: 1, AmountMinor: i64Ptr(80000)},
		},
		Movements: []SavingsMovement{
			movement(1, 1, SavingsMovementTypeWithdrawal, 80000, "2026-03-09T00:00:00Z"), // funds entry 3
			movement(2, 2, SavingsMovementTypeDeposit, 40000, "2026-03-15T00:00:00Z"),
			{ID: 3, AccountID: 2, MovementType: SavingsMovementTypeDeposit, DepositOrigin: strPtr(SavingsDepositOriginExternal), AmountMinor: 1500, CurrencyCode: "EUR", MovementDateUTC: "2026-03-31T00:00:00Z"},
			movement(4, 2, SavingsMovementTypeValuation, 999999, "2026-03-31T00:00:00Z"),
		},
		ManualTaxItems: []TaxPaymentItem{{Source: TaxPaymentSourceManual, ID: 1, AmountMinor: 5000, DateUTC: "2026-03-20T00:00:00Z"}},
		TaxSettings:    &tax,
		BudgetSettings: BudgetSettings{OwnTransferLabelID: i64Ptr(9)},
	}

	got := ComputeBudgetMonth(input)

	if got.IncomeMinor != 300000 {
		t.Fatalf("income should exclude refunds and own transfers, got %d", got.IncomeMinor)
	}
	if got.TotalSpendMinor != 150000 {
		t.Fatalf("total spend should include the savings-funded expense once, got %d", got.TotalSpendMinor)
	}
	if got.SavingsFundedExpensesMinor != 80000 || got.ExpensesMinor != 70000 {
		t.Fatalf("expenses should exclude the funded portion, got expenses=%d funded=%d", got.ExpensesMinor, got.SavingsFundedExpensesMinor)
	}
	if got.SavingsWithdrawalsMinor != 80000 {
		t.Fatalf("withdrawal is reported only on its own line, got %d", got.SavingsWithdrawalsMinor)
	}
	if got.TaxPaymentsMinor != 110000-10000+5000 {
		t.Fatalf("tax payments line should be net of refunds, got %d", got.TaxPaymentsMinor)
	}
	if got.TaxSetAsideMinor != 50000 {
		t.Fatalf("set-aside expected 50000, got %d", got.TaxSetAsideMinor)
	}
	if got.ToSavingsMinor != 40000 || got.SavingsExternalDepositsMinor != 1500 {
		t.Fatalf("to savings counts transfer deposits only, got to=%d external=%d", got.ToSavingsMinor, got.SavingsExternalDepositsMinor)
	}
	if got.OwnTransferCount != 2 || got.OwnTransferIncomeMinor != 70000 || got.OwnTransferExpenseMinor != 70000 {
		t.Fatalf("unexpected own transfers %+v", got)
	}
	// free = income - expenses - set-aside - to savings; the tax payment is not
	// subtracted a second time and the withdrawal does not add income.
	if got.FreeMinor != 300000-70000-50000-40000 {
		t.Fatalf("unexpected free %d", got.FreeMinor)
	}
	if got.OtherCurrencyEntryCount != 1 || len(got.Warnings) != 1 || got.Warnings[0].Code != WarningCodeOtherCurrencyIgnored {
		t.Fatalf("expected other-currency warning, got %+v", got.Warnings)
	}
}

func TestComputeBudgetMonthSetAsideStartsAtStartMonth(t *testing.T) {
	t.Parallel()

	tax := taxSettings()
	tax.StartMonth = "2026-04"
	got := ComputeBudgetMonth(BudgetMonthInput{MonthKey: "2026-03", CurrencyCode: "EUR", TaxSettings: &tax})
	if got.TaxSetAsideMinor != 0 {
		t.Fatalf("no set-aside before start month, got %d", got.TaxSetAsideMinor)
	}
	got = ComputeBudgetMonth(BudgetMonthInput{MonthKey: "2026-04", CurrencyCode: "EUR", TaxSettings: &tax})
	if got.TaxSetAsideMinor != 50000 {
		t.Fatalf("set-aside from start month, got %d", got.TaxSetAsideMinor)
	}
	got = ComputeBudgetMonth(BudgetMonthInput{MonthKey: "2026-04", CurrencyCode: "USD", TaxSettings: &tax})
	if got.TaxSetAsideMinor != 0 {
		t.Fatalf("set-aside only applies to the reserve currency, got %d", got.TaxSetAsideMinor)
	}
}

func TestComputeBudgetMonthFullFundingDefaultAndIgnoredIncomeFunding(t *testing.T) {
	t.Parallel()

	got := ComputeBudgetMonth(BudgetMonthInput{
		MonthKey:     "2026-03",
		CurrencyCode: "EUR",
		Entries: []Entry{
			budgetEntry(1, EntryTypeExpense, 25000),
			budgetEntry(2, EntryTypeIncome, 1000),
		},
		Fundings: map[int64]EntrySavingsFunding{
			1: {EntryID: 1, AccountID: 1},
			2: {EntryID: 2, AccountID: 1},
		},
	})
	if got.SavingsFundedExpensesMinor != 25000 || got.ExpensesMinor != 0 || got.TotalSpendMinor != 25000 {
		t.Fatalf("default funding covers the full expense, got %+v", got)
	}
	if len(got.Warnings) != 1 || got.Warnings[0].Code != WarningCodeSavingsFundingIgnored {
		t.Fatalf("expected ignored funding warning, got %+v", got.Warnings)
	}
}

func TestComputeBudgetMonthTaxPaymentWinsOverOwnTransferLabel(t *testing.T) {
	t.Parallel()

	tax := taxSettings()
	entry := budgetEntry(1, EntryTypeExpense, 30000, inCategory(7), withLabel(9))
	got := ComputeBudgetMonth(BudgetMonthInput{
		MonthKey:       "2026-03",
		CurrencyCode:   "EUR",
		Entries:        []Entry{entry},
		TaxSettings:    &tax,
		BudgetSettings: BudgetSettings{OwnTransferLabelID: i64Ptr(9)},
	})
	reserveItems := TaxPaymentItemsFromEntries([]Entry{entry}, tax)
	if got.TaxPaymentsMinor != 30000 || got.OwnTransferCount != 0 || len(reserveItems) != 1 {
		t.Fatalf("tax line and reserve must agree on the same entry, got line=%d own=%d reserve=%d", got.TaxPaymentsMinor, got.OwnTransferCount, len(reserveItems))
	}
}
