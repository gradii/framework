package docker

import (
	"fmt"
	"strings"

	contractsconfig "github.com/gradii/framework/contracts/config"
	contractsconsole "github.com/gradii/framework/contracts/console"
	"github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/contracts/database/seeder"
	"github.com/gradii/framework/contracts/testing/docker"
	"github.com/gradii/framework/errors"
)

type Database struct {
	docker.DatabaseDriver
	artisan    contractsconsole.Artisan
	config     contractsconfig.Config
	orm        contractsorm.Engine
	connection string
}

func NewDatabase(artisan contractsconsole.Artisan, config contractsconfig.Config, orm contractsorm.Engine, connection string) (*Database, error) {
	if artisan == nil {
		return nil, errors.ConsoleFacadeNotSet
	}
	if config == nil {
		return nil, errors.ConfigFacadeNotSet
	}
	if orm == nil {
		return nil, errors.OrmFacadeNotSet
	}

	if connection == "" {
		connection = config.GetString("database.default")
	}

	databaseDriverCallback, exist := config.Get(fmt.Sprintf("database.connections.%s.via", connection)).(func() (driver.Driver, error))
	if !exist {
		return nil, errors.DatabaseConfigNotFound
	}
	databaseDriver, err := databaseDriverCallback()
	if err != nil {
		return nil, err
	}

	databaseDocker, err := databaseDriver.Docker()
	if err != nil {
		return nil, err
	}

	return &Database{
		DatabaseDriver: databaseDocker,
		artisan:        artisan,
		config:         config,
		connection:     connection,
		orm:            orm,
	}, nil
}

func (r *Database) Migrate() error {
	return r.artisan.Call("--no-ansi migrate")
}

func (r *Database) Ready() error {
	if err := r.DatabaseDriver.Ready(); err != nil {
		return err
	}

	r.orm.Fresh()

	return nil
}

func (r *Database) Seed(seeders ...seeder.Seeder) error {
	command := "db:seed"
	if len(seeders) > 0 {
		signatures := make([]string, 0, len(seeders))
		for _, seed := range seeders {
			signatures = append(signatures, seed.Signature())
		}
		command += " --seeder " + strings.Join(signatures, ",")
	}

	return r.artisan.Call(command)
}
