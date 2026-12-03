package cli

import (
	"fmt"
	"io"
	"strings"

	"boring-budget/internal/cli/output"
	"boring-budget/internal/domain"
	"boring-budget/internal/service"
	"github.com/spf13/cobra"
)

type budgetReportSummaryPayload struct {
	IncomeMajor      string `json:"income_major"`
	ExpensesMajor    string `json:"expenses_major"`
	TaxSetAsideMajor string `json:"tax_set_aside_major"`
	ToSavingsMajor   string `json:"to_savings_major"`
	FreeMajor        string `json:"free_major"`
}

type budgetReportOwnTransfersPayload struct {
	Count        int    `json:"count"`
	IncomeMajor  string `json:"income_major"`
	ExpenseMajor string `json:"expense_major"`
}

type budgetReportDetailsPayload struct {
	TotalSpendMajor              string                          `json:"total_spend_major"`
	SavingsFundedExpensesMajor   string                          `json:"savings_funded_expenses_major"`
	SavingsWithdrawalsMajor      string                          `json:"savings_withdrawals_major"`
	SavingsExternalDepositsMajor string                          `json:"savings_external_deposits_major"`
	TaxPaymentsMajor             string                          `json:"tax_payments_major"`
	OwnTransfers                 budgetReportOwnTransfersPayload `json:"own_transfers"`
	OtherCurrencyEntryCount      int                             `json:"other_currency_entry_count"`
	OtherCurrencyMovementCount   int                             `json:"other_currency_movement_count"`
}

type budgetReportTaxReservePayload struct {
	AsOfDate                  string  `json:"as_of_date"`
	BalanceMajor              string  `json:"balance_major"`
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
}

type budgetReportValuationPayload struct {
	DateUTC     string `json:"date_utc"`
	AmountMajor string `json:"amount_major"`
}

type budgetReportAccountPayload struct {
	ID                  int64                         `json:"id"`
	Name                string                        `json:"name"`
	Kind                string                        `json:"kind"`
	CurrencyCode        string                        `json:"currency_code"`
	OpeningDate         *string                       `json:"opening_date"`
	OpeningBalanceMajor string                        `json:"opening_balance_major"`
	DepositsMajor       string                        `json:"deposits_major"`
	WithdrawalsMajor    string                        `json:"withdrawals_major"`
	BalanceMajor        string                        `json:"balance_major"`
	LastValuation       *budgetReportValuationPayload `json:"last_valuation"`
}

type budgetReportPayload struct {
	Month          string                         `json:"month"`
	CurrencyCode   string                         `json:"currency_code"`
	FromUTC        string                         `json:"from_utc"`
	ToUTC          string                         `json:"to_utc"`
	Summary        budgetReportSummaryPayload     `json:"summary"`
	Details        budgetReportDetailsPayload     `json:"details"`
	TaxReserve     *budgetReportTaxReservePayload `json:"tax_reserve"`
	SavingsAccount []budgetReportAccountPayload   `json:"savings_accounts"`
}

func NewBudgetCmd(opts *RootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "budget",
		Short: "Budget model: monthly free-money report and settings",
	}
	configCmd := &cobra.Command{Use: "config", Short: "Budget model settings"}
	configCmd.AddCommand(newBudgetConfigSetCmd(opts), newBudgetConfigShowCmd(opts))
	cmd.AddCommand(configCmd, newBudgetReportCmd(opts))
	return cmd
}

func newBudgetConfigSetCmd(opts *RootOptions) *cobra.Command {
	var labelIDRaw string
	var clearLabel bool
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Set budget model settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newBudgetService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			var set bool
			var labelID *int64
			if err := applyIDFlagPair(cmd, "own-transfer-label-id", "clear-own-transfer-label", labelIDRaw, clearLabel, &set, &labelID); err != nil {
				return printBudgetError(cmd, format, err)
			}
			if !set {
				return printBudgetError(cmd, format, budgetInvalidArgument("nothing to change: use --own-transfer-label-id or --clear-own-transfer-label", nil))
			}
			settings, err := svc.SetOwnTransferLabel(cmd.Context(), labelID)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"budget_settings": settings}, nil))
		},
	}
	cmd.Flags().StringVar(&labelIDRaw, "own-transfer-label-id", "", "Label marking entries as transfers between own accounts (neither income nor expense)")
	cmd.Flags().BoolVar(&clearLabel, "clear-own-transfer-label", false, "Remove the own-transfer label")
	return cmd
}

func newBudgetConfigShowCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show budget model settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newBudgetService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			settings, err := svc.GetBudgetSettings(cmd.Context())
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"budget_settings": settings}, nil))
		},
	}
}

func newBudgetReportCmd(opts *RootOptions) *cobra.Command {
	var month, currency string
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Monthly budget: income - expenses - tax set-aside - to savings = free",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newBudgetService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			if strings.TrimSpace(month) == "" {
				return printBudgetError(cmd, format, budgetInvalidArgument("month is required (YYYY-MM)", map[string]any{"field": "month"}))
			}
			report, warnings, err := svc.MonthlyReport(cmd.Context(), month, currency)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			payload, err := buildBudgetReportPayload(report)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			envelope := output.NewSuccessEnvelope(payload, toWarningPayloads(warnings))
			if strings.EqualFold(strings.TrimSpace(format), output.FormatHuman) {
				output.SetProcessExitCodeFromEnvelope(envelope)
				return writeBudgetReportText(cmd.OutOrStdout(), payload, envelope.Warnings)
			}
			return output.Print(cmd.OutOrStdout(), format, envelope)
		},
	}
	cmd.Flags().StringVar(&month, "month", "", "Calendar month (YYYY-MM, UTC)")
	cmd.Flags().StringVar(&currency, "currency", "", "Report currency (default: tax reserve currency, else settings default)")
	return cmd
}

