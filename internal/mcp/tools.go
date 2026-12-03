package mcp

import (
	"fmt"

	"boring-budget/internal/fx"
	"boring-budget/internal/service"
	sqlitestore "boring-budget/internal/store/sqlite"
)

// Toolset registers a group of related tools.
type Toolset func(r *Registry)

// builtinToolsets is the single place where tool groups are wired into the
// server. To expose a new feature, add a register function (one file per
// feature area, see docs/MCP.md) and append it here.
var builtinToolsets = []Toolset{
	registerEntryTools,
	registerCatalogTools,
	registerSavingsTools,
	registerReportTools,
	registerDataTools,
	registerBudgetTools,
}

// DefaultRegistry returns a registry with every built-in tool registered.
func DefaultRegistry() *Registry {
	registry := NewRegistry()
	for _, toolset := range builtinToolsets {
		toolset(registry)
	}
	return registry
}

// Service constructors mirror the CLI wiring so both surfaces share behavior.

func newEntryService(env *Env) (*service.EntryService, error) {
	cardSvc, err := service.NewCardService(sqlitestore.NewCardRepo(env.DB))
	if err != nil {
		return nil, fmt.Errorf("card service init: %w", err)
	}
	svc, err := service.NewEntryService(
		sqlitestore.NewEntryRepo(env.DB),
		service.WithEntryCapLookup(sqlitestore.NewCapRepo(env.DB)),
		service.WithEntryCardResolver(cardSvc),
		service.WithEntryBalanceLinkReader(sqlitestore.NewBankAccountRepo(env.DB)),
	)
	if err != nil {
		return nil, fmt.Errorf("entry service init: %w", err)
	}
	return svc, nil
}

func newSavingsService(env *Env) (*service.SavingsService, error) {
	savingsRepo := sqlitestore.NewSavingsRepo(env.DB)
	svc, err := service.NewSavingsService(
		sqlitestore.NewEntryRepo(env.DB),
		savingsRepo,
		service.WithSavingsBalanceLinkReader(sqlitestore.NewBankAccountRepo(env.DB)),
		service.WithSavingsAccountResolver(savingsRepo),
	)
	if err != nil {
		return nil, fmt.Errorf("savings service init: %w", err)
	}
	return svc, nil
}

func newFXConverter(env *Env) (*fx.Converter, error) {
	return fx.NewConverter(fx.NewFrankfurterClient(nil), sqlitestore.NewFXRepo(env.DB))
}

func newReportService(env *Env) (*service.ReportService, error) {
	entrySvc, err := service.NewEntryService(sqlitestore.NewEntryRepo(env.DB))
	if err != nil {
		return nil, fmt.Errorf("entry service init: %w", err)
	}
	capSvc, err := service.NewCapService(sqlitestore.NewCapRepo(env.DB))
	if err != nil {
		return nil, fmt.Errorf("cap service init: %w", err)
	}
	cardSvc, err := service.NewCardService(sqlitestore.NewCardRepo(env.DB))
	if err != nil {
		return nil, fmt.Errorf("card service init: %w", err)
	}

	options := []service.ReportServiceOption{
		service.WithReportSettingsReader(sqlitestore.NewSettingsRepo(env.DB)),
		service.WithReportCategoryReader(sqlitestore.NewCategoryRepo(env.DB)),
		service.WithReportCardDebtReader(cardSvc),
	}
	if converter, err := newFXConverter(env); err == nil {
		options = append(options, service.WithReportFXConverter(converter))
	}

	svc, err := service.NewReportService(entrySvc, capSvc, options...)
	if err != nil {
		return nil, fmt.Errorf("report service init: %w", err)
	}
	return svc, nil
}

func newBalanceService(env *Env) (*service.BalanceService, error) {
	entrySvc, err := service.NewEntryService(sqlitestore.NewEntryRepo(env.DB))
	if err != nil {
		return nil, fmt.Errorf("entry service init: %w", err)
	}
	converter, err := newFXConverter(env)
	if err != nil {
		return nil, fmt.Errorf("fx converter init: %w", err)
	}
	svc, err := service.NewBalanceService(entrySvc, service.WithBalanceFXConverter(converter))
	if err != nil {
		return nil, fmt.Errorf("balance service init: %w", err)
	}
	return svc, nil
}
