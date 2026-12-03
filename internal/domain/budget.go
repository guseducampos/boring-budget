package domain

import (
	"sort"
)

const (
	WarningCodeSavingsFundingIgnored = "SAVINGS_FUNDING_IGNORED"
	WarningCodeOtherCurrencyIgnored  = "OTHER_CURRENCY_IGNORED"
)

// SavingsAccountBalanceLine pairs an account with its derived balance.
type SavingsAccountBalanceLine struct {
	Account SavingsAccount        `json:"account"`
	Balance SavingsAccountBalance `json:"balance"`
}

// BudgetMonthlyReport is the full monthly budget result (service output,
// shared by the CLI and MCP payload builders).
type BudgetMonthlyReport struct {
	MonthKey     string
	CurrencyCode string
	FromUTC      string
	ToUTC        string
	Summary      BudgetMonthSummary
	TaxReserve   *TaxReserveStatus
	Accounts     []SavingsAccountBalanceLine
}

type BudgetSettings struct {
	OwnTransferLabelID *int64 `json:"own_transfer_label_id"`
	UpdatedAtUTC       string `json:"updated_at_utc,omitempty"`
}

// BudgetMonthInput carries everything dated inside one calendar month.
type BudgetMonthInput struct {
	MonthKey       string
	CurrencyCode   string
	Entries        []Entry
	Fundings       map[int64]EntrySavingsFunding
	Movements      []SavingsMovement
	ManualTaxItems []TaxPaymentItem
	TaxSettings    *TaxReserveSettings
	BudgetSettings BudgetSettings
}

// BudgetMonthSummary is the money model for one month in one currency:
//
//	free = income - expenses - tax_set_aside - to_savings
//
// income excludes own transfers and tax refunds; expenses exclude own
// transfers, tax-reserve payments and the savings-funded portion of
// expenses; to_savings counts transfer-origin deposits only.
type BudgetMonthSummary struct {
	MonthKey     string `json:"month"`
	CurrencyCode string `json:"currency_code"`

	IncomeMinor      int64 `json:"income_minor"`
	ExpensesMinor    int64 `json:"expenses_minor"`
	TaxSetAsideMinor int64 `json:"tax_set_aside_minor"`
	ToSavingsMinor   int64 `json:"to_savings_minor"`
	FreeMinor        int64 `json:"free_minor"`

	TotalSpendMinor              int64 `json:"total_spend_minor"`
	SavingsFundedExpensesMinor   int64 `json:"savings_funded_expenses_minor"`
	SavingsWithdrawalsMinor      int64 `json:"savings_withdrawals_minor"`
	SavingsExternalDepositsMinor int64 `json:"savings_external_deposits_minor"`
	TaxPaymentsMinor             int64 `json:"tax_payments_minor"`

	OwnTransferCount        int   `json:"own_transfer_count"`
	OwnTransferIncomeMinor  int64 `json:"own_transfer_income_minor"`
	OwnTransferExpenseMinor int64 `json:"own_transfer_expense_minor"`

	OtherCurrencyEntryCount    int `json:"other_currency_entry_count"`
	OtherCurrencyMovementCount int `json:"other_currency_movement_count"`

	Warnings []Warning `json:"-"`
}

// IsOwnTransferEntry reports whether an entry carries the configured
// own-transfer label (money moved between the user's own accounts).
func IsOwnTransferEntry(entry Entry, settings BudgetSettings) bool {
	if settings.OwnTransferLabelID == nil {
		return false
	}
	return containsInt64(entry.LabelIDs, *settings.OwnTransferLabelID)
}

