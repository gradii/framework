package validation

import (
	"context"

	"github.com/gradii/framework/contracts/binding"
	consolecontract "github.com/gradii/framework/contracts/console"
	"github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/contracts/foundation"
	contractstranslation "github.com/gradii/framework/contracts/translation"
	"github.com/gradii/framework/validation/console"
)

var (
	langFacade = func(ctx context.Context) contractstranslation.Translator { return nil }

	registeredApp foundation.Application
)

// makeDB resolves the DB facade from the application, and returns nil when the
// provider never registered.
func makeDB() db.DB {
	if registeredApp == nil {
		return nil
	}

	return registeredApp.MakeDB()
}

type ServiceProvider struct {
}

func (r *ServiceProvider) Relationship() binding.Relationship {
	return binding.Relationship{
		Bindings: []string{
			binding.Validation,
		},
		Dependencies: binding.Bindings[binding.Validation].Dependencies,
		ProvideFor:   []string{},
	}
}

func (r *ServiceProvider) Register(app foundation.Application) {
	registeredApp = app

	app.Singleton(binding.Validation, func(app foundation.Application) (any, error) {
		return NewValidation(), nil
	})
}

func (r *ServiceProvider) Boot(app foundation.Application) {
	// Resolving DB builds it at boot, so its connection warning keeps its timing.
	_ = app.MakeDB()
	langFacade = app.MakeLang

	app.Commands([]consolecontract.Command{
		console.NewLangPublishCommand(app.LangPath(), LangFS),
		&console.RuleMakeCommand{},
		&console.FilterMakeCommand{},
	})
}
