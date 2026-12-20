package kernel

import (
	"context"
	"fmt"
	"runtime/debug"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/uozi-tech/cosy/logger"
)

// cleanStackTrace removes kernel.Run wrapper frames from stack trace
// Uses sync.Pool for memory optimization
func cleanStackTrace(stack string) string {
	// Get slice from pool
	cleanedLinesInterface := stringSlicePool.Get()
	cleanedLines := cleanedLinesInterface.([]string)
	cleanedLines = cleanedLines[:0] // Reset slice but keep capacity
	defer stringSlicePool.Put(cleanedLines)

	lines := strings.Split(stack, "\n")

	skipNext := false
	for _, line := range lines {
		// Skip runtime/debug.Stack() frame
		if strings.Contains(line, "runtime/debug.Stack()") {
			skipNext = true
			continue
		}

		// Skip kernel.Run frame and its file location
		if strings.Contains(line, "github.com/uozi-tech/cosy/kernel.Run(") {
			skipNext = true
			continue
		}

		// Skip file location line after a skipped function
		if skipNext && strings.HasPrefix(line, "\t") && (strings.Contains(line, "/kernel/goroutine_tracker.go:") || strings.Contains(line, "/runtime/debug/stack.go:")) {
			skipNext = false
			continue
		}

		// Reset skip flag for non-tab lines (function signatures)
		if !strings.HasPrefix(line, "\t") {
			skipNext = false
		}

		cleanedLines = append(cleanedLines, line)
	}

	return strings.Join(cleanedLines, "\n")
}

// internString interns common strings to reduce memory usage
func internString(s string) string {
	// For small strings (< 32 bytes), interning may save memory
	if len(s) > 32 {
		return s
	}

	if interned, ok := commonStrings.Load(s); ok {
		return interned.(string)
	}

	// Store and return the interned string
	commonStrings.Store(s, s)
	return s
}

var (
	// Goroutine tracking
	goroutineTraces  sync.Map // goroutineID -> *GoroutineTrace (active goroutines)
	goroutineHistory = &traceHistory{}
	goroutineStats   = &GoroutineStats{}
	statsMutex       sync.RWMutex
	historyCleanupMu sync.Mutex
	historyCleanup   *historyCleanupWorker

	stringSlicePool = sync.Pool{
		New: func() any {
			return make([]string, 0, 64) // Preallocate capacity for string slices
		},
	}

	groupCopyPool = sync.Pool{
		New: func() any {
			return make([]*GoroutineTrace, 0, 100) // Preallocate for goroutine copies
		},
	}

	// String interning for common values to reduce memory usage
	commonStrings = sync.Map{} // string -> *string for interning
)

// maxGoroutineHistory is the number of completed goroutines that are kept
const maxGoroutineHistory = 1000

// traceHistory is a ring buffer of completed goroutines
type traceHistory struct {
	mu     sync.RWMutex
	traces []*GoroutineTrace
	next   int // position of the oldest trace once the buffer is full
}

func (h *traceHistory) add(trace *GoroutineTrace) {
	h.mu.Lock()
	defer h.mu.Unlock()

	// ClearGoroutineTraces may have moved it here already
	if slices.Contains(h.traces, trace) {
		return
	}
	if len(h.traces) < maxGoroutineHistory {
		h.traces = append(h.traces, trace)
		return
	}
	h.traces[h.next] = trace
	h.next = (h.next + 1) % maxGoroutineHistory
}

// all returns the traces, oldest first
func (h *traceHistory) all() []*GoroutineTrace {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return slices.Concat(h.traces[h.next:], h.traces[:h.next])
}

// removeFunc removes the traces for which del returns true
func (h *traceHistory) removeFunc(del func(*GoroutineTrace) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.traces = slices.DeleteFunc(slices.Concat(h.traces[h.next:], h.traces[:h.next]), del)
	h.next = 0
}

type historyCleanupWorker struct {
	stop chan struct{}
	done chan struct{}
}

