package kernel

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
)

// useServerSettings lets a test change ServerSettings.
func useServerSettings(t *testing.T, change func(*settings.Server)) {
	t.Helper()
	logger.Init("test")
	previous := *settings.ServerSettings
	t.Cleanup(func() { *settings.ServerSettings = previous })
	change(settings.ServerSettings)
}

func useHTTPS(t *testing.T, h2, h3 bool) {
	t.Helper()
	useServerSettings(t, func(s *settings.Server) { s.EnableHTTPS, s.EnableH2, s.EnableH3 = true, h2, h3 })
}

func selfSignedTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	require.NoError(t, err)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{certificate}, PrivateKey: key}}}
}

func startFactory(t *testing.T, network, address string, handler http.Handler, tlsConfig *tls.Config) (*ServerFactory, net.Listener, error) {
	t.Helper()
	listener, err := net.Listen(network, address)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	factory := NewServerFactory(handler, tlsConfig)
	require.NoError(t, factory.Initialize())
	return factory, listener, factory.Start(context.Background(), listener)
}

func shutdown(t *testing.T, factory *ServerFactory, budget time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	return factory.Shutdown(ctx)
}

func newH3Client(t *testing.T) *http.Client {
	t.Helper()
	transport := &http3.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	t.Cleanup(func() { _ = transport.Close() })
	return &http.Client{Transport: transport, Timeout: 10 * time.Second}
}

func TestSlowHeadersAreCutOff(t *testing.T) {
	useServerSettings(t, func(s *settings.Server) { s.EnableHTTPS, s.ReadHeaderTimeoutSeconds = false, 1 })
	factory, listener, err := startFactory(t, "tcp", "127.0.0.1:0", mockHandler(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = shutdown(t, factory, time.Second) })

	conn, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	_, err = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\nX-Slow: ")
	require.NoError(t, err)

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, err = io.Copy(io.Discard, conn)
	assert.NoError(t, err, "the server should have closed the connection")
}

func TestIdleConnectionsAreClosed(t *testing.T) {
	useServerSettings(t, func(s *settings.Server) { s.EnableHTTPS, s.IdleTimeoutSeconds = false, 1 })
	factory, listener, err := startFactory(t, "tcp", "127.0.0.1:0", mockHandler(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = shutdown(t, factory, time.Second) })

	conn, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	_, err = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	require.NoError(t, err)

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	require.NoError(t, err)
	_, err = io.Copy(io.Discard, response.Body)
	require.NoError(t, err)
	_, err = reader.ReadByte()
	assert.ErrorIs(t, err, io.EOF)
}

// A response may take longer than every default timeout.
func TestLongResponsesAreNotCutOff(t *testing.T) {
	useServerSettings(t, func(s *settings.Server) {
		s.EnableHTTPS, s.ReadHeaderTimeoutSeconds, s.IdleTimeoutSeconds = false, 1, 1
	})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for range 5 {
			time.Sleep(500 * time.Millisecond)
			_, _ = io.WriteString(w, "data\n")
			w.(http.Flusher).Flush()
		}
	})
	factory, listener, err := startFactory(t, "tcp", "127.0.0.1:0", handler, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = shutdown(t, factory, time.Second) })

	response, err := http.Get("http://" + listener.Addr().String())
	require.NoError(t, err)
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	assert.Len(t, body, 25)
}

func TestEnableH2DecidesOverHTTP2(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			useHTTPS(t, enabled, false)
			factory, listener, err := startFactory(t, "tcp", "127.0.0.1:0", mockHandler(), selfSignedTLSConfig(t))
			require.NoError(t, err)
			t.Cleanup(func() { _ = shutdown(t, factory, time.Second) })

			conn, err := tls.Dial("tcp", listener.Addr().String(), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h2"}})
			if enabled {
				require.NoError(t, err)
				assert.Equal(t, "h2", conn.ConnectionState().NegotiatedProtocol)
				_ = conn.Close()
			} else {
				assert.Error(t, err, "a client that only speaks HTTP/2 must be turned away")
			}

			conn, err = tls.Dial("tcp", listener.Addr().String(), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
			require.NoError(t, err)
			assert.Equal(t, "http/1.1", conn.ConnectionState().NegotiatedProtocol)
			_ = conn.Close()
		})
	}
}

