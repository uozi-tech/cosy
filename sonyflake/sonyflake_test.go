package sonyflake

import (
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/sony/sonyflake/v2"
	"github.com/stretchr/testify/assert"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
)

// withSettings runs the test with the given settings and a fresh generator.
func withSettings(t *testing.T, s settings.Sonyflake) {
	previous := *settings.SonyflakeSettings
	*settings.SonyflakeSettings = s
	sf = nil
	t.Cleanup(func() {
		*settings.SonyflakeSettings = previous
		sf = nil
	})
}

func TestSonyFlake(t *testing.T) {
	logger.Init("debug")
	withSettings(t, settings.Sonyflake{})

	Init()

	id1 := NextID()

	assert.NotEqual(t, uint64(0), id1)

	id2 := NextID()

	assert.NotEqual(t, id2, id1)

	settings.SonyflakeSettings.StartTime = time.Now()
	settings.SonyflakeSettings.MachineID = 1

	Init()

	id1 = NextID()

	assert.NotEqual(t, uint64(0), id1)
	assert.Equal(t, uint64(1), id1&0xffff, "Init applies the changed MachineID")

	id2 = NextID()

	assert.NotEqual(t, id2, id1)
}

// Init must not be a precondition: the generator is created on first use.
func TestNextIDWithoutInit(t *testing.T) {
	withSettings(t, settings.Sonyflake{MachineID: 7})

	assert.Equal(t, uint64(7), NextID()&0xffff)
}

// Init runs at every start, whether IDs are used or not, so a host without a
// private IPv4 address must not end the process there.
func TestNoPrivateAddress(t *testing.T) {
	withSettings(t, settings.Sonyflake{})
	newSonyflake = func(sonyflake.Settings) (*sonyflake.Sonyflake, error) {
		return nil, sonyflake.ErrNoPrivateAddress
	}
	t.Cleanup(func() { newSonyflake = sonyflake.New })

	Init()
	assert.Equal(t, uint64(0), NextID())

	id, err := NextIDWithError()
	assert.ErrorIs(t, err, sonyflake.ErrNoPrivateAddress)
	assert.Equal(t, uint64(0), id)

	// the next use tries again
	newSonyflake = sonyflake.New
	settings.SonyflakeSettings.MachineID = 1
	id, err = NextIDWithError()
	assert.NoError(t, err)
	assert.NotEqual(t, uint64(0), id)
}

// A mistake in the settings still ends the process at the start.
func TestInvalidMachineID(t *testing.T) {
	withSettings(t, settings.Sonyflake{MachineID: 1 << 16})
	if os.Getenv("SONYFLAKE_TEST_INVALID") != "" {
		Init()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "SONYFLAKE_TEST_INVALID=1")
	output, err := cmd.CombinedOutput()
	assert.Error(t, err)
	assert.Contains(t, string(output), sonyflake.ErrInvalidMachineID.Error())
}

func TestNextIDConcurrentFirstUse(t *testing.T) {
	withSettings(t, settings.Sonyflake{MachineID: 1})

	var (
		wg   sync.WaitGroup
		seen sync.Map
	)
	for range 50 {
		wg.Go(func() {
			_, duplicate := seen.LoadOrStore(NextID(), true)
			assert.False(t, duplicate)
		})
	}
	wg.Wait()
}
