package migration

import (
	contractsdb "github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/contracts/database/migration"
	"github.com/gradii/framework/contracts/database/schema"
	"github.com/gradii/framework/errors"
)

type dbConnectionChecker interface {
	HasConnection() bool
}

type Repository struct {
	schema schema.Schema
	table  string
}

func NewRepository(schema schema.Schema, table string) *Repository {
	return &Repository{
		schema: schema,
		table:  table,
	}
}

func (r *Repository) tableQuery() (contractsdb.Query, error) {
	if r.schema == nil {
		return nil, errors.DatabaseConnectionIsNil
	}
	conn := r.schema.DB()
	if conn == nil {
		return nil, errors.DatabaseConnectionIsNil
	}
	if checker, ok := conn.(dbConnectionChecker); ok && !checker.HasConnection() {
		return nil, errors.DatabaseConnectionIsNil
	}
	q := conn.Table(r.table)
	if q == nil {
		return nil, errors.DatabaseConnectionIsNil
	}
	return q, nil
}

func (r *Repository) CreateRepository() error {
	if r.schema == nil {
		return errors.DatabaseConnectionIsNil
	}
	return r.schema.Create(r.table, func(table schema.Blueprint) {
		table.ID()
		table.String("migration")
		table.Integer("batch")
	})
}

func (r *Repository) Delete(migration string) error {
	q, err := r.tableQuery()
	if err != nil {
		return err
	}
	_, err = q.Where("migration", migration).Delete()

	return err
}

func (r *Repository) DeleteRepository() error {
	if r.schema == nil {
		return errors.DatabaseConnectionIsNil
	}
	return r.schema.DropIfExists(r.table)
}

func (r *Repository) GetLast() ([]migration.File, error) {
	var files []migration.File
	lastBatchNumber, err := r.GetLastBatchNumber()
	if err != nil {
		return nil, err
	}

	q, err := r.tableQuery()
	if err != nil {
		return nil, err
	}
	if err := q.Where("batch", lastBatchNumber).OrderByDesc("migration").Get(&files); err != nil {
		return nil, err
	}

	return files, nil
}

func (r *Repository) GetMigrations() ([]migration.File, error) {
	var files []migration.File
	q, err := r.tableQuery()
	if err != nil {
		return nil, err
	}
	if err := q.OrderByDesc("batch").OrderByDesc("migration").Get(&files); err != nil {
		return nil, err
	}

	return files, nil
}

func (r *Repository) GetMigrationsByBatch(batch int) ([]migration.File, error) {
	var files []migration.File
	q, err := r.tableQuery()
	if err != nil {
		return nil, err
	}
	if err := q.Where("batch", batch).OrderByDesc("migration").Get(&files); err != nil {
		return nil, err
	}

	return files, nil
}

func (r *Repository) GetMigrationsByStep(steps int) ([]migration.File, error) {
	var files []migration.File
	q, err := r.tableQuery()
	if err != nil {
		return nil, err
	}
	if err := q.Where("batch", ">=", 1).OrderByDesc("batch").OrderByDesc("migration").Take(steps).Get(&files); err != nil {
		return nil, err
	}

	return files, nil
}

func (r *Repository) GetNextBatchNumber() (int, error) {
	lastBatchNumber, err := r.GetLastBatchNumber()
	if err != nil {
		return 0, err
	}

	return lastBatchNumber + 1, nil
}

func (r *Repository) GetRan() ([]string, error) {
	var migrations []string
	q, err := r.tableQuery()
	if err != nil {
		return nil, err
	}
	if err := q.OrderBy("batch").OrderBy("migration").Pluck("migration", &migrations); err != nil {
		return nil, err
	}

	return migrations, nil
}

func (r *Repository) Log(file string, batch int) error {
	q, err := r.tableQuery()
	if err != nil {
		return err
	}
	_, err = q.Insert(map[string]any{
		"migration": file,
		"batch":     batch,
	})

	return err
}

func (r *Repository) RepositoryExists() bool {
	if r.schema == nil {
		return false
	}
	return r.schema.HasTable(r.table)
}

func (r *Repository) GetLastBatchNumber() (int, error) {
	// Laravel reads the batch with max('batch'), which is NULL on an empty repository and is then
	// read as batch 0. Scanning through a *int keeps that NULL meaningful instead of turning it
	// into an error, unlike a plain int destination.
	var batch *int
	q, err := r.tableQuery()
	if err != nil {
		return 0, err
	}
	if err := q.Max("batch", &batch); err != nil {
		return 0, err
	}

	if batch == nil {
		return 0, nil
	}

	return *batch, nil
}
