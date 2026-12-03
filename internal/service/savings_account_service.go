package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"boring-budget/internal/domain"
)

type SavingsAccountRepository interface {
	AddAccount(ctx context.Context, input domain.SavingsAccountAddInput) (domain.SavingsAccount, error)
	GetAccount(ctx context.Context, id int64) (domain.SavingsAccount, error)
	GetActiveAccountByName(ctx context.Context, name string) (domain.SavingsAccount, error)
	ListAccounts(ctx context.Context, includeArchived bool) ([]domain.SavingsAccount, error)
	SaveAccount(ctx context.Context, account domain.SavingsAccount) (domain.SavingsAccount, error)
	ArchiveAccount(ctx context.Context, id int64) (domain.SavingsAccount, error)

	AddMovement(ctx context.Context, input domain.SavingsMovementAddInput) (domain.SavingsMovement, error)
	GetMovement(ctx context.Context, id int64) (domain.SavingsMovement, error)
	ListMovements(ctx context.Context, filter domain.SavingsMovementListFilter) ([]domain.SavingsMovement, error)
	SaveMovement(ctx context.Context, movement domain.SavingsMovement) (domain.SavingsMovement, error)
	DeleteMovement(ctx context.Context, id int64) (domain.SavingsMovement, error)

	GetActiveEntry(ctx context.Context, entryID int64) (domain.Entry, error)
	SetEntryFunding(ctx context.Context, input domain.EntrySavingsFundingSetInput) (domain.EntrySavingsFunding, error)
	ClearEntryFunding(ctx context.Context, entryID int64) (domain.EntrySavingsFunding, error)
}

// SavingsAccountService manages named savings accounts, their movements and
// savings funding marks on expense entries.
type SavingsAccountService struct {
	repo SavingsAccountRepository
	now  func() time.Time
}

type SavingsAccountAddRequest struct {
	Name                string
	CurrencyCode        string
	BankAccountID       *int64
	OpeningBalanceMinor *int64
	OpeningDate         string
}

func NewSavingsAccountService(repo SavingsAccountRepository) (*SavingsAccountService, error) {
	if repo == nil {
		return nil, fmt.Errorf("savings account service: repo is required")
	}
	return &SavingsAccountService{repo: repo, now: time.Now}, nil
}

// ResolveAccount accepts a numeric id (any account, archived included) or an
// active account name (case-insensitive).
func (s *SavingsAccountService) ResolveAccount(ctx context.Context, ref string) (domain.SavingsAccount, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return domain.SavingsAccount{}, domain.ErrInvalidSavingsAccountName
	}
	if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		if err := domain.ValidateSavingsAccountID(id); err != nil {
			return domain.SavingsAccount{}, err
		}
		return s.repo.GetAccount(ctx, id)
	}
	return s.repo.GetActiveAccountByName(ctx, trimmed)
}

func (s *SavingsAccountService) AddAccount(ctx context.Context, req SavingsAccountAddRequest) (domain.SavingsAccount, error) {
	name, err := domain.NormalizeSavingsAccountName(req.Name)
	if err != nil {
		return domain.SavingsAccount{}, err
	}
	currency, err := domain.NormalizeCurrencyCode(req.CurrencyCode)
	if err != nil {
		return domain.SavingsAccount{}, err
	}
	if err := domain.ValidateOptionalBankAccountID(req.BankAccountID); err != nil {
		return domain.SavingsAccount{}, err
	}
	openingBalance, openingDate, err := normalizeOpening(req.OpeningBalanceMinor, req.OpeningDate)
	if err != nil {
		return domain.SavingsAccount{}, err
	}
	return s.repo.AddAccount(ctx, domain.SavingsAccountAddInput{
		Name:                name,
		Kind:                domain.SavingsAccountKindUser,
		CurrencyCode:        currency,
		BankAccountID:       req.BankAccountID,
		OpeningBalanceMinor: openingBalance,
		OpeningDate:         openingDate,
	})
}

