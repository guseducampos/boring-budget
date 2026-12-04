package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"boring-budget/internal/domain"
	"boring-budget/internal/reporting"
	"boring-budget/internal/service"
	sqlitestore "boring-budget/internal/store/sqlite"
)

// Savings accounts, movements, savings-funded expenses, tax reserve and the
// monthly budget report. Handlers mirror the CLI commands in
// internal/cli/savings_account.go, tax_reserve.go and budget.go.

const sourceRefMaxLength = 256

func accountRefSchema(description string) Schema {
	return Schema{"type": "string", "minLength": 1, "maxLength": domain.SavingsAccountNameMaxLength, "description": description + " Account ID (digits) or active account name."}
}

func accountNameSchema(description string) Schema {
	return Schema{"type": "string", "minLength": 1, "maxLength": domain.SavingsAccountNameMaxLength, "description": description}
}

func sourceRefSchema(description string) Schema {
	return Schema{"type": "string", "minLength": 1, "maxLength": sourceRefMaxLength, "description": description}
}

func nullableSourceRefSchema(description string) Schema {
	return Schema{"type": []string{"string", "null"}, "maxLength": sourceRefMaxLength, "description": description}
}

func nullableAmountSchema(description string) Schema {
	return Schema{"type": []string{"string", "null"}, "pattern": amountPattern, "description": description}
}

func nullableDateSchema(description string) Schema {
	return Schema{"type": []string{"string", "null"}, "pattern": `^[0-9]{4}-[0-9]{2}-[0-9]{2}$`, "description": description + " (YYYY-MM-DD), or null"}
}

func confirmSchema() Schema {
	return booleanSchema("Must be true to perform the change.")
}

