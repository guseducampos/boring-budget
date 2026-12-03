package mcp

import (
	"context"

	"boring-budget/internal/domain"
	"boring-budget/internal/service"
	sqlitestore "boring-budget/internal/store/sqlite"
)

const (
	scopeLifetime = "lifetime"
	scopeRange    = "range"
	scopeBoth     = "both"
)

func registerSavingsTools(r *Registry) {
	r.MustRegister(
		Tool{
			Name:        "savings_transfer_add",
			Title:       "Transfer to savings",
			Description: "Move money from the general balance into savings (transfer_to_savings event) and return the event. Mirrors `savings transfer add`.",
			InputSchema: objectSchema(map[string]Schema{
				"amount":                 amountSchema("Positive amount in major units."),
				"currency":               currencySchema("ISO 4217 currency code."),
				"date":                   dateSchema("Event date"),
				"source_account_id":      idSchema("Optional source bank account ID; defaults from the general_balance link."),
				"destination_account_id": idSchema("Optional destination bank account ID; defaults from the savings link."),
				"savings_account":        accountRefSchema("Optional savings account; default: the account linked to the destination bank account, else 'Unassigned savings <CUR>'."),
				"note":                   noteSchema("Optional note."),
			}, "amount", "currency", "date"),
			Annotations: additiveWrite(false),
			Handler:     typed(savingsTransferAdd),
		},
		Tool{
			Name:        "savings_entry_add",
			Title:       "Add to savings",
			Description: "Add money directly into savings (independent_add event) and return the event. Mirrors `savings entry add`.",
			InputSchema: objectSchema(map[string]Schema{
				"amount":          amountSchema("Positive amount in major units."),
				"currency":        currencySchema("ISO 4217 currency code."),
				"date":            dateSchema("Event date"),
				"account_id":      idSchema("Optional savings bank account ID; defaults from the savings link."),
				"savings_account": accountRefSchema("Optional savings account; default: the account linked to the bank account, else 'Unassigned savings <CUR>'."),
				"note":            noteSchema("Optional note."),
			}, "amount", "currency", "date"),
			Annotations: additiveWrite(false),
			Handler:     typed(savingsEntryAdd),
		},
		Tool{
			Name:        "savings_show",
			Title:       "Show savings",
			Description: "Show general, savings and total balances per currency for lifetime, a date range, or both. Mirrors `savings show`.",
			InputSchema: objectSchema(map[string]Schema{
				"scope": enumSchema("View scope. Default both.", scopeLifetime, scopeRange, scopeBoth),
				"from":  dateSchema("Range start"),
				"to":    dateSchema("Range end"),
			}),
			Annotations: readOnly(false),
			Handler:     typed(savingsShow),
		},
	)
}

type savingsTransferArgs struct {
	Amount               string `json:"amount"`
	Currency             string `json:"currency"`
	Date                 string `json:"date"`
	SourceAccountID      int64  `json:"source_account_id"`
	DestinationAccountID int64  `json:"destination_account_id"`
	SavingsAccount       string `json:"savings_account"`
	Note                 string `json:"note"`
}

func savingsTransferAdd(ctx context.Context, env *Env, args savingsTransferArgs) (Result, error) {
	amountMinor, err := domain.ParseMajorAmountToMinor(args.Amount, args.Currency)
	if err != nil {
		return Result{}, err
	}
	svc, err := newSavingsService(env)
	if err != nil {
		return Result{}, err
	}
	savingsAccountID, err := resolveOptionalSavingsAccount(ctx, env, args.SavingsAccount)
	if err != nil {
		return Result{}, err
	}
	event, err := svc.AddTransfer(ctx, service.SavingsAddInput{
		SavingsAccountID:         savingsAccountID,
		AmountMinor:              amountMinor,
		CurrencyCode:             args.Currency,
		EventDateUTC:             args.Date,
		SourceBankAccountID:      optionalID(args.SourceAccountID),
		DestinationBankAccountID: optionalID(args.DestinationAccountID),
		Note:                     args.Note,
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"event": event}}, nil
}

type savingsEntryArgs struct {
	Amount         string `json:"amount"`
	Currency       string `json:"currency"`
	Date           string `json:"date"`
	AccountID      int64  `json:"account_id"`
	SavingsAccount string `json:"savings_account"`
	Note           string `json:"note"`
}

