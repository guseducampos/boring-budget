package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"boring-budget/internal/domain"
	queries "boring-budget/internal/store/sqlite/sqlc"
)

// BudgetRepo stores the tax reserve configuration, manual tax reserve
// payments and budget-model settings.
type BudgetRepo struct {
	db      *sql.DB
	queries *queries.Queries
}

func NewBudgetRepo(db *sql.DB) *BudgetRepo {
	return &BudgetRepo{db: db, queries: queries.New(db)}
}

func (r *BudgetRepo) GetTaxReserveSettings(ctx context.Context) (domain.TaxReserveSettings, error) {
	row, err := r.queries.GetTaxReserveSettings(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.TaxReserveSettings{}, domain.ErrTaxReserveNotConfigured
		}
		return domain.TaxReserveSettings{}, fmt.Errorf("get tax reserve settings: %w", err)
	}
	extras := []domain.TaxPaymentCategory{}
	if strings.TrimSpace(row.ExtraPaymentCategories) != "" {
		if err := json.Unmarshal([]byte(row.ExtraPaymentCategories), &extras); err != nil {
			return domain.TaxReserveSettings{}, fmt.Errorf("decode tax reserve extra payment categories: %w", err)
		}
	}
	if len(extras) == 0 {
		extras = nil
	}
	dueDates := []string{}
	if strings.TrimSpace(row.DueDates) != "" {
		dueDates = strings.Split(row.DueDates, ",")
	}
	return domain.TaxReserveSettings{
		CurrencyCode:             row.CurrencyCode,
		MonthlySetAsideMinor:     row.MonthlySetAsideMinor,
		StartMonth:               row.StartMonthKey,
		OpeningDate:              ptrStringFromNull(row.OpeningDate),
		OpeningBalanceMinor:      ptrInt64FromNull(row.OpeningBalanceMinor),
		PaymentCategoryID:        ptrInt64FromNull(row.PaymentCategoryID),
		PaymentLabelID:           ptrInt64FromNull(row.PaymentLabelID),
		DueDates:                 dueDates,
		NextPaymentEstimateMinor: ptrInt64FromNull(row.NextPaymentEstimateMinor),
		ExtraPaymentCategories:   extras,
		CreatedAtUTC:             row.CreatedAtUtc,
		UpdatedAtUTC:             row.UpdatedAtUtc,
	}, nil
}

func (r *BudgetRepo) SaveTaxReserveSettings(ctx context.Context, settings domain.TaxReserveSettings) (domain.TaxReserveSettings, error) {
	if settings.PaymentCategoryID != nil {
		exists, err := r.queries.ExistsActiveCategoryByID(ctx, *settings.PaymentCategoryID)
		if err != nil {
			return domain.TaxReserveSettings{}, fmt.Errorf("validate tax category: %w", err)
		}
		if !isTruthy(exists) {
			return domain.TaxReserveSettings{}, domain.ErrCategoryNotFound
		}
	}
	for _, extra := range settings.ExtraPaymentCategories {
		exists, err := r.queries.ExistsActiveCategoryByID(ctx, extra.CategoryID)
		if err != nil {
			return domain.TaxReserveSettings{}, fmt.Errorf("validate extra tax category: %w", err)
		}
		if !isTruthy(exists) {
			return domain.TaxReserveSettings{}, domain.ErrCategoryNotFound
		}
	}
	extras := settings.ExtraPaymentCategories
	if extras == nil {
		extras = []domain.TaxPaymentCategory{}
	}
	extrasJSON, err := json.Marshal(extras)
	if err != nil {
		return domain.TaxReserveSettings{}, fmt.Errorf("encode tax reserve extra payment categories: %w", err)
	}
	if settings.PaymentLabelID != nil {
		if err := r.validateActiveLabel(ctx, *settings.PaymentLabelID); err != nil {
			return domain.TaxReserveSettings{}, err
		}
	}
	if _, err := r.queries.UpsertTaxReserveSettings(ctx, queries.UpsertTaxReserveSettingsParams{
		CurrencyCode:             settings.CurrencyCode,
		MonthlySetAsideMinor:     settings.MonthlySetAsideMinor,
		StartMonthKey:            settings.StartMonth,
		OpeningDate:              nullableStringPtr(settings.OpeningDate),
		OpeningBalanceMinor:      nullableInt64(settings.OpeningBalanceMinor),
		PaymentCategoryID:        nullableInt64(settings.PaymentCategoryID),
		PaymentLabelID:           nullableInt64(settings.PaymentLabelID),
		DueDates:                 strings.Join(settings.DueDates, ","),
		NextPaymentEstimateMinor: nullableInt64(settings.NextPaymentEstimateMinor),
		ExtraPaymentCategories:   string(extrasJSON),
		UpdatedAtUtc:             nowUTC(),
	}); err != nil {
		return domain.TaxReserveSettings{}, fmt.Errorf("save tax reserve settings: %w", err)
	}
	return r.GetTaxReserveSettings(ctx)
}

