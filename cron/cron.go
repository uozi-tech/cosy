package cron

import (
	"runtime/debug"
	"sync"

	"github.com/go-co-op/gocron/v2"
	"github.com/uozi-tech/cosy/logger"
)

var (
	mu             sync.Mutex
	s              gocron.Scheduler // nil unless the scheduler is running
	registeredJobs = make(map[string]func(gocron.Scheduler))
)

// RegisterJob registers a job to be run by the scheduler
func RegisterJob(name string, job func(gocron.Scheduler)) {
	mu.Lock()
	defer mu.Unlock()
	registeredJobs[name] = job
}

// Start starts the scheduler with the jobs registered so far. It does nothing
// if the scheduler is already running.
func Start() {
	scheduler := create()
	if scheduler == nil {
		return
	}
	// The lock is not held here, as the job functions may register further jobs
	done := make(map[string]bool)
	for {
		name, job, ok := nextJob(done)
		if !ok {
			break
		}
		done[name] = true
		job(scheduler)
	}
	scheduler.Start()
}

// create makes a new scheduler the current one, or returns nil if there is one.
func create() gocron.Scheduler {
	mu.Lock()
	defer mu.Unlock()
	if s != nil {
		return nil
	}

	// gocron recovers a panicking task only if it has a panic listener, without
	// one the process dies. A job that sets its own listener keeps it.
	scheduler, err := gocron.NewScheduler(gocron.WithGlobalJobOptions(
		gocron.WithEventListeners(gocron.AfterJobRunsWithPanic(logPanic)),
	))
	if err != nil {
		logger.Fatal(err)
	}
	s = scheduler
	return scheduler
}

// nextJob returns a registered job that is not in done, if there is one.
func nextJob(done map[string]bool) (name string, job func(gocron.Scheduler), ok bool) {
	mu.Lock()
	defer mu.Unlock()
	for name, job = range registeredJobs {
		if !done[name] {
			return name, job, true
		}
	}
	return "", nil, false
}

// Stop stops the scheduler, waiting for the running jobs (gocron gives up after
// 10 seconds). Start may be called again afterwards.
func Stop() {
	mu.Lock()
	scheduler := s
	s = nil
	mu.Unlock()

	if scheduler == nil {
		return
	}
	if err := scheduler.Shutdown(); err != nil {
		logger.Errorf("cron: shutdown: %v", err)
	}
}

// logPanic is generic over the type of the job ID only to spare a direct
// dependency on the uuid package gocron uses.
func logPanic[ID any](jobID ID, jobName string, recovered any) {
	logger.Errorf("cron: job %q (%v) panicked: %v\n%s", jobName, jobID, recovered, debug.Stack())
}
