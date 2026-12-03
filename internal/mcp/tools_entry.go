package mcp

import (
	"context"
	"strings"

	"boring-budget/internal/domain"
)

func registerEntryTools(r *Registry) {
	r.MustRegister(
		Tool{
			Name:        "entry_list",
			Title:       "List entries",
			Description: "List active income/expense entries, ordered deterministically. All filters are optional and combine with AND. Mirrors `entry list`.",
			InputSchema: objectSchema(map[string]Schema{
				"type":            enumSchema("Filter by entry type.", domain.EntryTypeIncome, domain.EntryTypeExpense),
				"category_id":     idSchema("Filter by category ID."),
				"bank_account_id": idSchema("Filter by bank account ID."),
				"from":            dateSchema("Inclusive start date"),
				"to":              dateSchema("Inclusive end date; a bare date covers the whole day"),
				"note_contains":   stringSchema("Case-insensitive substring match on note."),
				"label_ids":       idListSchema("Filter by label IDs (see label_mode)."),
				"label_mode":      enumSchema("How label_ids match. Default any.", "any", "all", "none"),
				"payment_method":  enumSchema("Filter by payment method.", "cash", "card", "credit", "debit"),
				"card_id":         idSchema("Filter by card ID."),
				"card_nickname":   nonEmptyStringSchema("Filter by exact card nickname."),
				"card_lookup":     nonEmptyStringSchema("Filter by card lookup text."),
			}),
			Annotations: readOnly(false),
			Handler:     typed(entryList),
		},
		Tool{
			Name:        "entry_add",
			Title:       "Add entry",
			Description: "Record an income or expense entry and return the stored entry. Expenses default to payment method cash. Cap overspend is reported as a CAP_EXCEEDED warning, never blocked. Mirrors `entry add`.",
			InputSchema: objectSchema(map[string]Schema{
				"type":            enumSchema("Entry type.", domain.EntryTypeIncome, domain.EntryTypeExpense),
				"amount":          amountSchema("Positive amount in major units, e.g. \"74.25\"."),
				"currency":        currencySchema("ISO 4217 currency code, e.g. EUR."),
				"date":            dateSchema("Transaction date"),
				"category_id":     idSchema("Optional category ID."),
				"bank_account_id": idSchema("Optional bank account ID; defaults from the general_balance link when omitted."),
				"label_ids":       idListSchema("Optional label IDs."),
				"note":            stringSchema("Optional note."),
				"payment_method":  enumSchema("Expense payment method. Default cash.", "cash", "card"),
				"card_id":         idSchema("Card selector by ID (payment_method card)."),
				"card_nickname":   nonEmptyStringSchema("Card selector by exact nickname (payment_method card)."),
				"card_lookup":     nonEmptyStringSchema("Card selector by lookup text (payment_method card)."),
			}, "type", "amount", "currency", "date"),
			Annotations: additiveWrite(false),
			Handler:     typed(entryAdd),
		},
		Tool{
			Name:        "entry_update",
			Title:       "Update entry",
			Description: "Update fields of an existing entry and return the updated entry. Omitted fields stay unchanged; null clears category_id, bank_account_id or note; an empty label_ids array clears labels. amount requires currency. Mirrors `entry update`.",
			InputSchema: objectSchema(map[string]Schema{
				"id":              idSchema("Entry ID."),
				"type":            enumSchema("New entry type.", domain.EntryTypeIncome, domain.EntryTypeExpense),
				"amount":          amountSchema("New amount in major units; requires currency."),
				"currency":        currencySchema("New ISO 4217 currency code."),
				"date":            dateSchema("New transaction date"),
				"category_id":     nullableIDSchema("New category ID, or null to clear."),
				"bank_account_id": nullableIDSchema("New bank account ID, or null to clear."),
				"label_ids":       idListSchema("Replacement label IDs; [] clears all labels."),
				"note":            Schema{"type": []string{"string", "null"}, "description": "New note, or null to clear."},
				"payment_method":  enumSchema("New payment method.", "cash", "card"),
				"card_id":         idSchema("Card selector by ID."),
				"card_nickname":   nonEmptyStringSchema("Card selector by exact nickname."),
				"card_lookup":     nonEmptyStringSchema("Card selector by lookup text."),
			}, "id"),
			Annotations: additiveWrite(true),
			Handler:     typed(entryUpdate),
		},
		Tool{
			Name:        "entry_delete",
			Title:       "Delete entry",
			Description: "Soft-delete an entry (kept for audit, hidden from lists and reports). Requires confirm: true. Mirrors `entry delete`.",
			InputSchema: objectSchema(map[string]Schema{
				"id":      idSchema("Entry ID."),
				"confirm": booleanSchema("Must be true to perform the delete."),
			}, "confirm", "id"),
			Annotations: destructiveWrite(),
			Handler:     typed(entryDelete),
		},
	)
}

