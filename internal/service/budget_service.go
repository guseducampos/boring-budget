package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"boring-budget/internal/domain"
)

var ErrBudgetCurrencyRequired = errors.New("currency is required (no tax reserve or default currency configured)")

type BudgetRepository interface {
	GetTaxReserveSettings(ctx context.Context) (domain.TaxReserveSettings, error)
	SaveTaxReserveSettings(ctx context.Context, settings domain.TaxReserveSettings) (domain.TaxReserveSettings, error)
	AddTaxPayment(ctx context.Context, input domain.TaxReservePaymentAddInput) (domain.TaxReservePayment, error)
	ListTaxPayments(ctx context.Context, fromUTC, toUTC string, includeDeleted bool) ([]domain.TaxReservePayment, error)
	DeleteTaxPayment(ctx context.Context, id int64) (domain.TaxReservePayment, error)
	GetBudgetSettings(ctx context.Context) (domain.BudgetSettings, error)
	SaveBudgetSettings(ctx context.Context, settings domain.BudgetSettings) (domain.BudgetSettings, error)
}

type BudgetEntryReader interface {
	List(ctx context.Context, filter domain.EntryListFilter) ([]domain.Entry, error)
}

type BudgetSavingsReader interface {
	ListAccounts(ctx context.Context, includeArchived bool) ([]domain.SavingsAccount, error)
	ListMovements(ctx context.Context, filter domain.SavingsMovementListFilter) ([]domain.SavingsMovement, error)
	ListEntryFundings(ctx context.Context) (map[int64]domain.EntrySavingsFunding, error)
}

type BudgetDefaultCurrencyReader interface {
	Get(ctx context.Context) (domain.Settings, error)
}

// BudgetService implements the tax reserve and the monthly budget report.
type BudgetService struct {
	repo     BudgetRepository
	entries  BudgetEntryReader
	savings  BudgetSavingsReader
	defaults BudgetDefaultCurrencyReader
	now      func() time.Time
}

type BudgetServiceOption func(*BudgetService)

func WithBudgetDefaultCurrencyReader(reader BudgetDefaultCurrencyReader) BudgetServiceOption {
	return func(s *BudgetService) { s.defaults = reader }
}

func WithBudgetClock(now func() time.Time) BudgetServiceOption {
	return func(s *BudgetService) {
		if now != nil {
			s.now = now
		}
	}
}