func registerBudgetTools(r *Registry) {
	r.MustRegister(
		Tool{
			Name:        "savings_account_list",
			Title:       "List savings accounts",
			Description: "List savings accounts with derived balance (opening + deposits - withdrawals after the opening date) and last valuation. Mirrors `savings account list`.",
			InputSchema: objectSchema(map[string]Schema{
				"include_archived": booleanSchema("Include archived accounts. Default false."),
				"as_of":            dateSchema("Balance date; a bare date means end of that UTC day. Default now"),
			}),
			Annotations: readOnly(false),
			Handler:     typed(savingsAccountList),
		},
		Tool{
			Name:        "savings_account_show",
			Title:       "Show savings account",
			Description: "Show one savings account with its derived balance and its active movements.",
			InputSchema: objectSchema(map[string]Schema{
				"account": accountRefSchema("Savings account."),
				"as_of":   dateSchema("Balance date; a bare date means end of that UTC day. Default now"),
			}, "account"),
			Annotations: readOnly(false),
			Handler:     typed(savingsAccountShow),
		},
		Tool{
			Name:        "savings_account_add",
			Title:       "Add savings account",
			Description: "Create a savings account. opening_balance and opening_date go together; only movements after the opening date count. Mirrors `savings account add`.",
			InputSchema: objectSchema(map[string]Schema{
				"name":            accountNameSchema("Account name, unique case-insensitively among active accounts."),
				"currency":        currencySchema("ISO 4217 currency code of the account."),
				"bank_account_id": idSchema("Optional linked bank account ID."),
				"opening_balance": amountSchema("Optional opening balance in major units (requires opening_date)."),
				"opening_date":    dateSchema("Opening balance date"),
			}, "currency", "name"),
			Annotations: additiveWrite(false),
			Handler:     typed(savingsAccountAdd),
		},
		Tool{
			Name:        "savings_account_update",
			Title:       "Update savings account",
			Description: "Rename a savings account, change its bank-account link (null clears) or its opening balance (opening_balance + opening_date, both null clears). Currency is immutable. Mirrors `savings account rename|update`.",
			InputSchema: objectSchema(map[string]Schema{
				"account":         accountRefSchema("Savings account."),
				"name":            accountNameSchema("New name."),
				"bank_account_id": nullableIDSchema("New linked bank account ID, or null to clear."),
				"opening_balance": nullableAmountSchema("New opening balance in major units, or null to clear (with opening_date null)."),
				"opening_date":    nullableDateSchema("New opening date"),
			}, "account"),
			Annotations: additiveWrite(true),
			Handler:     typed(savingsAccountUpdate),
		},
		Tool{
			Name:        "savings_account_archive",
			Title:       "Archive savings account",
			Description: "Archive a savings account (movements are kept; no new movements accepted). Requires confirm: true. Mirrors `savings account archive`.",
			InputSchema: objectSchema(map[string]Schema{
				"account": accountRefSchema("Savings account."),
				"confirm": confirmSchema(),
			}, "account", "confirm"),
			Annotations: destructiveWrite(),
			Handler:     typed(savingsAccountArchive),
		},
		Tool{
			Name:        "savings_movement_list",
			Title:       "List savings movements",
			Description: "List savings movements ordered by date then ID. Mirrors `savings movement list`.",
			InputSchema: objectSchema(map[string]Schema{
				"account":         accountRefSchema("Filter by savings account."),
				"type":            enumSchema("Filter by movement type.", domain.SavingsMovementTypeDeposit, domain.SavingsMovementTypeWithdrawal, domain.SavingsMovementTypeValuation),
				"from":            dateSchema("Inclusive start date"),
				"to":              dateSchema("Inclusive end date; a bare date covers the whole day"),
				"source_ref":      sourceRefSchema("Filter by exact source reference."),
				"include_deleted": booleanSchema("Include soft-deleted movements. Default false."),
			}),
			Annotations: readOnly(false),
			Handler:     typed(savingsMovementList),
		},
		Tool{
			Name:        "savings_movement_add",
			Title:       "Add savings movement",
			Description: "Record a deposit, withdrawal or valuation on a savings account. Valuations never change the balance. source_ref is unique among active movements (CONFLICT on duplicates), so imports can be idempotent. Mirrors `savings movement add`.",
			InputSchema: objectSchema(map[string]Schema{
				"account":            accountRefSchema("Savings account."),
				"type":               enumSchema("Movement type.", domain.SavingsMovementTypeDeposit, domain.SavingsMovementTypeWithdrawal, domain.SavingsMovementTypeValuation),
				"amount":             amountSchema("Amount in major units (valuation: account value, may be 0)."),
				"currency":           currencySchema("Optional; must equal the account currency."),
				"date":               dateSchema("Movement date"),
				"origin":             enumSchema("Deposit origin. Default transfer (counts as to-savings in the budget report).", domain.SavingsDepositOriginTransfer, domain.SavingsDepositOriginExternal),
				"note":               noteSchema("Optional note."),
				"source_ref":         sourceRefSchema("Optional external reference, e.g. bank:<id>."),
				"general_account_id": idSchema("Optional bank account on the other side of the transfer."),
			}, "account", "amount", "date", "type"),
			Annotations: additiveWrite(false),
			Handler:     typed(savingsMovementAdd),
		},
		Tool{
			Name:        "savings_movement_update",
			Title:       "Edit savings movement",
			Description: "Edit a savings movement in place; previous values are kept in the audit trail. Omitted fields stay unchanged; null clears note, source_ref or general_account_id. Requires confirm: true. Mirrors `savings movement update`.",
			InputSchema: objectSchema(map[string]Schema{
				"id":                 idSchema("Movement ID."),
				"confirm":            confirmSchema(),
				"account":            accountRefSchema("Move to this account (same currency)."),
				"type":               enumSchema("New movement type.", domain.SavingsMovementTypeDeposit, domain.SavingsMovementTypeWithdrawal, domain.SavingsMovementTypeValuation),
				"amount":             amountSchema("New amount in major units."),
				"date":               dateSchema("New movement date"),
				"origin":             enumSchema("New deposit origin.", domain.SavingsDepositOriginTransfer, domain.SavingsDepositOriginExternal),
				"note":               nullableNoteSchema("New note, or null to clear."),
				"source_ref":         nullableSourceRefSchema("New source reference, or null to clear."),
				"general_account_id": nullableIDSchema("New other-side bank account ID, or null to clear."),
			}, "confirm", "id"),
			Annotations: destructiveWrite(),
			Handler:     typed(savingsMovementUpdate),
		},
		Tool{
			Name:        "savings_movement_delete",
			Title:       "Delete savings movement",
			Description: "Soft-delete a savings movement (kept for audit). Requires confirm: true. Mirrors `savings movement delete`.",
			InputSchema: objectSchema(map[string]Schema{
				"id":      idSchema("Movement ID."),
				"confirm": confirmSchema(),
			}, "confirm", "id"),
			Annotations: destructiveWrite(),
			Handler:     typed(savingsMovementDelete),
		},
		Tool{
			Name:        "entry_savings_funding_set",
			Title:       "Mark expense as paid from savings",
			Description: "Mark an expense entry as paid (fully, or amount) from a savings account; replaces any previous funding. Counts in total spend but not in budget expenses. Does not change the account balance: record the withdrawal movement too. Mirrors `entry savings-funding set`.",
			InputSchema: objectSchema(map[string]Schema{
				"entry_id": idSchema("Expense entry ID."),
				"account":  accountRefSchema("Savings account (same currency as the entry)."),
				"amount":   amountSchema("Funded amount in major units; default the full entry amount."),
				"note":     noteSchema("Optional note."),
			}, "account", "entry_id"),
			Annotations: additiveWrite(true),
			Handler:     typed(entrySavingsFundingSet),
		},
		Tool{
			Name:        "entry_savings_funding_clear",
			Title:       "Clear savings funding",
			Description: "Remove the savings funding of an entry. Requires confirm: true. Mirrors `entry savings-funding clear`.",
			InputSchema: objectSchema(map[string]Schema{
				"entry_id": idSchema("Entry ID."),
				"confirm":  confirmSchema(),
			}, "confirm", "entry_id"),
			Annotations: destructiveWrite(),
			Handler:     typed(entrySavingsFundingClear),
		},
		Tool{
			Name:        "tax_reserve_show",
			Title:       "Tax reserve status",
			Description: "Tax reserve balance (opening + monthly set-aside - payments + refunds), projected next payment, next due date and TAX_RESERVE_SHORTFALL warning. Payments are entries in the payment category (with the label filter), entries in each extra payment category dated in its from_month or later, and manual records; with extra categories configured, entry payments carry category_id and the status echoes payment_category_id and extra_payment_categories. Before the reserve is tracked (as_of before opening_date, or before start_month without an opening) status is \"not_tracked\" (tracked: false, tracked_from = first tracked day): balance_minor is null and there is no shortfall. Mirrors `tax-reserve show`.",
			InputSchema: objectSchema(map[string]Schema{
				"as_of": dateSchema("Status date; a bare date means end of that UTC day. Default now"),
			}),
			Annotations: readOnly(false),
			Handler:     typed(taxReserveShow),
		},
		Tool{
			Name:        "tax_reserve_config_show",
			Title:       "Tax reserve configuration",
			Description: "Show the tax reserve configuration. Mirrors `tax-reserve config show`.",
			InputSchema: objectSchema(nil),
			Annotations: readOnly(false),
			Handler:     typed(taxReserveConfigShow),
		},
		Tool{
			Name:        "tax_reserve_config_set",
			Title:       "Configure tax reserve",
			Description: "Create or update the tax reserve configuration; only given fields change, null clears optional fields. First call needs monthly_set_aside and start_month. extra_payment_categories adds more payment categories, each counted from an optional from_month (e.g. a second tax that the reserve starts paying in a later month); it replaces the whole list. Mirrors `tax-reserve config set`.",
			InputSchema: objectSchema(map[string]Schema{
				"currency":              currencySchema("Reserve currency (default: settings default currency)."),
				"monthly_set_aside":     amountSchema("Amount set aside each calendar month, major units."),
				"start_month":           monthSchema("First month with a set-aside"),
				"opening_balance":       nullableAmountSchema("Reserve balance on opening_date, or null to clear (with opening_date null)."),
				"opening_date":          nullableDateSchema("Opening date; replaces earlier set-asides and payments"),
				"category_id":           nullableIDSchema("Category whose entries are tax payments (income = refund), or null."),
				"label_id":              nullableIDSchema("Label an entry must also carry to count as a tax payment, or null."),
				"due_dates":             Schema{"type": "array", "items": Schema{"type": "string", "pattern": `^[0-9]{2}-[0-9]{2}$`}, "maxItems": 24, "description": "Payment due dates as MM-DD; [] clears."},
				"next_payment_estimate": nullableAmountSchema("Projected next payment in major units, or null to use the last payment."),
				"extra_payment_categories": Schema{
					"type":     "array",
					"maxItems": 16,
					"items": objectSchema(map[string]Schema{
						"category_id": idSchema("Extra category whose entries are tax payments (income = refund); the label filter does not apply."),
						"from_month":  Schema{"type": []string{"string", "null"}, "pattern": monthPattern, "description": "First month (YYYY-MM, UTC) whose entries count; null = every month the reserve counts."},
					}, "category_id"),
					"description": "Replaces the extra payment categories; [] clears. Omit to keep them.",
				},
			}),
			Annotations: additiveWrite(true),
			Handler:     typed(taxReserveConfigSet),
		},
		Tool{
			Name:        "tax_payment_add",
			Title:       "Add tax reserve payment",
			Description: "Record a manual tax reserve payment, or a refund/credit with refund: true (adds back). Mirrors `tax-reserve payment add`.",
			InputSchema: objectSchema(map[string]Schema{
				"amount":     amountSchema("Positive amount in major units."),
				"refund":     booleanSchema("Record a refund/credit. Default false."),
				"currency":   currencySchema("Optional; must equal the reserve currency."),
				"date":       dateSchema("Payment date"),
				"note":       noteSchema("Optional note."),
				"source_ref": sourceRefSchema("Optional external reference, unique among active payments."),
			}, "amount", "date"),
			Annotations: additiveWrite(false),
			Handler:     typed(taxPaymentAdd),
		},
		Tool{
			Name:        "tax_payment_list",
			Title:       "List tax reserve payments",
			Description: "List manual tax reserve payment records. Mirrors `tax-reserve payment list`.",
			InputSchema: objectSchema(map[string]Schema{
				"from":            dateSchema("Inclusive start date"),
				"to":              dateSchema("Inclusive end date"),
				"include_deleted": booleanSchema("Include soft-deleted payments. Default false."),
			}),
			Annotations: readOnly(false),
			Handler:     typed(taxPaymentList),
		},
		Tool{
			Name:        "tax_payment_delete",
			Title:       "Delete tax reserve payment",
			Description: "Soft-delete a manual tax reserve payment. Requires confirm: true. Mirrors `tax-reserve payment delete`.",
			InputSchema: objectSchema(map[string]Schema{
				"id":      idSchema("Payment ID."),
				"confirm": confirmSchema(),
			}, "confirm", "id"),
			Annotations: destructiveWrite(),
			Handler:     typed(taxPaymentDelete),
		},
		Tool{
			Name:        "budget_config_show",
			Title:       "Budget settings",
			Description: "Show budget model settings. Mirrors `budget config show`.",
			InputSchema: objectSchema(nil),
			Annotations: readOnly(false),
			Handler:     typed(budgetConfigShow),
		},
		Tool{
			Name:        "budget_config_set",
			Title:       "Set budget settings",
			Description: "Set (or clear with null) the label that marks entries as transfers between own accounts (neither income nor expense). Mirrors `budget config set`.",
			InputSchema: objectSchema(map[string]Schema{
				"own_transfer_label_id": nullableIDSchema("Own-transfer label ID, or null to clear."),
			}, "own_transfer_label_id"),
			Annotations: additiveWrite(true),
			Handler:     typed(budgetConfigSet),
		},
		Tool{
			Name:        "report_budget",
			Title:       "Monthly budget report",
			Description: "Monthly budget for one calendar month and currency: income - expenses - tax set-aside - to savings = free, with savings-funded expenses, withdrawals, tax payments (entries in the payment category and, from their from_month, in the extra payment categories; never expenses), tax reserve status and per-account balances. A month ending before the reserve is tracked (before opening_date, or before start_month without an opening) has tax_reserve.status \"not_tracked\" (tracked: false, tracked_from set): balance_major null, no shortfall or TAX_RESERVE_SHORTFALL warning; its tax payments still show in details. Amounts are *_major strings. Mirrors `budget report`.",
			InputSchema: objectSchema(map[string]Schema{
				"month":    monthSchema("Calendar month (UTC)"),
				"currency": currencySchema("Report currency (default: tax reserve currency, else settings default)."),
			}, "month"),
			Annotations: readOnly(false),
			Handler:     typed(reportBudget),
		},
	)
}