type entryListArgs struct {
	Type          string  `json:"type"`
	CategoryID    int64   `json:"category_id"`
	BankAccountID int64   `json:"bank_account_id"`
	From          string  `json:"from"`
	To            string  `json:"to"`
	NoteContains  string  `json:"note_contains"`
	LabelIDs      []int64 `json:"label_ids"`
	LabelMode     string  `json:"label_mode"`
	PaymentMethod string  `json:"payment_method"`
	CardID        int64   `json:"card_id"`
	CardNickname  string  `json:"card_nickname"`
	CardLookup    string  `json:"card_lookup"`
}

func entryList(ctx context.Context, env *Env, args entryListArgs) (Result, error) {
	fromUTC, err := normalizeDateBound(args.From, "from", false)
	if err != nil {
		return Result{}, err
	}
	toUTC, err := normalizeDateBound(args.To, "to", true)
	if err != nil {
		return Result{}, err
	}
	labelMode := args.LabelMode
	if labelMode == "" {
		labelMode = "any"
	}

	svc, err := newEntryService(env)
	if err != nil {
		return Result{}, err
	}
	entries, err := svc.List(ctx, domain.EntryListFilter{
		Type:                args.Type,
		CategoryID:          optionalID(args.CategoryID),
		BankAccountID:       optionalID(args.BankAccountID),
		DateFromUTC:         fromUTC,
		DateToUTC:           toUTC,
		NoteContains:        strings.TrimSpace(args.NoteContains),
		LabelIDs:            normalizeIDs(args.LabelIDs),
		LabelMode:           labelMode,
		PaymentMethod:       args.PaymentMethod,
		PaymentCardID:       optionalID(args.CardID),
		PaymentCardNickname: strings.TrimSpace(args.CardNickname),
		PaymentCardLookup:   strings.TrimSpace(args.CardLookup),
	})
	if err != nil {
		return Result{}, err
	}
	if entries == nil {
		entries = []domain.Entry{}
	}
	return Result{Data: map[string]any{"entries": entries, "count": len(entries)}}, nil
}

type entryAddArgs struct {
	Type          string  `json:"type"`
	Amount        string  `json:"amount"`
	Currency      string  `json:"currency"`
	Date          string  `json:"date"`
	CategoryID    int64   `json:"category_id"`
	BankAccountID int64   `json:"bank_account_id"`
	LabelIDs      []int64 `json:"label_ids"`
	Note          string  `json:"note"`
	PaymentMethod string  `json:"payment_method"`
	CardID        int64   `json:"card_id"`
	CardNickname  string  `json:"card_nickname"`
	CardLookup    string  `json:"card_lookup"`
}

func entryAdd(ctx context.Context, env *Env, args entryAddArgs) (Result, error) {
	amountMinor, err := domain.ParseMajorAmountToMinor(args.Amount, args.Currency)
	if err != nil {
		return Result{}, err
	}

	svc, err := newEntryService(env)
	if err != nil {
		return Result{}, err
	}
	result, err := svc.AddWithWarnings(ctx, domain.EntryAddInput{
		Type:                args.Type,
		AmountMinor:         amountMinor,
		CurrencyCode:        args.Currency,
		TransactionDateUTC:  args.Date,
		CategoryID:          optionalID(args.CategoryID),
		BankAccountID:       optionalID(args.BankAccountID),
		LabelIDs:            normalizeIDs(args.LabelIDs),
		Note:                args.Note,
		PaymentMethod:       args.PaymentMethod,
		PaymentCardID:       optionalID(args.CardID),
		PaymentCardNickname: strings.TrimSpace(args.CardNickname),
		PaymentCardLookup:   strings.TrimSpace(args.CardLookup),
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"entry": result.Entry}, Warnings: toWarnings(result.Warnings)}, nil
}

