package kernel

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"testing"
	"time"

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
