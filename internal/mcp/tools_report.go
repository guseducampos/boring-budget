package mcp

import (
	"context"
	"fmt"
	"strings"

	"boring-budget/internal/cli/output"
	"boring-budget/internal/domain"
	"boring-budget/internal/reporting"
	"boring-budget/internal/service"
)

func reportFilterProperties() map[string]Schema {
	return map[string]Schema{
		"group_by":       enumSchema("Grouping. Default month.", "day", "week", "month"),
		"category_id":    idSchema("Filter by category ID."),
		"label_ids":      idListSchema("Filter by label IDs (see label_mode)."),
		"label_mode":     enumSchema("How label_ids match. Default any.", "any", "all", "none"),
		"convert_to":     currencySchema("Optional target currency for converted totals (may fetch FX rates)."),
		"payment_method": enumSchema("Filter by payment method.", "cash", "card", "credit", "debit"),
		"card_id":        idSchema("Filter by card ID."),
		"card_nickname":  nonEmptyStringSchema("Filter by exact card nickname."),
		"card_lookup":    nonEmptyStringSchema("Filter by card lookup text."),
	}
}

func withProperties(base map[string]Schema, extra map[string]Schema) map[string]Schema {
	for key, value := range extra {
		base[key] = value
	}
	return base
}

const reportDescriptionSuffix = " Amounts are major-unit strings (*_major). Includes cap status/history, orphan warnings, general_balance and linked_accounts, like the CLI."

func registerReportTools(r *Registry) {
	r.MustRegister(
		Tool{
			Name:        "report_range",
			Title:       "Report for a date range",
			Description: "Earnings and spending report for a custom inclusive date range. Mirrors `report range`." + reportDescriptionSuffix,
			InputSchema: objectSchema(withProperties(reportFilterProperties(), map[string]Schema{
				"from": dateSchema("Range start"),
				"to":   dateSchema("Range end; a bare date covers the whole day"),
			}), "from", "to"),
			Annotations: readOnly(true),
			Handler:     typed(reportRange),
		},
		presetReportTool("report_monthly", "Monthly report", "one month", domain.ReportScopeMonthly, "report monthly"),
		presetReportTool("report_bimonthly", "Bimonthly report", "two months starting at month", domain.ReportScopeBimonthly, "report bimonthly"),
		presetReportTool("report_quarterly", "Quarterly report", "three months starting at month", domain.ReportScopeQuarterly, "report quarterly"),
		Tool{
			Name:        "balance_show",
			Title:       "Show balance",
			Description: "Net balance (income minus expense) per currency for lifetime, a date range, or both, with optional converted net. Mirrors `balance show`.",
			InputSchema: objectSchema(map[string]Schema{
				"scope":       enumSchema("View scope. Default both.", scopeLifetime, scopeRange, scopeBoth),
				"from":        dateSchema("Range start"),
				"to":          dateSchema("Range end"),
				"category_id": idSchema("Filter by category ID."),
				"label_ids":   idListSchema("Filter by label IDs (see label_mode)."),
				"label_mode":  enumSchema("How label_ids match. Default any.", "any", "all", "none"),
				"convert_to":  currencySchema("Optional target currency for converted net (may fetch FX rates)."),
			}),
			Annotations: readOnly(true),
			Handler:     typed(balanceShow),
		},
	)
}

func presetReportTool(name, title, span, scope, command string) Tool {
	return Tool{
		Name:        name,
		Title:       title,
		Description: fmt.Sprintf("Earnings and spending report for %s. Mirrors `%s`.%s", span, command, reportDescriptionSuffix),
		InputSchema: objectSchema(withProperties(reportFilterProperties(), map[string]Schema{
			"month": monthSchema("Anchor month"),
		}), "month"),
		Annotations: readOnly(true),
		Handler: typed(func(ctx context.Context, env *Env, args reportPresetArgs) (Result, error) {
			monthKey, err := domain.NormalizeMonthKey(args.Month)
			if err != nil {
				return Result{}, &ToolError{
					Code:    "INVALID_ARGUMENT",
					Message: "month must use YYYY-MM",
					Details: map[string]any{"field": "month", "value": args.Month},
				}
			}
			return runReport(ctx, env, args.reportFilterArgs, domain.ReportPeriodInput{Scope: scope, MonthKey: monthKey})
		}),
	}
}

