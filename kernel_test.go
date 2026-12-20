package cosy

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/logger"
)

// syncReporter is a log destination that says when logger.Sync reaches it.
type syncReporter struct{}

func (syncReporter) Send(time.Time, [][2]string) {}

func (syncReporter) Close(context.Context) error {
	fmt.Println("logs synced")
	return nil
}

// TestBootChild is not a test of its own: the tests below run it in a process
// that they can send signals to and whose exit status they can check.
func TestBootChild(t *testing.T) {
	confPath := os.Getenv("COSY_TEST_BOOT")
	if confPath == "" {
		t.Skip("run by the other Boot tests")
	}

	logger.RegisterDestination(logger.KindRuntime, syncReporter{})
	if path := os.Getenv("COSY_TEST_SOCKET"); path != "" {
		l, err := net.Listen("unix", path)
		require.NoError(t, err)
		SetListener(l)
	}
	RegisterInitFunc(func() {
		GetEngine().GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
		GetEngine().GET("/close", func(*gin.Context) { _ = listener.Close() })
		GetEngine().GET("/hang", func(*gin.Context) {
			fmt.Println("handler entered")
			select {}
		})
	})
	Boot(confPath)
	fmt.Println("Boot returned")
}

type bootedServer struct {
	*exec.Cmd
	lines chan string
}

// startBoot runs Boot with the given [server] settings in a child process.
func startBoot(t *testing.T, serverSettings string, env ...string) *bootedServer {
	t.Helper()
	confPath := filepath.Join(t.TempDir(), "app.ini")
	require.NoError(t, os.WriteFile(confPath, []byte("[server]\nHost = 127.0.0.1\n"+serverSettings+"\n[sonyflake]\nMachineID = 1\n"), 0o600))

	cmd := exec.Command(os.Args[0], "-test.run=^TestBootChild$", "-test.v")
	cmd.Env = append(append(os.Environ(), "COSY_TEST_BOOT="+confPath), env...)
	output, err := cmd.StdoutPipe()
	require.NoError(t, err)
	cmd.Stderr = cmd.Stdout
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	s := &bootedServer{Cmd: cmd, lines: make(chan string, 1000)}
	go func() {
		defer close(s.lines)
		for scanner := bufio.NewScanner(output); scanner.Scan(); {
			s.lines <- scanner.Text()
		}
	}()
	return s
}

// waitFor reads the output up to the line that contains text.
func (s *bootedServer) waitFor(t *testing.T, text string) string {
	t.Helper()
	timeout := time.After(20 * time.Second)
	var output strings.Builder
	for {
		select {
		case line, ok := <-s.lines:
			require.True(t, ok, "%q is missing in the output:\n%s", text, &output)
			output.WriteString(line + "\n")
			if strings.Contains(line, text) {
				return line
			}
		case <-timeout:
			require.Fail(t, "timeout", "waiting for %q, got:\n%s", text, &output)
		}
	}
}

func (s *bootedServer) exit(t *testing.T) *os.ProcessState {
	t.Helper()
	killer := time.AfterFunc(20*time.Second, func() { _ = s.Process.Kill() })
	defer killer.Stop()
	for range s.lines {
	}
	_ = s.Wait()
	return s.ProcessState
}

// get waits for the server to start and requests path without waiting for the
// response.
func (s *bootedServer) get(t *testing.T, path string) {
	t.Helper()
	started := s.waitFor(t, "Server started successfully on ")
	_, rest, _ := strings.Cut(started, "successfully on ")
	address, _, _ := strings.Cut(rest, ",")
	go func() {
		if response, err := http.Get("http://" + address + path); err == nil {
			_ = response.Body.Close()
		}
	}()
}

func TestBootSyncsLogsWhenTheDrainTimesOut(t *testing.T) {
	s := startBoot(t, "Port = 0\nShutdownTimeoutSeconds = 1")
	s.get(t, "/hang")
	s.waitFor(t, "handler entered")
	require.NoError(t, s.Process.Signal(syscall.SIGTERM))

	s.waitFor(t, "orced to shutdown")
	s.waitFor(t, "logs synced")
	assert.Equal(t, 1, s.exit(t).ExitCode())
}

func TestBootSecondSignalForcesTheExit(t *testing.T) {
	s := startBoot(t, "Port = 0\nShutdownTimeoutSeconds = 60")
	s.get(t, "/hang")
	s.waitFor(t, "handler entered")
	require.NoError(t, s.Process.Signal(os.Interrupt))
	s.waitFor(t, "shutting down gracefully")

	require.NoError(t, s.Process.Signal(os.Interrupt))
	assert.Equal(t, os.Interrupt, s.exit(t).Sys().(syscall.WaitStatus).Signal())
}

func TestBootServesAUnixSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	s := startBoot(t, "", "COSY_TEST_SOCKET="+path)
	s.waitFor(t, "Server started successfully")

	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", path)
	}}}
	response, err := client.Get("http://unix/")
	require.NoError(t, err)
	_ = response.Body.Close()
	assert.Equal(t, http.StatusNoContent, response.StatusCode)
	client.CloseIdleConnections()

	require.NoError(t, s.Process.Signal(syscall.SIGTERM))
	s.waitFor(t, "logs synced")
	s.waitFor(t, "Boot returned")
	assert.Equal(t, 0, s.exit(t).ExitCode())
}

func TestBootExitsWhenItCannotListen(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer taken.Close()

	s := startBoot(t, fmt.Sprintf("Port = %d", taken.Addr().(*net.TCPAddr).Port))
	s.waitFor(t, "listen: ")
	s.waitFor(t, "logs synced")
	assert.Equal(t, 1, s.exit(t).ExitCode())
}

func TestBootExitsWhenTheServerStopsByItself(t *testing.T) {
	s := startBoot(t, "Port = 0")
	s.get(t, "/close")
	s.waitFor(t, "server failed")
	s.waitFor(t, "logs synced")
	assert.Equal(t, 1, s.exit(t).ExitCode())
}

func TestBootSyncsLogsWhenTheRouterCannotStart(t *testing.T) {
	s := startBoot(t, "Port = 0\nTrustedProxies = nginx")
	s.waitFor(t, "TrustedProxies")
	s.waitFor(t, "logs synced")
	assert.Equal(t, 1, s.exit(t).ExitCode())
}
