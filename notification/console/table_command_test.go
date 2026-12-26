package console

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/gradii/framework/contracts/console/command"
	"github.com/gradii/framework/errors"
	mocksconsole "github.com/gradii/framework/mocks/console"
	"github.com/gradii/framework/support"
)

func TestNotificationsTableCommand_Metadata(t *testing.T) {
	cmd := NewNotificationsTableCommand()
	assert.Equal(t, "notifications:table", cmd.Signature())
	assert.Equal(t, "Create a migration for the notifications table (database channel)", cmd.Description())
	assert.Equal(t, command.Extend{}, cmd.Extend())
}

func TestNotificationsTableCommand_Handle_CreatesMigrationFile(t *testing.T) {
	t.Chdir(t.TempDir())

	ctx := mocksconsole.NewContext(t)
	ctx.EXPECT().Info(mock.MatchedBy(func(s string) bool {
		return strings.HasPrefix(s, "Migration created successfully:")
	})).Once()
	ctx.EXPECT().Warning(mock.MatchedBy(func(s string) bool {
		return strings.HasPrefix(s, "Could not auto-register migration:")
	})).Once()
	ctx.EXPECT().Warning("Add manually to your migrations registration:").Once()
	ctx.EXPECT().Info(mock.MatchedBy(func(s string) bool {
		return strings.HasPrefix(s, "  &migrations.")
	})).Once()
	ctx.EXPECT().Info("Run `./artisan migrate` to apply it.").Once()

	cmd := NewNotificationsTableCommand()
	err := cmd.Handle(ctx)
	assert.NoError(t, err)

	entries, err := os.ReadDir("database/migrations")
	assert.NoError(t, err)
	assert.Len(t, entries, 1)
	assert.Contains(t, entries[0].Name(), "_create_notifications_table.go")
}

func TestNotificationsTableCommand_Handle_WarnsAndSkips_WhenMigrationAlreadyExists(t *testing.T) {
	t.Chdir(t.TempDir())

	firstCtx := mocksconsole.NewContext(t)
	firstCtx.EXPECT().Info(mock.Anything).Maybe()
	firstCtx.EXPECT().Warning(mock.Anything).Maybe()

	cmd := NewNotificationsTableCommand()
	assert.NoError(t, cmd.Handle(firstCtx))

	entries, err := os.ReadDir("database/migrations")
	assert.NoError(t, err)
	assert.Len(t, entries, 1)

	secondCtx := mocksconsole.NewContext(t)
	secondCtx.EXPECT().Warning(mock.MatchedBy(func(s string) bool {
		return strings.HasPrefix(s, "Migration already exists:")
	})).Once()

	assert.NoError(t, cmd.Handle(secondCtx))

	// Still only one file — the second call returned early.
	entries, err = os.ReadDir("database/migrations")
	assert.NoError(t, err)
	assert.Len(t, entries, 1)

	// Rename to an older timestamp to verify detection across second boundaries.
	olderDest := "database/migrations/20260101000000_create_notifications_table.go"
	assert.NoError(t, os.Rename("database/migrations/"+entries[0].Name(), olderDest))

	thirdCtx := mocksconsole.NewContext(t)
	thirdCtx.EXPECT().Warning("Migration already exists: " + olderDest).Once()
	assert.NoError(t, cmd.Handle(thirdCtx))

	entries, err = os.ReadDir("database/migrations")
	assert.NoError(t, err)
	assert.Len(t, entries, 1)
}

func TestNotificationsTableCommand_RegisterMigration_ReturnsError_WhenNotBootstrapSetup(t *testing.T) {
	t.Chdir(t.TempDir())

	cmd := NewNotificationsTableCommand()
	err := cmd.registerMigration("M20260101000000CreateNotificationsTable")
	assert.ErrorIs(t, err, errors.NotificationTableRequiresBootstrapSetup)
}

func TestMigrationStub_ContainsExpectedSchema(t *testing.T) {
	stub := migrationStub("20260101000000")

	assert.Contains(t, stub, "type M20260101000000CreateNotificationsTable struct{}")
	assert.Contains(t, stub, `return "20260101000000_create_notifications_table"`)
	assert.Contains(t, stub, `facades.Schema().HasTable("notifications")`)
	assert.Contains(t, stub, `table.String("notifiable_type")`)
	assert.Contains(t, stub, `table.Index("notifiable_type", "notifiable_id")`)
	assert.Contains(t, stub, `facades.Schema().DropIfExists("notifications")`)
}

func TestMigrationStub_UsesDynamicPackagesPaths(t *testing.T) {
	t.Chdir(t.TempDir())
	assert.NoError(t, os.MkdirAll("bootstrap", 0o755))
	assert.NoError(t, os.WriteFile("bootstrap/app.go", []byte("package bootstrap\n\nvar App = foundation.Setup().Create()\n"), 0o644))

	origPaths := support.Config.Paths
	t.Cleanup(func() {
		support.Config.Paths = origPaths
	})
	support.Config.Paths.Facades = "internal/myfacades"
	support.Config.Paths.Migrations = "db/custom_migrations"

	stub := migrationStub("20260101000000")
	assert.Contains(t, stub, "package custom_migrations")
	assert.Contains(t, stub, `/internal/myfacades"`)
	assert.Contains(t, stub, `myfacades.Schema().HasTable("notifications")`)
	assert.Contains(t, stub, `myfacades.Schema().Create("notifications"`)
	assert.Contains(t, stub, `myfacades.Schema().DropIfExists("notifications")`)
}
