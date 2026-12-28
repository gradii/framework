package db

import (
	"context"
	"time"

	"github.com/gradii/framework/contracts/config"
	"github.com/gradii/framework/contracts/database/logger"
	"github.com/gradii/framework/contracts/log"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
)

var (
	traceStr     = "[%.3fms] [rows:%v] %s"
	traceWarnStr = "[%.3fms] [rows:%v] [SLOW] %s"
	traceErrStr  = "[%.3fms] [rows:%v] %s\t%s"
)

func NewLogger(config config.Config, log log.Log) logger.Logger {
	level := logger.Warn
	if config.GetBool("app.debug") {
		level = logger.Info
	}

	slowThreshold := config.GetInt("database.slow_threshold", 200)
	if slowThreshold <= 0 {
		slowThreshold = 200
	}

	return &Logger{
		log:           log,
		level:         level,
		slowThreshold: time.Duration(slowThreshold) * time.Millisecond,
	}
}

type Logger struct {
	log           log.Log
	level         logger.Level
	slowThreshold time.Duration
}

func (r *Logger) Log() log.Log {
	return r.log
}

func (r *Logger) Level(level logger.Level) logger.Logger {
	if r == nil {
		return nil
	}
	next := *r
	next.level = level

	return &next
}

func (r *Logger) Infof(ctx context.Context, msg string, data ...any) {
	if r.level >= logger.Info {
		r.log.WithContext(ctx).Infof(msg, data...)
	}
}

func (r *Logger) Warningf(ctx context.Context, msg string, data ...any) {
	if r.level >= logger.Warn {
		r.log.WithContext(ctx).Warningf(msg, data...)
	}
}

func (r *Logger) Errorf(ctx context.Context, msg string, data ...any) {
	for _, item := range data {
		if tempItem, ok := item.(error); ok {
			if str.Of(tempItem.Error()).Contains("Access denied", "connection refused") {
				return
			}
		}
	}

	if r.level >= logger.Error {
		r.log.WithContext(ctx).Errorf(msg, data...)
	}
}

func (r *Logger) Panicf(ctx context.Context, msg string, data ...any) {
	r.log.WithContext(ctx).Panicf(msg, data...)
}

func (r *Logger) Trace(ctx context.Context, begin *carbon.Carbon, sql string, rowsAffected int64, err error) {
	if r.level <= logger.Silent {
		return
	}

	duration := begin.DiffInDuration()
	elapsed := float64(duration.Nanoseconds()) / 1e6

	addQueryLogToContext(ctx, sql, elapsed)

	switch {
	case err != nil && r.level >= logger.Error && !errors.Is(err, errors.OrmRecordNotFound):
		if rowsAffected == -1 {
			r.Errorf(ctx, traceErrStr, elapsed, "-", sql, err)
		} else {
			r.Errorf(ctx, traceErrStr, elapsed, rowsAffected, sql, err)
		}
	case duration > r.slowThreshold && r.slowThreshold != 0 && r.level >= logger.Warn:
		if rowsAffected == -1 {
			r.Warningf(ctx, traceWarnStr, elapsed, "-", sql)
		} else {
			r.Warningf(ctx, traceWarnStr, elapsed, rowsAffected, sql)
		}
	case r.level == logger.Info:
		if rowsAffected == -1 {
			r.Infof(ctx, traceStr, elapsed, "-", sql)
		} else {
			r.Infof(ctx, traceStr, elapsed, rowsAffected, sql)
		}
	}
}

func addQueryLogToContext(ctx context.Context, sql string, time float64) {
	if ctx == nil {
		return
	}
	value := ctx.Value(queryLogKey{})
	if value == nil {
		return
	}

	ql, ok := value.(*queryLogValue)
	if !ok || ql == nil {
		return
	}
	ql.mu.Lock()
	defer ql.mu.Unlock()
	if !ql.enabled {
		return
	}

	ql.queryLogs = append(ql.queryLogs, QueryLog{
		Query: sql,
		Time:  time,
	})
}