type reportFilterArgs struct {
	GroupBy       string  `json:"group_by"`
	CategoryID    int64   `json:"category_id"`
	LabelIDs      []int64 `json:"label_ids"`
	LabelMode     string  `json:"label_mode"`
	ConvertTo     string  `json:"convert_to"`
	PaymentMethod string  `json:"payment_method"`
	CardID        int64   `json:"card_id"`
	CardNickname  string  `json:"card_nickname"`
	CardLookup    string  `json:"card_lookup"`
}

type reportRangeArgs struct {
	reportFilterArgs
	From string `json:"from"`
	To   string `json:"to"`
}

type reportPresetArgs struct {
	reportFilterArgs
	Month string `json:"month"`
}

func reportRange(ctx context.Context, env *Env, args reportRangeArgs) (Result, error) {
	fromUTC, err := normalizeDateBound(args.From, "from", false)
	if err != nil {
		return Result{}, err
	}
	toUTC, err := normalizeDateBound(args.To, "to", true)
	if err != nil {
		return Result{}, err
	}
	if err := domain.ValidateDateRange(fromUTC, toUTC); err != nil {
		return Result{}, err
	}
	return runReport(ctx, env, args.reportFilterArgs, domain.ReportPeriodInput{
		Scope:       domain.ReportScopeRange,
		DateFromUTC: fromUTC,
		DateToUTC:   toUTC,
	})
}

func runReport(ctx context.Context, env *Env, args reportFilterArgs, period domain.ReportPeriodInput) (Result, error) {
	grouping := args.GroupBy
	if grouping == "" {
		grouping = "month"
	}
	labelMode := args.LabelMode
	if labelMode == "" {
		labelMode = "any"
	}

	svc, err := newReportService(env)
	if err != nil {
		return Result{}, err
	}
	result, err := svc.Generate(ctx, service.ReportRequest{
		Period:              period,
		Grouping:            grouping,
		CategoryID:          optionalID(args.CategoryID),
		LabelIDs:            normalizeIDs(args.LabelIDs),
		LabelMode:           labelMode,
		ConvertTo:           args.ConvertTo,
		PaymentMethod:       args.PaymentMethod,
		PaymentCardID:       optionalID(args.CardID),
		PaymentCardNickname: strings.TrimSpace(args.CardNickname),
		PaymentCardLookup:   strings.TrimSpace(args.CardLookup),
	})
	if err != nil {
		return Result{}, err
	}

	data, err := reporting.ToMajorUnitMap(result.Report)
	if err != nil {
		return Result{}, fmt.Errorf("format report payload: %w", err)
	}
	warnings, err := reportWarnings(result.Warnings)
	if err != nil {
		return Result{}, err
	}
	addGeneralBalance(ctx, env, data)
	data["linked_accounts"] = loadBalanceLinks(ctx, env)
	return Result{Data: data, Warnings: warnings}, nil
}

func reportWarnings(warnings []domain.Warning) ([]output.WarningPayload, error) {
	if len(warnings) == 0 {
		return nil, nil
	}
	raw, err := reporting.ToMajorUnitMapSlice(warnings)
	if err != nil {
		return nil, fmt.Errorf("format report warning payload: %w", err)
	}
	out := make([]output.WarningPayload, 0, len(raw))
	for _, warning := range raw {
		code, _ := warning["code"].(string)
		message, _ := warning["message"].(string)
		out = append(out, output.WarningPayload{Code: code, Message: message, Details: warning["details"]})
	}
	return out, nil
}

// addGeneralBalance adds the lifetime general balance per currency, matching
// the CLI report payload. Failures leave the field out (best effort).
func addGeneralBalance(ctx context.Context, env *Env, data map[string]any) {
	svc, err := newSavingsService(env)
	if err != nil {
		return
	}
	views, err := svc.Show(ctx, service.SavingsShowRequest{IncludeLifetime: true})
	if err != nil || views.Lifetime == nil {
		return
	}
	byCurrency := make([]map[string]any, 0, len(views.Lifetime.ByCurrency))
	for _, row := range views.Lifetime.ByCurrency {
		major, err := domain.FormatMinorToMajorString(row.GeneralBalanceMinor, row.CurrencyCode)
		if err != nil {
			continue
		}
		byCurrency = append(byCurrency, map[string]any{"currency_code": row.CurrencyCode, "total_major": major})
	}
	data["general_balance"] = map[string]any{"by_currency": byCurrency}
}

