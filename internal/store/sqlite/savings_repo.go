package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"boring-budget/internal/domain"
	queries "boring-budget/internal/store/sqlite/sqlc"
)

type SavingsRepo struct {
	db      *sql.DB
	queries *queries.Queries
}

func NewSavingsRepo(db *sql.DB) *SavingsRepo {
	return &SavingsRepo{
		db:      db,
		queries: queries.New(db),
	}
}

// ---- Savings accounts ----

func (r *SavingsRepo) AddAccount(ctx context.Context, input domain.SavingsAccountAddInput) (domain.SavingsAccount, error) {
	if r.db == nil {
		return domain.SavingsAccount{}, fmt.Errorf("add savings account: db is nil")
	}
	if input.BankAccountID != nil {
		if err := r.validateActiveBankAccount(ctx, *input.BankAccountID); err != nil {
			return domain.SavingsAccount{}, err
		}
	}
	kind := input.Kind
	if kind == "" {
		kind = domain.SavingsAccountKindUser
	}

	result, err := r.queries.CreateSavingsAccount(ctx, queries.CreateSavingsAccountParams{
		Name:                input.Name,
		Kind:                kind,
		CurrencyCode:        input.CurrencyCode,
		BankAccountID:       nullableInt64(input.BankAccountID),
		OpeningBalanceMinor: nullableInt64(input.OpeningBalanceMinor),
		OpeningDate:         nullableStringPtr(input.OpeningDate),
	})
	if err != nil {
		if isUniqueConstraintError(err) {
			return domain.SavingsAccount{}, domain.ErrSavingsAccountNameConflict
		}
		return domain.SavingsAccount{}, fmt.Errorf("add savings account: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return domain.SavingsAccount{}, fmt.Errorf("add savings account read id: %w", err)
	}
	return r.GetAccount(ctx, id)
}

func (r *SavingsRepo) GetAccount(ctx context.Context, id int64) (domain.SavingsAccount, error) {
	row, err := r.queries.GetSavingsAccountByID(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.SavingsAccount{}, domain.ErrSavingsAccountNotFound
		}
		return domain.SavingsAccount{}, fmt.Errorf("get savings account: %w", err)
	}
	return mapSQLCSavingsAccountToDomain(row), nil
}

func (r *SavingsRepo) GetActiveAccountByName(ctx context.Context, name string) (domain.SavingsAccount, error) {
	row, err := r.queries.GetActiveSavingsAccountByName(ctx, strings.TrimSpace(name))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.SavingsAccount{}, domain.ErrSavingsAccountNotFound
		}
		return domain.SavingsAccount{}, fmt.Errorf("get savings account by name: %w", err)
	}
	return mapSQLCSavingsAccountToDomain(row), nil
}

func (r *SavingsRepo) ListAccounts(ctx context.Context, includeArchived bool) ([]domain.SavingsAccount, error) {
	rows, err := r.queries.ListSavingsAccounts(ctx, boolToInt64(includeArchived))
	if err != nil {
		return nil, fmt.Errorf("list savings accounts: %w", err)
	}
	accounts := make([]domain.SavingsAccount, 0, len(rows))
	for _, row := range rows {
		accounts = append(accounts, mapSQLCSavingsAccountToDomain(row))
	}
	return accounts, nil
}

