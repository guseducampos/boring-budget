package domain

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	TaxPaymentSourceEntry  = "entry"
	TaxPaymentSourceManual = "manual"

	TaxProjectionSourceEstimate    = "estimate"
	TaxProjectionSourceLastPayment = "last_payment"

	// TaxReserveStatusTracked: the reserve existed on the as-of date.
	TaxReserveStatusTracked = "tracked"
	// TaxReserveStatusNotTracked: the as-of date is before the reserve was
	// tracked (before the opening date, or before start_month without an
	// opening), so it has no balance and never raises a shortfall.
	TaxReserveStatusNotTracked = "not_tracked"

	WarningCodeTaxReserveShortfall       = "TAX_RESERVE_SHORTFALL"
	WarningCodeTaxReserveCurrencyChanged = "TAX_RESERVE_CURRENCY_CHANGED"
)

var (
	ErrTaxReserveNotConfigured    = errors.New("tax reserve is not configured")
	ErrInvalidTaxSetAside         = errors.New("invalid monthly set-aside")
	ErrInvalidDueDates            = errors.New("invalid due dates")
	ErrInvalidTaxPaymentID        = errors.New("invalid tax payment id")
	ErrTaxPaymentNotFound         = errors.New("tax payment not found")
	ErrTaxPaymentCurrency         = errors.New("tax payment currency must match the tax reserve currency")
	ErrTaxPaymentSourceRefExists  = errors.New("tax payment source_ref already exists")
	ErrInvalidTaxPaymentEstimate  = errors.New("invalid next payment estimate")
	ErrTaxReserveRequiresSetAside = errors.New("monthly set-aside and start month are required on first configuration")
	// ErrTaxReserveCurrencyAmounts: changing the currency of an existing reserve
	// requires restating every configured amount in the new currency.
	ErrTaxReserveCurrencyAmounts = errors.New("changing the reserve currency requires restating the monthly set-aside, the opening (or clearing it) and the next payment estimate (or clearing it)")
	// ErrInvalidExtraPaymentCategories: an extra payment category is not
	// CATEGORY_ID[@YYYY-MM], repeats a category, or repeats the main payment
	// category.
	ErrInvalidExtraPaymentCategories = errors.New("invalid extra payment categories")
)

type TaxReserveSettings struct {
	CurrencyCode             string   `json:"currency_code"`
	MonthlySetAsideMinor     int64    `json:"monthly_set_aside_minor"`
	StartMonth               string   `json:"start_month"`
	OpeningDate              *string  `json:"opening_date"`
	OpeningBalanceMinor      *int64   `json:"opening_balance_minor"`
	PaymentCategoryID        *int64   `json:"payment_category_id"`
	PaymentLabelID           *int64   `json:"payment_label_id"`
	DueDates                 []string `json:"due_dates"`
	NextPaymentEstimateMinor *int64   `json:"next_payment_estimate_minor"`
	// ExtraPaymentCategories: more categories whose entries are reserve
	// payments, each from an optional month. Omitted from JSON when empty,
	// so a reserve without them reads exactly as before.
	ExtraPaymentCategories []TaxPaymentCategory `json:"extra_payment_categories,omitempty"`
	CreatedAtUTC           string               `json:"created_at_utc"`
	UpdatedAtUTC           string               `json:"updated_at_utc"`
}

// TaxPaymentCategory is an extra category whose entries (in the reserve
// currency) are drawn from the reserve: expenses are payments, income is a
// refund. The main payment label filter does not apply to it. FromMonth
// (YYYY-MM, UTC) limits it to entries dated in that month or later; nil
// counts every entry the reserve counts (after the opening, or from
// start_month).
type TaxPaymentCategory struct {
	CategoryID int64   `json:"category_id"`
	FromMonth  *string `json:"from_month"`
}

type TaxReservePayment struct {
	ID             int64   `json:"id"`
	AmountMinor    int64   `json:"amount_minor"`
	CurrencyCode   string  `json:"currency_code"`
	PaymentDateUTC string  `json:"payment_date_utc"`
	Note           *string `json:"note"`
	SourceRef      *string `json:"source_ref"`
	CreatedAtUTC   string  `json:"created_at_utc"`
	DeletedAtUTC   *string `json:"deleted_at_utc"`
}