// GoroutineTrace contains tracking information for a goroutine
type GoroutineTrace struct {
	mu            sync.RWMutex
	ID            string                `json:"id"`
	CorrelationID string                `json:"correlation_id"`
	Name          string                `json:"name"`
	Status        string                `json:"status"`
	StartTime     int64                 `json:"start_time"`
	EndTime       int64                 `json:"end_time,omitempty"`
	Stack         string                `json:"stack"`
	Error         string                `json:"error,omitempty"`
	SessionLogs   []logger.LogItem      `json:"session_logs,omitempty"`
	LastLogSync   int64                 `json:"last_log_sync,omitempty"` // Last time session logs were synchronized
	sessionLogger *logger.SessionLogger // internal session logger
}

// GoroutineStats contains statistical information for goroutines
type GoroutineStats struct {
	TotalStarted   int64 `json:"total_started"`
	TotalCompleted int64 `json:"total_completed"`
	TotalFailed    int64 `json:"total_failed"`
	CurrentActive  int64 `json:"current_active"`
	PeakActive     int64 `json:"peak_active"`
	LastResetTime  int64 `json:"last_reset_time"`
}

// updateStats updates goroutine statistics
func updateStats(started, completed, failed int64) {
	statsMutex.Lock()
	defer statsMutex.Unlock()

	goroutineStats.TotalStarted += started
	goroutineStats.TotalCompleted += completed
	goroutineStats.TotalFailed += failed
	goroutineStats.CurrentActive = goroutineStats.TotalStarted - goroutineStats.TotalCompleted - goroutineStats.TotalFailed

	if goroutineStats.CurrentActive > goroutineStats.PeakActive {
		goroutineStats.PeakActive = goroutineStats.CurrentActive
	}
}

// SyncGoroutineSessionLogs synchronizes session logs for the specified goroutine
func SyncGoroutineSessionLogs(id string) {
	if trace, ok := goroutineTraces.Load(id); ok {
		t := trace.(*GoroutineTrace)
		if t.sessionLogger != nil && t.sessionLogger.Logs != nil {
			// Only get new logs (after the last sync time)
			allLogs := t.sessionLogger.Logs.Snapshot()
			t.mu.RLock()
			currentLogsLen := len(t.SessionLogs)
			t.mu.RUnlock()
			if len(allLogs) > currentLogsLen {
				t.mu.Lock()
				defer t.mu.Unlock()
				t.SessionLogs = allLogs
				t.LastLogSync = time.Now().Unix()
			}
		}
	}
}

// SyncAllActiveGoroutineSessionLogs synchronizes session logs for all active goroutines
func SyncAllActiveGoroutineSessionLogs() {
	goroutineTraces.Range(func(key, value any) bool {
		t := value.(*GoroutineTrace)
		if t.Status == "running" && t.sessionLogger != nil && t.sessionLogger.Logs != nil {
			// Sync logs for active goroutines
			allLogs := t.sessionLogger.Logs.Snapshot()
			if len(allLogs) > len(t.SessionLogs) {
				t.SessionLogs = allLogs
				t.LastLogSync = time.Now().Unix()
			}
		}
		return true
	})
}

// moveToHistory moves completed goroutines to history records
func moveToHistory(id string, trace *GoroutineTrace) {
	// Final log synchronization
	if trace.sessionLogger != nil && trace.sessionLogger.Logs != nil {
		trace.mu.Lock()
		trace.SessionLogs = trace.sessionLogger.Logs.Snapshot()
		trace.LastLogSync = time.Now().Unix()
		trace.mu.Unlock()
	}

	// Move to history records
	goroutineHistory.add(trace)
	goroutineTraces.Delete(id)
}

// snapshot returns a copy without internal fields for JSON response
func (t *GoroutineTrace) snapshot() *GoroutineTrace {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return &GoroutineTrace{
		ID:            t.ID,
		CorrelationID: t.CorrelationID,
		Name:          t.Name,
		Status:        t.Status,
		StartTime:     t.StartTime,
		EndTime:       t.EndTime,
		Stack:         t.Stack,
		Error:         t.Error,
		SessionLogs:   t.SessionLogs,
		LastLogSync:   t.LastLogSync,
	}
}

// GetGoroutineTrace retrieves the trace information for a specific goroutine
func GetGoroutineTrace(id string) *GoroutineTrace {
	// First check active goroutines
	if trace, ok := goroutineTraces.Load(id); ok {
		// Real-time synchronization of session logs
		SyncGoroutineSessionLogs(id)
		return trace.(*GoroutineTrace).snapshot()
	}

	// Then check history records
	for _, trace := range goroutineHistory.all() {
		if trace.ID == id {
			return trace.snapshot()
		}
	}
	return nil
}

