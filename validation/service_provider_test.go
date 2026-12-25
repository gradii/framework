package validation

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/gradii/framework/contracts/binding"
	contractsconsole "github.com/gradii/framework/contracts/console"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsfoundation "github.com/gradii/framework/contracts/foundation"
	mocksdb "github.com/gradii/framework/mocks/database/db"
	mocksfoundation "github.com/gradii/framework/mocks/foundation"
	"github.com/gradii/framework/validation/console"
)

func TestServiceProvider_Register(t *testing.T) {
	tests := []struct {
		name string
	}{
		{name: "remembers the application and binds the facade"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previous := registeredApp
			t.Cleanup(func() {
				registeredApp = previous
			})

			mockApp := mocksfoundation.NewApplication(t)
			mockApp.EXPECT().Singleton(binding.Validation, mock.MatchedBy(func(callback func(contractsfoundation.Application) (any, error)) bool { return callback != nil })).Once()

			(&ServiceProvider{}).Register(mockApp)

			assert.Same(t, mockApp, registeredApp)
		})
	}
}

func TestServiceProvider_Boot(t *testing.T) {
	tests := []struct {
		name string
	}{
		{name: "builds the DB and registers the commands"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previousLangFacade := langFacade
			t.Cleanup(func() {
				langFacade = previousLangFacade
			})

			mockApp := mocksfoundation.NewApplication(t)
			mockApp.EXPECT().MakeDB().Return(mocksdb.NewDB(t)).Once()
			mockApp.EXPECT().LangPath().Return("lang").Once()
			mockApp.EXPECT().Commands([]contractsconsole.Command{
				console.NewLangPublishCommand("lang", LangFS),
				&console.RuleMakeCommand{},
				&console.FilterMakeCommand{},
			}).Once()

			(&ServiceProvider{}).Boot(mockApp)
		})
	}
}

func TestMakeDB(t *testing.T) {
	first := mocksdb.NewDB(t)
	second := mocksdb.NewDB(t)
	mockApp := mocksfoundation.NewApplication(t)
	mockApp.EXPECT().MakeDB().Return(first).Once()
	mockApp.EXPECT().MakeDB().Return(second).Once()

	tests := []struct {
		name string
		app  contractsfoundation.Application
		want []contractsdb.DB
	}{
		{name: "returns nil when the provider never registered", want: []contractsdb.DB{nil, nil}},
		{name: "resolves the new instance after the binding is dropped", app: mockApp, want: []contractsdb.DB{first, second}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previous := registeredApp
			t.Cleanup(func() {
				registeredApp = previous
			})
			registeredApp = tt.app

			got := []contractsdb.DB{makeDB(), makeDB()}

			for i := range tt.want {
				assert.True(t, tt.want[i] == got[i], "call %d returned the wrong instance", i+1)
			}
		})
	}
}