type TaxReservePaymentAddInput struct {
	AmountMinor    int64
	CurrencyCode   string
	PaymentDateUTC string
	Note           string
	SourceRef      string
}

// TaxPaymentItem is one payment drawn from (positive) or credited back to
// (negative) the reserve, from a categorized entry or a manual record.
type TaxPaymentItem struct {
	Source      string `json:"source"`
	ID          int64  `json:"id"`
	AmountMinor int64  `json:"amount_minor"`
	DateUTC     string `json:"date_utc"`
	// CategoryID is set on entry items only when extra payment categories
	// are configured (it tells the main category from the extra ones).
	CategoryID *int64 `json:"category_id,omitempty"`
}

type TaxReserveStatus struct {
	AsOfDate string `json:"as_of_date"`
	// Tracked is false (Status "not_tracked") when AsOfDate is before
	// TrackedFrom: the reserve did not exist yet, BalanceMinor is null and no
	// shortfall is computed.
	Tracked bool   `json:"tracked"`
	Status  string `json:"status"`
	// TrackedFrom is the first day the reserve is tracked: the opening date
	// when an opening is configured, else the first day of start_month.
	TrackedFrom               string           `json:"tracked_from"`
	CurrencyCode              string           `json:"currency_code"`
	MonthlySetAsideMinor      int64            `json:"monthly_set_aside_minor"`
	OpeningDate               *string          `json:"opening_date"`
	OpeningBalanceMinor       int64            `json:"opening_balance_minor"`
	FirstAccrualMonth         string           `json:"first_accrual_month"`
	MonthsAccrued             int64            `json:"months_accrued"`
	SetAsideTotalMinor        int64            `json:"set_aside_total_minor"`
	PaymentsTotalMinor        int64            `json:"payments_total_minor"`
	BalanceMinor              *int64           `json:"balance_minor"`
	ProjectedNextPaymentMinor *int64           `json:"projected_next_payment_minor"`
	ProjectionSource          *string          `json:"projection_source"`
	NextDueDate               *string          `json:"next_due_date"`
	Shortfall                 bool             `json:"shortfall"`
	ShortfallMinor            int64            `json:"shortfall_minor"`
	Payments                  []TaxPaymentItem `json:"payments"`
	// PaymentCategoryID / ExtraPaymentCategories echo the configured payment
	// categories when extra ones are configured (omitted otherwise).
	PaymentCategoryID      *int64               `json:"payment_category_id,omitempty"`
	ExtraPaymentCategories []TaxPaymentCategory `json:"extra_payment_categories,omitempty"`
}

// NormalizeDueDates parses a comma separated list of MM-DD values (e.g.
// "01-20,04-20,07-20,10-20"), returning them sorted and de-duplicated.
// An empty input yields an empty list.
func NormalizeDueDates(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []string{}, nil
	}
	seen := map[string]struct{}{}
	out := []string{}
	for _, part := range strings.Split(trimmed, ",") {
		value := strings.TrimSpace(part)
		if value == "" {
			continue
		}
		// 2001 is not a leap year, so 02-29 is rejected (it would not exist every year).
		parsed, err := time.Parse("2006-01-02", "2001-"+value)
		if err != nil {
			return nil, ErrInvalidDueDates
		}
		normalized := parsed.Format("01-02")
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	sort.Strings(out)
	return out, nil
}

// NextDueDate returns the first configured due date on or after asOf (UTC day).
func NextDueDate(dueDates []string, asOfUTC time.Time) (string, bool) {
	if len(dueDates) == 0 {
		return "", false
	}
	today := asOfUTC.UTC().Format("2006-01-02")
	year := asOfUTC.UTC().Year()
	for _, offset := range []int{0, 1} {
		for _, monthDay := range dueDates {
			candidate := time.Date(year+offset, 1, 1, 0, 0, 0, 0, time.UTC).Format("2006") + "-" + monthDay
			if candidate >= today {
				return candidate, true
			}
		}
	}
	return "", false
}

