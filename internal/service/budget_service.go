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
}

func (s *BudgetService) GetTaxReserveSettings(ctx context.Context) (domain.TaxReserveSettings, error) {
	return s.repo.GetTaxReserveSettings(ctx)
}

func (s *BudgetService) ConfigureTaxReserve(ctx context.Context, input TaxReserveConfigInput) (domain.TaxReserveSettings, error) {
	current, err := s.repo.GetTaxReserveSettings(ctx)
	isNew := false
	if err != nil {
		if !errors.Is(err, domain.ErrTaxReserveNotConfigured) {
			return domain.TaxReserveSettings{}, err
		}
		isNew = true
		current = domain.TaxReserveSettings{DueDates: []string{}}
		if input.MonthlySetAsideMinor == nil || input.StartMonth == nil {
			return domain.TaxReserveSettings{}, domain.ErrTaxReserveRequiresSetAside
		}
	}

	if input.CurrencyCode != nil {
		currency, err := domain.NormalizeCurrencyCode(*input.CurrencyCode)
		if err != nil {
			return domain.TaxReserveSettings{}, err
		}
		current.CurrencyCode = currency
	} else if isNew {
		currency, err := s.defaultCurrency(ctx)
		if err != nil {
			return domain.TaxReserveSettings{}, err
		}
		current.CurrencyCode = currency
	}
	if input.MonthlySetAsideMinor != nil {
		if *input.MonthlySetAsideMinor < 0 {
			return domain.TaxReserveSettings{}, domain.ErrInvalidTaxSetAside
		}
		current.MonthlySetAsideMinor = *input.MonthlySetAsideMinor
	}
	if input.StartMonth != nil {
		month, err := domain.NormalizeMonthKey(*input.StartMonth)
		if err != nil {
			return domain.TaxReserveSettings{}, err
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
			return domain.TaxReserveSettings{}, domain.ErrOpeningBalanceIncomplete
		default:
			date, err := domain.NormalizeOpeningDate(rawDate)
			if err != nil {
				return domain.TaxReserveSettings{}, err
			}
			balance := *input.OpeningBalanceMinor
			current.OpeningBalanceMinor = &balance
			current.OpeningDate = &date
		}
	}
	if input.SetCategory {
		if input.CategoryID != nil && *input.CategoryID <= 0 {
			return domain.TaxReserveSettings{}, domain.ErrInvalidCategoryID
		}
		current.PaymentCategoryID = input.CategoryID
	}
	if input.SetLabel {
		if input.LabelID != nil && *input.LabelID <= 0 {
			return domain.TaxReserveSettings{}, domain.ErrInvalidLabelID
		}
		current.PaymentLabelID = input.LabelID
	}
	if input.DueDates != nil {
		dueDates, err := domain.NormalizeDueDates(*input.DueDates)
		if err != nil {
			return domain.TaxReserveSettings{}, err
		}
		current.DueDates = dueDates
	}
	if input.SetEstimate {
		if input.EstimateMinor != nil && *input.EstimateMinor <= 0 {
			return domain.TaxReserveSettings{}, domain.ErrInvalidTaxPaymentEstimate
		}
		current.NextPaymentEstimateMinor = input.EstimateMinor
	}
	return s.repo.SaveTaxReserveSettings(ctx, current)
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
	return s.repo.ListTaxPayments(ctx, fromUTC, toUTC, includeDeleted)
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
	if settings.PaymentCategoryID != nil {
		entries, err := s.entries.List(ctx, domain.EntryListFilter{CategoryID: settings.PaymentCategoryID})
		if err != nil {
			return domain.TaxReserveStatus{}, nil, err
		}
		items = append(items, domain.TaxPaymentItemsFromEntries(entries, settings)...)
	}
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

type BudgetAccountLine struct {
	Account domain.SavingsAccount        `json:"account"`
	Balance domain.SavingsAccountBalance `json:"balance"`
}

type BudgetMonthlyReport struct {
	MonthKey     string
	CurrencyCode string
	FromUTC      string
	ToUTC        string
	Summary      domain.BudgetMonthSummary
	TaxReserve   *domain.TaxReserveStatus
	Accounts     []BudgetAccountLine
}

// MonthlyReport builds the budget report for a calendar month (UTC). Balances
// (tax reserve and savings accounts) are as of the last instant of the month.
func (s *BudgetService) MonthlyReport(ctx context.Context, monthKey, currencyCode string) (BudgetMonthlyReport, []domain.Warning, error) {
	month, err := domain.NormalizeMonthKey(monthKey)
	if err != nil {
		return BudgetMonthlyReport{}, nil, err
	}
	startRaw, nextRaw, err := domain.MonthRangeUTC(month)
	if err != nil {
		return BudgetMonthlyReport{}, nil, err
	}
	nextStart, err := time.Parse(time.RFC3339Nano, nextRaw)
	if err != nil {
		return BudgetMonthlyReport{}, nil, err
	}
	monthEnd := nextStart.Add(-time.Nanosecond)
	endRaw := monthEnd.Format(time.RFC3339Nano)

	var taxSettings *domain.TaxReserveSettings
	settings, err := s.repo.GetTaxReserveSettings(ctx)
	switch {
	case err == nil:
		taxSettings = &settings
	case !errors.Is(err, domain.ErrTaxReserveNotConfigured):
		return BudgetMonthlyReport{}, nil, err
	}

	currency := ""
	if strings.TrimSpace(currencyCode) != "" {
		currency, err = domain.NormalizeCurrencyCode(currencyCode)
		if err != nil {
			return BudgetMonthlyReport{}, nil, err
		}
	} else if taxSettings != nil {
		currency = taxSettings.CurrencyCode
	} else {
		currency, err = s.defaultCurrency(ctx)
		if err != nil {
			return BudgetMonthlyReport{}, nil, err
		}
	}

	budgetSettings, err := s.repo.GetBudgetSettings(ctx)
	if err != nil {
		return BudgetMonthlyReport{}, nil, err
	}
	entries, err := s.entries.List(ctx, domain.EntryListFilter{DateFromUTC: startRaw, DateToUTC: endRaw})
	if err != nil {
		return BudgetMonthlyReport{}, nil, err
	}
	fundings, err := s.savings.ListEntryFundings(ctx)
	if err != nil {
		return BudgetMonthlyReport{}, nil, err
	}
	allMovements, err := s.savings.ListMovements(ctx, domain.SavingsMovementListFilter{})
	if err != nil {
		return BudgetMonthlyReport{}, nil, err
	}
	monthMovements := []domain.SavingsMovement{}
	for _, movement := range allMovements {
		if movement.MovementDateUTC >= startRaw && movement.MovementDateUTC <= endRaw {
			monthMovements = append(monthMovements, movement)
		}
	}

	manualItems := []domain.TaxPaymentItem{}
	if taxSettings != nil && taxSettings.CurrencyCode == currency {
		manual, err := s.repo.ListTaxPayments(ctx, startRaw, endRaw, false)
		if err != nil {
			return BudgetMonthlyReport{}, nil, err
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

	report := BudgetMonthlyReport{
		MonthKey:     month,
		CurrencyCode: currency,
		FromUTC:      startRaw,
		ToUTC:        endRaw,
		Summary:      summary,
		Accounts:     []BudgetAccountLine{},
	}

	if taxSettings != nil && taxSettings.CurrencyCode == currency {
		status, taxWarnings, err := s.taxReserveStatus(ctx, *taxSettings, monthEnd)
		if err != nil {
			return BudgetMonthlyReport{}, nil, err
		}
		report.TaxReserve = &status
		warnings = append(warnings, taxWarnings...)
	}

	accounts, err := s.savings.ListAccounts(ctx, false)
	if err != nil {
		return BudgetMonthlyReport{}, nil, err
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
			return BudgetMonthlyReport{}, nil, err
		}
		report.Accounts = append(report.Accounts, BudgetAccountLine{Account: account, Balance: balance})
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
