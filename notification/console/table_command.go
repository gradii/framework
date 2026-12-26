package console

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gradii/framework/contracts/console"
	"github.com/gradii/framework/contracts/console/command"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/packages"
	"github.com/gradii/framework/packages/modify"
	"github.com/gradii/framework/support/env"
)

// Usage:
//
//	./artisan notifications:table
//	./artisan migrate
type NotificationsTableCommand struct{}

func NewNotificationsTableCommand() *NotificationsTableCommand {
	return &NotificationsTableCommand{}
}

func (c *NotificationsTableCommand) Signature() string {
	return "notifications:table"
}

func (c *NotificationsTableCommand) Description() string {
	return "Create a migration for the notifications table (database channel)"
}

func (c *NotificationsTableCommand) Extend() command.Extend {
	return command.Extend{}
}

func (c *NotificationsTableCommand) Handle(ctx console.Context) error {
	migrationsPath := packages.Paths().Migrations()
	migrationsDir := migrationsPath.String()
	if err := os.MkdirAll(migrationsDir, 0o755); err != nil {
		return err
	}

	if existing, err := filepath.Glob(filepath.Join(migrationsDir, "*_create_notifications_table.go")); err == nil && len(existing) > 0 {
		ctx.Warning("Migration already exists: " + existing[0])
		return nil
	}

	timestamp := time.Now().Format("20060102150405")
	filename := timestamp + "_create_notifications_table.go"
	dest := filepath.Join(migrationsDir, filename)

	if err := os.WriteFile(dest, []byte(migrationStub(timestamp)), 0o644); err != nil {
		return err
	}

	ctx.Info("Migration created successfully: " + dest)

	structName := "M" + timestamp + "CreateNotificationsTable"
	if err := c.registerMigration(structName); err != nil {
		ctx.Warning("Could not auto-register migration: " + err.Error())
		ctx.Warning("Add manually to your migrations registration:")
		ctx.Info(fmt.Sprintf("  &%s.%s{},", migrationsPath.Package(), structName))
	} else {
		ctx.Info("Migration registered successfully")
	}

	ctx.Info("Run `./artisan migrate` to apply it.")
	return nil
}

func (c *NotificationsTableCommand) registerMigration(structName string) error {
	if !env.IsBootstrapSetup() {
		return errors.NotificationTableRequiresBootstrapSetup
	}

	migrationsPath := packages.Paths().Migrations()
	entry := fmt.Sprintf("&%s.%s{}", migrationsPath.Package(), structName)

	return modify.AddMigration(migrationsPath.Import(), entry)
}

// Column shape here MUST stay in sync with DatabaseNotificationModel in
// notification/channels/database.go.
func migrationStub(timestamp string) string {
	facadesPath := packages.Paths().Facades()
	facadesImport := facadesPath.Import()
	facadesPackage := facadesPath.Package()
	if !env.IsBootstrapSetup() {
		facadesImport = "github.com/gradii/framework/facades"
		facadesPackage = "facades"
	}
	migrationsPackage := packages.Paths().Migrations().Package()

	return `package ` + migrationsPackage + `

import (
	"github.com/gradii/framework/contracts/database/schema"

	"` + facadesImport + `"
)

type M` + timestamp + `CreateNotificationsTable struct{}

func (r *M` + timestamp + `CreateNotificationsTable) Signature() string {
	return "` + timestamp + `_create_notifications_table"
}

func (r *M` + timestamp + `CreateNotificationsTable) Up() error {
	if ` + facadesPackage + `.Schema().HasTable("notifications") {
		return nil
	}

	return ` + facadesPackage + `.Schema().Create("notifications", func(table schema.Blueprint) {
		table.String("id", 36)
		table.Primary("id")
		table.String("type")
		table.String("notifiable_type")
		table.String("notifiable_id")
		table.Text("data")
		table.Timestamp("read_at").Nullable()
		table.Timestamps()
		table.Index("notifiable_type", "notifiable_id")
	})
}

func (r *M` + timestamp + `CreateNotificationsTable) Down() error {
	return ` + facadesPackage + `.Schema().DropIfExists("notifications")
}
`
}
