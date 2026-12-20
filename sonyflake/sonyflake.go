package sonyflake

import (
	"errors"
	"sync"
	"time"

	"github.com/sony/sonyflake/v2"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
)

var (
	mu sync.Mutex
	sf *sonyflake.Sonyflake // nil until Init or the first ID succeeds

	newSonyflake = sonyflake.New // replaced in tests
)

// Init initializes sonyflake with the current settings. Calling it is optional,
// the first ID does the same.
//
// Invalid settings end the process. A host without a private IPv4 address to
// derive the machine ID from does not, since most builds never ask for an ID:
// NextID fails there until MachineID is configured.
func Init() {
	mu.Lock()
	defer mu.Unlock()

	var err error
	sf, err = create()
	switch {
	case err == nil:
	case errors.Is(err, sonyflake.ErrInvalidMachineID), errors.Is(err, sonyflake.ErrStartTimeAhead):
		logger.Fatal(err)
	default:
		logger.Warnf("sonyflake is not available, set MachineID in [sonyflake] to use it: %v", err)
	}
}

func create() (*sonyflake.Sonyflake, error) {
	var st sonyflake.Settings

	if !settings.SonyflakeSettings.StartTime.IsZero() {
		st.StartTime = settings.SonyflakeSettings.StartTime
	} else {
		st.StartTime = time.Date(2023, 3, 23, 00, 00, 00, 00, time.UTC)
	}

	if settings.SonyflakeSettings.MachineID > 0 {
		st.MachineID = func() (int, error) {
			return settings.SonyflakeSettings.MachineID, nil
		}
	}

	return newSonyflake(st)
}

// generator returns the generator, creating it if there is none yet.
func generator() (*sonyflake.Sonyflake, error) {
	mu.Lock()
	defer mu.Unlock()

	if sf == nil {
		var err error
		if sf, err = create(); err != nil {
			return nil, err
		}
	}
	return sf, nil
}

// NextID generates a new sonyflake ID. It logs an error and returns 0 if there
// is none to be had; use NextIDWithError to handle that case.
func NextID() uint64 {
	id, err := NextIDWithError()
	if err != nil {
		logger.Errorf("sonyflake: %v", err)
	}
	return id
}

// NextIDWithError generates a new sonyflake ID, or returns 0 and the reason why
// it cannot.
func NextIDWithError() (uint64, error) {
	g, err := generator()
	if err != nil {
		return 0, err
	}
	id, err := g.NextID()
	if err != nil {
		return 0, err
	}
	return uint64(id), nil
}