func buildBudgetReportPayload(report service.BudgetMonthlyReport) (budgetReportPayload, error) {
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
	payload := budgetReportPayload{
		Month:        report.MonthKey,
		CurrencyCode: cur,
		FromUTC:      report.FromUTC,
		ToUTC:        report.ToUTC,
		Summary: budgetReportSummaryPayload{
			IncomeMajor:      major(s.IncomeMinor),
			ExpensesMajor:    major(s.ExpensesMinor),
			TaxSetAsideMajor: major(s.TaxSetAsideMinor),
			ToSavingsMajor:   major(s.ToSavingsMinor),
			FreeMajor:        major(s.FreeMinor),
		},
		Details: budgetReportDetailsPayload{
			TotalSpendMajor:              major(s.TotalSpendMinor),
			SavingsFundedExpensesMajor:   major(s.SavingsFundedExpensesMinor),
			SavingsWithdrawalsMajor:      major(s.SavingsWithdrawalsMinor),
			SavingsExternalDepositsMajor: major(s.SavingsExternalDepositsMinor),
			TaxPaymentsMajor:             major(s.TaxPaymentsMinor),
			OwnTransfers: budgetReportOwnTransfersPayload{
				Count:        s.OwnTransferCount,
				IncomeMajor:  major(s.OwnTransferIncomeMinor),
				ExpenseMajor: major(s.OwnTransferExpenseMinor),
			},
			OtherCurrencyEntryCount:    s.OtherCurrencyEntryCount,
			OtherCurrencyMovementCount: s.OtherCurrencyMovementCount,
		},
		SavingsAccount: []budgetReportAccountPayload{},
	}
	if tr := report.TaxReserve; tr != nil {
		trPayload := &budgetReportTaxReservePayload{
			AsOfDate:            tr.AsOfDate,
			BalanceMajor:        major(tr.BalanceMinor),
			OpeningDate:         tr.OpeningDate,
			OpeningBalanceMajor: major(tr.OpeningBalanceMinor),
			MonthsAccrued:       tr.MonthsAccrued,
			SetAsideTotalMajor:  major(tr.SetAsideTotalMinor),
			PaymentsTotalMajor:  major(tr.PaymentsTotalMinor),
			ProjectionSource:    tr.ProjectionSource,
			NextDueDate:         tr.NextDueDate,
			Shortfall:           tr.Shortfall,
			ShortfallMajor:      major(tr.ShortfallMinor),
		}
		if tr.ProjectedNextPaymentMinor != nil {
			projected := major(*tr.ProjectedNextPaymentMinor)
			trPayload.ProjectedNextPaymentMajor = &projected
		}
		payload.TaxReserve = trPayload
	}
	for _, line := range report.Accounts {
		account := budgetReportAccountPayload{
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
			account.LastValuation = &budgetReportValuationPayload{DateUTC: v.DateUTC, AmountMajor: major(v.AmountMinor)}
		}
		payload.SavingsAccount = append(payload.SavingsAccount, account)
	}
	return payload, firstErr
}

func writeBudgetReportText(w io.Writer, p budgetReportPayload, warnings []output.WarningPayload) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Budget %s (%s)\n", p.Month, p.CurrencyCode)
	row := func(label, value string) { fmt.Fprintf(&b, "  %-32s %14s\n", label, value) }
	row("Income", p.Summary.IncomeMajor)
	row("Expenses", "-"+p.Summary.ExpensesMajor)
	row("Tax set-aside", "-"+p.Summary.TaxSetAsideMajor)
	row("To savings", "-"+p.Summary.ToSavingsMajor)
	row("Free", p.Summary.FreeMajor)
	b.WriteString("Details\n")
	row("Total spend", p.Details.TotalSpendMajor)
	row("Savings-funded expenses", p.Details.SavingsFundedExpensesMajor)
	row("Savings withdrawals", p.Details.SavingsWithdrawalsMajor)
	row("External savings deposits", p.Details.SavingsExternalDepositsMajor)
	row("Tax paid from reserve", p.Details.TaxPaymentsMajor)
	if p.Details.OwnTransfers.Count > 0 {
		row(fmt.Sprintf("Own transfers excluded (%d)", p.Details.OwnTransfers.Count), p.Details.OwnTransfers.IncomeMajor+" in / "+p.Details.OwnTransfers.ExpenseMajor+" out")
	}
	if tr := p.TaxReserve; tr != nil {
		fmt.Fprintf(&b, "Tax reserve (as of %s)\n", tr.AsOfDate)
		row("Balance", tr.BalanceMajor)
		if tr.ProjectedNextPaymentMajor != nil {
			row("Projected next payment", *tr.ProjectedNextPaymentMajor)
		}
		if tr.NextDueDate != nil {
			row("Next due date", *tr.NextDueDate)
		}
		if tr.Shortfall {
			row("SHORTFALL", tr.ShortfallMajor)
		}
	}
	if len(p.SavingsAccount) > 0 {
		b.WriteString("Savings accounts\n")
		for _, account := range p.SavingsAccount {
			valuation := ""
			if account.LastValuation != nil {
				valuation = fmt.Sprintf("  (valuation %s on %s)", account.LastValuation.AmountMajor, account.LastValuation.DateUTC[:10])
			}
			fmt.Fprintf(&b, "  %-32s %14s%s\n", account.Name, account.BalanceMajor, valuation)
		}
	}
	for _, warning := range warnings {
		fmt.Fprintf(&b, "warning[%s]: %s\n", warning.Code, warning.Message)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
