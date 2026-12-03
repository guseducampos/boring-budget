package cli

import (
	"fmt"
	"io"
	"strings"

	"boring-budget/internal/cli/output"
	"boring-budget/internal/reporting"
	"github.com/spf13/cobra"
)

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
			payload, err := reporting.BuildBudgetReportPayload(report)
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

func writeBudgetReportText(w io.Writer, p reporting.BudgetReportPayload, warnings []output.WarningPayload) error {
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
		if tr.Tracked && tr.BalanceMajor != nil {
			row("Balance", *tr.BalanceMajor)
		} else {
			row("Balance", "not tracked (reserve opens "+tr.TrackedFrom+")")
		}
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
	if len(p.SavingsAccounts) > 0 {
		b.WriteString("Savings accounts\n")
		for _, account := range p.SavingsAccounts {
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
