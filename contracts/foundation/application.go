package foundation

import (
	"context"

	"github.com/gradii/framework/contracts/ai"
	"github.com/gradii/framework/contracts/auth"
	"github.com/gradii/framework/contracts/auth/access"
	"github.com/gradii/framework/contracts/broadcasting"
	"github.com/gradii/framework/contracts/cache"
	"github.com/gradii/framework/contracts/config"
	"github.com/gradii/framework/contracts/console"
	"github.com/gradii/framework/contracts/crypt"
	"github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/contracts/database/schema"
	"github.com/gradii/framework/contracts/database/seeder"
	"github.com/gradii/framework/contracts/event"
	"github.com/gradii/framework/contracts/filesystem"
	"github.com/gradii/framework/contracts/grpc"
	"github.com/gradii/framework/contracts/hash"
	"github.com/gradii/framework/contracts/http"
	"github.com/gradii/framework/contracts/http/client"
	"github.com/gradii/framework/contracts/log"
	"github.com/gradii/framework/contracts/mail"
	"github.com/gradii/framework/contracts/module"
	"github.com/gradii/framework/contracts/notification"
	"github.com/gradii/framework/contracts/process"
	"github.com/gradii/framework/contracts/queue"
	"github.com/gradii/framework/contracts/route"
	"github.com/gradii/framework/contracts/schedule"
	"github.com/gradii/framework/contracts/session"
	"github.com/gradii/framework/contracts/telemetry"
	"github.com/gradii/framework/contracts/testing"
	"github.com/gradii/framework/contracts/translation"
	"github.com/gradii/framework/contracts/validation"
	"github.com/gradii/framework/contracts/view"
	"github.com/gradii/framework/contracts/vite"
)

type Runner interface {
	Signature() string
	ShouldRun() bool
	Run() error
	Shutdown() error
}

type RunnerWithShutdownPriority interface {
	Runner

	// ShutdownPriority determines the shutdown order; groups are shut down in
	// ascending order, runners within a group concurrently. Runners without
	// this interface default to 0.
	ShutdownPriority() int
}

type AboutItem struct {
	Key   string
	Value string
}

