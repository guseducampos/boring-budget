package cli

import (
	"strings"
	"time"

	"boring-budget/internal/cli/output"
	"boring-budget/internal/domain"
	"boring-budget/internal/service"
	sqlitestore "boring-budget/internal/store/sqlite"
	"github.com/spf13/cobra"
)

type savingsAccountListItem struct {
	domain.SavingsAccount
	Balance domain.SavingsAccountBalance `json:"balance"`
}

func newSavingsAccountService(opts *RootOptions) (*service.SavingsAccountService, error) {
	if err := requireDB(opts); err != nil {
		return nil, err
	}
	return service.NewSavingsAccountService(sqlitestore.NewSavingsRepo(opts.db))
}

func newSavingsAccountCmd(opts *RootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "account",
		Short: "Manage named savings accounts",
	}
	cmd.AddCommand(
		newSavingsAccountAddCmd(opts),
		newSavingsAccountListCmd(opts),
		newSavingsAccountRenameCmd(opts),
		newSavingsAccountUpdateCmd(opts),
		newSavingsAccountArchiveCmd(opts),
	)
	return cmd
}

func newSavingsAccountAddCmd(opts *RootOptions) *cobra.Command {
	var name, currency, bankAccountIDRaw, openingBalanceRaw, openingDateRaw string
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Create a savings account",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			req := service.SavingsAccountAddRequest{Name: name, CurrencyCode: currency, OpeningDate: openingDateRaw}
			if cmd.Flags().Changed("bank-account-id") {
				id, err := parsePositiveInt64(bankAccountIDRaw, "bank-account-id")
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				req.BankAccountID = &id
			}
			if cmd.Flags().Changed("opening-balance") {
				amount, err := parseNonNegativeMajor(openingBalanceRaw, currency)
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				req.OpeningBalanceMinor = &amount
			}
			account, err := svc.AddAccount(cmd.Context(), req)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"account": account}, nil))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Account name (unique among active accounts)")
	cmd.Flags().StringVar(&currency, "currency", defaultEntryCurrency, "ISO currency code of the account")
	cmd.Flags().StringVar(&bankAccountIDRaw, "bank-account-id", "", "Optional linked bank account ID")
	cmd.Flags().StringVar(&openingBalanceRaw, "opening-balance", "", "Optional opening balance in major units (requires --opening-date)")
	cmd.Flags().StringVar(&openingDateRaw, "opening-date", "", "Opening balance date (YYYY-MM-DD); only movements after it count")
	return cmd
}

func newSavingsAccountListCmd(opts *RootOptions) *cobra.Command {
	var includeArchived bool
	var asOfRaw string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List savings accounts with balances",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			asOf, err := parseAsOf(asOfRaw)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			views, err := svc.ListAccounts(cmd.Context(), includeArchived, asOf)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			items := make([]savingsAccountListItem, 0, len(views))
			for _, view := range views {
				items = append(items, savingsAccountListItem{SavingsAccount: view.Account, Balance: view.Balance})
			}
			data := map[string]any{"accounts": items}
			if !asOf.IsZero() {
				data["as_of_utc"] = asOf.Format(time.RFC3339Nano)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(data, nil))
		},
	}
	cmd.Flags().BoolVar(&includeArchived, "include-archived", false, "Include archived accounts")
	cmd.Flags().StringVar(&asOfRaw, "as-of", "", "Balance date (YYYY-MM-DD end of day or RFC3339); default now")
	return cmd
}

func newSavingsAccountRenameCmd(opts *RootOptions) *cobra.Command {
	var accountRef, name string
	cmd := &cobra.Command{
		Use:   "rename",
		Short: "Rename a savings account",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			account, err := svc.ResolveAccount(cmd.Context(), accountRef)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			updated, err := svc.UpdateAccount(cmd.Context(), domain.SavingsAccountUpdateInput{ID: account.ID, Name: &name})
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"account": updated}, nil))
		},
	}
	cmd.Flags().StringVar(&accountRef, "account", "", "Account ID or name")
	cmd.Flags().StringVar(&name, "name", "", "New name")
	return cmd
}