// UpdateAccount changes name, bank-account link and/or opening balance.
// Currency is immutable (movements are recorded in the account currency).
func (s *SavingsAccountService) UpdateAccount(ctx context.Context, input domain.SavingsAccountUpdateInput) (domain.SavingsAccount, error) {
	if err := domain.ValidateSavingsAccountID(input.ID); err != nil {
		return domain.SavingsAccount{}, err
	}
	if input.Name == nil && !input.SetBankAccount && !input.SetOpening {
		return domain.SavingsAccount{}, domain.ErrNoSavingsAccountUpdateFields
	}
	account, err := s.repo.GetAccount(ctx, input.ID)
	if err != nil {
		return domain.SavingsAccount{}, err
	}
	if account.ArchivedAtUTC != nil {
		return domain.SavingsAccount{}, domain.ErrSavingsAccountArchived
	}
	if input.Name != nil {
		name, err := domain.NormalizeSavingsAccountName(*input.Name)
		if err != nil {
			return domain.SavingsAccount{}, err
		}
		account.Name = name
	}
	if input.SetBankAccount {
		if err := domain.ValidateOptionalBankAccountID(input.BankAccountID); err != nil {
			return domain.SavingsAccount{}, err
		}
		account.BankAccountID = input.BankAccountID
	}
	if input.SetOpening {
		rawDate := ""
		if input.OpeningDate != nil {
			rawDate = *input.OpeningDate
		}
		openingBalance, openingDate, err := normalizeOpening(input.OpeningBalanceMinor, rawDate)
		if err != nil {
			return domain.SavingsAccount{}, err
		}
		account.OpeningBalanceMinor = openingBalance
		account.OpeningDate = openingDate
	}
	return s.repo.SaveAccount(ctx, account)
}

func (s *SavingsAccountService) ArchiveAccount(ctx context.Context, id int64) (domain.SavingsAccount, error) {
	if err := domain.ValidateSavingsAccountID(id); err != nil {
		return domain.SavingsAccount{}, err
	}
	return s.repo.ArchiveAccount(ctx, id)
}

// ListAccounts returns accounts with balances as of asOf (zero = now).
func (s *SavingsAccountService) ListAccounts(ctx context.Context, includeArchived bool, asOfUTC time.Time) ([]domain.SavingsAccountListItem, error) {
	if asOfUTC.IsZero() {
		asOfUTC = s.now().UTC()
	}
	accounts, err := s.repo.ListAccounts(ctx, includeArchived)
	if err != nil {
		return nil, err
	}
	movements, err := s.repo.ListMovements(ctx, domain.SavingsMovementListFilter{})
	if err != nil {
		return nil, err
	}
	byAccount := map[int64][]domain.SavingsMovement{}
	for _, movement := range movements {
		byAccount[movement.AccountID] = append(byAccount[movement.AccountID], movement)
	}
	views := make([]domain.SavingsAccountListItem, 0, len(accounts))
	for _, account := range accounts {
		balance, err := domain.ComputeSavingsAccountBalance(account, byAccount[account.ID], asOfUTC)
		if err != nil {
			return nil, err
		}
		views = append(views, domain.SavingsAccountListItem{SavingsAccount: account, Balance: balance})
	}
	return views, nil
}

func (s *SavingsAccountService) AddMovement(ctx context.Context, input domain.SavingsMovementAddInput) (domain.SavingsMovement, error) {
	account, err := s.activeAccount(ctx, input.AccountID)
	if err != nil {
		return domain.SavingsMovement{}, err
	}
	movementType, err := domain.NormalizeSavingsMovementType(input.MovementType)
	if err != nil {
		return domain.SavingsMovement{}, err
	}
	if err := domain.ValidateSavingsMovementAmount(movementType, input.AmountMinor); err != nil {
		return domain.SavingsMovement{}, err
	}
	currency := account.CurrencyCode
	if strings.TrimSpace(input.CurrencyCode) != "" {
		currency, err = domain.NormalizeCurrencyCode(input.CurrencyCode)
		if err != nil {
			return domain.SavingsMovement{}, err
		}
		if currency != account.CurrencyCode {
			return domain.SavingsMovement{}, domain.ErrSavingsMovementCurrency
		}
	}
	date, err := domain.NormalizeTransactionDateUTC(input.MovementDateUTC)
	if err != nil {
		return domain.SavingsMovement{}, err
	}
	origin := ""
	if movementType == domain.SavingsMovementTypeDeposit {
		origin, err = domain.NormalizeSavingsDepositOrigin(input.DepositOrigin)
		if err != nil {
			return domain.SavingsMovement{}, err
		}
	} else if strings.TrimSpace(input.DepositOrigin) != "" {
		return domain.SavingsMovement{}, domain.ErrInvalidSavingsDepositOrigin
	}
	if err := domain.ValidateOptionalBankAccountID(input.GeneralBankAccountID); err != nil {
		return domain.SavingsMovement{}, err
	}
	return s.repo.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID:            account.ID,
		MovementType:         movementType,
		DepositOrigin:        origin,
		AmountMinor:          input.AmountMinor,
		CurrencyCode:         currency,
		MovementDateUTC:      date,
		Note:                 strings.TrimSpace(input.Note),
		SourceRef:            strings.TrimSpace(input.SourceRef),
		GeneralBankAccountID: input.GeneralBankAccountID,
	})
}

