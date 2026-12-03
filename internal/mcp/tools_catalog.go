package mcp

import (
	"context"
	"fmt"

	"boring-budget/internal/domain"
	"boring-budget/internal/service"
	sqlitestore "boring-budget/internal/store/sqlite"
)

func registerCatalogTools(r *Registry) {
	r.MustRegister(
		Tool{
			Name:        "category_list",
			Title:       "List categories",
			Description: "List active categories. Mirrors `category list`.",
			InputSchema: objectSchema(nil),
			Annotations: readOnly(false),
			Handler:     typed(categoryList),
		},
		Tool{
			Name:        "category_add",
			Title:       "Add category",
			Description: "Create a category and return it. Names are unique case-insensitively (CONFLICT otherwise). Mirrors `category add`.",
			InputSchema: objectSchema(map[string]Schema{
				"name": Schema{"type": "string", "minLength": 1, "maxLength": domain.CategoryNameMaxLength, "description": "Category name."},
			}, "name"),
			Annotations: additiveWrite(false),
			Handler:     typed(categoryAdd),
		},
		Tool{
			Name:        "label_list",
			Title:       "List labels",
			Description: "List active labels. Mirrors `label list`.",
			InputSchema: objectSchema(nil),
			Annotations: readOnly(false),
			Handler:     typed(labelList),
		},
		Tool{
			Name:        "label_add",
			Title:       "Add label",
			Description: "Create a label and return it. Names are unique case-insensitively (CONFLICT otherwise). Mirrors `label add`.",
			InputSchema: objectSchema(map[string]Schema{
				"name": nonEmptyStringSchema("Label name."),
			}, "name"),
			Annotations: additiveWrite(false),
			Handler:     typed(labelAdd),
		},
	)
}

type emptyArgs struct{}

type nameArgs struct {
	Name string `json:"name"`
}

func categoryList(ctx context.Context, env *Env, _ emptyArgs) (Result, error) {
	categories, err := service.NewCategoryService(sqlitestore.NewCategoryRepo(env.DB)).List(ctx)
	if err != nil {
		return Result{}, err
	}
	if categories == nil {
		categories = []domain.Category{}
	}
	return Result{Data: map[string]any{"categories": categories, "count": len(categories)}}, nil
}

func categoryAdd(ctx context.Context, env *Env, args nameArgs) (Result, error) {
	category, err := service.NewCategoryService(sqlitestore.NewCategoryRepo(env.DB)).Add(ctx, args.Name)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"category": category}}, nil
}

func newLabelService(env *Env) (*service.LabelService, error) {
	repo, err := sqlitestore.NewLabelRepo(env.DB)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrStorage, err)
	}
	svc, err := service.NewLabelService(repo)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrStorage, err)
	}
	return svc, nil
}

func labelList(ctx context.Context, env *Env, _ emptyArgs) (Result, error) {
	svc, err := newLabelService(env)
	if err != nil {
		return Result{}, err
	}
	labels, err := svc.List(ctx)
	if err != nil {
		return Result{}, err
	}
	if labels == nil {
		labels = []domain.Label{}
	}
	return Result{Data: map[string]any{"labels": labels, "count": len(labels)}}, nil
}

func labelAdd(ctx context.Context, env *Env, args nameArgs) (Result, error) {
	svc, err := newLabelService(env)
	if err != nil {
		return Result{}, err
	}
	label, err := svc.Add(ctx, args.Name)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"label": label}}, nil
}