func savingsEntryAdd(ctx context.Context, env *Env, args savingsEntryArgs) (Result, error) {
	amountMinor, err := domain.ParseMajorAmountToMinor(args.Amount, args.Currency)
	if err != nil {
		return Result{}, err
	}
	svc, err := newSavingsService(env)
	if err != nil {
		return Result{}, err
	}
	savingsAccountID, err := resolveOptionalSavingsAccount(ctx, env, args.SavingsAccount)
	if err != nil {
		return Result{}, err
	}
	event, err := svc.AddEntry(ctx, service.SavingsAddInput{
		SavingsAccountID:         savingsAccountID,
		AmountMinor:              amountMinor,
		CurrencyCode:             args.Currency,
		EventDateUTC:             args.Date,
		DestinationBankAccountID: optionalID(args.AccountID),
		Note:                     args.Note,
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"event": event}}, nil
}

type scopedRangeArgs struct {
	Scope string `json:"scope"`
	From  string `json:"from"`
	To    string `json:"to"`
}

type scopedRange struct {
	Scope           string
	FromUTC         string
	ToUTC           string
	IncludeLifetime bool
	IncludeRange    bool
}

func resolveScopedRange(args scopedRangeArgs) (scopedRange, error) {
	scope := args.Scope
	if scope == "" {
		scope = scopeBoth
	}
	fromUTC, err := normalizeDateBound(args.From, "from", false)
	if err != nil {
		return scopedRange{}, err
	}
	toUTC, err := normalizeDateBound(args.To, "to", true)
	if err != nil {
		return scopedRange{}, err
	}
	if err := domain.ValidateDateRange(fromUTC, toUTC); err != nil {
		return scopedRange{}, err
	}
	return scopedRange{
		Scope:           scope,
		FromUTC:         fromUTC,
		ToUTC:           toUTC,
		IncludeLifetime: scope == scopeLifetime || scope == scopeBoth,
		IncludeRange:    scope == scopeRange || scope == scopeBoth,
	}, nil
}

type savingsViewPayload struct {
	ByCurrency []domain.SavingsCurrencyBalance `json:"by_currency"`
}

type savingsRangePayload struct {
	FromUTC    string                          `json:"from_utc,omitempty"`
	ToUTC      string                          `json:"to_utc,omitempty"`
	ByCurrency []domain.SavingsCurrencyBalance `json:"by_currency"`
}

type savingsShowPayload struct {
	Scope          string                      `json:"scope"`
	Lifetime       *savingsViewPayload         `json:"lifetime,omitempty"`
	Range          *savingsRangePayload        `json:"range,omitempty"`
	LinkedAccounts []domain.BalanceAccountLink `json:"linked_accounts"`
}

func savingsShow(ctx context.Context, env *Env, args scopedRangeArgs) (Result, error) {
	req, err := resolveScopedRange(args)
	if err != nil {
		return Result{}, err
	}
	svc, err := newSavingsService(env)
	if err != nil {
		return Result{}, err
	}
	views, err := svc.Show(ctx, service.SavingsShowRequest{
		IncludeLifetime: req.IncludeLifetime,
		IncludeRange:    req.IncludeRange,
		RangeFromUTC:    req.FromUTC,
		RangeToUTC:      req.ToUTC,
	})
	if err != nil {
		return Result{}, err
	}

	payload := savingsShowPayload{Scope: req.Scope, LinkedAccounts: loadBalanceLinks(ctx, env)}
	if views.Lifetime != nil {
		payload.Lifetime = &savingsViewPayload{ByCurrency: nonNilSavingsRows(views.Lifetime.ByCurrency)}
	}
	if views.Range != nil {
		payload.Range = &savingsRangePayload{
			FromUTC:    req.FromUTC,
			ToUTC:      req.ToUTC,
			ByCurrency: nonNilSavingsRows(views.Range.ByCurrency),
		}
	}
	return Result{Data: payload}, nil
}

func nonNilSavingsRows(rows []domain.SavingsCurrencyBalance) []domain.SavingsCurrencyBalance {
	if rows == nil {
		return []domain.SavingsCurrencyBalance{}
	}
	return rows
}

// loadBalanceLinks returns the general_balance/savings links, or an empty list
// when they cannot be read (same best-effort behavior as the CLI).
func loadBalanceLinks(ctx context.Context, env *Env) []domain.BalanceAccountLink {
	svc, err := service.NewBankAccountService(sqlitestore.NewBankAccountRepo(env.DB))
	if err != nil {
		return []domain.BalanceAccountLink{}
	}
	links, err := svc.ListBalanceLinks(ctx)
	if err != nil || links == nil {
		return []domain.BalanceAccountLink{}
	}
	return links
}

// resolveOptionalSavingsAccount mirrors the CLI --savings-account flag.
func resolveOptionalSavingsAccount(ctx context.Context, env *Env, ref string) (*int64, error) {
	if ref == "" {
		return nil, nil
	}
	svc, err := newSavingsAccountService(env)
	if err != nil {
		return nil, err
	}
	account, err := svc.ResolveAccount(ctx, ref)
	if err != nil {
		return nil, err
	}
	return &account.ID, nil
}
