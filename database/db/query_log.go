package db

import (
	"context"
	"slices"
	"sync"
)

type queryLogKey struct{}

type queryLogValue struct {
	mu        sync.Mutex
	queryLogs []QueryLog
	enabled   bool
}

type QueryLog struct {
	Query string  `json:"query"`
	Time  float64 `json:"time"`
}

func DisableQueryLog(ctx context.Context) context.Context {
	return context.WithValue(ctx, queryLogKey{}, &queryLogValue{
		enabled:   false,
		queryLogs: nil,
	})
}

func EnableQueryLog(ctx context.Context) context.Context {
	return context.WithValue(ctx, queryLogKey{}, &queryLogValue{
		enabled:   true,
		queryLogs: nil,
	})
}

func GetQueryLog(ctx context.Context) []QueryLog {
	if ctx == nil {
		return nil
	}
	value := ctx.Value(queryLogKey{})
	if value == nil {
		return nil
	}

	ql, ok := value.(*queryLogValue)
	if !ok || ql == nil {
		return nil
	}
	ql.mu.Lock()
	defer ql.mu.Unlock()
	if !ql.enabled {
		return nil
	}

	return slices.Clone(ql.queryLogs)
}
