package domain

import (
	"errors"
	"strings"
	"time"
)

const (
	SavingsAccountKindUser       = "user"
	SavingsAccountKindUnassigned = "unassigned"

	SavingsMovementTypeDeposit    = "deposit"
	SavingsMovementTypeWithdrawal = "withdrawal"
	SavingsMovementTypeValuation  = "valuation"

	SavingsDepositOriginTransfer = "transfer"
	SavingsDepositOriginExternal = "external"

	UnassignedSavingsAccountNamePrefix = "Unassigned savings "

	openingDateLayout = "2006-01-02"

	// SavingsAccountNameMaxLength matches the category name limit.
	SavingsAccountNameMaxLength = CategoryNameMaxLength
)

var (
	ErrInvalidSavingsAccountID        = errors.New("invalid savings account id")
	ErrInvalidSavingsAccountName      = errors.New("invalid savings account name")
	ErrSavingsAccountNotFound         = errors.New("savings account not found")
	ErrSavingsAccountArchived         = errors.New("savings account is archived")
	ErrSavingsAccountNameConflict     = errors.New("savings account name already exists")
	ErrInvalidOpeningBalance          = errors.New("invalid opening balance")
	ErrInvalidOpeningDate             = errors.New("invalid opening date")
	ErrOpeningBalanceIncomplete       = errors.New("opening balance and opening date must be set together")
	ErrInvalidSavingsMovementID       = errors.New("invalid savings movement id")
	ErrInvalidSavingsMovementType     = errors.New("invalid savings movement type")
	ErrInvalidSavingsDepositOrigin    = errors.New("invalid savings deposit origin")
	ErrSavingsMovementNotFound        = errors.New("savings movement not found")
	ErrSavingsMovementCurrency        = errors.New("movement currency must match the savings account currency")
	ErrSavingsSourceRefConflict       = errors.New("savings movement source_ref already exists")
	ErrNoSavingsMovementUpdateFields  = errors.New("no savings movement update fields")
	ErrNoSavingsAccountUpdateFields   = errors.New("no savings account update fields")
	ErrSavingsFundingNotFound         = errors.New("entry savings funding not found")
	ErrSavingsFundingRequiresExpense  = errors.New("savings funding requires an expense entry")
	ErrSavingsFundingExceedsEntry     = errors.New("savings funding amount exceeds entry amount")
	ErrSavingsFundingCurrencyMismatch = errors.New("savings funding account currency must match entry currency")
)

type SavingsAccount struct {
	ID                  int64   `json:"id"`
	Name                string  `json:"name"`
	Kind                string  `json:"kind"`
	CurrencyCode        string  `json:"currency_code"`
	BankAccountID       *int64  `json:"bank_account_id"`
	OpeningBalanceMinor *int64  `json:"opening_balance_minor"`
	OpeningDate         *string `json:"opening_date"`
	CreatedAtUTC        string  `json:"created_at_utc"`
	UpdatedAtUTC        string  `json:"updated_at_utc"`
	ArchivedAtUTC       *string `json:"archived_at_utc"`
}

type SavingsAccountAddInput struct {
	Name                string
	Kind                string
	CurrencyCode        string
	BankAccountID       *int64
	OpeningBalanceMinor *int64
	OpeningDate         *string
}

type SavingsAccountUpdateInput struct {
	ID                  int64
	Name                *string
	SetBankAccount      bool
	BankAccountID       *int64
	SetOpening          bool
	OpeningBalanceMinor *int64
	OpeningDate         *string
}

type SavingsMovement struct {
	ID                   int64   `json:"id"`
	AccountID            int64   `json:"account_id"`
	MovementType         string  `json:"movement_type"`
	DepositOrigin        *string `json:"deposit_origin"`
	AmountMinor          int64   `json:"amount_minor"`
	CurrencyCode         string  `json:"currency_code"`
	MovementDateUTC      string  `json:"movement_date_utc"`
	Note                 *string `json:"note"`
	SourceRef            *string `json:"source_ref"`
	GeneralBankAccountID *int64  `json:"general_bank_account_id"`
	LegacySavingsEventID *int64  `json:"legacy_savings_event_id"`
	CreatedAtUTC         string  `json:"created_at_utc"`
	UpdatedAtUTC         string  `json:"updated_at_utc"`
	DeletedAtUTC         *string `json:"deleted_at_utc"`
}