func NewBudgetService(repo BudgetRepository, entries BudgetEntryReader, savings BudgetSavingsReader, opts ...BudgetServiceOption) (*BudgetService, error) {
	if repo == nil || entries == nil || savings == nil {
		return nil, fmt.Errorf("budget service: repo, entry reader and savings reader are required")
	}
	s := &BudgetService{repo: repo, entries: entries, savings: savings, now: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// TaxReserveConfigInput is a partial update; on first configuration
// MonthlySetAsideMinor and StartMonth are required.
type TaxReserveConfigInput struct {
	CurrencyCode         *string
	MonthlySetAsideMinor *int64
	StartMonth           *string
	SetOpening           bool
	OpeningBalanceMinor  *int64
	OpeningDate          *string
	SetCategory          bool
	CategoryID           *int64
	SetLabel             bool
	LabelID              *int64
	DueDates             *string
	SetEstimate          bool
	EstimateMinor        *int64
	// ExtraPaymentCategories, when non-nil, replaces the extra payment
	// categories (an empty slice clears them).
	ExtraPaymentCategories *[]domain.TaxPaymentCategory
}

func (s *BudgetService) GetTaxReserveSettings(ctx context.Context) (domain.TaxReserveSettings, error) {
	return s.repo.GetTaxReserveSettings(ctx)
}

func (s *BudgetService) ConfigureTaxReserve(ctx context.Context, input TaxReserveConfigInput) (domain.TaxReserveSettings, []domain.Warning, error) {
	current, err := s.repo.GetTaxReserveSettings(ctx)
	isNew := false
	if err != nil {
		if !errors.Is(err, domain.ErrTaxReserveNotConfigured) {
			return domain.TaxReserveSettings{}, nil, err
		}
		isNew = true
		current = domain.TaxReserveSettings{DueDates: []string{}}
		if input.MonthlySetAsideMinor == nil || input.StartMonth == nil {
			return domain.TaxReserveSettings{}, nil, domain.ErrTaxReserveRequiresSetAside
		}
	}

	previousCurrency := current.CurrencyCode
	if input.CurrencyCode != nil {
		currency, err := domain.NormalizeCurrencyCode(*input.CurrencyCode)
		if err != nil {
			return domain.TaxReserveSettings{}, nil, err
		}
		if !isNew && currency != current.CurrencyCode {
			// Amounts are stored in minor units of the reserve currency; never
			// reinterpret them silently in another currency.
			missingOpening := current.OpeningBalanceMinor != nil && !input.SetOpening
			missingEstimate := current.NextPaymentEstimateMinor != nil && !input.SetEstimate
			if input.MonthlySetAsideMinor == nil || missingOpening || missingEstimate {
				return domain.TaxReserveSettings{}, nil, domain.ErrTaxReserveCurrencyAmounts
			}
		}
		current.CurrencyCode = currency
	} else if isNew {
		currency, err := s.defaultCurrency(ctx)
		if err != nil {
			return domain.TaxReserveSettings{}, nil, err
		}
		current.CurrencyCode = currency
	}
	if input.MonthlySetAsideMinor != nil {
		if *input.MonthlySetAsideMinor < 0 {
			return domain.TaxReserveSettings{}, nil, domain.ErrInvalidTaxSetAside
		}
		current.MonthlySetAsideMinor = *input.MonthlySetAsideMinor
	}
	if input.StartMonth != nil {
		month, err := domain.NormalizeMonthKey(*input.StartMonth)
		if err != nil {
			return domain.TaxReserveSettings{}, nil, err
		}
		current.StartMonth = month
	}
	if input.SetOpening {
		rawDate := ""
		if input.OpeningDate != nil {
			rawDate = *input.OpeningDate
		}
		hasDate := strings.TrimSpace(rawDate) != ""
		switch {
		case input.OpeningBalanceMinor == nil && !hasDate:
			current.OpeningBalanceMinor = nil
			current.OpeningDate = nil
		case input.OpeningBalanceMinor == nil || !hasDate:
			return domain.TaxReserveSettings{}, nil, domain.ErrOpeningBalanceIncomplete
		default:
			date, err := domain.NormalizeOpeningDate(rawDate)
			if err != nil {
				return domain.TaxReserveSettings{}, nil, err
			}
			balance := *input.OpeningBalanceMinor
			current.OpeningBalanceMinor = &balance
			current.OpeningDate = &date
		}
	}
	if input.SetCategory {
		if input.CategoryID != nil && *input.CategoryID <= 0 {
			return domain.TaxReserveSettings{}, nil, domain.ErrInvalidCategoryID
		}
		current.PaymentCategoryID = input.CategoryID
	}
	if input.ExtraPaymentCategories != nil {
		current.ExtraPaymentCategories = *input.ExtraPaymentCategories
	}
	if input.SetCategory || input.ExtraPaymentCategories != nil {
		extras, err := domain.NormalizeExtraPaymentCategories(current.ExtraPaymentCategories, current.PaymentCategoryID)
		if err != nil {
			return domain.TaxReserveSettings{}, nil, err
		}
		current.ExtraPaymentCategories = extras
	}
	if input.SetLabel {
		if input.LabelID != nil && *input.LabelID <= 0 {
			return domain.TaxReserveSettings{}, nil, domain.ErrInvalidLabelID
		}
		current.PaymentLabelID = input.LabelID
	}
	if input.DueDates != nil {
		dueDates, err := domain.NormalizeDueDates(*input.DueDates)
		if err != nil {
			return domain.TaxReserveSettings{}, nil, err
		}
		current.DueDates = dueDates
	}
	if input.SetEstimate {
		if input.EstimateMinor != nil && *input.EstimateMinor <= 0 {
			return domain.TaxReserveSettings{}, nil, domain.ErrInvalidTaxPaymentEstimate
		}
		current.NextPaymentEstimateMinor = input.EstimateMinor
	}
	warnings := []domain.Warning{}
	if !isNew && previousCurrency != current.CurrencyCode {
		warning, ok, err := s.currencyChangeWarning(ctx, current, previousCurrency)
		if err != nil {
			return domain.TaxReserveSettings{}, nil, err
		}
		if ok {
			warnings = append(warnings, warning)
		}
	}
	saved, err := s.repo.SaveTaxReserveSettings(ctx, current)
	if err != nil {
		return domain.TaxReserveSettings{}, nil, err
	}
	return saved, warnings, nil
}

// currencyChangeWarning reports payments recorded in the previous reserve
// currency: after the change they no longer count toward the reserve.
func (s *BudgetService) currencyChangeWarning(ctx context.Context, settings domain.TaxReserveSettings, previousCurrency string) (domain.Warning, bool, error) {
	manual, err := s.repo.ListTaxPayments(ctx, "", "", false)
	if err != nil {
		return domain.Warning{}, false, err
	}
	manualCount := len(domain.TaxPaymentItemsFromManual(manual, previousCurrency))
	entries, err := s.taxPaymentCategoryEntries(ctx, settings)
	if err != nil {
		return domain.Warning{}, false, err
	}
	old := settings
	old.CurrencyCode = previousCurrency
	entryCount := len(domain.TaxPaymentItemsFromEntries(entries, old))
	if manualCount == 0 && entryCount == 0 {
		return domain.Warning{}, false, nil
	}
	return domain.Warning{
		Code:    domain.WarningCodeTaxReserveCurrencyChanged,
		Message: "tax reserve currency changed; payments recorded in the previous currency no longer count toward the reserve",
		Details: map[string]any{
			"previous_currency_code": previousCurrency,
			"currency_code":          settings.CurrencyCode,
			"manual_payment_count":   manualCount,
			"entry_payment_count":    entryCount,
		},
	}, true, nil
}

// AddTaxPayment records a manual payment (refund=false) or refund/credit
// (refund=true, stored negative) in the reserve currency.
func (s *BudgetService) AddTaxPayment(ctx context.Context, amountMinor int64, refund bool, currencyCode, dateRaw, note, sourceRef string) (domain.TaxReservePayment, error) {
	settings, err := s.repo.GetTaxReserveSettings(ctx)
	if err != nil {
		return domain.TaxReservePayment{}, err
	}
	if err := domain.ValidateAmountMinor(amountMinor); err != nil {
		return domain.TaxReservePayment{}, err
	}
	currency := settings.CurrencyCode
	if strings.TrimSpace(currencyCode) != "" {
		currency, err = domain.NormalizeCurrencyCode(currencyCode)
		if err != nil {
			return domain.TaxReservePayment{}, err
		}
		if currency != settings.CurrencyCode {
			return domain.TaxReservePayment{}, domain.ErrTaxPaymentCurrency
		}
	}
	date, err := domain.NormalizeTransactionDateUTC(dateRaw)
	if err != nil {
		return domain.TaxReservePayment{}, err
	}
	signed := amountMinor
	if refund {
		signed = -amountMinor
	}
	return s.repo.AddTaxPayment(ctx, domain.TaxReservePaymentAddInput{
		AmountMinor:    signed,
		CurrencyCode:   currency,
		PaymentDateUTC: date,
		Note:           note,
		SourceRef:      sourceRef,
	})
}

func (s *BudgetService) ListTaxPayments(ctx context.Context, fromUTC, toUTC string, includeDeleted bool) ([]domain.TaxReservePayment, error) {
	if err := domain.ValidateDateRange(fromUTC, toUTC); err != nil {
		return nil, err
	}
	return s.listTaxPaymentsInRange(ctx, fromUTC, toUTC, includeDeleted)
}

// listTaxPaymentsInRange filters on parsed instants (see
// domain.TimestampInRange) instead of SQL string comparison.
func (s *BudgetService) listTaxPaymentsInRange(ctx context.Context, fromUTC, toUTC string, includeDeleted bool) ([]domain.TaxReservePayment, error) {
	payments, err := s.repo.ListTaxPayments(ctx, "", "", includeDeleted)
	if err != nil {
		return nil, err
	}
	out := make([]domain.TaxReservePayment, 0, len(payments))
	for _, payment := range payments {
		inRange, err := domain.TimestampInRange(payment.PaymentDateUTC, fromUTC, toUTC)
		if err != nil {
			return nil, err
		}
		if inRange {
			out = append(out, payment)
		}
	}
	return out, nil
}

func (s *BudgetService) DeleteTaxPayment(ctx context.Context, id int64) (domain.TaxReservePayment, error) {
	if id <= 0 {
		return domain.TaxReservePayment{}, domain.ErrInvalidTaxPaymentID
	}
	return s.repo.DeleteTaxPayment(ctx, id)
}

// TaxReserveStatus computes the reserve as of asOf (zero = now). The second
// return value carries the shortfall warning when applicable.
func (s *BudgetService) TaxReserveStatus(ctx context.Context, asOfUTC time.Time) (domain.TaxReserveStatus, []domain.Warning, error) {
	settings, err := s.repo.GetTaxReserveSettings(ctx)
	if err != nil {
		return domain.TaxReserveStatus{}, nil, err
	}
	if asOfUTC.IsZero() {
		asOfUTC = s.now().UTC()
	}
	return s.taxReserveStatus(ctx, settings, asOfUTC)
}

func (s *BudgetService) taxReserveStatus(ctx context.Context, settings domain.TaxReserveSettings, asOfUTC time.Time) (domain.TaxReserveStatus, []domain.Warning, error) {
	items := []domain.TaxPaymentItem{}
	entries, err := s.taxPaymentCategoryEntries(ctx, settings)
	if err != nil {
		return domain.TaxReserveStatus{}, nil, err
	}
	items = append(items, domain.TaxPaymentItemsFromEntries(entries, settings)...)
	manual, err := s.repo.ListTaxPayments(ctx, "", "", false)
	if err != nil {
		return domain.TaxReserveStatus{}, nil, err
	}
	items = append(items, domain.TaxPaymentItemsFromManual(manual, settings.CurrencyCode)...)

	status, err := domain.ComputeTaxReserveStatus(settings, items, asOfUTC)
	if err != nil {
		return domain.TaxReserveStatus{}, nil, err
	}
	warnings := []domain.Warning{}
	if warning, ok := domain.TaxReserveShortfallWarning(status); ok {
		warnings = append(warnings, warning)
	}
	return status, warnings, nil
}

// taxPaymentCategoryEntries lists the entries of the main and the extra
// payment categories (TaxPaymentItemsFromEntries applies the label filter,
// the currency and the extra categories' from_month).
func (s *BudgetService) taxPaymentCategoryEntries(ctx context.Context, settings domain.TaxReserveSettings) ([]domain.Entry, error) {
	out := []domain.Entry{}
	for _, categoryID := range domain.TaxPaymentCategoryIDs(settings) {
		id := categoryID
		entries, err := s.entries.List(ctx, domain.EntryListFilter{CategoryID: &id})
		if err != nil {
			return nil, err
		}
		out = append(out, entries...)
	}
	return out, nil
}

func (s *BudgetService) GetBudgetSettings(ctx context.Context) (domain.BudgetSettings, error) {
	return s.repo.GetBudgetSettings(ctx)
}

// SetOwnTransferLabel sets (or clears with nil) the label that marks entries
// as transfers between the user's own accounts.
func (s *BudgetService) SetOwnTransferLabel(ctx context.Context, labelID *int64) (domain.BudgetSettings, error) {
	if labelID != nil && *labelID <= 0 {
		return domain.BudgetSettings{}, domain.ErrInvalidLabelID
	}
	current, err := s.repo.GetBudgetSettings(ctx)
	if err != nil {
		return domain.BudgetSettings{}, err
	}
	current.OwnTransferLabelID = labelID
	return s.repo.SaveBudgetSettings(ctx, current)
}

// MonthlyReport builds the budget report for a calendar month (UTC). Balances
// (tax reserve and savings accounts) are as of the last instant of the month.
func (s *BudgetService) MonthlyReport(ctx context.Context, monthKey, currencyCode string) (domain.BudgetMonthlyReport, []domain.Warning, error) {
	month, err := domain.NormalizeMonthKey(monthKey)
	if err != nil {
		return domain.BudgetMonthlyReport{}, nil, err
	}
	startRaw, nextRaw, err := domain.MonthRangeUTC(month)
	if err != nil {
		return domain.BudgetMonthlyReport{}, nil, err
	}
	nextStart, err := time.Parse(time.RFC3339Nano, nextRaw)
	if err != nil {
		return domain.BudgetMonthlyReport{}, nil, err
	}
	monthEnd := nextStart.Add(-time.Nanosecond)
	endRaw := monthEnd.Format(time.RFC3339Nano)

	var taxSettings *domain.TaxReserveSettings
	settings, err := s.repo.GetTaxReserveSettings(ctx)
	switch {
	case err == nil:
		taxSettings = &settings
	case !errors.Is(err, domain.ErrTaxReserveNotConfigured):
		return domain.BudgetMonthlyReport{}, nil, err
	}

	currency := ""
	if strings.TrimSpace(currencyCode) != "" {
		currency, err = domain.NormalizeCurrencyCode(currencyCode)
		if err != nil {
			return domain.BudgetMonthlyReport{}, nil, err
		}
	} else if taxSettings != nil {
		currency = taxSettings.CurrencyCode
	} else {
		currency, err = s.defaultCurrency(ctx)
		if err != nil {
			return domain.BudgetMonthlyReport{}, nil, err
		}
	}

	budgetSettings, err := s.repo.GetBudgetSettings(ctx)
	if err != nil {
		return domain.BudgetMonthlyReport{}, nil, err
	}
	entries, err := s.entries.List(ctx, domain.EntryListFilter{DateFromUTC: startRaw, DateToUTC: endRaw})
	if err != nil {
		return domain.BudgetMonthlyReport{}, nil, err
	}
	fundings, err := s.savings.ListEntryFundings(ctx)
	if err != nil {
		return domain.BudgetMonthlyReport{}, nil, err
	}
	allMovements, err := s.savings.ListMovements(ctx, domain.SavingsMovementListFilter{})
	if err != nil {
		return domain.BudgetMonthlyReport{}, nil, err
	}
	monthMovements := []domain.SavingsMovement{}
	for _, movement := range allMovements {
		inMonth, err := domain.TimestampInRange(movement.MovementDateUTC, startRaw, endRaw)
		if err != nil {
			return domain.BudgetMonthlyReport{}, nil, err
		}
		if inMonth {
			monthMovements = append(monthMovements, movement)
		}
	}

	manualItems := []domain.TaxPaymentItem{}
	if taxSettings != nil && taxSettings.CurrencyCode == currency {
		manual, err := s.listTaxPaymentsInRange(ctx, startRaw, endRaw, false)
		if err != nil {
			return domain.BudgetMonthlyReport{}, nil, err
		}
		manualItems = domain.TaxPaymentItemsFromManual(manual, currency)
	}

	summary := domain.ComputeBudgetMonth(domain.BudgetMonthInput{
		MonthKey:       month,
		CurrencyCode:   currency,
		Entries:        entries,
		Fundings:       fundings,
		Movements:      monthMovements,
		ManualTaxItems: manualItems,
		TaxSettings:    taxSettings,
		BudgetSettings: budgetSettings,
	})
	warnings := append([]domain.Warning{}, summary.Warnings...)

	report := domain.BudgetMonthlyReport{
		MonthKey:     month,
		CurrencyCode: currency,
		FromUTC:      startRaw,
		ToUTC:        endRaw,
		Summary:      summary,
		Accounts:     []domain.SavingsAccountBalanceLine{},
	}

	if taxSettings != nil && taxSettings.CurrencyCode == currency {
		status, taxWarnings, err := s.taxReserveStatus(ctx, *taxSettings, monthEnd)
		if err != nil {
			return domain.BudgetMonthlyReport{}, nil, err
		}
		report.TaxReserve = &status
		warnings = append(warnings, taxWarnings...)
	}

	accounts, err := s.savings.ListAccounts(ctx, false)
	if err != nil {
		return domain.BudgetMonthlyReport{}, nil, err
	}
	byAccount := map[int64][]domain.SavingsMovement{}
	for _, movement := range allMovements {
		byAccount[movement.AccountID] = append(byAccount[movement.AccountID], movement)
	}
	for _, account := range accounts {
		if account.CurrencyCode != currency {
			continue
		}
		balance, err := domain.ComputeSavingsAccountBalance(account, byAccount[account.ID], monthEnd)
		if err != nil {
			return domain.BudgetMonthlyReport{}, nil, err
		}
		report.Accounts = append(report.Accounts, domain.SavingsAccountBalanceLine{Account: account, Balance: balance})
	}

	return report, warnings, nil
}

func (s *BudgetService) defaultCurrency(ctx context.Context) (string, error) {
	if s.defaults == nil {
		return "", ErrBudgetCurrencyRequired
	}
	settings, err := s.defaults.Get(ctx)
	if err != nil {
		if errors.Is(err, domain.ErrSettingsNotFound) {
			return "", ErrBudgetCurrencyRequired
		}
		return "", err
	}
	if strings.TrimSpace(settings.DefaultCurrencyCode) == "" {
		return "", ErrBudgetCurrencyRequired
	}
	return settings.DefaultCurrencyCode, nil
}

// TaxReserveCurrency returns override (normalized) when set, else the
// configured reserve currency, else the default settings currency.
func (s *BudgetService) TaxReserveCurrency(ctx context.Context, override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return domain.NormalizeCurrencyCode(override)
	}
	settings, err := s.repo.GetTaxReserveSettings(ctx)
	if err == nil {
		return settings.CurrencyCode, nil
	}
	if !errors.Is(err, domain.ErrTaxReserveNotConfigured) {
		return "", err
	}
	return s.defaultCurrency(ctx)
}