func TestConstructorsLeaveTheTLSConfigAlone(t *testing.T) {
	useHTTPS(t, true, true)
	tlsConfig := selfSignedTLSConfig(t)
	NewHTTP3Server(tlsConfig)
	NewHTTPSServer(tlsConfig)
	assert.Empty(t, tlsConfig.NextProtos)
}

func TestStartReportsATakenHTTP3Port(t *testing.T) {
	useHTTPS(t, true, true)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	taken, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: listener.Addr().(*net.TCPAddr).Port})
	require.NoError(t, err)
	defer taken.Close()

	factory := NewServerFactory(mockHandler(), selfSignedTLSConfig(t))
	require.NoError(t, factory.Initialize())
	err = factory.Start(context.Background(), listener)
	assert.ErrorContains(t, err, "HTTP/3")
	assert.False(t, factory.IsRunning())
}

func TestHTTP3(t *testing.T) {
	useHTTPS(t, true, true)
	entered := make(chan struct{})
	mux := http.NewServeMux()
	mux.Handle("/", mockHandler())
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		time.Sleep(500 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	})
	factory, listener, err := startFactory(t, "tcp", "127.0.0.1:0", mux, selfSignedTLSConfig(t))
	require.NoError(t, err)
	url := "https://" + listener.Addr().String()

	t.Run("is announced to the other protocols", func(t *testing.T) {
		client := &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true,
		}}
		defer client.CloseIdleConnections()
		response, err := client.Get(url)
		require.NoError(t, err)
		defer response.Body.Close()
		assert.Equal(t, 2, response.ProtoMajor)
		assert.Contains(t, response.Header.Get("Alt-Svc"), fmt.Sprintf(`h3=":%d"`, listener.Addr().(*net.TCPAddr).Port))
	})

	t.Run("drains on shutdown", func(t *testing.T) {
		client := newH3Client(t)
		type result struct {
			body string
			err  error
		}
		results := make(chan result, 1)
		go func() {
			response, err := client.Get(url + "/slow")
			if err != nil {
				results <- result{err: err}
				return
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			results <- result{string(body), err}
		}()
		<-entered
		assert.NoError(t, shutdown(t, factory, 5*time.Second))
		assert.Equal(t, result{body: "done"}, <-results)

		// The port is free again once Shutdown has returned.
		conn, err := net.ListenPacket("udp", listener.Addr().String())
		require.NoError(t, err)
		_ = conn.Close()
	})
}

func TestHTTP3ShutdownKeepsToTheBudget(t *testing.T) {
	useHTTPS(t, true, true)
	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	})
	factory, listener, err := startFactory(t, "tcp", "127.0.0.1:0", handler, selfSignedTLSConfig(t))
	require.NoError(t, err)

	client := newH3Client(t)
	go func() {
		if response, err := client.Get("https://" + listener.Addr().String()); err == nil {
			_ = response.Body.Close()
		}
	}()
	<-entered

	start := time.Now()
	assert.ErrorIs(t, shutdown(t, factory, 500*time.Millisecond), context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 3*time.Second)
}

