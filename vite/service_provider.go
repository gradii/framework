package vite

import (
	"github.com/gradii/framework/contracts/binding"
	contractsconsole "github.com/gradii/framework/contracts/console"
	"github.com/gradii/framework/contracts/foundation"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/color"
	"github.com/gradii/framework/vite/console"
)

type ServiceProvider struct{}

func (r *ServiceProvider) Relationship() binding.Relationship {
	return binding.Relationship{
		Bindings: []string{
			binding.Vite,
		},
		Dependencies: binding.Bindings[binding.Vite].Dependencies,
		ProvideFor:   []string{},
	}
}

func (r *ServiceProvider) Register(app foundation.Application) {
	app.Singleton(binding.Vite, func(app foundation.Application) (any, error) {
		config := app.MakeConfig()
		if config == nil {
			return nil, errors.ConfigFacadeNotSet.SetModule(errors.ModuleVite)
		}

		return NewVite(config), nil
	})
}

// Boot registers the vite template functions and the vite:inputs command. The
// view set is compiled only after every provider has booted, so the functions
// are in place before the first template is parsed.
// A missing dependency is reported, not swallowed: otherwise the first symptom is
// `function "vite" not defined` at parse time with nothing pointing at the cause.
func (r *ServiceProvider) Boot(app foundation.Application) {
	view := app.MakeView()
	if view == nil {
		color.Warningln(errors.ViewFacadeNotSet.SetModule(errors.ModuleVite))
		return
	}

	vite := app.MakeVite()
	if vite == nil {
		color.Warningln(errors.ViteFacadeNotSet)
	} else {
		view.AddFuncs(Funcs(vite))
	}

	app.Commands([]contractsconsole.Command{
		console.NewInputsCommand(view, vite, app.MakeConfig(), app.MakeModule()),
	})
}