// UpdateMovement edits a movement in place; the previous values are kept in
// the audit trail (audit_events, entity_type=savings_movement).
func (s *SavingsAccountService) UpdateMovement(ctx context.Context, input domain.SavingsMovementUpdateInput) (domain.SavingsMovement, error) {
	if err := domain.ValidateSavingsMovementID(input.ID); err != nil {
		return domain.SavingsMovement{}, err
	}
	if input.AccountID == nil && input.MovementType == nil && input.DepositOrigin == nil && input.AmountMinor == nil &&
		input.MovementDateUTC == nil && !input.SetNote && !input.SetSourceRef && !input.SetGeneralBankAccount {
		return domain.SavingsMovement{}, domain.ErrNoSavingsMovementUpdateFields
	}
	movement, err := s.repo.GetMovement(ctx, input.ID)
	if err != nil {
		return domain.SavingsMovement{}, err
	}
	if movement.DeletedAtUTC != nil {
		return domain.SavingsMovement{}, domain.ErrSavingsMovementNotFound
	}

	if input.AccountID != nil && *input.AccountID != movement.AccountID {
		account, err := s.activeAccount(ctx, *input.AccountID)
		if err != nil {
			return domain.SavingsMovement{}, err
		}
		if account.CurrencyCode != movement.CurrencyCode {
			return domain.SavingsMovement{}, domain.ErrSavingsMovementCurrency
		}
		movement.AccountID = account.ID
	}
	if input.MovementType != nil {
		movementType, err := domain.NormalizeSavingsMovementType(*input.MovementType)
		if err != nil {
			return domain.SavingsMovement{}, err
		}
		movement.MovementType = movementType
	}
	if movement.MovementType == domain.SavingsMovementTypeDeposit {
		rawOrigin := ""
		if input.DepositOrigin != nil {
			rawOrigin = *input.DepositOrigin
		} else if movement.DepositOrigin != nil {
			rawOrigin = *movement.DepositOrigin
		}
		origin, err := domain.NormalizeSavingsDepositOrigin(rawOrigin)
		if err != nil {
			return domain.SavingsMovement{}, err
		}
		movement.DepositOrigin = &origin
	} else {
		if input.DepositOrigin != nil && strings.TrimSpace(*input.DepositOrigin) != "" {
			return domain.SavingsMovement{}, domain.ErrInvalidSavingsDepositOrigin
		}
		movement.DepositOrigin = nil
	}
	if input.AmountMinor != nil {
		movement.AmountMinor = *input.AmountMinor
	}
	if err := domain.ValidateSavingsMovementAmount(movement.MovementType, movement.AmountMinor); err != nil {
		return domain.SavingsMovement{}, err
	}
	if input.MovementDateUTC != nil {
		date, err := domain.NormalizeTransactionDateUTC(*input.MovementDateUTC)
		if err != nil {
			return domain.SavingsMovement{}, err
		}
		movement.MovementDateUTC = date
	}
	if input.SetNote {
		movement.Note = trimmedPtr(input.Note)
	}
	if input.SetSourceRef {
		movement.SourceRef = trimmedPtr(input.SourceRef)
	}
	if input.SetGeneralBankAccount {
		if err := domain.ValidateOptionalBankAccountID(input.GeneralBankAccountID); err != nil {
			return domain.SavingsMovement{}, err
		}
		movement.GeneralBankAccountID = input.GeneralBankAccountID
	}
	return s.repo.SaveMovement(ctx, movement)
}

func (s *SavingsAccountService) GetMovement(ctx context.Context, id int64) (domain.SavingsMovement, error) {
	if err := domain.ValidateSavingsMovementID(id); err != nil {
		return domain.SavingsMovement{}, err
	}
	return s.repo.GetMovement(ctx, id)
}

func (s *SavingsAccountService) DeleteMovement(ctx context.Context, id int64) (domain.SavingsMovement, error) {
	if err := domain.ValidateSavingsMovementID(id); err != nil {
		return domain.SavingsMovement{}, err
	}
	return s.repo.DeleteMovement(ctx, id)
}