func newSavingsAccountService(env *Env) (*service.SavingsAccountService, error) {
	svc, err := service.NewSavingsAccountService(sqlitestore.NewSavingsRepo(env.DB))
	if err != nil {
		return nil, fmt.Errorf("savings account service init: %w", err)
	}
	return svc, nil
}

func newBudgetService(env *Env) (*service.BudgetService, error) {
	svc, err := service.NewBudgetService(
		sqlitestore.NewBudgetRepo(env.DB),
		sqlitestore.NewEntryRepo(env.DB),
		sqlitestore.NewSavingsRepo(env.DB),
		service.WithBudgetDefaultCurrencyReader(sqlitestore.NewSettingsRepo(env.DB)),
	)
	if err != nil {
		return nil, fmt.Errorf("budget service init: %w", err)
	}
	return svc, nil
}

// parseAsOf mirrors the CLI: a bare date is the end of that UTC day; empty is
// the zero time (services default it to now).
func parseAsOf(raw string) (time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, nil
	}
	if day, err := time.Parse("2006-01-02", value); err == nil {
		return day.UTC().AddDate(0, 0, 1).Add(-time.Nanosecond), nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, invalidArgument("as_of", "as_of must be RFC3339 or YYYY-MM-DD")
}

func parseMajor(field, raw, currency string) (int64, error) {
	amount, err := domain.ParseMajorAmountToMinor(raw, currency)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", field, err)
	}
	return amount, nil
}

