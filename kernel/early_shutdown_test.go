package kernel

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A signal right after the start finds requests that are already running. They
// get the same time to finish as later ones.
func TestASignalDuringTheStartDrainsRequests(t *testing.T) {
	setupTest()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	ctx, signal := context.WithCancel(t.Context())
	defer signal()
	manager := NewProtocolManager(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		signal()
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "finished")
	}))
	manager.AddServer(NewHTTPServer())

	answer := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			answer <- err.Error()
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		answer <- string(body)
	}()

	assert.ErrorIs(t, manager.StartAll(ctx, listener), context.Canceled)
	assert.Equal(t, "finished", <-answer)
}
