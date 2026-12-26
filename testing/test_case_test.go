package testing

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"

	mocksconsole "github.com/gradii/framework/mocks/console"
	mocksfoundation "github.com/gradii/framework/mocks/foundation"
	mocksroute "github.com/gradii/framework/mocks/route"
	mockssession "github.com/gradii/framework/mocks/session"
)

type TestCaseSuite struct {
	suite.Suite
	mockApp     *mocksfoundation.Application
	mockArtisan *mocksconsole.Artisan
	testCase    *TestCase
}

func TestTestCaseSuite(t *testing.T) {
	suite.Run(t, new(TestCaseSuite))
}

// SetupTest will run before each test in the suite.
func (s *TestCaseSuite) SetupTest() {
	s.mockApp = mocksfoundation.NewApplication(s.T())
	s.mockArtisan = mocksconsole.NewArtisan(s.T())
	s.testCase = &TestCase{}
	useRegisteredApp(s.T(), s.mockApp)
}

func (s *TestCaseSuite) TestHttp() {
	s.mockApp.EXPECT().MakeRoute().Return(mocksroute.NewRoute(s.T())).Once()
	s.mockApp.EXPECT().MakeSession().Return(mockssession.NewManager(s.T())).Once()

	s.NotNil(s.testCase.Http(s.T()))
}

func (s *TestCaseSuite) TestSeed() {
	s.mockApp.EXPECT().MakeArtisan().Return(s.mockArtisan).Times(4)

	s.mockArtisan.On("Call", "--no-ansi db:seed").Return(nil).Once()
	s.testCase.Seed()

	s.mockArtisan.On("Call", "--no-ansi db:seed --seeder mock").Return(nil).Once()
	s.testCase.Seed(&MockSeeder{})

	s.mockArtisan.On("Call", "--no-ansi db:seed --seeder mock,mock2").Return(nil).Once()
	s.testCase.Seed(&MockSeeder{}, &MockSeeder2{})

	s.Panics(func() {
		s.mockArtisan.On("Call", "--no-ansi db:seed").Return(assert.AnError).Once()
		s.testCase.Seed()
	})
}

func (s *TestCaseSuite) TestRefreshDatabase() {
	s.mockApp.EXPECT().MakeArtisan().Return(s.mockArtisan).Times(3)

	s.mockArtisan.On("Call", "--no-ansi migrate:refresh").Return(nil).Once()
	s.testCase.RefreshDatabase()

	s.mockArtisan.On("Call", "--no-ansi migrate:refresh --seeder mock,mock2").Return(nil).Once()
	s.testCase.RefreshDatabase(&MockSeeder{}, &MockSeeder2{})

	s.Panics(func() {
		s.mockArtisan.On("Call", "--no-ansi migrate:refresh").Return(assert.AnError).Once()
		s.testCase.RefreshDatabase()
	})
}

type MockSeeder struct{}

func (m *MockSeeder) Signature() string {
	return "mock"
}

func (m *MockSeeder) Run() error {
	return nil
}

type MockSeeder2 struct{}

func (m *MockSeeder2) Signature() string {
	return "mock2"
}

func (m *MockSeeder2) Run() error {
	return nil
}
