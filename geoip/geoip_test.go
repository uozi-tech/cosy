package geoip

import (
	"os"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/uozi-tech/cosy/logger"
)

// allocatedAtStart is what the process had allocated once all packages were
// initialized.
var allocatedAtStart uint64

func TestMain(m *testing.M) {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	allocatedAtStart = stats.TotalAlloc
	os.Exit(m.Run())
}

// Decompressing the database takes about 75 MB and 300 ms, which a program
// that imports the package without using it must not pay for.
func TestImportDoesNotLoad(t *testing.T) {
	assert.Less(t, allocatedAtStart, uint64(16<<20))
}

func TestParseIP(t *testing.T) {
	logger.Init("debug")

	// the first calls may come at the same time
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { assert.Equal(t, "US", ParseIP("8.8.8.8")) })
	}
	wg.Wait()
	assert.NoError(t, Load())

	assert.Equal(t, "", ParseIP("192.168.1.1"))
	assert.Equal(t, "Unknown", ParseIP("not an IP"))
}