// FindActiveAccountByBankAccount returns the oldest active user account linked
// to bankAccountID in currencyCode, or nil when there is none.
func (r *SavingsRepo) FindActiveAccountByBankAccount(ctx context.Context, bankAccountID int64, currencyCode string) (*domain.SavingsAccount, error) {
	rows, err := r.queries.ListActiveSavingsAccountsByBankAccount(ctx, queries.ListActiveSavingsAccountsByBankAccountParams{
		BankAccountID: sql.NullInt64{Int64: bankAccountID, Valid: true},
		CurrencyCode:  currencyCode,
	})
	if err != nil {
		return nil, fmt.Errorf("find savings account by bank account: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	account := mapSQLCSavingsAccountToDomain(rows[0])
	return &account, nil
}

// GetOrCreateUnassignedAccount returns the active per-currency unassigned
// account, creating it when missing.
func (r *SavingsRepo) GetOrCreateUnassignedAccount(ctx context.Context, currencyCode string) (domain.SavingsAccount, error) {
	row, err := r.queries.GetActiveUnassignedSavingsAccount(ctx, currencyCode)
	if err == nil {
		return mapSQLCSavingsAccountToDomain(row), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.SavingsAccount{}, fmt.Errorf("get unassigned savings account: %w", err)
	}
	return r.AddAccount(ctx, domain.SavingsAccountAddInput{
		Name:         domain.UnassignedSavingsAccountNamePrefix + currencyCode,
		Kind:         domain.SavingsAccountKindUnassigned,
		CurrencyCode: currencyCode,
	})
}

// SaveAccount writes the mutable fields of an active account.
func (r *SavingsRepo) SaveAccount(ctx context.Context, account domain.SavingsAccount) (domain.SavingsAccount, error) {
	if account.BankAccountID != nil {
		if err := r.validateActiveBankAccount(ctx, *account.BankAccountID); err != nil {
			return domain.SavingsAccount{}, err
		}
	}
	result, err := r.queries.UpdateSavingsAccount(ctx, queries.UpdateSavingsAccountParams{
		Name:                account.Name,
		BankAccountID:       nullableInt64(account.BankAccountID),
		OpeningBalanceMinor: nullableInt64(account.OpeningBalanceMinor),
		OpeningDate:         nullableStringPtr(account.OpeningDate),
		UpdatedAtUtc:        nowUTC(),
		ID:                  account.ID,
	})
	if err != nil {
		if isUniqueConstraintError(err) {
			return domain.SavingsAccount{}, domain.ErrSavingsAccountNameConflict
		}
		return domain.SavingsAccount{}, fmt.Errorf("update savings account: %w", err)
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return domain.SavingsAccount{}, domain.ErrSavingsAccountArchived
	}
	return r.GetAccount(ctx, account.ID)
}

func (r *SavingsRepo) ArchiveAccount(ctx context.Context, id int64) (domain.SavingsAccount, error) {
	current, err := r.GetAccount(ctx, id)
	if err != nil {
		return domain.SavingsAccount{}, err
	}
	if current.ArchivedAtUTC != nil {
		return domain.SavingsAccount{}, domain.ErrSavingsAccountArchived
	}
	if _, err := r.queries.ArchiveSavingsAccount(ctx, queries.ArchiveSavingsAccountParams{
		ArchivedAtUtc: sql.NullString{String: nowUTC(), Valid: true},
		ID:            id,
	}); err != nil {
		return domain.SavingsAccount{}, fmt.Errorf("archive savings account: %w", err)
	}
	return r.GetAccount(ctx, id)
}

// ---- Savings movements ----

func (r *SavingsRepo) AddMovement(ctx context.Context, input domain.SavingsMovementAddInput) (domain.SavingsMovement, error) {
	if r.db == nil {
		return domain.SavingsMovement{}, fmt.Errorf("add savings movement: db is nil")
	}
	if input.GeneralBankAccountID != nil {
		if err := r.validateActiveBankAccount(ctx, *input.GeneralBankAccountID); err != nil {
			return domain.SavingsMovement{}, err
		}
	}
	depositOrigin := sql.NullString{}
	if input.MovementType == domain.SavingsMovementTypeDeposit {
		depositOrigin = sql.NullString{String: input.DepositOrigin, Valid: true}
	}

	result, err := r.queries.CreateSavingsMovement(ctx, queries.CreateSavingsMovementParams{
		AccountID:            input.AccountID,
		MovementType:         input.MovementType,
		DepositOrigin:        depositOrigin,
		AmountMinor:          input.AmountMinor,
		CurrencyCode:         input.CurrencyCode,
		MovementDateUtc:      input.MovementDateUTC,
		Note:                 nullableTrimmedString(input.Note),
		SourceRef:            nullableTrimmedString(input.SourceRef),
		GeneralBankAccountID: nullableInt64(input.GeneralBankAccountID),
	})
	if err != nil {
		if isUniqueConstraintError(err) {
			return domain.SavingsMovement{}, domain.ErrSavingsSourceRefConflict
		}
		return domain.SavingsMovement{}, fmt.Errorf("add savings movement: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return domain.SavingsMovement{}, fmt.Errorf("add savings movement read id: %w", err)
	}
	return r.GetMovement(ctx, id)
}

func (r *SavingsRepo) GetMovement(ctx context.Context, id int64) (domain.SavingsMovement, error) {
	row, err := r.queries.GetSavingsMovementByID(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.SavingsMovement{}, domain.ErrSavingsMovementNotFound
		}
		return domain.SavingsMovement{}, fmt.Errorf("get savings movement: %w", err)
	}
	return mapSQLCSavingsMovementToDomain(row), nil
}

func (r *SavingsRepo) ListMovements(ctx context.Context, filter domain.SavingsMovementListFilter) ([]domain.SavingsMovement, error) {
	rows, err := r.queries.ListSavingsMovements(ctx, queries.ListSavingsMovementsParams{
		IncludeDeleted: boolToInt64(filter.IncludeDeleted),
		AccountID:      nullableInt64(filter.AccountID),
		MovementType:   nullableString(filter.MovementType),
		DateFromUtc:    nullableString(filter.DateFromUTC),
		DateToUtc:      nullableString(filter.DateToUTC),
		SourceRef:      nullableString(strings.TrimSpace(filter.SourceRef)),
	})
	if err != nil {
		return nil, fmt.Errorf("list savings movements: %w", err)
	}
	movements := make([]domain.SavingsMovement, 0, len(rows))
	for _, row := range rows {
		movements = append(movements, mapSQLCSavingsMovementToDomain(row))
	}
	return movements, nil
}

// SaveMovement writes all mutable fields of an active movement.
func (r *SavingsRepo) SaveMovement(ctx context.Context, movement domain.SavingsMovement) (domain.SavingsMovement, error) {
	if movement.GeneralBankAccountID != nil {
		if err := r.validateActiveBankAccount(ctx, *movement.GeneralBankAccountID); err != nil {
			return domain.SavingsMovement{}, err
		}
	}
	result, err := r.queries.UpdateSavingsMovement(ctx, queries.UpdateSavingsMovementParams{
		AccountID:            movement.AccountID,
		MovementType:         movement.MovementType,
		DepositOrigin:        nullableStringPtr(movement.DepositOrigin),
		AmountMinor:          movement.AmountMinor,
		CurrencyCode:         movement.CurrencyCode,
		MovementDateUtc:      movement.MovementDateUTC,
		Note:                 nullableStringPtr(movement.Note),
		SourceRef:            nullableStringPtr(movement.SourceRef),
		GeneralBankAccountID: nullableInt64(movement.GeneralBankAccountID),
		UpdatedAtUtc:         nowUTC(),
		ID:                   movement.ID,
	})
	if err != nil {
		if isUniqueConstraintError(err) {
			return domain.SavingsMovement{}, domain.ErrSavingsSourceRefConflict
		}
		return domain.SavingsMovement{}, fmt.Errorf("update savings movement: %w", err)
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return domain.SavingsMovement{}, domain.ErrSavingsMovementNotFound
	}
	return r.GetMovement(ctx, movement.ID)
}

func (r *SavingsRepo) DeleteMovement(ctx context.Context, id int64) (domain.SavingsMovement, error) {
	result, err := r.queries.SoftDeleteSavingsMovement(ctx, queries.SoftDeleteSavingsMovementParams{
		DeletedAtUtc: sql.NullString{String: nowUTC(), Valid: true},
		ID:           id,
	})
	if err != nil {
		return domain.SavingsMovement{}, fmt.Errorf("delete savings movement: %w", err)
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return domain.SavingsMovement{}, domain.ErrSavingsMovementNotFound
	}
	return r.GetMovement(ctx, id)
}

// ---- Entry savings funding ----

// SetEntryFunding replaces the active funding of an entry (soft-deleting the
// previous one) in a single transaction.
func (r *SavingsRepo) SetEntryFunding(ctx context.Context, input domain.EntrySavingsFundingSetInput) (domain.EntrySavingsFunding, error) {
	if r.db == nil {
		return domain.EntrySavingsFunding{}, fmt.Errorf("set entry savings funding: db is nil")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.EntrySavingsFunding{}, fmt.Errorf("set entry savings funding begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := r.queries.WithTx(tx)

	if _, err := q.SoftDeleteEntrySavingsFunding(ctx, queries.SoftDeleteEntrySavingsFundingParams{
		DeletedAtUtc:  sql.NullString{String: nowUTC(), Valid: true},
		TransactionID: input.EntryID,
	}); err != nil {
		return domain.EntrySavingsFunding{}, fmt.Errorf("set entry savings funding clear previous: %w", err)
	}
	if _, err := q.CreateEntrySavingsFunding(ctx, queries.CreateEntrySavingsFundingParams{
		TransactionID: input.EntryID,
		AccountID:     input.AccountID,
		AmountMinor:   nullableInt64(input.AmountMinor),
		Note:          nullableTrimmedString(input.Note),
	}); err != nil {
		return domain.EntrySavingsFunding{}, fmt.Errorf("set entry savings funding: %w", err)
	}
	row, err := q.GetActiveEntrySavingsFunding(ctx, input.EntryID)
	if err != nil {
		return domain.EntrySavingsFunding{}, fmt.Errorf("set entry savings funding load: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.EntrySavingsFunding{}, fmt.Errorf("set entry savings funding commit: %w", err)
	}
	return mapSQLCEntrySavingsFundingToDomain(row), nil
}

func (r *SavingsRepo) ClearEntryFunding(ctx context.Context, entryID int64) (domain.EntrySavingsFunding, error) {
	row, err := r.queries.GetActiveEntrySavingsFunding(ctx, entryID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.EntrySavingsFunding{}, domain.ErrSavingsFundingNotFound
		}
		return domain.EntrySavingsFunding{}, fmt.Errorf("clear entry savings funding: %w", err)
	}
	if _, err := r.queries.SoftDeleteEntrySavingsFunding(ctx, queries.SoftDeleteEntrySavingsFundingParams{
		DeletedAtUtc:  sql.NullString{String: nowUTC(), Valid: true},
		TransactionID: entryID,
	}); err != nil {
		return domain.EntrySavingsFunding{}, fmt.Errorf("clear entry savings funding: %w", err)
	}
	return mapSQLCEntrySavingsFundingToDomain(row), nil
}

func (r *SavingsRepo) ListEntryFundings(ctx context.Context) (map[int64]domain.EntrySavingsFunding, error) {
	rows, err := r.queries.ListActiveEntrySavingsFundings(ctx)
	if err != nil {
		return nil, fmt.Errorf("list entry savings fundings: %w", err)
	}
	out := make(map[int64]domain.EntrySavingsFunding, len(rows))
	for _, row := range rows {
		out[row.TransactionID] = mapSQLCEntrySavingsFundingToDomain(row)
	}
	return out, nil
}

// ---- Legacy savings-event view ----

// AddEvent records a legacy savings event (transfer_to_savings or
// independent_add) as a deposit movement on input.SavingsAccountID.
func (r *SavingsRepo) AddEvent(ctx context.Context, input domain.SavingsEventAddInput) (domain.SavingsEvent, error) {
	if r.db == nil {
		return domain.SavingsEvent{}, fmt.Errorf("add savings event: db is nil")
	}
	if input.DestinationBankAccountID != nil {
		if err := r.validateActiveBankAccount(ctx, *input.DestinationBankAccountID); err != nil {
			return domain.SavingsEvent{}, err
		}
	}
	origin := domain.SavingsDepositOriginExternal
	if input.EventType == domain.SavingsEventTypeTransferToSavings {
		origin = domain.SavingsDepositOriginTransfer
	}
	movement, err := r.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID:            input.SavingsAccountID,
		MovementType:         domain.SavingsMovementTypeDeposit,
		DepositOrigin:        origin,
		AmountMinor:          input.AmountMinor,
		CurrencyCode:         input.CurrencyCode,
		MovementDateUTC:      input.EventDateUTC,
		Note:                 input.Note,
		GeneralBankAccountID: input.SourceBankAccountID,
	})
	if err != nil {
		return domain.SavingsEvent{}, fmt.Errorf("add savings event: %w", err)
	}

	event := domain.SavingsEvent{
		ID:                       movement.ID,
		SavingsAccountID:         movement.AccountID,
		EventType:                input.EventType,
		AmountMinor:              movement.AmountMinor,
		CurrencyCode:             movement.CurrencyCode,
		EventDateUTC:             movement.MovementDateUTC,
		SourceBankAccountID:      movement.GeneralBankAccountID,
		DestinationBankAccountID: input.DestinationBankAccountID,
		CreatedAtUTC:             movement.CreatedAtUTC,
	}
	if movement.Note != nil {
		event.Note = *movement.Note
	}
	if event.DestinationBankAccountID == nil {
		account, err := r.GetAccount(ctx, movement.AccountID)
		if err == nil {
			event.DestinationBankAccountID = account.BankAccountID
		}
	}
	return event, nil
}

// ListEvents exposes the savings-account model as legacy savings events for
// the general/savings replays: deposits keep their legacy type (transfer ->
// transfer_to_savings, external -> independent_add), withdrawals become
// withdrawal_from_savings and account opening balances become
// opening_balance events dated on the opening date. Valuations are excluded.
func (r *SavingsRepo) ListEvents(ctx context.Context, filter domain.SavingsEventListFilter) ([]domain.SavingsEvent, error) {
	if r.db == nil {
		return nil, fmt.Errorf("list savings events: db is nil")
	}

	// Date bounds are applied in Go on parsed instants (see
	// domain.TimestampInRange), not as SQL string comparisons.
	rows, err := r.queries.ListActiveSavingsMovementsWithBankAccount(ctx, queries.ListActiveSavingsMovementsWithBankAccountParams{})
	if err != nil {
		return nil, fmt.Errorf("list savings events: %w", err)
	}
	accounts, err := r.ListAccounts(ctx, true)
	if err != nil {
		return nil, err
	}
	openingDateByAccount := make(map[int64]string, len(accounts))
	for _, account := range accounts {
		if account.OpeningBalanceMinor != nil && account.OpeningDate != nil {
			openingDateByAccount[account.ID] = *account.OpeningDate
		}
	}

	events := make([]domain.SavingsEvent, 0, len(rows))
	for _, row := range rows {
		inRange, err := domain.TimestampInRange(row.MovementDateUtc, filter.DateFromUTC, filter.DateToUTC)
		if err != nil {
			return nil, err
		}
		if !inRange {
			continue
		}
		// Movements on or before an account's opening date are already part
		// of the opening balance (emitted below as an opening_balance event):
		// counting them again would double count.
		if openingDate, ok := openingDateByAccount[row.AccountID]; ok {
			after, err := domain.IsAfterOpeningDate(row.MovementDateUtc, openingDate)
			if err != nil {
				return nil, err
			}
			if !after {
				continue
			}
		}
		event := domain.SavingsEvent{
			ID:               row.ID,
			SavingsAccountID: row.AccountID,
			AmountMinor:      row.AmountMinor,
			CurrencyCode:     row.CurrencyCode,
			EventDateUTC:     row.MovementDateUtc,
			CreatedAtUTC:     row.CreatedAtUtc,
		}
		if row.Note.Valid {
			event.Note = row.Note.String
		}
		switch row.MovementType {
		case domain.SavingsMovementTypeDeposit:
			event.EventType = domain.SavingsEventTypeTransferToSavings
			if row.DepositOrigin.Valid && row.DepositOrigin.String == domain.SavingsDepositOriginExternal {
				event.EventType = domain.SavingsEventTypeIndependentAdd
			}
			event.SourceBankAccountID = ptrInt64FromNull(row.GeneralBankAccountID)
			event.DestinationBankAccountID = ptrInt64FromNull(row.SavingsBankAccountID)
		case domain.SavingsMovementTypeWithdrawal:
			event.EventType = domain.SavingsEventTypeWithdrawal
			event.SourceBankAccountID = ptrInt64FromNull(row.SavingsBankAccountID)
			event.DestinationBankAccountID = ptrInt64FromNull(row.GeneralBankAccountID)
		default:
			continue
		}
		if filter.EventType != "" && filter.EventType != event.EventType {
			continue
		}
		events = append(events, event)
	}

	if filter.EventType == "" || filter.EventType == domain.SavingsEventTypeOpeningBalance {
		for _, account := range accounts {
			if account.OpeningBalanceMinor == nil || account.OpeningDate == nil || *account.OpeningBalanceMinor == 0 {
				continue
			}
			openingDay, err := time.Parse("2006-01-02", *account.OpeningDate)
			if err != nil {
				return nil, domain.ErrInvalidOpeningDate
			}
			dateUTC := openingDay.UTC().Format(time.RFC3339Nano)
			inRange, err := domain.TimestampInRange(dateUTC, filter.DateFromUTC, filter.DateToUTC)
			if err != nil {
				return nil, err
			}
			if !inRange {
				continue
			}
			events = append(events, domain.SavingsEvent{
				// Negative IDs keep synthetic opening events distinct from movements.
				ID:                       -account.ID,
				SavingsAccountID:         account.ID,
				EventType:                domain.SavingsEventTypeOpeningBalance,
				AmountMinor:              *account.OpeningBalanceMinor,
				CurrencyCode:             account.CurrencyCode,
				EventDateUTC:             dateUTC,
				DestinationBankAccountID: account.BankAccountID,
				CreatedAtUTC:             account.CreatedAtUTC,
			})
		}
	}

	eventTimes := make(map[int64]time.Time, len(events))
	for _, event := range events {
		parsed, err := time.Parse(time.RFC3339Nano, event.EventDateUTC)
		if err != nil {
			return nil, domain.ErrInvalidTransactionDate
		}
		eventTimes[event.ID] = parsed
	}
	sort.SliceStable(events, func(i, j int) bool {
		left, right := eventTimes[events[i].ID], eventTimes[events[j].ID]
		if !left.Equal(right) {
			return left.Before(right)
		}
		return events[i].ID < events[j].ID
	})
	return events, nil
}

// ---- mapping helpers ----

func mapSQLCSavingsAccountToDomain(row queries.SavingsAccount) domain.SavingsAccount {
	return domain.SavingsAccount{
		ID:                  row.ID,
		Name:                row.Name,
		Kind:                row.Kind,
		CurrencyCode:        row.CurrencyCode,
		BankAccountID:       ptrInt64FromNull(row.BankAccountID),
		OpeningBalanceMinor: ptrInt64FromNull(row.OpeningBalanceMinor),
		OpeningDate:         ptrStringFromNull(row.OpeningDate),
		CreatedAtUTC:        row.CreatedAtUtc,
		UpdatedAtUTC:        row.UpdatedAtUtc,
		ArchivedAtUTC:       ptrStringFromNull(row.ArchivedAtUtc),
	}
}

func mapSQLCSavingsMovementToDomain(row queries.SavingsMovement) domain.SavingsMovement {
	return domain.SavingsMovement{
		ID:                   row.ID,
		AccountID:            row.AccountID,
		MovementType:         row.MovementType,
		DepositOrigin:        ptrStringFromNull(row.DepositOrigin),
		AmountMinor:          row.AmountMinor,
		CurrencyCode:         row.CurrencyCode,
		MovementDateUTC:      row.MovementDateUtc,
		Note:                 ptrStringFromNull(row.Note),
		SourceRef:            ptrStringFromNull(row.SourceRef),
		GeneralBankAccountID: ptrInt64FromNull(row.GeneralBankAccountID),
		LegacySavingsEventID: ptrInt64FromNull(row.LegacySavingsEventID),
		CreatedAtUTC:         row.CreatedAtUtc,
		UpdatedAtUTC:         row.UpdatedAtUtc,
		DeletedAtUTC:         ptrStringFromNull(row.DeletedAtUtc),
	}
}

func mapSQLCEntrySavingsFundingToDomain(row queries.EntrySavingsFunding) domain.EntrySavingsFunding {
	return domain.EntrySavingsFunding{
		EntryID:      row.TransactionID,
		AccountID:    row.AccountID,
		AmountMinor:  ptrInt64FromNull(row.AmountMinor),
		Note:         ptrStringFromNull(row.Note),
		CreatedAtUTC: row.CreatedAtUtc,
	}
}

func (r *SavingsRepo) validateActiveBankAccount(ctx context.Context, bankAccountID int64) error {
	exists, err := r.queries.ExistsActiveBankAccountByID(ctx, bankAccountID)
	if err != nil {
		return fmt.Errorf("validate bank account: %w", err)
	}
	if !isTruthy(exists) {
		return domain.ErrBankAccountNotFound
	}
	return nil
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func nullableTrimmedString(value string) sql.NullString {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: trimmed, Valid: true}
}

// GetActiveEntry returns the active entry fields needed to validate a savings
// funding (type, amount, currency).
func (r *SavingsRepo) GetActiveEntry(ctx context.Context, entryID int64) (domain.Entry, error) {
	row, err := r.queries.GetActiveEntryByID(ctx, entryID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Entry{}, domain.ErrEntryNotFound
		}
		return domain.Entry{}, fmt.Errorf("get entry for savings funding: %w", err)
	}
	return domain.Entry{
		ID:                 row.ID,
		Type:               row.Type,
		AmountMinor:        row.AmountMinor,
		CurrencyCode:       row.CurrencyCode,
		TransactionDateUTC: row.TransactionDateUtc,
	}, nil
}
