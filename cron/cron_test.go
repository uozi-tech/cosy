package cron

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/stretchr/testify/assert"
)

func TestRegisterJob(t *testing.T) {
	// Initialize test data
	testJobName := "testJob"
	testJobFunc := func(s gocron.Scheduler) {}

	// Call the function we want to test
	RegisterJob(testJobName, testJobFunc)
	t.Cleanup(func() { delete(registeredJobs, testJobName) })

	// Check if the job was registered
	if _, ok := registeredJobs[testJobName]; !ok {
		t.Errorf("job %s was not registered", testJobName)
	}
}

// registerRunOnce registers a job that calls task once, as soon as the
// scheduler starts.
func registerRunOnce(t *testing.T, name string, task func()) {
	RegisterJob(name, func(s gocron.Scheduler) {
		_, err := s.NewJob(
			gocron.OneTimeJob(gocron.OneTimeJobStartImmediately()),
			gocron.NewTask(task),
		)
		if err != nil {
			t.Errorf("error creating job: %v", err)
		}
	})
	t.Cleanup(func() { delete(registeredJobs, name) })
}

func TestStart(t *testing.T) {
	var test atomic.Int32
	registerRunOnce(t, "testJob", func() { test.Add(1) })

	// Call the function we want to test
	Start()
	t.Cleanup(Stop)

	time.Sleep(1 * time.Second)

	// Check if the job was executed
	assert.Equal(t, int32(1), test.Load(), "testJobFunc was not executed")
}

// Calling Start again must not schedule every job a second time, and Stop has
// to stop everything that was started.
func TestStartTwice(t *testing.T) {
	var runs atomic.Int32
	RegisterJob("ticker", func(s gocron.Scheduler) {
		_, err := s.NewJob(
			gocron.DurationJob(100*time.Millisecond),
			gocron.NewTask(func() { runs.Add(1) }),
		)
		assert.NoError(t, err)
	})
	t.Cleanup(func() { delete(registeredJobs, "ticker") })

	Start()
	Start()
	time.Sleep(1050 * time.Millisecond)
	Stop()

	stopped := runs.Load()
	assert.LessOrEqual(t, stopped, int32(11), "the job is scheduled once")
	assert.Greater(t, stopped, int32(0))

	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, stopped, runs.Load(), "nothing runs after Stop")
}

// The scheduler can be started again after it was stopped, and stopping it
// when it is not running is fine.
func TestRestart(t *testing.T) {
	Stop()

	var runs atomic.Int32
	registerRunOnce(t, "restart", func() { runs.Add(1) })

	for want := int32(1); want <= 2; want++ {
		Start()
		assert.Eventually(t, func() bool { return runs.Load() == want }, 3*time.Second, 10*time.Millisecond)
		Stop()
	}
	Stop()
}

// A panicking job must not take the process down, nor keep the job from
// running again.
func TestJobPanic(t *testing.T) {
	var runs atomic.Int32
	RegisterJob("panics", func(s gocron.Scheduler) {
		_, err := s.NewJob(
			gocron.DurationJob(50*time.Millisecond),
			gocron.NewTask(func() {
				runs.Add(1)
				panic("job failed")
			}),
			gocron.WithName("panics"),
		)
		assert.NoError(t, err)
	})
	t.Cleanup(func() { delete(registeredJobs, "panics") })

	Start()
	t.Cleanup(Stop)
	assert.Eventually(t, func() bool { return runs.Load() >= 2 }, 3*time.Second, 10*time.Millisecond)
}

// The function of a job may register further jobs, which start with the others.
func TestRegisterJobWhileStarting(t *testing.T) {
	var runs atomic.Int32
	RegisterJob("outer", func(gocron.Scheduler) {
		registerRunOnce(t, "inner", func() { runs.Add(1) })
	})
	t.Cleanup(func() { delete(registeredJobs, "outer") })

	started := make(chan struct{})
	go func() {
		Start()
		close(started)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("Start is blocked")
	}
	t.Cleanup(Stop)
	assert.Eventually(t, func() bool { return runs.Load() == 1 }, 3*time.Second, 10*time.Millisecond)
}
