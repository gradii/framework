package testing

import (
	"strings"

	contractsseeder "github.com/gradii/framework/contracts/database/seeder"
	"github.com/gradii/framework/contracts/testing"
	contractshttp "github.com/gradii/framework/contracts/testing/http"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/testing/http"
)

type TestCase struct {
}

func (r *TestCase) Http(t testing.TestingT) contractshttp.Request {
	return http.NewTestRequest(t, json, makeRoute(), makeSession())
}

func (r *TestCase) Seed(seeders ...contractsseeder.Seeder) {
	artisan := makeArtisan()
	if artisan == nil {
		panic(errors.ConsoleFacadeNotSet.SetModule(errors.ModuleTesting))
	}

	if err := artisan.Call("--no-ansi db:seed" + getCommandOptionOfSeeders(seeders)); err != nil {
		panic(err)
	}
}

func (r *TestCase) RefreshDatabase(seeders ...contractsseeder.Seeder) {
	artisan := makeArtisan()
	if artisan == nil {
		panic(errors.ConsoleFacadeNotSet.SetModule(errors.ModuleTesting))
	}

	if err := artisan.Call("--no-ansi migrate:refresh" + getCommandOptionOfSeeders(seeders)); err != nil {
		panic(err)
	}
}

func getCommandOptionOfSeeders(seeders []contractsseeder.Seeder) string {
	if len(seeders) == 0 {
		return ""
	}

	signatures := make([]string, 0, len(seeders))
	for _, seed := range seeders {
		signatures = append(signatures, seed.Signature())
	}

	return " --seeder " + strings.Join(signatures, ",")
}