func (s *SavingsAccountService) ListMovements(ctx context.Context, filter domain.SavingsMovementListFilter) ([]domain.SavingsMovement, error) {
	if strings.TrimSpace(filter.MovementType) != "" {
		movementType, err := domain.NormalizeSavingsMovementType(filter.MovementType)
		if err != nil {
			return nil, err
		}
		filter.MovementType = movementType
	}
	if err := domain.ValidateDateRange(filter.DateFromUTC, filter.DateToUTC); err != nil {
		return nil, err
	}
	// Date bounds are applied on parsed instants, not as SQL string comparisons.
	fromUTC, toUTC := filter.DateFromUTC, filter.DateToUTC
	filter.DateFromUTC, filter.DateToUTC = "", ""
	movements, err := s.repo.ListMovements(ctx, filter)
	if err != nil {
		return nil, err
	}
	out := make([]domain.SavingsMovement, 0, len(movements))
	for _, movement := range movements {
		inRange, err := domain.TimestampInRange(movement.MovementDateUTC, fromUTC, toUTC)
		if err != nil {
			return nil, err
		}
		if inRange {
			out = append(out, movement)
		}
	}
	return out, nil
}

// SetEntryFunding marks an expense entry as paid (fully when amount is nil,
// partly otherwise) from a savings account. It never changes the account
// balance: record the matching withdrawal movement for that.
func (s *SavingsAccountService) SetEntryFunding(ctx context.Context, input domain.EntrySavingsFundingSetInput) (domain.EntrySavingsFunding, error) {
	if err := domain.ValidateEntryID(input.EntryID); err != nil {
		return domain.EntrySavingsFunding{}, err
	}
	entry, err := s.repo.GetActiveEntry(ctx, input.EntryID)
	if err != nil {
		return domain.EntrySavingsFunding{}, err
	}
	if entry.Type != domain.EntryTypeExpense {
		return domain.EntrySavingsFunding{}, domain.ErrSavingsFundingRequiresExpense
	}
	account, err := s.activeAccount(ctx, input.AccountID)
	if err != nil {
		return domain.EntrySavingsFunding{}, err
	}
	if account.CurrencyCode != entry.CurrencyCode {
		return domain.EntrySavingsFunding{}, domain.ErrSavingsFundingCurrencyMismatch
	}
	if input.AmountMinor != nil {
		if err := domain.ValidateAmountMinor(*input.AmountMinor); err != nil {
			return domain.EntrySavingsFunding{}, err
		}
		if *input.AmountMinor > entry.AmountMinor {
			return domain.EntrySavingsFunding{}, domain.ErrSavingsFundingExceedsEntry
		}
	}
	return s.repo.SetEntryFunding(ctx, domain.EntrySavingsFundingSetInput{
		EntryID:     entry.ID,
		AccountID:   account.ID,
		AmountMinor: input.AmountMinor,
		Note:        strings.TrimSpace(input.Note),
	})
}

func (s *SavingsAccountService) ClearEntryFunding(ctx context.Context, entryID int64) (domain.EntrySavingsFunding, error) {
	if err := domain.ValidateEntryID(entryID); err != nil {
		return domain.EntrySavingsFunding{}, err
	}
	return s.repo.ClearEntryFunding(ctx, entryID)
}

func (s *SavingsAccountService) activeAccount(ctx context.Context, id int64) (domain.SavingsAccount, error) {
	if err := domain.ValidateSavingsAccountID(id); err != nil {
		return domain.SavingsAccount{}, err
	}
	account, err := s.repo.GetAccount(ctx, id)
	if err != nil {
		return domain.SavingsAccount{}, err
	}
	if account.ArchivedAtUTC != nil {
		return domain.SavingsAccount{}, domain.ErrSavingsAccountArchived
	}
	return account, nil
}

func normalizeOpening(balance *int64, rawDate string) (*int64, *string, error) {
	hasDate := strings.TrimSpace(rawDate) != ""
	if balance == nil && !hasDate {
		return nil, nil, nil
	}
	if balance == nil || !hasDate {
		return nil, nil, domain.ErrOpeningBalanceIncomplete
	}
	if *balance < 0 {
		return nil, nil, domain.ErrInvalidOpeningBalance
	}
	date, err := domain.NormalizeOpeningDate(rawDate)
	if err != nil {
		return nil, nil, err
	}
	value := *balance
	return &value, &date, nil
}

func trimmedPtr(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}