type entryUpdateArgs struct {
	ID            int64             `json:"id"`
	Type          Optional[string]  `json:"type"`
	Amount        Optional[string]  `json:"amount"`
	Currency      Optional[string]  `json:"currency"`
	Date          Optional[string]  `json:"date"`
	CategoryID    Optional[int64]   `json:"category_id"`
	BankAccountID Optional[int64]   `json:"bank_account_id"`
	LabelIDs      Optional[[]int64] `json:"label_ids"`
	Note          Optional[string]  `json:"note"`
	PaymentMethod Optional[string]  `json:"payment_method"`
	CardID        Optional[int64]   `json:"card_id"`
	CardNickname  Optional[string]  `json:"card_nickname"`
	CardLookup    Optional[string]  `json:"card_lookup"`
}

func entryUpdate(ctx context.Context, env *Env, args entryUpdateArgs) (Result, error) {
	if args.Amount.Set && !args.Currency.Set {
		return Result{}, &ToolError{
			Code:    "INVALID_ARGUMENT",
			Message: "currency is required when amount is provided",
			Details: map[string]any{"fields": []string{"amount", "currency"}},
		}
	}

	input := domain.EntryUpdateInput{ID: args.ID}
	if args.Type.Set {
		input.Type = &args.Type.Value
	}
	if args.Amount.Set {
		amountMinor, err := domain.ParseMajorAmountToMinor(args.Amount.Value, args.Currency.Value)
		if err != nil {
			return Result{}, err
		}
		input.AmountMinor = &amountMinor
	}
	if args.Currency.Set {
		input.CurrencyCode = &args.Currency.Value
	}
	if args.Date.Set {
		input.TransactionDateUTC = &args.Date.Value
	}
	if args.CategoryID.Set {
		input.SetCategory = true
		if !args.CategoryID.Null {
			input.CategoryID = &args.CategoryID.Value
		}
	}
	if args.BankAccountID.Set {
		input.SetBankAccount = true
		if !args.BankAccountID.Null {
			input.BankAccountID = &args.BankAccountID.Value
		}
	}
	if args.LabelIDs.Set {
		input.SetLabelIDs = true
		input.LabelIDs = normalizeIDs(args.LabelIDs.Value)
		if input.LabelIDs == nil {
			input.LabelIDs = []int64{}
		}
	}
	if args.Note.Set {
		input.SetNote = true
		if !args.Note.Null {
			input.Note = &args.Note.Value
		}
	}
	if args.PaymentMethod.Set {
		input.SetPaymentMethod = true
		input.PaymentMethod = &args.PaymentMethod.Value
	}
	if args.CardID.Set || args.CardNickname.Set || args.CardLookup.Set {
		input.SetPaymentCard = true
		if args.CardID.Set {
			input.PaymentCardID = &args.CardID.Value
		}
		if args.CardNickname.Set {
			value := strings.TrimSpace(args.CardNickname.Value)
			input.PaymentCardNickname = &value
		}
		if args.CardLookup.Set {
			value := strings.TrimSpace(args.CardLookup.Value)
			input.PaymentCardLookup = &value
		}
	}
	if !domain.HasEntryUpdateChanges(input) {
		return Result{}, &ToolError{
			Code:    "INVALID_ARGUMENT",
			Message: "at least one update field is required",
			Details: map[string]any{"field": "id"},
		}
	}

	svc, err := newEntryService(env)
	if err != nil {
		return Result{}, err
	}
	result, err := svc.UpdateWithWarnings(ctx, input)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"entry": result.Entry}, Warnings: toWarnings(result.Warnings)}, nil
}

type entryDeleteArgs struct {
	ID      int64 `json:"id"`
	Confirm bool  `json:"confirm"`
}

func entryDelete(ctx context.Context, env *Env, args entryDeleteArgs) (Result, error) {
	if !args.Confirm {
		return Result{}, invalidArgument("confirm", "entry_delete requires confirm: true")
	}
	svc, err := newEntryService(env)
	if err != nil {
		return Result{}, err
	}
	deleted, err := svc.Delete(ctx, args.ID)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"deleted": deleted}}, nil
}
