package mail

import (
	"github.com/gradii/framework/contracts/binding"
	contractsconsole "github.com/gradii/framework/contracts/console"
	"github.com/gradii/framework/contracts/foundation"
	contractsqueue "github.com/gradii/framework/contracts/queue"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/mail/console"
	"github.com/gradii/framework/mail/template"
	"github.com/gradii/framework/support/color"
)

type ServiceProvider struct {
}

func (r *ServiceProvider) Relationship() binding.Relationship {
	return binding.Relationship{
		Bindings: []string{
			binding.Mail,
		},
		Dependencies: binding.Bindings[binding.Mail].Dependencies,
		ProvideFor:   []string{},
	}
}

func (r *ServiceProvider) Register(app foundation.Application) {
	// Share the fake across every Application resolved from this registration,
	// including rebuilds via app.Fresh(binding.Mail).
	fake := NewFake()

	app.Singleton(binding.Mail, func(app foundation.Application) (any, error) {
		config := app.MakeConfig()
		if config == nil {
			return nil, errors.ConfigFacadeNotSet.SetModule(errors.ModuleMail)
		}

		queue := app.MakeQueue()
		if queue == nil {
			return nil, errors.QueueFacadeNotSet.SetModule(errors.ModuleMail)
		}

		application, err := NewApplication(config, queue)
		if err != nil {
			return nil, err
		}
		application.fake = fake

		return application, nil
	})
}

func (r *ServiceProvider) Boot(app foundation.Application) {
	app.Commands([]contractsconsole.Command{
		console.NewMailMakeCommand(),
	})

	r.registerJobs(app)
}

func (r *ServiceProvider) registerJobs(app foundation.Application) {
	queueFacade := app.MakeQueue()
	if queueFacade == nil {
		color.Warningln("Queue Facade is not initialized. Skipping job registration.")
		return
	}

	configFacade := app.MakeConfig()
	if configFacade == nil {
		color.Warningln("Config Facade is not initialized. Skipping job registration.")
		return
	}

	queueFacade.Register([]contractsqueue.Job{
		NewSendMailJob(configFacade),
	})
}

// FlushState forgets the cached mail template engines.
func (r *ServiceProvider) FlushState(foundation.Application) {
	template.FlushEngines()
}