// ComputeBudgetMonth applies the money model to one month. Each amount is
// counted exactly once:
//   - a savings-funded expense counts in total_spend but not in expenses; the
//     matching withdrawal movement only appears on the withdrawals line;
//   - a tax-reserve payment is never an expense; the reserve absorbs it via the
//     monthly set-aside;
//   - tax refunds (income in the tax category) never count as income;
//   - own transfers are neither income nor expense.
//
// An entry that is both a tax-reserve payment and labeled as an own transfer
// is treated as a tax-reserve payment, matching the reserve balance (which
// does not look at the own-transfer label).
func ComputeBudgetMonth(input BudgetMonthInput) BudgetMonthSummary {
	summary := BudgetMonthSummary{
		MonthKey:     input.MonthKey,
		CurrencyCode: input.CurrencyCode,
		Warnings:     []Warning{},
	}

	var taxSettings TaxReserveSettings
	hasTax := input.TaxSettings != nil
	if hasTax {
		taxSettings = *input.TaxSettings
	}

	ignoredFundings := []int64{}
	entries := append([]Entry(nil), input.Entries...)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })

	for _, entry := range entries {
		if entry.CurrencyCode != input.CurrencyCode {
			summary.OtherCurrencyEntryCount++
			continue
		}
		if hasTax && IsTaxPaymentEntry(entry, taxSettings) {
			if entry.Type == EntryTypeIncome {
				summary.TaxPaymentsMinor -= entry.AmountMinor
			} else {
				summary.TaxPaymentsMinor += entry.AmountMinor
			}
			continue
		}
		if IsOwnTransferEntry(entry, input.BudgetSettings) {
			summary.OwnTransferCount++
			if entry.Type == EntryTypeIncome {
				summary.OwnTransferIncomeMinor += entry.AmountMinor
			} else {
				summary.OwnTransferExpenseMinor += entry.AmountMinor
			}
			continue
		}

		switch entry.Type {
		case EntryTypeIncome:
			summary.IncomeMinor += entry.AmountMinor
			if _, ok := input.Fundings[entry.ID]; ok {
				ignoredFundings = append(ignoredFundings, entry.ID)
			}
		case EntryTypeExpense:
			summary.TotalSpendMinor += entry.AmountMinor
			if funding, ok := input.Fundings[entry.ID]; ok {
				summary.SavingsFundedExpensesMinor += EffectiveFundedAmount(entry, funding)
			}
		}
	}
	summary.ExpensesMinor = summary.TotalSpendMinor - summary.SavingsFundedExpensesMinor

	for _, item := range input.ManualTaxItems {
		summary.TaxPaymentsMinor += item.AmountMinor
	}

	for _, movement := range input.Movements {
		if movement.DeletedAtUTC != nil {
			continue
		}
		if movement.CurrencyCode != input.CurrencyCode {
			summary.OtherCurrencyMovementCount++
			continue
		}
		switch movement.MovementType {
		case SavingsMovementTypeDeposit:
			if movement.DepositOrigin != nil && *movement.DepositOrigin == SavingsDepositOriginExternal {
				summary.SavingsExternalDepositsMinor += movement.AmountMinor
			} else {
				summary.ToSavingsMinor += movement.AmountMinor
			}
		case SavingsMovementTypeWithdrawal:
			summary.SavingsWithdrawalsMinor += movement.AmountMinor
		}
	}

	if hasTax && taxSettings.CurrencyCode == input.CurrencyCode {
		summary.TaxSetAsideMinor = TaxSetAsideForMonth(taxSettings, input.MonthKey)
	}

	summary.FreeMinor = summary.IncomeMinor - summary.ExpensesMinor - summary.TaxSetAsideMinor - summary.ToSavingsMinor

	if len(ignoredFundings) > 0 {
		summary.Warnings = append(summary.Warnings, Warning{
			Code:    WarningCodeSavingsFundingIgnored,
			Message: "savings funding is set on non-expense entries and was ignored",
			Details: map[string]any{"entry_ids": ignoredFundings},
		})
	}
	if summary.OtherCurrencyEntryCount > 0 || summary.OtherCurrencyMovementCount > 0 {
		summary.Warnings = append(summary.Warnings, Warning{
			Code:    WarningCodeOtherCurrencyIgnored,
			Message: "entries or savings movements in other currencies were excluded from this report",
			Details: map[string]any{
				"currency_code":  input.CurrencyCode,
				"entry_count":    summary.OtherCurrencyEntryCount,
				"movement_count": summary.OtherCurrencyMovementCount,
			},
		})
	}

	return summary
}
