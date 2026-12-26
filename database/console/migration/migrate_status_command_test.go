package migration

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	contractsmigration "github.com/gradii/framework/contracts/database/migration"
	mocksconsole "github.com/gradii/framework/mocks/console"
	mocksmigration "github.com/gradii/framework/mocks/database/migration"
)

func TestMigrateStatusCommand(t *testing.T) {
	t.Run("Happy path", func(t *testing.T) {
		mockContext := mocksconsole.NewContext(t)
		mockMigrator := mocksmigration.NewMigrator(t)

		mockMigrator.EXPECT().Status().Return([]contractsmigration.Status{
			{Name: "20240101_create_users_table", Batch: 1, Ran: true},
			{Name: "20240102_create_posts_table", Ran: false},
		}, nil).Once()
		mockContext.EXPECT().NewLine().Twice()
		mockContext.EXPECT().TwoColumnDetail(mock.Anything, mock.Anything).Times(3)

		command := NewMigrateStatusCommand(mockMigrator)
		assert.NoError(t, command.Handle(mockContext))
	})

	t.Run("Sad path - status failed returns early without rendering partial list", func(t *testing.T) {
		mockContext := mocksconsole.NewContext(t)
		mockMigrator := mocksmigration.NewMigrator(t)

		mockMigrator.EXPECT().Status().Return([]contractsmigration.Status{
			{Name: "partial", Batch: 1, Ran: true},
		}, assert.AnError).Once()
		mockContext.EXPECT().Error(assert.AnError.Error()).Once()

		command := NewMigrateStatusCommand(mockMigrator)
		assert.NoError(t, command.Handle(mockContext))
	})
}
