package cli

import (
	"boring-budget/internal/cli/output"
	"boring-budget/internal/domain"
	"boring-budget/internal/service"
	sqlitestore "boring-budget/internal/store/sqlite"
	"github.com/spf13/cobra"
)

func newBudgetService(opts *RootOptions) (*service.BudgetService, error) {
	if err := requireDB(opts); err != nil {
		return nil, err
	}
	return service.NewBudgetService(
		sqlitestore.NewBudgetRepo(opts.db),
		sqlitestore.NewEntryRepo(opts.db),
		sqlitestore.NewSavingsRepo(opts.db),
		service.WithBudgetDefaultCurrencyReader(sqlitestore.NewSettingsRepo(opts.db)),
	)
}

func NewTaxReserveCmd(opts *RootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tax-reserve",
		Short: "Track a tax reserve: monthly set-aside, payments drawn, shortfall warning",
	}

	configCmd := &cobra.Command{Use: "config", Short: "Tax reserve configuration"}
	configCmd.AddCommand(newTaxReserveConfigSetCmd(opts), newTaxReserveConfigShowCmd(opts))

	paymentCmd := &cobra.Command{Use: "payment", Short: "Manual tax reserve payment records"}
	paymentCmd.AddCommand(newTaxPaymentAddCmd(opts), newTaxPaymentListCmd(opts), newTaxPaymentDeleteCmd(opts))

	cmd.AddCommand(configCmd, paymentCmd, newTaxReserveShowCmd(opts))
	return cmd
}

func newTaxReserveConfigSetCmd(opts *RootOptions) *cobra.Command {
	var currency, setAsideRaw, startMonth, openingBalanceRaw, openingDate, categoryIDRaw, labelIDRaw, dueDates, estimateRaw string
	var clearOpening, clearCategory, clearLabel, clearEstimate, clearExtras bool
	var extraCategories []string
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Create or update the tax reserve configuration (only given flags change)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newBudgetService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			flags := cmd.Flags()
			amountCurrency, err := svc.TaxReserveCurrency(cmd.Context(), currency)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			input := service.TaxReserveConfigInput{}
			if flags.Changed("currency") {
				input.CurrencyCode = &currency
			}
			if flags.Changed("monthly-set-aside") {
				amount, err := parseNonNegativeMajor(setAsideRaw, amountCurrency)
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				input.MonthlySetAsideMinor = &amount
			}
			if flags.Changed("start-month") {
				input.StartMonth = &startMonth
			}
			openingChanged := flags.Changed("opening-balance") || flags.Changed("opening-date")
			if openingChanged && clearOpening {
				return printBudgetError(cmd, format, budgetInvalidArgument("--opening-balance/--opening-date and --clear-opening are mutually exclusive", nil))
			}
			if openingChanged {
				input.SetOpening = true
				if flags.Changed("opening-balance") {
					amount, err := parseNonNegativeMajor(openingBalanceRaw, amountCurrency)
					if err != nil {
						return printBudgetError(cmd, format, err)
					}
					input.OpeningBalanceMinor = &amount
				}
				input.OpeningDate = &openingDate
			}
			if clearOpening {
				input.SetOpening = true
			}
			if err := applyIDFlagPair(cmd, "category-id", "clear-category", categoryIDRaw, clearCategory, &input.SetCategory, &input.CategoryID); err != nil {
				return printBudgetError(cmd, format, err)
			}
			if err := applyIDFlagPair(cmd, "label-id", "clear-label", labelIDRaw, clearLabel, &input.SetLabel, &input.LabelID); err != nil {
				return printBudgetError(cmd, format, err)
			}
			if flags.Changed("due-dates") {
				input.DueDates = &dueDates
			}
			if flags.Changed("next-payment-estimate") && clearEstimate {
				return printBudgetError(cmd, format, budgetInvalidArgument("--next-payment-estimate and --clear-estimate are mutually exclusive", nil))
			}
			if flags.Changed("next-payment-estimate") {
				amount, err := domain.ParseMajorAmountToMinor(estimateRaw, amountCurrency)
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				input.SetEstimate = true
				input.EstimateMinor = &amount
			}
			if clearEstimate {
				input.SetEstimate = true
			}
			if flags.Changed("extra-payment-category") && clearExtras {
				return printBudgetError(cmd, format, budgetInvalidArgument("--extra-payment-category and --clear-extra-payment-categories are mutually exclusive", nil))
			}
			if flags.Changed("extra-payment-category") || clearExtras {
				extras := []domain.TaxPaymentCategory{}
				for _, raw := range extraCategories {
					extra, err := domain.ParseExtraPaymentCategory(raw)
					if err != nil {
						return printBudgetError(cmd, format, err)
					}
					extras = append(extras, extra)
				}
				input.ExtraPaymentCategories = &extras
			}
			settings, warnings, err := svc.ConfigureTaxReserve(cmd.Context(), input)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"tax_reserve": settings}, toWarningPayloads(warnings)))
		},
	}
	cmd.Flags().StringVar(&currency, "currency", "", "Reserve currency (default: settings default currency); changing it requires restating --monthly-set-aside and any opening/estimate")
	cmd.Flags().StringVar(&setAsideRaw, "monthly-set-aside", "", "Amount set aside each calendar month, major units")
	cmd.Flags().StringVar(&startMonth, "start-month", "", "First month with a set-aside (YYYY-MM)")
	cmd.Flags().StringVar(&openingBalanceRaw, "opening-balance", "", "Reserve balance on --opening-date, major units")
	cmd.Flags().StringVar(&openingDate, "opening-date", "", "Opening date (YYYY-MM-DD); replaces earlier set-asides and payments")
	cmd.Flags().BoolVar(&clearOpening, "clear-opening", false, "Remove the opening balance")
	cmd.Flags().StringVar(&categoryIDRaw, "category-id", "", "Category whose entries are tax payments (income = refund)")
	cmd.Flags().BoolVar(&clearCategory, "clear-category", false, "Remove the payment category")
	cmd.Flags().StringVar(&labelIDRaw, "label-id", "", "Optional label an entry must also carry to count as a tax payment")
	cmd.Flags().BoolVar(&clearLabel, "clear-label", false, "Remove the label filter")
	cmd.Flags().StringVar(&dueDates, "due-dates", "", "Comma separated MM-DD payment due dates (e.g. 01-20,04-20,07-20,10-20); empty clears")
	cmd.Flags().StringVar(&estimateRaw, "next-payment-estimate", "", "Projected next payment, major units (default: last payment amount)")
	cmd.Flags().BoolVar(&clearEstimate, "clear-estimate", false, "Remove the configured estimate")
	cmd.Flags().StringArrayVar(&extraCategories, "extra-payment-category", nil, "Extra payment category CATEGORY_ID[@YYYY-MM]: its entries count as tax payments (income = refund) from that month on, without the label filter; repeatable, replaces the list")
	cmd.Flags().BoolVar(&clearExtras, "clear-extra-payment-categories", false, "Remove every extra payment category")
	return cmd
}

func newTaxReserveConfigShowCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show the tax reserve configuration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newBudgetService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			settings, err := svc.GetTaxReserveSettings(cmd.Context())
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"tax_reserve": settings}, nil))
		},
	}
}

func newTaxReserveShowCmd(opts *RootOptions) *cobra.Command {
	var asOfRaw string
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show the tax reserve balance, projected next payment and shortfall warning",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newBudgetService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			asOf, err := parseAsOf(asOfRaw)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			status, warnings, err := svc.TaxReserveStatus(cmd.Context(), asOf)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"status": status}, toWarningPayloads(warnings)))
		},
	}
	cmd.Flags().StringVar(&asOfRaw, "as-of", "", "Status date (YYYY-MM-DD end of day or RFC3339); default now")
	return cmd
}

func newTaxPaymentAddCmd(opts *RootOptions) *cobra.Command {
	var amountRaw, currency, dateRaw, note, sourceRef string
	var refund bool
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Record a manual tax reserve payment (or a refund/credit with --refund)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newBudgetService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			amountCurrency, err := svc.TaxReserveCurrency(cmd.Context(), currency)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			amount, err := domain.ParseMajorAmountToMinor(amountRaw, amountCurrency)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			payment, err := svc.AddTaxPayment(cmd.Context(), amount, refund, currency, dateRaw, note, sourceRef)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"payment": payment}, nil))
		},
	}
	cmd.Flags().StringVar(&amountRaw, "amount", "", "Amount in major units (positive)")
	cmd.Flags().BoolVar(&refund, "refund", false, "Record a refund/credit that adds back to the reserve")
	cmd.Flags().StringVar(&currency, "currency", "", "Currency (must match the reserve currency)")
	cmd.Flags().StringVar(&dateRaw, "date", "", "Payment date (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&note, "note", "", "Optional note")
	cmd.Flags().StringVar(&sourceRef, "source-ref", "", "Optional external reference, unique among active payments")
	return cmd
}

func newTaxPaymentListCmd(opts *RootOptions) *cobra.Command {
	var fromRaw, toRaw string
	var includeDeleted bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List manual tax reserve payments",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newBudgetService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			fromUTC, err := normalizeListDateBound(fromRaw, false)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			toUTC, err := normalizeListDateBound(toRaw, true)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			payments, err := svc.ListTaxPayments(cmd.Context(), fromUTC, toUTC, includeDeleted)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"payments": payments}, nil))
		},
	}
	cmd.Flags().StringVar(&fromRaw, "from", "", "Start date (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "End date (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().BoolVar(&includeDeleted, "include-deleted", false, "Include soft-deleted payments")
	return cmd
}

func newTaxPaymentDeleteCmd(opts *RootOptions) *cobra.Command {
	var idRaw string
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Soft-delete a manual tax reserve payment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newBudgetService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			id, err := parsePositiveInt64(idRaw, "id")
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			payment, err := svc.DeleteTaxPayment(cmd.Context(), id)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"payment": payment}, nil))
		},
	}
	cmd.Flags().StringVar(&idRaw, "id", "", "Payment ID")
	return cmd
}

func applyIDFlagPair(cmd *cobra.Command, setFlag, clearFlag, raw string, clear bool, setField *bool, field **int64) error {
	changed := cmd.Flags().Changed(setFlag)
	if changed && clear {
		return budgetInvalidArgument("--"+setFlag+" and --"+clearFlag+" are mutually exclusive", nil)
	}
	if changed {
		id, err := parsePositiveInt64(raw, setFlag)
		if err != nil {
			return err
		}
		*setField = true
		*field = &id
	}
	if clear {
		*setField = true
		*field = nil
	}
	return nil
}