func (r *BudgetRepo) AddTaxPayment(ctx context.Context, input domain.TaxReservePaymentAddInput) (domain.TaxReservePayment, error) {
	result, err := r.queries.CreateTaxReservePayment(ctx, queries.CreateTaxReservePaymentParams{
		AmountMinor:    input.AmountMinor,
		CurrencyCode:   input.CurrencyCode,
		PaymentDateUtc: input.PaymentDateUTC,
		Note:           nullableTrimmedString(input.Note),
		SourceRef:      nullableTrimmedString(input.SourceRef),
	})
	if err != nil {
		if isUniqueConstraintError(err) {
			return domain.TaxReservePayment{}, domain.ErrTaxPaymentSourceRefExists
		}
		return domain.TaxReservePayment{}, fmt.Errorf("add tax payment: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return domain.TaxReservePayment{}, fmt.Errorf("add tax payment read id: %w", err)
	}
	return r.GetTaxPayment(ctx, id)
}

func (r *BudgetRepo) GetTaxPayment(ctx context.Context, id int64) (domain.TaxReservePayment, error) {
	row, err := r.queries.GetTaxReservePaymentByID(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.TaxReservePayment{}, domain.ErrTaxPaymentNotFound
		}
		return domain.TaxReservePayment{}, fmt.Errorf("get tax payment: %w", err)
	}
	return mapSQLCTaxPaymentToDomain(row), nil
}

func (r *BudgetRepo) ListTaxPayments(ctx context.Context, fromUTC, toUTC string, includeDeleted bool) ([]domain.TaxReservePayment, error) {
	rows, err := r.queries.ListTaxReservePayments(ctx, queries.ListTaxReservePaymentsParams{
		IncludeDeleted: boolToInt64(includeDeleted),
		DateFromUtc:    nullableString(fromUTC),
		DateToUtc:      nullableString(toUTC),
	})
	if err != nil {
		return nil, fmt.Errorf("list tax payments: %w", err)
	}
	out := make([]domain.TaxReservePayment, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapSQLCTaxPaymentToDomain(row))
	}
	return out, nil
}

func (r *BudgetRepo) DeleteTaxPayment(ctx context.Context, id int64) (domain.TaxReservePayment, error) {
	result, err := r.queries.SoftDeleteTaxReservePayment(ctx, queries.SoftDeleteTaxReservePaymentParams{
		DeletedAtUtc: sql.NullString{String: nowUTC(), Valid: true},
		ID:           id,
	})
	if err != nil {
		return domain.TaxReservePayment{}, fmt.Errorf("delete tax payment: %w", err)
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return domain.TaxReservePayment{}, domain.ErrTaxPaymentNotFound
	}
	return r.GetTaxPayment(ctx, id)
}

func (r *BudgetRepo) GetBudgetSettings(ctx context.Context) (domain.BudgetSettings, error) {
	row, err := r.queries.GetBudgetSettings(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.BudgetSettings{}, nil
		}
		return domain.BudgetSettings{}, fmt.Errorf("get budget settings: %w", err)
	}
	return domain.BudgetSettings{
		OwnTransferLabelID: ptrInt64FromNull(row.OwnTransferLabelID),
		UpdatedAtUTC:       row.UpdatedAtUtc,
	}, nil
}

func (r *BudgetRepo) SaveBudgetSettings(ctx context.Context, settings domain.BudgetSettings) (domain.BudgetSettings, error) {
	if settings.OwnTransferLabelID != nil {
		if err := r.validateActiveLabel(ctx, *settings.OwnTransferLabelID); err != nil {
			return domain.BudgetSettings{}, err
		}
	}
	if _, err := r.queries.UpsertBudgetSettings(ctx, queries.UpsertBudgetSettingsParams{
		OwnTransferLabelID: nullableInt64(settings.OwnTransferLabelID),
		UpdatedAtUtc:       nowUTC(),
	}); err != nil {
		return domain.BudgetSettings{}, fmt.Errorf("save budget settings: %w", err)
	}
	return r.GetBudgetSettings(ctx)
}

func (r *BudgetRepo) validateActiveLabel(ctx context.Context, labelID int64) error {
	exists, err := r.queries.ExistsActiveLabelByID(ctx, labelID)
	if err != nil {
		return fmt.Errorf("validate label: %w", err)
	}
	if !isTruthy(exists) {
		return domain.ErrLabelNotFound
	}
	return nil
}

func mapSQLCTaxPaymentToDomain(row queries.TaxReservePayment) domain.TaxReservePayment {
	return domain.TaxReservePayment{
		ID:             row.ID,
		AmountMinor:    row.AmountMinor,
		CurrencyCode:   row.CurrencyCode,
		PaymentDateUTC: row.PaymentDateUtc,
		Note:           ptrStringFromNull(row.Note),
		SourceRef:      ptrStringFromNull(row.SourceRef),
		CreatedAtUTC:   row.CreatedAtUtc,
		DeletedAtUTC:   ptrStringFromNull(row.DeletedAtUtc),
	}
}