type savingsAccountListArgs struct {
	IncludeArchived bool   `json:"include_archived"`
	AsOf            string `json:"as_of"`
}

func savingsAccountList(ctx context.Context, env *Env, args savingsAccountListArgs) (Result, error) {
	asOf, err := parseAsOf(args.AsOf)
	if err != nil {
		return Result{}, err
	}
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	items, err := svc.ListAccounts(ctx, args.IncludeArchived, asOf)
	if err != nil {
		return Result{}, err
	}
	data := map[string]any{"accounts": items}
	if !asOf.IsZero() {
		data["as_of_utc"] = asOf.Format(time.RFC3339Nano)
	}
	return Result{Data: data}, nil
}

type savingsAccountShowArgs struct {
	Account string `json:"account"`
	AsOf    string `json:"as_of"`
}

func savingsAccountShow(ctx context.Context, env *Env, args savingsAccountShowArgs) (Result, error) {
	asOf, err := parseAsOf(args.AsOf)
	if err != nil {
		return Result{}, err
	}
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	account, err := svc.ResolveAccount(ctx, args.Account)
	if err != nil {
		return Result{}, err
	}
	items, err := svc.ListAccounts(ctx, true, asOf)
	if err != nil {
		return Result{}, err
	}
	var item *domain.SavingsAccountListItem
	for i := range items {
		if items[i].ID == account.ID {
			item = &items[i]
			break
		}
	}
	if item == nil {
		return Result{}, domain.ErrSavingsAccountNotFound
	}
	movements, err := svc.ListMovements(ctx, domain.SavingsMovementListFilter{AccountID: &account.ID})
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"account": item, "movements": movements}}, nil
}