// ParseExtraPaymentCategory parses CATEGORY_ID or CATEGORY_ID@YYYY-MM.
func ParseExtraPaymentCategory(raw string) (TaxPaymentCategory, error) {
	idRaw, monthRaw, hasMonth := strings.Cut(strings.TrimSpace(raw), "@")
	id, err := strconv.ParseInt(strings.TrimSpace(idRaw), 10, 64)
	if err != nil || id <= 0 {
		return TaxPaymentCategory{}, ErrInvalidExtraPaymentCategories
	}
	out := TaxPaymentCategory{CategoryID: id}
	if hasMonth {
		month, err := NormalizeMonthKey(monthRaw)
		if err != nil {
			return TaxPaymentCategory{}, ErrInvalidExtraPaymentCategories
		}
		out.FromMonth = &month
	}
	return out, nil
}

// NormalizeExtraPaymentCategories validates the list (positive ids, YYYY-MM
// months, no repeated category, not the main payment category) and returns it
// sorted by category id. An empty input yields an empty list.
func NormalizeExtraPaymentCategories(extras []TaxPaymentCategory, mainCategoryID *int64) ([]TaxPaymentCategory, error) {
	out := make([]TaxPaymentCategory, 0, len(extras))
	seen := map[int64]struct{}{}
	for _, extra := range extras {
		if extra.CategoryID <= 0 {
			return nil, ErrInvalidExtraPaymentCategories
		}
		if mainCategoryID != nil && extra.CategoryID == *mainCategoryID {
			return nil, ErrInvalidExtraPaymentCategories
		}
		if _, ok := seen[extra.CategoryID]; ok {
			return nil, ErrInvalidExtraPaymentCategories
		}
		seen[extra.CategoryID] = struct{}{}
		normalized := TaxPaymentCategory{CategoryID: extra.CategoryID}
		if extra.FromMonth != nil {
			month, err := NormalizeMonthKey(*extra.FromMonth)
			if err != nil {
				return nil, ErrInvalidExtraPaymentCategories
			}
			normalized.FromMonth = &month
		}
		out = append(out, normalized)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CategoryID < out[j].CategoryID })
	return out, nil
}

// TaxPaymentCategoryIDs lists the main payment category (if any) and every
// extra one.
func TaxPaymentCategoryIDs(settings TaxReserveSettings) []int64 {
	ids := []int64{}
	if settings.PaymentCategoryID != nil {
		ids = append(ids, *settings.PaymentCategoryID)
	}
	for _, extra := range settings.ExtraPaymentCategories {
		ids = append(ids, extra.CategoryID)
	}
	return ids
}

// IsTaxPaymentEntry reports whether an entry is drawn from the tax reserve.
// The entry must be in the reserve currency and either
//   - in the main payment category and, when a label filter is configured,
//     carry that label; or
//   - in an extra payment category, dated (UTC) in its from_month or later
//     (the label filter does not apply).
func IsTaxPaymentEntry(entry Entry, settings TaxReserveSettings) bool {
	if entry.CategoryID == nil || entry.CurrencyCode != settings.CurrencyCode {
		return false
	}
	if settings.PaymentCategoryID != nil && *entry.CategoryID == *settings.PaymentCategoryID {
		return settings.PaymentLabelID == nil || containsInt64(entry.LabelIDs, *settings.PaymentLabelID)
	}
	for _, extra := range settings.ExtraPaymentCategories {
		if extra.CategoryID != *entry.CategoryID {
			continue
		}
		if extra.FromMonth == nil {
			return true
		}
		entryTime, err := parseTimestampUTC(entry.TransactionDateUTC)
		if err != nil {
			return false
		}
		return entryTime.Format("2006-01") >= *extra.FromMonth
	}
	return false
}

// TaxPaymentItemsFromEntries turns tax-payment entries into reserve items:
// expenses draw from the reserve, income (refunds/credits) adds back.
func TaxPaymentItemsFromEntries(entries []Entry, settings TaxReserveSettings) []TaxPaymentItem {
	items := []TaxPaymentItem{}
	for _, entry := range entries {
		if !IsTaxPaymentEntry(entry, settings) {
			continue
		}
		amount := entry.AmountMinor
		if entry.Type == EntryTypeIncome {
			amount = -amount
		}
		item := TaxPaymentItem{
			Source:      TaxPaymentSourceEntry,
			ID:          entry.ID,
			AmountMinor: amount,
			DateUTC:     entry.TransactionDateUTC,
		}
		if len(settings.ExtraPaymentCategories) > 0 {
			categoryID := *entry.CategoryID
			item.CategoryID = &categoryID
		}
		items = append(items, item)
	}
	return items
}

