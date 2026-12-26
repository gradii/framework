package queue

import (
	"github.com/gradii/framework/contracts/config"
	"github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/contracts/foundation"
	contractsqueue "github.com/gradii/framework/contracts/queue"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/queue/models"
	"github.com/gradii/framework/queue/utils"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/convert"
)

type Failer struct {
	db         db.DB
	connection string
	table      string
	queue      contractsqueue.Queue
	json       foundation.Json
}

func NewFailer(config config.Config, db db.DB, queue contractsqueue.Queue, json foundation.Json) *Failer {
	return &Failer{
		db:         db,
		connection: config.GetString("queue.failed.database"),
		table:      config.GetString("queue.failed.table"),
		queue:      queue,
		json:       json,
	}
}

func (r *Failer) newQuery() (db.Query, error) {
	if r.db == nil {
		return nil, errors.DBFacadeNotSet
	}
	conn := r.db.Connection(r.connection)
	if conn == nil {
		return nil, errors.DatabaseConnectionIsNil
	}
	query := conn.Table(r.table)
	if query == nil {
		return nil, errors.DatabaseConnectionIsNil
	}
	return query, nil
}

func (r *Failer) All() ([]contractsqueue.FailedJob, error) {
	query, err := r.newQuery()
	if err != nil {
		return nil, err
	}

	var modelFailedJobs []models.FailedJob
	if err := query.Get(&modelFailedJobs); err != nil {
		return nil, err
	}

	return r.modelFailedJobsToFailedJobs(modelFailedJobs), nil
}

func (r *Failer) Get(connection, queue string, uuids []string) ([]contractsqueue.FailedJob, error) {
	query, err := r.newQuery()
	if err != nil {
		return nil, err
	}

	if connection != "" {
		query = query.Where("connection", connection)
	}

	if queue != "" {
		query = query.Where("queue", queue)
	}

	if len(uuids) > 0 {
		query = query.WhereIn("uuid", convert.ToAnySlice(uuids))
	}

	var modelFailedJobs []models.FailedJob
	if err := query.Get(&modelFailedJobs); err != nil {
		return nil, err
	}

	return r.modelFailedJobsToFailedJobs(modelFailedJobs), nil
}

func (r *Failer) modelFailedJobsToFailedJobs(modelFailedJobs []models.FailedJob) []contractsqueue.FailedJob {
	var failedJobs []contractsqueue.FailedJob
	for _, modelFailedJob := range modelFailedJobs {
		failedJobs = append(failedJobs, newFailedJobWithQueryFactory(modelFailedJob, r.newQuery, r.queue, r.json))
	}

	return failedJobs
}

type FailedJob struct {
	query     db.Query
	newQuery  func() (db.Query, error)
	queue     contractsqueue.Queue
	json      foundation.Json
	failedJob models.FailedJob
}

func NewFailedJob(failedJob models.FailedJob, query db.Query, queue contractsqueue.Queue, json foundation.Json) *FailedJob {
	return &FailedJob{failedJob: failedJob, query: query, queue: queue, json: json}
}

func newFailedJobWithQueryFactory(failedJob models.FailedJob, newQuery func() (db.Query, error), queue contractsqueue.Queue, json foundation.Json) *FailedJob {
	return &FailedJob{failedJob: failedJob, newQuery: newQuery, queue: queue, json: json}
}

func (r *FailedJob) Connection() string {
	return r.failedJob.Connection
}

func (r *FailedJob) Queue() string {
	return r.failedJob.Queue
}

func (r *FailedJob) Retry() error {
	if r.newQuery == nil && r.query == nil {
		return errors.DBFacadeNotSet
	}

	connection, err := r.queue.Connection(r.failedJob.Connection)
	if err != nil {
		return err
	}

	task, err := utils.JsonToTask(r.failedJob.Payload, r.queue.JobStorer(), r.json)
	if err != nil {
		return err
	}

	if err := connection.Push(task, r.failedJob.Queue); err != nil {
		return err
	}

	query := r.query
	if r.newQuery != nil {
		query, err = r.newQuery()
		if err != nil {
			return err
		}
	}

	_, err = query.Where("id", r.failedJob.ID).Delete()

	return err
}

func (r *FailedJob) FailedAt() *carbon.DateTime {
	return r.failedJob.FailedAt
}

func (r *FailedJob) Signature() string {
	task, err := utils.JsonToTask(r.failedJob.Payload, r.queue.JobStorer(), r.json)
	if err != nil {
		return ""
	}

	return task.Job.Signature()
}

func (r *FailedJob) UUID() string {
	return r.failedJob.UUID
}