type savingsAccountAddArgs struct {
	Name           string `json:"name"`
	Currency       string `json:"currency"`
	BankAccountID  int64  `json:"bank_account_id"`
	OpeningBalance string `json:"opening_balance"`
	OpeningDate    string `json:"opening_date"`
}

func savingsAccountAdd(ctx context.Context, env *Env, args savingsAccountAddArgs) (Result, error) {
	req := service.SavingsAccountAddRequest{
		Name:          args.Name,
		CurrencyCode:  args.Currency,
		BankAccountID: optionalID(args.BankAccountID),
		OpeningDate:   args.OpeningDate,
	}
	if args.OpeningBalance != "" {
		amount, err := parseMajor("opening_balance", args.OpeningBalance, args.Currency)
		if err != nil {
			return Result{}, err
		}
		req.OpeningBalanceMinor = &amount
	}
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	account, err := svc.AddAccount(ctx, req)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"account": account}}, nil
}

type savingsAccountUpdateArgs struct {
	Account        string           `json:"account"`
	Name           Optional[string] `json:"name"`
	BankAccountID  Optional[int64]  `json:"bank_account_id"`
	OpeningBalance Optional[string] `json:"opening_balance"`
	OpeningDate    Optional[string] `json:"opening_date"`
}

func savingsAccountUpdate(ctx context.Context, env *Env, args savingsAccountUpdateArgs) (Result, error) {
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	account, err := svc.ResolveAccount(ctx, args.Account)
	if err != nil {
		return Result{}, err
	}
	input := domain.SavingsAccountUpdateInput{ID: account.ID}
	if args.Name.Set && !args.Name.Null {
		input.Name = &args.Name.Value
	}
	if args.BankAccountID.Set {
		input.SetBankAccount = true
		if !args.BankAccountID.Null {
			input.BankAccountID = &args.BankAccountID.Value
		}
	}
	if args.OpeningBalance.Set || args.OpeningDate.Set {
		input.SetOpening = true
		if args.OpeningBalance.Set && !args.OpeningBalance.Null {
			amount, err := parseMajor("opening_balance", args.OpeningBalance.Value, account.CurrencyCode)
			if err != nil {
				return Result{}, err
			}
			input.OpeningBalanceMinor = &amount
		}
		if args.OpeningDate.Set && !args.OpeningDate.Null {
			input.OpeningDate = &args.OpeningDate.Value
		}
	}
	updated, err := svc.UpdateAccount(ctx, input)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"account": updated}}, nil
}

type accountConfirmArgs struct {
	Account string `json:"account"`
	Confirm bool   `json:"confirm"`
}

func savingsAccountArchive(ctx context.Context, env *Env, args accountConfirmArgs) (Result, error) {
	if !args.Confirm {
		return Result{}, invalidArgument("confirm", "savings_account_archive requires confirm: true")
	}
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	account, err := svc.ResolveAccount(ctx, args.Account)
	if err != nil {
		return Result{}, err
	}
	archived, err := svc.ArchiveAccount(ctx, account.ID)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"account": archived}}, nil
}

type savingsMovementListArgs struct {
	Account        string `json:"account"`
	Type           string `json:"type"`
	From           string `json:"from"`
	To             string `json:"to"`
	SourceRef      string `json:"source_ref"`
	IncludeDeleted bool   `json:"include_deleted"`
}