// TaxPaymentItemsFromManual converts manual payment records in the reserve
// currency into reserve items.
func TaxPaymentItemsFromManual(payments []TaxReservePayment, currencyCode string) []TaxPaymentItem {
	items := []TaxPaymentItem{}
	for _, payment := range payments {
		if payment.DeletedAtUTC != nil || payment.CurrencyCode != currencyCode {
			continue
		}
		items = append(items, TaxPaymentItem{
			Source:      TaxPaymentSourceManual,
			ID:          payment.ID,
			AmountMinor: payment.AmountMinor,
			DateUTC:     payment.PaymentDateUTC,
		})
	}
	return items
}

// TaxSetAsideForMonth is the budgeted set-aside for a calendar month: the
// monthly amount for months on or after start_month, else zero. It ignores the
// opening cut-off on purpose (the opening only re-bases the reserve balance).
func TaxSetAsideForMonth(settings TaxReserveSettings, monthKey string) int64 {
	if monthKey >= settings.StartMonth {
		return settings.MonthlySetAsideMinor
	}
	return 0
}

// ComputeTaxReserveStatus derives the reserve as of asOfUTC (inclusive):
//
//	balance = opening + set_aside * months_accrued - payments
//
// With an opening {date, balance}, months accrue from max(start_month, month
// after the opening month) and only payments dated after the opening date
// count. Without an opening, months accrue from start_month and payments
// dated from the first day of start_month count. Months accrue through the
// asOf month inclusive.
//
// The reserve is tracked from the opening date (any time on that UTC day) or,
// without an opening, from the first day of start_month. Before that the
// status is not_tracked: balance is nil, nothing is counted and there is no
// shortfall (the projection and next due date are still reported).
//
// Without next_payment_estimate the projection is the latest positive
// payment in the main category or a manual record (extra-category payments
// are left out of the projection; they still reduce the balance).
func ComputeTaxReserveStatus(settings TaxReserveSettings, items []TaxPaymentItem, asOfUTC time.Time) (TaxReserveStatus, error) {
	asOfUTC = asOfUTC.UTC()
	status := TaxReserveStatus{
		AsOfDate:             asOfUTC.Format("2006-01-02"),
		CurrencyCode:         settings.CurrencyCode,
		MonthlySetAsideMinor: settings.MonthlySetAsideMinor,
		OpeningDate:          settings.OpeningDate,
		Payments:             []TaxPaymentItem{},
	}
	if len(settings.ExtraPaymentCategories) > 0 {
		status.PaymentCategoryID = settings.PaymentCategoryID
		status.ExtraPaymentCategories = append([]TaxPaymentCategory(nil), settings.ExtraPaymentCategories...)
	}

	startMonth, err := time.Parse("2006-01", settings.StartMonth)
	if err != nil {
		return TaxReserveStatus{}, ErrInvalidMonthKey
	}
	firstAccrual := startMonth
	trackedFrom := startMonth
	hasOpening := settings.OpeningDate != nil && settings.OpeningBalanceMinor != nil
	openingDate := ""
	if hasOpening {
		openingDate = *settings.OpeningDate
		openingDay, err := time.Parse("2006-01-02", openingDate)
		if err != nil {
			return TaxReserveStatus{}, ErrInvalidOpeningDate
		}
		monthAfterOpening := time.Date(openingDay.Year(), openingDay.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
		if monthAfterOpening.After(firstAccrual) {
			firstAccrual = monthAfterOpening
		}
		if !openingDay.After(asOfUTC) {
			status.OpeningBalanceMinor = *settings.OpeningBalanceMinor
		}
		trackedFrom = openingDay
	}
	status.FirstAccrualMonth = firstAccrual.Format("2006-01")
	status.TrackedFrom = trackedFrom.Format("2006-01-02")
	status.Tracked = !trackedFrom.After(asOfUTC)
	status.Status = TaxReserveStatusTracked
	if !status.Tracked {
		status.Status = TaxReserveStatusNotTracked
	}

	asOfMonth := time.Date(asOfUTC.Year(), asOfUTC.Month(), 1, 0, 0, 0, 0, time.UTC)
	if !asOfMonth.Before(firstAccrual) {
		status.MonthsAccrued = int64((asOfMonth.Year()-firstAccrual.Year())*12+int(asOfMonth.Month())-int(firstAccrual.Month())) + 1
	}
	status.SetAsideTotalMinor = status.MonthsAccrued * settings.MonthlySetAsideMinor

	sorted := append([]TaxPaymentItem(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].DateUTC != sorted[j].DateUTC {
			return sorted[i].DateUTC < sorted[j].DateUTC
		}
		if sorted[i].Source != sorted[j].Source {
			return sorted[i].Source < sorted[j].Source
		}
		return sorted[i].ID < sorted[j].ID
	})

	var lastPayment *TaxPaymentItem
	var lastPaymentTime time.Time
	for i := range sorted {
		item := sorted[i]
		itemTime, err := parseTimestampUTC(item.DateUTC)
		if err != nil {
			return TaxReserveStatus{}, ErrInvalidTransactionDate
		}
		if itemTime.After(asOfUTC) {
			continue
		}
		// Extra-category payments (e.g. a recurring monthly charge) never
		// become the projected next payment: the projection follows the main
		// category and the manual records.
		if item.AmountMinor > 0 && !isExtraCategoryItem(item, settings) && (lastPayment == nil || !itemTime.Before(lastPaymentTime)) {
			lastPayment = &sorted[i]
			lastPaymentTime = itemTime
		}

		counted := false
		if hasOpening {
			after, err := IsAfterOpeningDate(item.DateUTC, openingDate)
			if err != nil {
				return TaxReserveStatus{}, err
			}
			counted = after
		} else {
			counted = !itemTime.Before(startMonth)
		}
		if !counted {
			continue
		}
		status.PaymentsTotalMinor += item.AmountMinor
		status.Payments = append(status.Payments, item)
	}

	if status.Tracked {
		balance := status.OpeningBalanceMinor + status.SetAsideTotalMinor - status.PaymentsTotalMinor
		status.BalanceMinor = &balance
	}

	if settings.NextPaymentEstimateMinor != nil {
		projected := *settings.NextPaymentEstimateMinor
		source := TaxProjectionSourceEstimate
		status.ProjectedNextPaymentMinor = &projected
		status.ProjectionSource = &source
	} else if lastPayment != nil {
		projected := lastPayment.AmountMinor
		source := TaxProjectionSourceLastPayment
		status.ProjectedNextPaymentMinor = &projected
		status.ProjectionSource = &source
	}

	if due, ok := NextDueDate(settings.DueDates, asOfUTC); ok {
		status.NextDueDate = &due
	}

	if status.BalanceMinor != nil && status.ProjectedNextPaymentMinor != nil && *status.ProjectedNextPaymentMinor > *status.BalanceMinor {
		status.Shortfall = true
		status.ShortfallMinor = *status.ProjectedNextPaymentMinor - *status.BalanceMinor
	}

	return status, nil
}