func newSavingsAccountUpdateCmd(opts *RootOptions) *cobra.Command {
	var accountRef, name, bankAccountIDRaw, openingBalanceRaw, openingDateRaw string
	var clearBankAccount, clearOpening bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update name, bank-account link or opening balance of a savings account",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			account, err := svc.ResolveAccount(cmd.Context(), accountRef)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			input := domain.SavingsAccountUpdateInput{ID: account.ID}
			if cmd.Flags().Changed("name") {
				input.Name = &name
			}
			if cmd.Flags().Changed("bank-account-id") && clearBankAccount {
				return printBudgetError(cmd, format, budgetInvalidArgument("--bank-account-id and --clear-bank-account are mutually exclusive", nil))
			}
			if cmd.Flags().Changed("bank-account-id") {
				id, err := parsePositiveInt64(bankAccountIDRaw, "bank-account-id")
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				input.SetBankAccount = true
				input.BankAccountID = &id
			}
			if clearBankAccount {
				input.SetBankAccount = true
			}
			openingChanged := cmd.Flags().Changed("opening-balance") || cmd.Flags().Changed("opening-date")
			if openingChanged && clearOpening {
				return printBudgetError(cmd, format, budgetInvalidArgument("--opening-balance/--opening-date and --clear-opening are mutually exclusive", nil))
			}
			if openingChanged {
				input.SetOpening = true
				if cmd.Flags().Changed("opening-balance") {
					amount, err := parseNonNegativeMajor(openingBalanceRaw, account.CurrencyCode)
					if err != nil {
						return printBudgetError(cmd, format, err)
					}
					input.OpeningBalanceMinor = &amount
				}
				input.OpeningDate = &openingDateRaw
			}
			if clearOpening {
				input.SetOpening = true
			}
			updated, err := svc.UpdateAccount(cmd.Context(), input)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"account": updated}, nil))
		},
	}
	cmd.Flags().StringVar(&accountRef, "account", "", "Account ID or name")
	cmd.Flags().StringVar(&name, "name", "", "New name")
	cmd.Flags().StringVar(&bankAccountIDRaw, "bank-account-id", "", "Link a bank account ID")
	cmd.Flags().BoolVar(&clearBankAccount, "clear-bank-account", false, "Remove the bank account link")
	cmd.Flags().StringVar(&openingBalanceRaw, "opening-balance", "", "Opening balance in major units (with --opening-date)")
	cmd.Flags().StringVar(&openingDateRaw, "opening-date", "", "Opening balance date (YYYY-MM-DD)")
	cmd.Flags().BoolVar(&clearOpening, "clear-opening", false, "Remove the opening balance")
	return cmd
}

func newSavingsAccountArchiveCmd(opts *RootOptions) *cobra.Command {
	var accountRef string
	cmd := &cobra.Command{
		Use:   "archive",
		Short: "Archive a savings account (movements are kept)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			account, err := svc.ResolveAccount(cmd.Context(), accountRef)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			archived, err := svc.ArchiveAccount(cmd.Context(), account.ID)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"account": archived}, nil))
		},
	}
	cmd.Flags().StringVar(&accountRef, "account", "", "Account ID or name")
	return cmd
}

func newSavingsMovementCmd(opts *RootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "movement",
		Short: "Manage savings account movements (deposit, withdrawal, valuation)",
	}
	cmd.AddCommand(
		newSavingsMovementAddCmd(opts),
		newSavingsMovementListCmd(opts),
		newSavingsMovementUpdateCmd(opts),
		newSavingsMovementDeleteCmd(opts),
	)
	return cmd
}

func newSavingsMovementAddCmd(opts *RootOptions) *cobra.Command {
	var accountRef, movementType, amountRaw, currency, dateRaw, origin, note, sourceRef, generalAccountIDRaw string
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Record a deposit, withdrawal or valuation on a savings account",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			account, err := svc.ResolveAccount(cmd.Context(), accountRef)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			amountCurrency := account.CurrencyCode
			if strings.TrimSpace(currency) != "" {
				amountCurrency = currency
			}
			normalizedType, err := domain.NormalizeSavingsMovementType(movementType)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			var amount int64
			if normalizedType == domain.SavingsMovementTypeValuation {
				amount, err = parseNonNegativeMajor(amountRaw, amountCurrency)
			} else {
				amount, err = domain.ParseMajorAmountToMinor(amountRaw, amountCurrency)
			}
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			input := domain.SavingsMovementAddInput{
				AccountID:       account.ID,
				MovementType:    normalizedType,
				DepositOrigin:   origin,
				AmountMinor:     amount,
				CurrencyCode:    currency,
				MovementDateUTC: dateRaw,
				Note:            note,
				SourceRef:       sourceRef,
			}
			if cmd.Flags().Changed("general-account-id") {
				id, err := parsePositiveInt64(generalAccountIDRaw, "general-account-id")
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				input.GeneralBankAccountID = &id
			}
			movement, err := svc.AddMovement(cmd.Context(), input)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"movement": movement}, nil))
		},
	}
	cmd.Flags().StringVar(&accountRef, "account", "", "Account ID or name")
	cmd.Flags().StringVar(&movementType, "type", "", "Movement type: deposit|withdrawal|valuation")
	cmd.Flags().StringVar(&amountRaw, "amount", "", "Amount in major units (valuation: account value, may be 0)")
	cmd.Flags().StringVar(&currency, "currency", "", "ISO currency code (defaults to the account currency; must match it)")
	cmd.Flags().StringVar(&dateRaw, "date", "", "Movement date (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&origin, "origin", "", "Deposit origin: transfer (default, counts as 'to savings') | external")
	cmd.Flags().StringVar(&note, "note", "", "Optional note")
	cmd.Flags().StringVar(&sourceRef, "source-ref", "", "Optional external reference (e.g. bank:<id>), unique among active movements")
	cmd.Flags().StringVar(&generalAccountIDRaw, "general-account-id", "", "Optional bank account on the other side of the transfer")
	return cmd
}

