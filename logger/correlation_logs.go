package logger

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/sls"
	"go.uber.org/zap/zapcore"
)

const correlationLogPageSize = 100

type correlationLogPageFetcher func(context.Context, sls.GetLogsRequest) ([]map[string]string, error)

// CorrelationLogQuery loads the run-log entries of one correlation ID in the
// time range [from, to] (Unix seconds).
type CorrelationLogQuery func(ctx context.Context, correlationID string, from, to int64) ([]LogItem, error)

var correlationLogQuery atomic.Pointer[CorrelationLogQuery]

// SetCorrelationLogQuery replaces how QueryCorrelationLogs reads the run
// log, for a run log that is not SLS (the direct writer's log store, for
// one). nil restores the SLS query.
func SetCorrelationLogQuery(q CorrelationLogQuery) {
	if q == nil {
		correlationLogQuery.Store(nil)
		return
	}
	correlationLogQuery.Store(&q)
}

// CanQueryCorrelationLogs reports whether QueryCorrelationLogs can return
// anything: a query was set, or SLS is available.
func CanQueryCorrelationLogs() bool {
	return correlationLogQuery.Load() != nil || HasSLSSupport()
}

// QueryCorrelationLogs loads Default Log entries for one request or background
// task, through the query set with SetCorrelationLogQuery or, by default,
// from SLS, walking all result pages until exhausted or the caller cancels
// the request.
func QueryCorrelationLogs(ctx context.Context, correlationID string, from, to int64) ([]LogItem, error) {
	if q := correlationLogQuery.Load(); q != nil {
		return (*q)(ctx, correlationID, from, to)
	}
	return querySLSCorrelationLogs(ctx, correlationID, from, to)
}

func querySLSCorrelationLogs(ctx context.Context, correlationID string, from, to int64) ([]LogItem, error) {
	if !HasSLSSupport() {
		return nil, nil
	}
	if correlationID == "" {
		return nil, nil
	}
	client := sls.NewClient(settings.SLSSettings.EndPoint, settings.SLSSettings.GetCredentials())
	query := fmt.Sprintf(`%s: "%s"`, FieldCorrelationID, escapeSLSQueryValue(correlationID))
	return queryCorrelationLogPages(ctx, from, to, query, func(ctx context.Context, request sls.GetLogsRequest) ([]map[string]string, error) {
		return client.GetLogs(ctx, settings.SLSSettings.ProjectName, settings.SLSSettings.DefaultLogStoreName, request)
	})
}

func queryCorrelationLogPages(ctx context.Context, from, to int64, query string, fetchPage correlationLogPageFetcher) ([]LogItem, error) {
	items := make([]LogItem, 0, correlationLogPageSize)
	for offset := int64(0); ; offset += correlationLogPageSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, err := fetchPage(ctx, sls.GetLogsRequest{
			From:    from,
			To:      to,
			Lines:   correlationLogPageSize,
			Offset:  offset,
			Reverse: false,
			Query:   query,
		})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			items = append(items, logItemFromSLS(row))
		}
		if len(rows) < correlationLogPageSize {
			break
		}
	}
	return items, nil
}

func escapeSLSQueryValue(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	return strings.ReplaceAll(value, `"`, `\"`)
}

func logItemFromSLS(row map[string]string) LogItem {
	timestamp, _ := strconv.ParseFloat(row["time"], 64)
	level := zapcore.InfoLevel
	_ = level.Set(row["level"])
	caller := row[FieldDBCaller]
	if caller == "" {
		caller = row["caller"]
	}
	message := row["msg"]
	if message == "" {
		message = row["message"]
	}
	return LogItem{
		Time:    int64(timestamp),
		Level:   level,
		Caller:  caller,
		Message: message,
	}
}