type Application interface {
	// About add information to the application's about command.
	About(section string, items []AboutItem)
	// Boot register and bootstrap configured service providers.
	// It can be deprecated in the future given the With* functions are implemented.
	Boot()
	// Build creates a new application instance after configuring.
	Build() Application
	// Commands register the given commands with the console application.
	Commands([]console.Command)
	// CommandsFilter returns the positive-list of command signatures to keep
	// (set via WithCommandsFilter). nil means no filter.
	CommandsFilter() []string
	// CommandHooks returns the hooks that run around Artisan commands, keyed by
	// command signature or '*' pattern (set via WithCommandHooks).
	CommandHooks() map[string][]console.CommandHook
	// Context gets the application context.
	Context() context.Context
	// GetJson get the JSON implementation.
	// DEPRECATED, use Json instead.
	GetJson() Json
	// IsLocale get the current application locale.
	IsLocale(ctx context.Context, locale string) bool
	// Json gets the JSON implementation.
	Json() Json
	// Publishes register the given paths to be published by the "vendor:publish" command.
	Publishes(packageName string, paths map[string]string, groups ...string)
	// Refresh reboots facades after changing config, if you want to restart the runners as well, please use the Restart method.
	// It drops the container instances, calls FlushState on every booted provider that implements
	// ServiceProviderWithFlushState, and then builds the application again.
	// Refresh must run in a single goroutine, while no runner, request handler, or other goroutine
	// uses the state that is flushed, because flushing can close resources such as connections.
	Refresh()
	// Restart restarts the application.
	Restart() error
	// SetBuilder sets the application builder.
	SetBuilder(builder ApplicationBuilder) Application
	// SetJson set the JSON implementation.
	SetJson(json Json)
	// SetLocale set the current application locale.
	SetLocale(ctx context.Context, locale string) context.Context
	// Shutdown the application and all its runners.
	Shutdown() error
	// Start starts modules.
	Start()
	// Version gets the version number of the application.
	Version() string

	// Paths

	// BasePath get the base path of the Goravel installation.
	BasePath(path ...string) string
	// BootstrapPath gets the path to the bootstrap directory.
	BootstrapPath(path ...string) string
	// ConfigPath get the path to the configuration files.
	ConfigPath(path ...string) string
	// CurrentLocale get the current application locale.
	CurrentLocale(ctx context.Context) string
	// ModelPath get the path to the models directory.
	ModelPath(path ...string) string
	// DatabasePath get the path to the database directory.
	DatabasePath(path ...string) string
	// DEPRECATED, use BasePath instead.
	// ExecutablePath get the path to the executable of the running Goravel application.
	ExecutablePath(path ...string) string
	// FacadesPath get the path to the facade files.
	FacadesPath(path ...string) string
	// LangPath get the path to the language files.
	LangPath(path ...string) string
	// Path gets the path respective to "app" directory.
	Path(path ...string) string
	// PublicPath get the path to the public directory.
	PublicPath(path ...string) string
	// ResourcePath get the path to the resources directory.
	ResourcePath(path ...string) string
	// StoragePath get the path to the storage directory.
	StoragePath(path ...string) string

	// Container

	// Bind registers a binding with the container.
	Bind(key any, callback func(app Application) (any, error))
	// Bindings returns all bindings registered in the container.
	Bindings() []any
	// BindWith registers a binding with the container.
	BindWith(key any, callback func(app Application, parameters map[string]any) (any, error))
	// Fresh modules after changing config, will fresh all bindings except for config if no bindings provided.
	// Notice, this method only freshs the facade, if another facade injects the facade previously, the another
	// facades should be fresh simulaneously.
	Fresh(bindings ...any)
	// Instance registers an existing instance as shared in the container.
	Instance(key, instance any)
	// Make resolves the given type from the container.
	Make(key any) (any, error)
	// MakeAI resolves the ai instance.
	MakeAI() ai.AI
	// MakeArtisan resolves the artisan console instance.
	MakeArtisan() console.Artisan
	// MakeAuth resolves the auth instance.
	MakeAuth(ctx ...http.Context) auth.Auth
	// MakeBroadcast resolves the broadcast instance.
	MakeBroadcast() broadcasting.Broadcast
	// MakeCache resolves the cache instance.
	MakeCache() cache.Cache
	// MakeConfig resolves the config instance.
	MakeConfig() config.Config
	// MakeCrypt resolves the crypt instance.
	MakeCrypt() crypt.Crypt
	// MakeDB resolves the db instance.
	MakeDB() db.DB
	// MakeEvent resolves the event instance.
	MakeEvent() event.Instance
	// MakeGate resolves the gate instance.
	MakeGate() access.Gate
	// MakeGrpc resolves the grpc instance.
	MakeGrpc() grpc.Grpc
	// MakeHash resolves the hash instance.
	MakeHash() hash.Hash
	// MakeHttp resolves the http instance.
	MakeHttp() client.Factory
	// MakeLang resolves the lang instance.
	MakeLang(ctx context.Context) translation.Translator
	// MakeLog resolves the log instance.
	MakeLog() log.Log
	// MakeMail resolves the mail instance.
	MakeMail() mail.Mail
	// MakeModule resolves the module registry; nil without foundation.Setup().
	MakeModule() module.Registry
	// MakeNotification resolves the notification instance.
	MakeNotification() notification.Manager
	// MakeOrm resolves the orm engine instance.
	MakeOrm() orm.Engine
	// MakeProcess resolves the process instance.
	MakeProcess() process.Process
	// MakeQueue resolves the queue instance.
	MakeQueue() queue.Queue
	// MakeRateLimiter resolves the rate limiter instance.
	MakeRateLimiter() http.RateLimiter
	// MakeRoute resolves the route instance.
	MakeRoute() route.Route
	// MakeSchedule resolves the schedule instance.
	MakeSchedule() schedule.Schedule
	// MakeSchema resolves the schema instance.
	MakeSchema() schema.Schema
	// MakeSession resolves the session instance.
	MakeSession() session.Manager
	// MakeStorage resolves the storage instance.
	MakeStorage() filesystem.Storage
	// MakeTelemetry resolves the telemetry instance.
	MakeTelemetry() telemetry.Telemetry
	// MakeTesting resolves the testing instance.
	MakeTesting() testing.Testing
	// MakeValidation resolves the validation instance.
	MakeValidation() validation.Validation
	// MakeView resolves the view instance.
	MakeView() view.View
	// MakeVite resolves the vite instance.
	MakeVite() vite.Vite
	// MakeSeeder resolves the seeder instance.
	MakeSeeder() seeder.Facade
	// MakeWith resolves the given type with the given parameters from the container.
	MakeWith(key any, parameters map[string]any) (any, error)
	// Singleton registers a shared binding in the container.
	Singleton(key any, callback func(app Application) (any, error))
}