func newSavingsMovementListCmd(opts *RootOptions) *cobra.Command {
	var accountRef, movementType, fromRaw, toRaw, sourceRef string
	var includeDeleted bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List savings movements",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			filter := domain.SavingsMovementListFilter{MovementType: movementType, SourceRef: sourceRef, IncludeDeleted: includeDeleted}
			if strings.TrimSpace(accountRef) != "" {
				account, err := svc.ResolveAccount(cmd.Context(), accountRef)
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				filter.AccountID = &account.ID
			}
			if filter.DateFromUTC, err = normalizeListDateBound(fromRaw, false); err != nil {
				return printBudgetError(cmd, format, err)
			}
			if filter.DateToUTC, err = normalizeListDateBound(toRaw, true); err != nil {
				return printBudgetError(cmd, format, err)
			}
			movements, err := svc.ListMovements(cmd.Context(), filter)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"movements": movements}, nil))
		},
	}
	cmd.Flags().StringVar(&accountRef, "account", "", "Filter by account ID or name")
	cmd.Flags().StringVar(&movementType, "type", "", "Filter by type: deposit|withdrawal|valuation")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Start date (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "End date (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&sourceRef, "source-ref", "", "Filter by exact source reference")
	cmd.Flags().BoolVar(&includeDeleted, "include-deleted", false, "Include soft-deleted movements")
	return cmd
}

func newSavingsMovementUpdateCmd(opts *RootOptions) *cobra.Command {
	var idRaw, accountRef, movementType, amountRaw, dateRaw, origin, note, sourceRef, generalAccountIDRaw string
	var clearNote, clearSourceRef, clearGeneralAccount bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Edit a savings movement (previous values are kept in the audit trail)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			id, err := parsePositiveInt64(idRaw, "id")
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			input := domain.SavingsMovementUpdateInput{ID: id}
			if cmd.Flags().Changed("account") {
				account, err := svc.ResolveAccount(cmd.Context(), accountRef)
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				input.AccountID = &account.ID
			}
			if cmd.Flags().Changed("type") {
				input.MovementType = &movementType
			}
			if cmd.Flags().Changed("origin") {
				input.DepositOrigin = &origin
			}
			if cmd.Flags().Changed("amount") {
				current, err := svc.GetMovement(cmd.Context(), id)
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				amount, err := parseNonNegativeMajor(amountRaw, current.CurrencyCode)
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				input.AmountMinor = &amount
			}
			if cmd.Flags().Changed("date") {
				input.MovementDateUTC = &dateRaw
			}
			if err := applyStringFlagPair(cmd, "note", "clear-note", note, clearNote, &input.SetNote, &input.Note); err != nil {
				return printBudgetError(cmd, format, err)
			}
			if err := applyStringFlagPair(cmd, "source-ref", "clear-source-ref", sourceRef, clearSourceRef, &input.SetSourceRef, &input.SourceRef); err != nil {
				return printBudgetError(cmd, format, err)
			}
			if cmd.Flags().Changed("general-account-id") && clearGeneralAccount {
				return printBudgetError(cmd, format, budgetInvalidArgument("--general-account-id and --clear-general-account are mutually exclusive", nil))
			}
			if cmd.Flags().Changed("general-account-id") {
				bankID, err := parsePositiveInt64(generalAccountIDRaw, "general-account-id")
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				input.SetGeneralBankAccount = true
				input.GeneralBankAccountID = &bankID
			}
			if clearGeneralAccount {
				input.SetGeneralBankAccount = true
			}
			movement, err := svc.UpdateMovement(cmd.Context(), input)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"movement": movement}, nil))
		},
	}
	cmd.Flags().StringVar(&idRaw, "id", "", "Movement ID")
	cmd.Flags().StringVar(&accountRef, "account", "", "Move to account (ID or name; same currency)")
	cmd.Flags().StringVar(&movementType, "type", "", "New type: deposit|withdrawal|valuation")
	cmd.Flags().StringVar(&amountRaw, "amount", "", "New amount in major units")
	cmd.Flags().StringVar(&dateRaw, "date", "", "New date (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&origin, "origin", "", "Deposit origin: transfer|external")
	cmd.Flags().StringVar(&note, "note", "", "New note")
	cmd.Flags().BoolVar(&clearNote, "clear-note", false, "Remove the note")
	cmd.Flags().StringVar(&sourceRef, "source-ref", "", "New source reference")
	cmd.Flags().BoolVar(&clearSourceRef, "clear-source-ref", false, "Remove the source reference")
	cmd.Flags().StringVar(&generalAccountIDRaw, "general-account-id", "", "New bank account on the other side")
	cmd.Flags().BoolVar(&clearGeneralAccount, "clear-general-account", false, "Remove the other-side bank account")
	return cmd
}