type balanceShowArgs struct {
	scopedRangeArgs
	CategoryID int64   `json:"category_id"`
	LabelIDs   []int64 `json:"label_ids"`
	LabelMode  string  `json:"label_mode"`
	ConvertTo  string  `json:"convert_to"`
}

type balanceCurrencyNet struct {
	CurrencyCode string `json:"currency_code"`
	NetMinor     int64  `json:"net_minor"`
}

type balanceView struct {
	ByCurrency []balanceCurrencyNet `json:"by_currency"`
}

type balanceRangeView struct {
	FromUTC    string               `json:"from_utc,omitempty"`
	ToUTC      string               `json:"to_utc,omitempty"`
	ByCurrency []balanceCurrencyNet `json:"by_currency"`
}

type balanceConvertedView struct {
	TargetCurrency   string `json:"target_currency"`
	NetMinor         int64  `json:"net_minor"`
	UsedEstimateRate bool   `json:"used_estimate_rate"`
}

type balancePayload struct {
	Scope             string                `json:"scope"`
	Lifetime          *balanceView          `json:"lifetime,omitempty"`
	Range             *balanceRangeView     `json:"range,omitempty"`
	LifetimeConverted *balanceConvertedView `json:"lifetime_converted,omitempty"`
	RangeConverted    *balanceConvertedView `json:"range_converted,omitempty"`
}

func balanceShow(ctx context.Context, env *Env, args balanceShowArgs) (Result, error) {
	req, err := resolveScopedRange(args.scopedRangeArgs)
	if err != nil {
		return Result{}, err
	}
	labelMode := args.LabelMode
	if labelMode == "" {
		labelMode = "any"
	}

	svc, err := newBalanceService(env)
	if err != nil {
		return Result{}, err
	}
	result, err := svc.Compute(ctx, service.BalanceRequest{
		IncludeLifetime: req.IncludeLifetime,
		IncludeRange:    req.IncludeRange,
		RangeFromUTC:    req.FromUTC,
		RangeToUTC:      req.ToUTC,
		CategoryID:      optionalID(args.CategoryID),
		LabelIDs:        normalizeIDs(args.LabelIDs),
		LabelMode:       labelMode,
		ConvertTo:       args.ConvertTo,
	})
	if err != nil {
		return Result{}, err
	}

	payload := balancePayload{Scope: req.Scope}
	if result.Lifetime != nil {
		payload.Lifetime = &balanceView{ByCurrency: toBalanceRows(result.Lifetime.ByCurrency)}
	}
	if result.Range != nil {
		payload.Range = &balanceRangeView{FromUTC: req.FromUTC, ToUTC: req.ToUTC, ByCurrency: toBalanceRows(result.Range.ByCurrency)}
	}
	if converted := result.LifetimeConverted; converted != nil {
		payload.LifetimeConverted = &balanceConvertedView{TargetCurrency: converted.TargetCurrency, NetMinor: converted.NetMinor, UsedEstimateRate: converted.UsedEstimateRate}
	}
	if converted := result.RangeConverted; converted != nil {
		payload.RangeConverted = &balanceConvertedView{TargetCurrency: converted.TargetCurrency, NetMinor: converted.NetMinor, UsedEstimateRate: converted.UsedEstimateRate}
	}

	var warnings []domain.Warning
	if (result.LifetimeConverted != nil && result.LifetimeConverted.UsedEstimateRate) ||
		(result.RangeConverted != nil && result.RangeConverted.UsedEstimateRate) {
		warnings = append(warnings, domain.Warning{
			Code:    domain.WarningCodeFXEstimateUsed,
			Message: domain.FXEstimateWarningMessage,
			Details: map[string]any{"target_currency": args.ConvertTo},
		})
	}
	return Result{Data: payload, Warnings: toWarnings(warnings)}, nil
}

func toBalanceRows(rows []domain.CurrencyNet) []balanceCurrencyNet {
	out := make([]balanceCurrencyNet, 0, len(rows))
	for _, row := range rows {
		out = append(out, balanceCurrencyNet{CurrencyCode: row.CurrencyCode, NetMinor: row.NetMinor})
	}
	return out
}