type SavingsMovementAddInput struct {
	AccountID            int64
	MovementType         string
	DepositOrigin        string
	AmountMinor          int64
	CurrencyCode         string
	MovementDateUTC      string
	Note                 string
	SourceRef            string
	GeneralBankAccountID *int64
}

type SavingsMovementUpdateInput struct {
	ID                    int64
	AccountID             *int64
	MovementType          *string
	DepositOrigin         *string
	AmountMinor           *int64
	MovementDateUTC       *string
	SetNote               bool
	Note                  *string
	SetSourceRef          bool
	SourceRef             *string
	SetGeneralBankAccount bool
	GeneralBankAccountID  *int64
}

type SavingsMovementListFilter struct {
	AccountID      *int64
	MovementType   string
	DateFromUTC    string
	DateToUTC      string
	SourceRef      string
	IncludeDeleted bool
}

type SavingsValuation struct {
	MovementID  int64  `json:"movement_id"`
	DateUTC     string `json:"date_utc"`
	AmountMinor int64  `json:"amount_minor"`
}

// SavingsAccountBalance is the derived balance of one account as of a date.
type SavingsAccountBalance struct {
	AccountID              int64             `json:"account_id"`
	CurrencyCode           string            `json:"currency_code"`
	OpeningBalanceMinor    int64             `json:"opening_balance_minor"`
	DepositsMinor          int64             `json:"deposits_minor"`
	WithdrawalsMinor       int64             `json:"withdrawals_minor"`
	BalanceMinor           int64             `json:"balance_minor"`
	MovementsBeforeOpening int               `json:"movements_before_opening"`
	LastValuation          *SavingsValuation `json:"last_valuation"`
}

// SavingsAccountListItem is the list/show contract shape: the account fields
// plus its derived balance.
type SavingsAccountListItem struct {
	SavingsAccount
	Balance SavingsAccountBalance `json:"balance"`
}

// EntrySavingsFunding marks an expense entry as (partly) paid from a savings
// account. AmountMinor nil means the full entry amount.
type EntrySavingsFunding struct {
	EntryID      int64   `json:"entry_id"`
	AccountID    int64   `json:"account_id"`
	AmountMinor  *int64  `json:"amount_minor"`
	Note         *string `json:"note"`
	CreatedAtUTC string  `json:"created_at_utc"`
}

type EntrySavingsFundingSetInput struct {
	EntryID     int64
	AccountID   int64
	AmountMinor *int64
	Note        string
}

func NormalizeSavingsAccountName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || len([]rune(trimmed)) > SavingsAccountNameMaxLength {
		return "", ErrInvalidSavingsAccountName
	}
	return trimmed, nil
}

func ValidateSavingsAccountID(id int64) error {
	if id <= 0 {
		return ErrInvalidSavingsAccountID
	}
	return nil
}

func ValidateSavingsMovementID(id int64) error {
	if id <= 0 {
		return ErrInvalidSavingsMovementID
	}
	return nil
}

func NormalizeSavingsMovementType(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case SavingsMovementTypeDeposit, SavingsMovementTypeWithdrawal, SavingsMovementTypeValuation:
		return normalized, nil
	default:
		return "", ErrInvalidSavingsMovementType
	}
}

func NormalizeSavingsDepositOrigin(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "":
		return SavingsDepositOriginTransfer, nil
	case SavingsDepositOriginTransfer, SavingsDepositOriginExternal:
		return normalized, nil
	default:
		return "", ErrInvalidSavingsDepositOrigin
	}
}

// ValidateSavingsMovementAmount: deposit/withdrawal > 0, valuation >= 0.
func ValidateSavingsMovementAmount(movementType string, amountMinor int64) error {
	if movementType == SavingsMovementTypeValuation {
		if amountMinor < 0 {
			return ErrInvalidAmountMinor
		}
		return nil
	}
	return ValidateAmountMinor(amountMinor)
}

// NormalizeOpeningDate accepts YYYY-MM-DD or RFC3339 and returns YYYY-MM-DD (UTC).
func NormalizeOpeningDate(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", ErrInvalidOpeningDate
	}
	if parsed, err := time.Parse(openingDateLayout, trimmed); err == nil {
		return parsed.Format(openingDateLayout), nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.UTC().Format(openingDateLayout), nil
		}
	}
	return "", ErrInvalidOpeningDate
}

// UTCDateOf returns the UTC calendar date (YYYY-MM-DD) of an RFC3339 timestamp.
func UTCDateOf(value string) (string, error) {
	parsed, err := parseTimestampUTC(value)
	if err != nil {
		return "", ErrInvalidTransactionDate
	}
	return parsed.UTC().Format(openingDateLayout), nil
}

