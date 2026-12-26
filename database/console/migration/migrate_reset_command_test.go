package migration

import (
	"testing"

	"github.com/stretchr/testify/assert"

	mocksconsole "github.com/gradii/framework/mocks/console"
	mocksmigration "github.com/gradii/framework/mocks/database/migration"
)

func TestMigrateResetCommand(t *testing.T) {
	t.Run("Happy path", func(t *testing.T) {
		mockContext := mocksconsole.NewContext(t)
		mockMigrator := mocksmigration.NewMigrator(t)

		mockMigrator.EXPECT().Reset().Return(nil).Once()
		mockContext.EXPECT().Success("Migration reset success").Once()

		command := NewMigrateResetCommand(mockMigrator)
		assert.NoError(t, command.Handle(mockContext))
	})

	t.Run("Sad path - reset failed does not print success", func(t *testing.T) {
		mockContext := mocksconsole.NewContext(t)
		mockMigrator := mocksmigration.NewMigrator(t)

		mockMigrator.EXPECT().Reset().Return(assert.AnError).Once()
		mockContext.EXPECT().Error(assert.AnError.Error()).Once()

		command := NewMigrateResetCommand(mockMigrator)
		assert.NoError(t, command.Handle(mockContext))
	})
}
