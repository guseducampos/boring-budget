package reporting

import "boring-budget/internal/domain"

// Budget report payload (report contract: monetary fields are *_major strings).
// Shared by `budget report` and the MCP report_budget tool.

type BudgetReportSummary struct {
	IncomeMajor      string `json:"income_major"`
	ExpensesMajor    string `json:"expenses_major"`
	TaxSetAsideMajor string `json:"tax_set_aside_major"`
	ToSavingsMajor   string `json:"to_savings_major"`
	FreeMajor        string `json:"free_major"`
}

type BudgetReportOwnTransfers struct {
	Count        int    `json:"count"`
	IncomeMajor  string `json:"income_major"`
	ExpenseMajor string `json:"expense_major"`
}

type BudgetReportDetails struct {
	TotalSpendMajor              string                   `json:"total_spend_major"`
	SavingsFundedExpensesMajor   string                   `json:"savings_funded_expenses_major"`
	SavingsWithdrawalsMajor      string                   `json:"savings_withdrawals_major"`
	SavingsExternalDepositsMajor string                   `json:"savings_external_deposits_major"`
	TaxPaymentsMajor             string                   `json:"tax_payments_major"`
	OwnTransfers                 BudgetReportOwnTransfers `json:"own_transfers"`
	OtherCurrencyEntryCount      int                      `json:"other_currency_entry_count"`
	OtherCurrencyMovementCount   int                      `json:"other_currency_movement_count"`
}

type BudgetReportTaxReserve struct {
	AsOfDate string `json:"as_of_date"`
	// Tracked/Status: "not_tracked" when the month ends before TrackedFrom
	// (the reserve did not exist yet); then BalanceMajor is null and there
	// is no shortfall.
	Tracked                   bool    `json:"tracked"`
	Status                    string  `json:"status"`
	TrackedFrom               string  `json:"tracked_from"`
	BalanceMajor              *string `json:"balance_major"`
	OpeningDate               *string `json:"opening_date"`
	OpeningBalanceMajor       string  `json:"opening_balance_major"`
	MonthsAccrued             int64   `json:"months_accrued"`
	SetAsideTotalMajor        string  `json:"set_aside_total_major"`
	PaymentsTotalMajor        string  `json:"payments_total_major"`
	ProjectedNextPaymentMajor *string `json:"projected_next_payment_major"`
	ProjectionSource          *string `json:"projection_source"`
	NextDueDate               *string `json:"next_due_date"`
	Shortfall                 bool    `json:"shortfall"`
	ShortfallMajor            string  `json:"shortfall_major"`
	// PaymentCategoryID / ExtraPaymentCategories echo the payment categories
	// when extra ones are configured (omitted otherwise).
	PaymentCategoryID      *int64                      `json:"payment_category_id,omitempty"`
	ExtraPaymentCategories []domain.TaxPaymentCategory `json:"extra_payment_categories,omitempty"`
}

type BudgetReportValuation struct {
	DateUTC     string `json:"date_utc"`
	AmountMajor string `json:"amount_major"`
}

type BudgetReportAccount struct {
	ID                  int64                  `json:"id"`
	Name                string                 `json:"name"`
	Kind                string                 `json:"kind"`
	CurrencyCode        string                 `json:"currency_code"`
	OpeningDate         *string                `json:"opening_date"`
	OpeningBalanceMajor string                 `json:"opening_balance_major"`
	DepositsMajor       string                 `json:"deposits_major"`
	WithdrawalsMajor    string                 `json:"withdrawals_major"`
	BalanceMajor        string                 `json:"balance_major"`
	LastValuation       *BudgetReportValuation `json:"last_valuation"`
}

type BudgetReportPayload struct {
	Month           string                  `json:"month"`
	CurrencyCode    string                  `json:"currency_code"`
	FromUTC         string                  `json:"from_utc"`
	ToUTC           string                  `json:"to_utc"`
	Summary         BudgetReportSummary     `json:"summary"`
	Details         BudgetReportDetails     `json:"details"`
	TaxReserve      *BudgetReportTaxReserve `json:"tax_reserve"`
	SavingsAccounts []BudgetReportAccount   `json:"savings_accounts"`
}