func newSavingsMovementDeleteCmd(opts *RootOptions) *cobra.Command {
	var idRaw string
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Soft-delete a savings movement",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			id, err := parsePositiveInt64(idRaw, "id")
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			movement, err := svc.DeleteMovement(cmd.Context(), id)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"movement": movement}, nil))
		},
	}
	cmd.Flags().StringVar(&idRaw, "id", "", "Movement ID")
	return cmd
}

func newEntrySavingsFundingCmd(opts *RootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "savings-funding",
		Short: "Mark expense entries as paid from a savings account",
	}

	var entryIDRaw, accountRef, amountRaw, note string
	setCmd := &cobra.Command{
		Use:   "set",
		Short: "Set (or replace) the savings funding of an expense entry",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			entryID, err := parsePositiveInt64(entryIDRaw, "entry-id")
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			account, err := svc.ResolveAccount(cmd.Context(), accountRef)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			input := domain.EntrySavingsFundingSetInput{EntryID: entryID, AccountID: account.ID, Note: note}
			if cmd.Flags().Changed("amount") {
				amount, err := domain.ParseMajorAmountToMinor(amountRaw, account.CurrencyCode)
				if err != nil {
					return printBudgetError(cmd, format, err)
				}
				input.AmountMinor = &amount
			}
			funding, err := svc.SetEntryFunding(cmd.Context(), input)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"funding": funding}, nil))
		},
	}
	setCmd.Flags().StringVar(&entryIDRaw, "entry-id", "", "Expense entry ID")
	setCmd.Flags().StringVar(&accountRef, "account", "", "Savings account ID or name")
	setCmd.Flags().StringVar(&amountRaw, "amount", "", "Funded amount in major units (default: full entry amount)")
	setCmd.Flags().StringVar(&note, "note", "", "Optional note")

	var clearEntryIDRaw string
	clearCmd := &cobra.Command{
		Use:   "clear",
		Short: "Remove the savings funding of an entry",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := cmdOutputFormat(opts)
			svc, err := newSavingsAccountService(opts)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			entryID, err := parsePositiveInt64(clearEntryIDRaw, "entry-id")
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			funding, err := svc.ClearEntryFunding(cmd.Context(), entryID)
			if err != nil {
				return printBudgetError(cmd, format, err)
			}
			return output.Print(cmd.OutOrStdout(), format, output.NewSuccessEnvelope(map[string]any{"cleared": true, "funding": funding}, nil))
		},
	}
	clearCmd.Flags().StringVar(&clearEntryIDRaw, "entry-id", "", "Entry ID")

	cmd.AddCommand(setCmd, clearCmd)
	return cmd
}

// parseNonNegativeMajor parses a major-unit amount allowing zero.
func parseNonNegativeMajor(raw, currency string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, domain.ErrInvalidAmount
	}
	return domain.ParseMajorAmountToMinor(trimmed, currency)
}

// parseAsOf accepts YYYY-MM-DD (end of that UTC day) or RFC3339; empty = zero time.
func parseAsOf(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, nil
	}
	if day, err := time.Parse("2006-01-02", trimmed); err == nil {
		return day.UTC().AddDate(0, 0, 1).Add(-time.Nanosecond), nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, domain.ErrInvalidTransactionDate
}

func applyStringFlagPair(cmd *cobra.Command, setFlag, clearFlag, value string, clear bool, setField *bool, field **string) error {
	changed := cmd.Flags().Changed(setFlag)
	if changed && clear {
		return budgetInvalidArgument("--"+setFlag+" and --"+clearFlag+" are mutually exclusive", nil)
	}
	if changed {
		*setField = true
		copied := value
		*field = &copied
	}
	if clear {
		*setField = true
		*field = nil
	}
	return nil
}