func savingsMovementList(ctx context.Context, env *Env, args savingsMovementListArgs) (Result, error) {
	fromUTC, err := normalizeDateBound(args.From, "from", false)
	if err != nil {
		return Result{}, err
	}
	toUTC, err := normalizeDateBound(args.To, "to", true)
	if err != nil {
		return Result{}, err
	}
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	filter := domain.SavingsMovementListFilter{
		MovementType:   args.Type,
		DateFromUTC:    fromUTC,
		DateToUTC:      toUTC,
		SourceRef:      args.SourceRef,
		IncludeDeleted: args.IncludeDeleted,
	}
	if args.Account != "" {
		account, err := svc.ResolveAccount(ctx, args.Account)
		if err != nil {
			return Result{}, err
		}
		filter.AccountID = &account.ID
	}
	movements, err := svc.ListMovements(ctx, filter)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"movements": movements}}, nil
}

type savingsMovementAddArgs struct {
	Account          string `json:"account"`
	Type             string `json:"type"`
	Amount           string `json:"amount"`
	Currency         string `json:"currency"`
	Date             string `json:"date"`
	Origin           string `json:"origin"`
	Note             string `json:"note"`
	SourceRef        string `json:"source_ref"`
	GeneralAccountID int64  `json:"general_account_id"`
}

func savingsMovementAdd(ctx context.Context, env *Env, args savingsMovementAddArgs) (Result, error) {
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	account, err := svc.ResolveAccount(ctx, args.Account)
	if err != nil {
		return Result{}, err
	}
	amountCurrency := account.CurrencyCode
	if args.Currency != "" {
		amountCurrency = args.Currency
	}
	amount, err := parseMajor("amount", args.Amount, amountCurrency)
	if err != nil {
		return Result{}, err
	}
	movement, err := svc.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID:            account.ID,
		MovementType:         args.Type,
		DepositOrigin:        args.Origin,
		AmountMinor:          amount,
		CurrencyCode:         args.Currency,
		MovementDateUTC:      args.Date,
		Note:                 args.Note,
		SourceRef:            args.SourceRef,
		GeneralBankAccountID: optionalID(args.GeneralAccountID),
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"movement": movement}}, nil
}

type savingsMovementUpdateArgs struct {
	ID               int64            `json:"id"`
	Confirm          bool             `json:"confirm"`
	Account          string           `json:"account"`
	Type             string           `json:"type"`
	Amount           string           `json:"amount"`
	Date             string           `json:"date"`
	Origin           string           `json:"origin"`
	Note             Optional[string] `json:"note"`
	SourceRef        Optional[string] `json:"source_ref"`
	GeneralAccountID Optional[int64]  `json:"general_account_id"`
}

func savingsMovementUpdate(ctx context.Context, env *Env, args savingsMovementUpdateArgs) (Result, error) {
	if !args.Confirm {
		return Result{}, invalidArgument("confirm", "savings_movement_update requires confirm: true")
	}
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	input := domain.SavingsMovementUpdateInput{ID: args.ID}
	if args.Account != "" {
		account, err := svc.ResolveAccount(ctx, args.Account)
		if err != nil {
			return Result{}, err
		}
		input.AccountID = &account.ID
	}
	if args.Type != "" {
		input.MovementType = &args.Type
	}
	if args.Origin != "" {
		input.DepositOrigin = &args.Origin
	}
	if args.Amount != "" {
		current, err := svc.GetMovement(ctx, args.ID)
		if err != nil {
			return Result{}, err
		}
		amount, err := parseMajor("amount", args.Amount, current.CurrencyCode)
		if err != nil {
			return Result{}, err
		}
		input.AmountMinor = &amount
	}
	if args.Date != "" {
		input.MovementDateUTC = &args.Date
	}
	if args.Note.Set {
		input.SetNote = true
		if !args.Note.Null {
			input.Note = &args.Note.Value
		}
	}
	if args.SourceRef.Set {
		input.SetSourceRef = true
		if !args.SourceRef.Null {
			input.SourceRef = &args.SourceRef.Value
		}
	}
	if args.GeneralAccountID.Set {
		input.SetGeneralBankAccount = true
		if !args.GeneralAccountID.Null {
			input.GeneralBankAccountID = &args.GeneralAccountID.Value
		}
	}
	movement, err := svc.UpdateMovement(ctx, input)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"movement": movement}}, nil
}

type idConfirmArgs struct {
	ID      int64 `json:"id"`
	Confirm bool  `json:"confirm"`
}