func TestUnixSocket(t *testing.T) {
	t.Run("serves HTTP", func(t *testing.T) {
		useServerSettings(t, func(s *settings.Server) { s.EnableHTTPS = false })
		path := filepath.Join(t.TempDir(), "s")
		factory, _, err := startFactory(t, "unix", path, mockHandler(), nil)
		require.NoError(t, err)

		client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", path)
		}}}
		response, err := client.Get("http://unix/")
		require.NoError(t, err)
		_ = response.Body.Close()
		assert.Equal(t, http.StatusOK, response.StatusCode)
		client.CloseIdleConnections()
		assert.NoError(t, shutdown(t, factory, time.Second))
	})

	t.Run("cannot serve HTTP/3", func(t *testing.T) {
		useHTTPS(t, true, true)
		_, _, err := startFactory(t, "unix", filepath.Join(t.TempDir(), "s"), mockHandler(), selfSignedTLSConfig(t))
		assert.ErrorContains(t, err, "TCP")
	})
}

// lateServer is a server whose goroutine gets to run late. It serves unless its
// context has ended by then, like the real ones.
type lateServer struct {
	started chan struct{}
	served  atomic.Bool
}

func (s *lateServer) Start(ctx context.Context, _ net.Listener, _ http.Handler) error {
	defer close(s.started)
	time.Sleep(400 * time.Millisecond)
	s.served.Store(ctx.Err() == nil)
	return ctx.Err()
}
func (s *lateServer) Shutdown(context.Context) error { return nil }
func (s *lateServer) Protocol() string               { return "late" }

type brokenServer struct{ lateServer }

func (*brokenServer) Start(context.Context, net.Listener, http.Handler) error {
	return errors.New("broken")
}

func TestShutdownReachesAServerThatIsNotListeningYet(t *testing.T) {
	logger.Init("test")
	for name, stop := range map[string]func(*testing.T, *ProtocolManager){
		"after the start": func(t *testing.T, manager *ProtocolManager) {
			require.NoError(t, manager.StartAll(context.Background(), nil))
			require.NoError(t, manager.ShutdownAll(context.Background()))
		},
		"after a failed start": func(t *testing.T, manager *ProtocolManager) {
			manager.AddServer(&brokenServer{})
			require.ErrorContains(t, manager.StartAll(context.Background(), nil), "broken")
		},
	} {
		t.Run(name, func(t *testing.T) {
			late := &lateServer{started: make(chan struct{})}
			manager := NewProtocolManager(mockHandler())
			manager.AddServer(late)
			stop(t, manager)
			<-late.started
			assert.False(t, late.served.Load(), "it would go on serving with nobody to stop it")
		})
	}
}

func TestShutdownClosesWhatDoesNotFinish(t *testing.T) {
	for _, https := range []bool{false, true} {
		t.Run(fmt.Sprintf("https=%t", https), func(t *testing.T) {
			useServerSettings(t, func(s *settings.Server) { s.EnableHTTPS, s.EnableH2, s.EnableH3 = https, true, false })
			entered, left := make(chan struct{}), make(chan struct{})
			handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				close(entered)
				<-r.Context().Done()
				close(left)
			})
			factory, listener, err := startFactory(t, "tcp", "127.0.0.1:0", handler, selfSignedTLSConfig(t))
			require.NoError(t, err)

			scheme := "http"
			if https {
				scheme = "https"
			}
			client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
			go func() {
				if response, err := client.Get(scheme + "://" + listener.Addr().String()); err == nil {
					_ = response.Body.Close()
				}
			}()
			<-entered
			assert.ErrorIs(t, shutdown(t, factory, 100*time.Millisecond), context.DeadlineExceeded)

			select {
			case <-left:
			case <-time.After(5 * time.Second):
				t.Error("the handler still waits for its client")
			}
		})
	}
}

func TestServerInfoDoesNotBlockAShutdown(t *testing.T) {
	useServerSettings(t, func(s *settings.Server) { s.EnableHTTPS = false })
	factory := NewServerFactory(mockHandler(), nil)
	require.NoError(t, factory.Initialize())
	factory.running = true

	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for range 20000 {
					factory.GetServerInfo()
				}
			})
		}
		wg.Go(func() {
			for range 20000 {
				factory.mu.Lock() // stands for Start and Shutdown
				factory.mu.Unlock()
			}
		})
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("deadlock")
	}
}