// GetActiveGoroutineTraces retrieves trace information for active goroutines only
// Uses sync.Pool for memory optimization
func GetActiveGoroutineTraces() []*GoroutineTrace {
	// Get slice from pool
	tracesInterface := groupCopyPool.Get()
	traces := tracesInterface.([]*GoroutineTrace)
	traces = traces[:0] // Reset slice but keep capacity
	defer groupCopyPool.Put(traces)

	// Get active goroutines
	goroutineTraces.Range(func(key, value any) bool {
		t := value.(*GoroutineTrace)

		// Real-time sync session logs before locking
		var syncedLogs []logger.LogItem
		var lastSync int64
		logsSynced := false

		if t.sessionLogger != nil && t.sessionLogger.Logs != nil {
			allLogs := t.sessionLogger.Logs.Snapshot()
			t.mu.RLock()
			currentLogsLen := len(t.SessionLogs)
			t.mu.RUnlock()

			if len(allLogs) > currentLogsLen {
				t.mu.Lock()
				t.SessionLogs = allLogs
				t.LastLogSync = time.Now().Unix()
				syncedLogs = t.SessionLogs
				lastSync = t.LastLogSync
				logsSynced = true
				t.mu.Unlock()
			}
		}

		// Now lock and create a copy
		t.mu.RLock()
		defer t.mu.RUnlock()

		traceCopy := &GoroutineTrace{
			ID:            t.ID,
			CorrelationID: t.CorrelationID,
			Name:          t.Name,
			Status:        t.Status,
			StartTime:     t.StartTime,
			EndTime:       t.EndTime,
			Stack:         t.Stack,
			Error:         t.Error,
			SessionLogs:   t.SessionLogs,
			LastLogSync:   t.LastLogSync,
		}

		// If logs were just synchronized, ensure the copy has the latest data
		if logsSynced {
			traceCopy.SessionLogs = syncedLogs
			traceCopy.LastLogSync = lastSync
		}

		traces = append(traces, traceCopy)
		return true
	})

	// Create a copy of traces to return (avoiding pool reference escape)
	result := make([]*GoroutineTrace, len(traces))
	copy(result, traces)
	return result
}

// GetHistoryGoroutineTraces retrieves trace information for completed goroutines only.
// It returns the last maxGoroutineHistory ones, oldest first
func GetHistoryGoroutineTraces() []*GoroutineTrace {
	traces := goroutineHistory.all()
	for i, trace := range traces {
		traces[i] = trace.snapshot()
	}
	return traces
}

// GetAllGoroutineTraces retrieves trace information for all goroutines (active + history)
func GetAllGoroutineTraces() []*GoroutineTrace {
	var traces []*GoroutineTrace

	// Get active goroutines
	activeTraces := GetActiveGoroutineTraces()
	traces = append(traces, activeTraces...)

	// Get history records
	historyTraces := GetHistoryGoroutineTraces()
	traces = append(traces, historyTraces...)

	return traces
}

// GetGoroutineStats retrieves goroutine statistics
func GetGoroutineStats() *GoroutineStats {
	statsMutex.RLock()
	defer statsMutex.RUnlock()

	// Return a copy
	stats := *goroutineStats
	return &stats
}

// ResetGoroutineStats resets the goroutine statistics
func ResetGoroutineStats() {
	statsMutex.Lock()
	defer statsMutex.Unlock()

	goroutineStats = &GoroutineStats{
		LastResetTime: time.Now().Unix(),
	}
}

// StartHistoryCleanup starts the history cleanup timer
func StartHistoryCleanup() {
	worker := &historyCleanupWorker{
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}

	historyCleanupMu.Lock()
	if historyCleanup != nil {
		historyCleanupMu.Unlock()
		return
	}
	historyCleanup = worker
	go worker.run()
	historyCleanupMu.Unlock()
}

// StopHistoryCleanup stops the history cleanup timer
func StopHistoryCleanup() {
	historyCleanupMu.Lock()
	worker := historyCleanup
	if worker != nil {
		historyCleanup = nil
		close(worker.stop)
	}
	historyCleanupMu.Unlock()

	if worker != nil {
		<-worker.done
	}
}