func savingsMovementDelete(ctx context.Context, env *Env, args idConfirmArgs) (Result, error) {
	if !args.Confirm {
		return Result{}, invalidArgument("confirm", "savings_movement_delete requires confirm: true")
	}
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	movement, err := svc.DeleteMovement(ctx, args.ID)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"movement": movement}}, nil
}

type entrySavingsFundingSetArgs struct {
	EntryID int64  `json:"entry_id"`
	Account string `json:"account"`
	Amount  string `json:"amount"`
	Note    string `json:"note"`
}

func entrySavingsFundingSet(ctx context.Context, env *Env, args entrySavingsFundingSetArgs) (Result, error) {
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	account, err := svc.ResolveAccount(ctx, args.Account)
	if err != nil {
		return Result{}, err
	}
	input := domain.EntrySavingsFundingSetInput{EntryID: args.EntryID, AccountID: account.ID, Note: args.Note}
	if args.Amount != "" {
		amount, err := parseMajor("amount", args.Amount, account.CurrencyCode)
		if err != nil {
			return Result{}, err
		}
		input.AmountMinor = &amount
	}
	funding, err := svc.SetEntryFunding(ctx, input)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"funding": funding}}, nil
}

type entryConfirmArgs struct {
	EntryID int64 `json:"entry_id"`
	Confirm bool  `json:"confirm"`
}

func entrySavingsFundingClear(ctx context.Context, env *Env, args entryConfirmArgs) (Result, error) {
	if !args.Confirm {
		return Result{}, invalidArgument("confirm", "entry_savings_funding_clear requires confirm: true")
	}
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return Result{}, err
	}
	funding, err := svc.ClearEntryFunding(ctx, args.EntryID)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"cleared": true, "funding": funding}}, nil
}

type asOfArgs struct {
	AsOf string `json:"as_of"`
}

func taxReserveShow(ctx context.Context, env *Env, args asOfArgs) (Result, error) {
	asOf, err := parseAsOf(args.AsOf)
	if err != nil {
		return Result{}, err
	}
	svc, err := newBudgetService(env)
	if err != nil {
		return Result{}, err
	}
	status, warnings, err := svc.TaxReserveStatus(ctx, asOf)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"status": status}, Warnings: toWarnings(warnings)}, nil
}

type noArgs struct{}

func taxReserveConfigShow(ctx context.Context, env *Env, _ noArgs) (Result, error) {
	svc, err := newBudgetService(env)
	if err != nil {
		return Result{}, err
	}
	settings, err := svc.GetTaxReserveSettings(ctx)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"tax_reserve": settings}}, nil
}

type taxReserveConfigSetArgs struct {
	Currency            string           `json:"currency"`
	MonthlySetAside     string           `json:"monthly_set_aside"`
	StartMonth          string           `json:"start_month"`
	OpeningBalance      Optional[string] `json:"opening_balance"`
	OpeningDate         Optional[string] `json:"opening_date"`
	CategoryID          Optional[int64]  `json:"category_id"`
	LabelID             Optional[int64]  `json:"label_id"`
	DueDates            *[]string        `json:"due_dates"`
	NextPaymentEstimate Optional[string] `json:"next_payment_estimate"`
	// ExtraPaymentCategories, when given, replaces the list ([] clears).
	ExtraPaymentCategories *[]domain.TaxPaymentCategory `json:"extra_payment_categories"`
}

func taxReserveConfigSet(ctx context.Context, env *Env, args taxReserveConfigSetArgs) (Result, error) {
	svc, err := newBudgetService(env)
	if err != nil {
		return Result{}, err
	}
	currency, err := svc.TaxReserveCurrency(ctx, args.Currency)
	if err != nil {
		return Result{}, err
	}
	input := service.TaxReserveConfigInput{}
	if args.Currency != "" {
		input.CurrencyCode = &args.Currency
	}
	if args.MonthlySetAside != "" {
		amount, err := parseMajor("monthly_set_aside", args.MonthlySetAside, currency)
		if err != nil {
			return Result{}, err
		}
		input.MonthlySetAsideMinor = &amount
	}
	if args.StartMonth != "" {
		input.StartMonth = &args.StartMonth
	}
	if args.OpeningBalance.Set || args.OpeningDate.Set {
		input.SetOpening = true
		if args.OpeningBalance.Set && !args.OpeningBalance.Null {
			amount, err := parseMajor("opening_balance", args.OpeningBalance.Value, currency)
			if err != nil {
				return Result{}, err
			}
			input.OpeningBalanceMinor = &amount
		}
		if args.OpeningDate.Set && !args.OpeningDate.Null {
			input.OpeningDate = &args.OpeningDate.Value
		}
	}
	if args.CategoryID.Set {
		input.SetCategory = true
		if !args.CategoryID.Null {
			input.CategoryID = &args.CategoryID.Value
		}
	}
	if args.LabelID.Set {
		input.SetLabel = true
		if !args.LabelID.Null {
			input.LabelID = &args.LabelID.Value
		}
	}
	if args.DueDates != nil {
		joined := strings.Join(*args.DueDates, ",")
		input.DueDates = &joined
	}
	if args.NextPaymentEstimate.Set {
		input.SetEstimate = true
		if !args.NextPaymentEstimate.Null {
			amount, err := parseMajor("next_payment_estimate", args.NextPaymentEstimate.Value, currency)
			if err != nil {
				return Result{}, err
			}
			input.EstimateMinor = &amount
		}
	}
	if args.ExtraPaymentCategories != nil {
		extras := append([]domain.TaxPaymentCategory{}, *args.ExtraPaymentCategories...)
		input.ExtraPaymentCategories = &extras
	}
	settings, warnings, err := svc.ConfigureTaxReserve(ctx, input)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"tax_reserve": settings}, Warnings: toWarnings(warnings)}, nil
}