// IsAfterOpeningDate reports whether a timestamp falls on a UTC calendar day
// strictly after openingDate. Everything on or before the opening date is
// already contained in the opening balance.
func IsAfterOpeningDate(dateUTC, openingDate string) (bool, error) {
	day, err := UTCDateOf(dateUTC)
	if err != nil {
		return false, err
	}
	return day > openingDate, nil
}

// ComputeSavingsAccountBalance derives the balance of an account as of asOfUTC
// (inclusive): opening + deposits - withdrawals dated after the opening date.
// Valuations never change the balance; the latest one up to asOf is reported.
// Movements must belong to the account; deleted movements are ignored.
func ComputeSavingsAccountBalance(account SavingsAccount, movements []SavingsMovement, asOfUTC time.Time) (SavingsAccountBalance, error) {
	result := SavingsAccountBalance{
		AccountID:    account.ID,
		CurrencyCode: account.CurrencyCode,
	}
	openingDate := ""
	if account.OpeningBalanceMinor != nil && account.OpeningDate != nil {
		openingDate = *account.OpeningDate
		openingDay, err := time.Parse(openingDateLayout, openingDate)
		if err != nil {
			return SavingsAccountBalance{}, ErrInvalidOpeningDate
		}
		if !openingDay.After(asOfUTC) {
			result.OpeningBalanceMinor = *account.OpeningBalanceMinor
		}
	}

	var lastValuationTime time.Time
	for _, movement := range movements {
		if movement.AccountID != account.ID || movement.DeletedAtUTC != nil {
			continue
		}
		movementTime, err := parseTimestampUTC(movement.MovementDateUTC)
		if err != nil {
			return SavingsAccountBalance{}, ErrInvalidTransactionDate
		}
		if movementTime.After(asOfUTC) {
			continue
		}

		if movement.MovementType == SavingsMovementTypeValuation {
			if result.LastValuation == nil || !movementTime.Before(lastValuationTime) {
				lastValuationTime = movementTime
				result.LastValuation = &SavingsValuation{
					MovementID:  movement.ID,
					DateUTC:     movement.MovementDateUTC,
					AmountMinor: movement.AmountMinor,
				}
			}
			continue
		}

		if openingDate != "" {
			after, err := IsAfterOpeningDate(movement.MovementDateUTC, openingDate)
			if err != nil {
				return SavingsAccountBalance{}, err
			}
			if !after {
				result.MovementsBeforeOpening++
				continue
			}
		}

		switch movement.MovementType {
		case SavingsMovementTypeDeposit:
			result.DepositsMinor += movement.AmountMinor
		case SavingsMovementTypeWithdrawal:
			result.WithdrawalsMinor += movement.AmountMinor
		default:
			return SavingsAccountBalance{}, ErrInvalidSavingsMovementType
		}
	}

	result.BalanceMinor = result.OpeningBalanceMinor + result.DepositsMinor - result.WithdrawalsMinor
	return result, nil
}

// EffectiveFundedAmount returns the portion of an entry paid from savings:
// the funding amount (or the full entry amount when unset), capped at the
// entry amount. Non-expense entries are never funded.
func EffectiveFundedAmount(entry Entry, funding EntrySavingsFunding) int64 {
	if entry.Type != EntryTypeExpense {
		return 0
	}
	amount := entry.AmountMinor
	if funding.AmountMinor != nil && *funding.AmountMinor < amount {
		amount = *funding.AmountMinor
	}
	if amount < 0 {
		return 0
	}
	return amount
}

// TimestampInRange reports whether an RFC3339 timestamp falls inside the
// inclusive [fromUTC, toUTC] window (either bound may be empty). Timestamps
// are compared as instants, never as strings: RFC3339Nano values are not
// fixed-width, so lexical order can differ from time order.
func TimestampInRange(dateUTC, fromUTC, toUTC string) (bool, error) {
	value, err := parseTimestampUTC(dateUTC)
	if err != nil {
		return false, ErrInvalidTransactionDate
	}
	if fromUTC != "" {
		from, err := parseTimestampUTC(fromUTC)
		if err != nil {
			return false, ErrInvalidTransactionDate
		}
		if value.Before(from) {
			return false, nil
		}
	}
	if toUTC != "" {
		to, err := parseTimestampUTC(toUTC)
		if err != nil {
			return false, ErrInvalidTransactionDate
		}
		if value.After(to) {
			return false, nil
		}
	}
	return true, nil
}