func (w *historyCleanupWorker) run() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	defer close(w.done)

	for {
		select {
		case <-ticker.C:
			CleanOldHistoryTraces(30 * time.Minute)
		case <-w.stop:
			return
		}
	}
}

// CleanOldHistoryTraces cleans up history records older than the specified duration
func CleanOldHistoryTraces(maxAge time.Duration) {
	cutoffTime := time.Now().Add(-maxAge).Unix()

	goroutineHistory.removeFunc(func(trace *GoroutineTrace) bool {
		trace.mu.RLock()
		defer trace.mu.RUnlock()
		return trace.EndTime > 0 && trace.EndTime < cutoffTime
	})
}

// ClearGoroutineTraces clears all completed goroutine traces (moves them to history)
func ClearGoroutineTraces() {
	goroutineTraces.Range(func(key, value any) bool {
		trace := value.(*GoroutineTrace)
		if trace.Status == "completed" || trace.Status == "failed" {
			moveToHistory(key.(string), trace)
		}
		return true
	})
}

// ClearAllGoroutineData clears all goroutine data (for testing purposes)
func ClearAllGoroutineData() {
	goroutineTraces = sync.Map{}
	goroutineHistory = &traceHistory{}
	ResetGoroutineStats()
}

// Run wraps a function with goroutine tracking and session logging support
// It can be called synchronously or asynchronously based on the caller's choice:
//   - Synchronous: kernel.Run(ctx, "my-task", func(ctx) { ... })
//   - Asynchronous: go kernel.Run(ctx, "my-task", func(ctx) { ... })
//
// Session logs are streamed to the default logger when SLS is available. The
// trace keeps their CorrelationID and, without SLS, a bounded fallback copy.
func Run(ctx context.Context, name string, fn func(context.Context)) {
	goroutineID := uuid.New().String()

	// Set pprof labels
	labels := pprof.Labels("goroutine_id", goroutineID, "name", name, "type", "runtime")
	ctxWithLabels := pprof.WithLabels(ctx, labels)

	// Fork the correlated session logger for this goroutine.
	ctxWithSessionLogger, sessionLogger := logger.ForkSessionLogger(ctxWithLabels)

	// Create trace record with cleaned stack (skip kernel.Run frames)
	stack := string(debug.Stack())
	cleanedStack := cleanStackTrace(stack)

	trace := &GoroutineTrace{
		ID:            goroutineID,
		CorrelationID: sessionLogger.CorrelationID,
		Name:          name,
		Status:        "running",
		StartTime:     time.Now().Unix(),
		Stack:         cleanedStack,
		sessionLogger: sessionLogger,
	}
	goroutineTraces.Store(goroutineID, trace)

	// Update statistics
	updateStats(1, 0, 0)

	// Channel to signal function completion
	done := make(chan struct{})

	// Start a background goroutine to manage the trace lifecycle
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-done:
				// Sync final session logs
				if trace.sessionLogger != nil && trace.sessionLogger.Logs != nil {
					trace.mu.Lock()
					trace.SessionLogs = trace.sessionLogger.Logs.Snapshot()
					trace.LastLogSync = time.Now().Unix()
					trace.mu.Unlock()
				}
				// Update end time
				trace.mu.Lock()
				trace.EndTime = time.Now().Unix()
				trace.mu.Unlock()
				// Move to history
				moveToHistory(goroutineID, trace)
				return
			case <-ticker.C:
				// Periodically sync session logs
				SyncGoroutineSessionLogs(goroutineID)
			}
		}
	}()

	// Execute the function
	defer func() {
		if r := recover(); r != nil {
			trace.mu.Lock()
			trace.Status = "failed"
			trace.Error = fmt.Sprintf("%v", r)
			trace.Stack = cleanStackTrace(string(debug.Stack()))
			trace.mu.Unlock()

			// Log panic
			logger.LogPanicWithContext(ctx, r)
			updateStats(0, 0, 1)

			// Signal completion to background goroutine
			close(done)
		} else {
			trace.mu.Lock()
			trace.Status = "completed"
			trace.mu.Unlock()
			updateStats(0, 1, 0)

			// Signal completion to background goroutine
			close(done)
		}
	}()

	// Execute the actual function
	fn(ctxWithSessionLogger)
}