type taxPaymentAddArgs struct {
	Amount    string `json:"amount"`
	Refund    bool   `json:"refund"`
	Currency  string `json:"currency"`
	Date      string `json:"date"`
	Note      string `json:"note"`
	SourceRef string `json:"source_ref"`
}

func taxPaymentAdd(ctx context.Context, env *Env, args taxPaymentAddArgs) (Result, error) {
	svc, err := newBudgetService(env)
	if err != nil {
		return Result{}, err
	}
	currency, err := svc.TaxReserveCurrency(ctx, args.Currency)
	if err != nil {
		return Result{}, err
	}
	amount, err := parseMajor("amount", args.Amount, currency)
	if err != nil {
		return Result{}, err
	}
	payment, err := svc.AddTaxPayment(ctx, amount, args.Refund, args.Currency, args.Date, args.Note, args.SourceRef)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"payment": payment}}, nil
}

type taxPaymentListArgs struct {
	From           string `json:"from"`
	To             string `json:"to"`
	IncludeDeleted bool   `json:"include_deleted"`
}

func taxPaymentList(ctx context.Context, env *Env, args taxPaymentListArgs) (Result, error) {
	fromUTC, err := normalizeDateBound(args.From, "from", false)
	if err != nil {
		return Result{}, err
	}
	toUTC, err := normalizeDateBound(args.To, "to", true)
	if err != nil {
		return Result{}, err
	}
	svc, err := newBudgetService(env)
	if err != nil {
		return Result{}, err
	}
	payments, err := svc.ListTaxPayments(ctx, fromUTC, toUTC, args.IncludeDeleted)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"payments": payments}}, nil
}

func taxPaymentDelete(ctx context.Context, env *Env, args idConfirmArgs) (Result, error) {
	if !args.Confirm {
		return Result{}, invalidArgument("confirm", "tax_payment_delete requires confirm: true")
	}
	svc, err := newBudgetService(env)
	if err != nil {
		return Result{}, err
	}
	payment, err := svc.DeleteTaxPayment(ctx, args.ID)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"payment": payment}}, nil
}

func budgetConfigShow(ctx context.Context, env *Env, _ noArgs) (Result, error) {
	svc, err := newBudgetService(env)
	if err != nil {
		return Result{}, err
	}
	settings, err := svc.GetBudgetSettings(ctx)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"budget_settings": settings}}, nil
}

type budgetConfigSetArgs struct {
	OwnTransferLabelID Optional[int64] `json:"own_transfer_label_id"`
}

func budgetConfigSet(ctx context.Context, env *Env, args budgetConfigSetArgs) (Result, error) {
	svc, err := newBudgetService(env)
	if err != nil {
		return Result{}, err
	}
	var labelID *int64
	if args.OwnTransferLabelID.Set && !args.OwnTransferLabelID.Null {
		labelID = &args.OwnTransferLabelID.Value
	}
	settings, err := svc.SetOwnTransferLabel(ctx, labelID)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"budget_settings": settings}}, nil
}

type reportBudgetArgs struct {
	Month    string `json:"month"`
	Currency string `json:"currency"`
}

func reportBudget(ctx context.Context, env *Env, args reportBudgetArgs) (Result, error) {
	svc, err := newBudgetService(env)
	if err != nil {
		return Result{}, err
	}
	report, warnings, err := svc.MonthlyReport(ctx, args.Month, args.Currency)
	if err != nil {
		return Result{}, err
	}
	payload, err := reporting.BuildBudgetReportPayload(report)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: payload, Warnings: toWarnings(warnings)}, nil
}