// BuildBudgetReportPayload converts the monthly budget result into the report contract.
func BuildBudgetReportPayload(report domain.BudgetMonthlyReport) (BudgetReportPayload, error) {
	cur := report.CurrencyCode
	var firstErr error
	major := func(value int64) string {
		formatted, err := domain.FormatMinorToMajorString(value, cur)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return formatted
	}
	s := report.Summary
	payload := BudgetReportPayload{
		Month:        report.MonthKey,
		CurrencyCode: cur,
		FromUTC:      report.FromUTC,
		ToUTC:        report.ToUTC,
		Summary: BudgetReportSummary{
			IncomeMajor:      major(s.IncomeMinor),
			ExpensesMajor:    major(s.ExpensesMinor),
			TaxSetAsideMajor: major(s.TaxSetAsideMinor),
			ToSavingsMajor:   major(s.ToSavingsMinor),
			FreeMajor:        major(s.FreeMinor),
		},
		Details: BudgetReportDetails{
			TotalSpendMajor:              major(s.TotalSpendMinor),
			SavingsFundedExpensesMajor:   major(s.SavingsFundedExpensesMinor),
			SavingsWithdrawalsMajor:      major(s.SavingsWithdrawalsMinor),
			SavingsExternalDepositsMajor: major(s.SavingsExternalDepositsMinor),
			TaxPaymentsMajor:             major(s.TaxPaymentsMinor),
			OwnTransfers: BudgetReportOwnTransfers{
				Count:        s.OwnTransferCount,
				IncomeMajor:  major(s.OwnTransferIncomeMinor),
				ExpenseMajor: major(s.OwnTransferExpenseMinor),
			},
			OtherCurrencyEntryCount:    s.OtherCurrencyEntryCount,
			OtherCurrencyMovementCount: s.OtherCurrencyMovementCount,
		},
		SavingsAccounts: []BudgetReportAccount{},
	}
	if tr := report.TaxReserve; tr != nil {
		trPayload := &BudgetReportTaxReserve{
			AsOfDate:            tr.AsOfDate,
			Tracked:             tr.Tracked,
			Status:              tr.Status,
			TrackedFrom:         tr.TrackedFrom,
			OpeningDate:         tr.OpeningDate,
			OpeningBalanceMajor: major(tr.OpeningBalanceMinor),
			MonthsAccrued:       tr.MonthsAccrued,
			SetAsideTotalMajor:  major(tr.SetAsideTotalMinor),
			PaymentsTotalMajor:  major(tr.PaymentsTotalMinor),
			ProjectionSource:    tr.ProjectionSource,
			NextDueDate:         tr.NextDueDate,
			Shortfall:           tr.Shortfall,
			ShortfallMajor:      major(tr.ShortfallMinor),

			PaymentCategoryID:      tr.PaymentCategoryID,
			ExtraPaymentCategories: tr.ExtraPaymentCategories,
		}
		if tr.BalanceMinor != nil {
			balance := major(*tr.BalanceMinor)
			trPayload.BalanceMajor = &balance
		}
		if tr.ProjectedNextPaymentMinor != nil {
			projected := major(*tr.ProjectedNextPaymentMinor)
			trPayload.ProjectedNextPaymentMajor = &projected
		}
		payload.TaxReserve = trPayload
	}
	for _, line := range report.Accounts {
		account := BudgetReportAccount{
			ID:                  line.Account.ID,
			Name:                line.Account.Name,
			Kind:                line.Account.Kind,
			CurrencyCode:        line.Account.CurrencyCode,
			OpeningDate:         line.Account.OpeningDate,
			OpeningBalanceMajor: major(line.Balance.OpeningBalanceMinor),
			DepositsMajor:       major(line.Balance.DepositsMinor),
			WithdrawalsMajor:    major(line.Balance.WithdrawalsMinor),
			BalanceMajor:        major(line.Balance.BalanceMinor),
		}
		if v := line.Balance.LastValuation; v != nil {
			account.LastValuation = &BudgetReportValuation{DateUTC: v.DateUTC, AmountMajor: major(v.AmountMinor)}
		}
		payload.SavingsAccounts = append(payload.SavingsAccounts, account)
	}
	return payload, firstErr
}