// TaxReserveShortfallWarning builds the warning emitted when the projected
// next payment exceeds the reserve balance.
func TaxReserveShortfallWarning(status TaxReserveStatus) (Warning, bool) {
	if !status.Tracked || !status.Shortfall || status.ProjectedNextPaymentMinor == nil || status.BalanceMinor == nil {
		return Warning{}, false
	}
	balance, _ := FormatMinorToMajorString(*status.BalanceMinor, status.CurrencyCode)
	projected, _ := FormatMinorToMajorString(*status.ProjectedNextPaymentMinor, status.CurrencyCode)
	shortfall, _ := FormatMinorToMajorString(status.ShortfallMinor, status.CurrencyCode)
	details := map[string]any{
		"currency_code":                status.CurrencyCode,
		"balance_major":                balance,
		"projected_next_payment_major": projected,
		"shortfall_major":              shortfall,
		"next_due_date":                status.NextDueDate,
	}
	return Warning{
		Code:    WarningCodeTaxReserveShortfall,
		Message: "projected next tax payment exceeds the tax reserve balance",
		Details: details,
	}, true
}

func isExtraCategoryItem(item TaxPaymentItem, settings TaxReserveSettings) bool {
	if item.Source != TaxPaymentSourceEntry || item.CategoryID == nil {
		return false
	}
	return settings.PaymentCategoryID == nil || *item.CategoryID != *settings.PaymentCategoryID
}

func containsInt64(values []int64, target int64) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
