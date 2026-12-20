package kernel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/quic-go/quic-go/http3"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
)

// Protocol constants
const (
	ProtocolH1 = "h1"
	ProtocolH2 = "h2"
	ProtocolH3 = "h3"
)

// Server interface defines the common operations for all protocol servers
type Server interface {
	// Start serves until Shutdown. An error means that the server cannot serve,
	// or no longer does.
	Start(ctx context.Context, listener net.Listener, handler http.Handler) error
	Shutdown(ctx context.Context) error
	Protocol() string
}

// ProtocolManager manages multiple protocol servers
type ProtocolManager struct {
	servers []Server
	handler http.Handler
	mu      sync.Mutex
	stop    context.CancelFunc // ends the context that the servers got from start
}

// NewProtocolManager creates a new protocol manager
func NewProtocolManager(handler http.Handler) *ProtocolManager {
	return &ProtocolManager{
		handler: handler,
		servers: make([]Server, 0),
	}
}

// AddServer adds a server to the manager
func (pm *ProtocolManager) AddServer(server Server) {
	pm.servers = append(pm.servers, server)
}

// StartAll starts all registered servers. If one of them fails to start, it
// shuts down the others and returns the error.
func (pm *ProtocolManager) StartAll(ctx context.Context, listener net.Listener) error {
	_, err := pm.start(ctx, listener)
	return err
}

// start starts the servers one after the other and gives each a moment to fail,
// e.g. because its port is taken. Errors that come later go to the channel it
// returns, which is never closed.
func (pm *ProtocolManager) start(parent context.Context, listener net.Listener) (_ <-chan error, err error) {
	ctx, stop := context.WithCancel(parent)
	pm.mu.Lock()
	pm.stop = stop
	pm.mu.Unlock()
	defer func() {
		if err != nil {
			// parent may be what ended the start, the requests still get their time
			shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(parent), settings.ServerSettings.ShutdownTimeout())
			defer cancel()
			_ = pm.ShutdownAll(shutdownCtx)
		}
	}()

	handler := pm.handler
	for _, server := range pm.servers {
		if h3, ok := server.(*HTTP3Server); ok {
			handler = h3.announce(handler)
		}
	}

	failed := make(chan error, len(pm.servers))
	for _, server := range pm.servers {
		go func() {
			// Errors due to context cancellation are expected during shutdown
			if err := server.Start(ctx, listener, handler); err != nil && ctx.Err() == nil {
				logger.Errorf("%s server failed: %v", server.Protocol(), err)
				failed <- err
			}
		}()

		select {
		case err := <-failed:
			return nil, err
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return failed, nil
}

// ShutdownAll gracefully shuts down all servers, at the same time, so that each
// of them has until the deadline of ctx.
func (pm *ProtocolManager) ShutdownAll(ctx context.Context) error {
	// Shutdown does nothing for a server that has not come to listening yet.
	// This keeps it from doing so afterwards.
	pm.mu.Lock()
	if pm.stop != nil {
		pm.stop()
	}
	pm.mu.Unlock()

	errs := make([]error, len(pm.servers))
	var wg sync.WaitGroup
	for i, server := range pm.servers {
		wg.Go(func() {
			if errs[i] = server.Shutdown(ctx); errs[i] != nil {
				logger.Errorf("Error shutting down %s server: %v", server.Protocol(), errs[i])
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// newHTTPServer creates the server for HTTP/1.1 and HTTP/2
func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: settings.ServerSettings.ReadHeaderTimeout(),
		ReadTimeout:       settings.ServerSettings.ReadTimeout(),
		WriteTimeout:      settings.ServerSettings.WriteTimeout(),
		IdleTimeout:       settings.ServerSettings.IdleTimeout(),
	}
}

// HTTPServer implements HTTP/1.1 server
type HTTPServer struct {
	mu     sync.RWMutex
	server *http.Server
}

// NewHTTPServer creates a new HTTP/1.1 server
func NewHTTPServer() *HTTPServer {
	return &HTTPServer{}
}

// Start starts the HTTP/1.1 server
func (h *HTTPServer) Start(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := newHTTPServer(handler)
	h.mu.Lock()
	h.server = server
	h.mu.Unlock()

	// Check if context is already cancelled before starting
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
		// Check if the error is due to context cancellation
		select {
		case <-ctx.Done():
			// Context was cancelled, this is expected during shutdown
			return nil
		default:
			protocolErr := fmt.Errorf("failed to start HTTP/1.1 server: %w", err)
			return protocolErr
		}
	}

	return nil
}

// Shutdown gracefully shuts down the HTTP/1.1 server
func (h *HTTPServer) Shutdown(ctx context.Context) error {
	h.mu.RLock()
	server := h.server
	h.mu.RUnlock()
	if server != nil {
		if err := server.Shutdown(ctx); err != nil {
			// What is still running would otherwise go on until its client leaves
			_ = server.Close()
			return fmt.Errorf("failed to shutdown HTTP/1.1 server: %w", err)
		}
	}
	return nil
}

// Protocol returns the protocol name
func (h *HTTPServer) Protocol() string {
	return ProtocolH1
}

// HTTPSServer implements HTTP/1.1 and HTTP/2 server with TLS
type HTTPSServer struct {
	mu        sync.RWMutex
	server    *http.Server
	tlsConfig *tls.Config
	enableH2  bool // Track if HTTP/2 is enabled
}

// withNextProtos returns a copy of tlsConfig, which the servers share, that
// offers protocols as well.
func withNextProtos(tlsConfig *tls.Config, protocols ...string) *tls.Config {
	tlsConfig = tlsConfig.Clone()
	tlsConfig.NextProtos = slices.Concat(tlsConfig.NextProtos, protocols)
	return tlsConfig
}

// NewHTTPSServer creates a new HTTPS server with optional HTTP/2 support
func NewHTTPSServer(tlsConfig *tls.Config) *HTTPSServer {
	enableH2 := settings.ServerSettings.EnableH2

	// Add protocols to ALPN based on configuration
	protocols := []string{"http/1.1"}
	if enableH2 {
		protocols = []string{"h2", "http/1.1"}
	}

	return &HTTPSServer{
		tlsConfig: withNextProtos(tlsConfig, protocols...),
		enableH2:  enableH2,
	}
}

// Start starts the HTTPS server with HTTP/2 support
func (h *HTTPSServer) Start(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := newHTTPServer(handler)
	server.TLSConfig = h.tlsConfig
	// Leaving h2 out of NextProtos does not turn HTTP/2 off, net/http adds it.
	server.Protocols = new(http.Protocols)
	server.Protocols.SetHTTP1(true)
	server.Protocols.SetHTTP2(h.enableH2)
	h.mu.Lock()
	h.server = server
	h.mu.Unlock()

	// Check if context is already cancelled before starting
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	if err := server.ServeTLS(listener, "", ""); err != nil && err != http.ErrServerClosed {
		// Check if the error is due to context cancellation
		select {
		case <-ctx.Done():
			// Context was cancelled, this is expected during shutdown
			return nil
		default:
			protocolErr := fmt.Errorf("failed to start HTTP/2 server: %w", err)
			return protocolErr
		}
	}

	return nil
}

// Shutdown gracefully shuts down the HTTPS server
func (h *HTTPSServer) Shutdown(ctx context.Context) error {
	h.mu.RLock()
	server := h.server
	h.mu.RUnlock()
	if server != nil {
		if err := server.Shutdown(ctx); err != nil {
			_ = server.Close()
			return fmt.Errorf("failed to shutdown HTTPS server: %w", err)
		}
	}
	return nil
}

// Protocol returns the protocol name based on configuration
func (h *HTTPSServer) Protocol() string {
	if h.enableH2 {
		return ProtocolH2
	}
	return ProtocolH1
}

// HTTP3Server implements HTTP/3 server
type HTTP3Server struct {
	mu        sync.RWMutex
	server    *http3.Server
	conn      net.PacketConn
	tlsConfig *tls.Config
}

// NewHTTP3Server creates a new HTTP/3 server
func NewHTTP3Server(tlsConfig *tls.Config) *HTTP3Server {
	return &HTTP3Server{
		tlsConfig: withNextProtos(tlsConfig, "h3"),
	}
}

// Start starts the HTTP/3 server
func (h *HTTP3Server) Start(ctx context.Context, listener net.Listener, handler http.Handler) error {
	// HTTP/3 uses UDP with port reuse on the same port as TCP
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return fmt.Errorf("failed to start HTTP/3 server: it uses the port of a TCP listener, but this one is %s", listener.Addr().Network())
	}

	conn, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(tcpAddr.AddrPort()))
	if err != nil {
		return fmt.Errorf("failed to start HTTP/3 server: %w", err)
	}

	server := &http3.Server{
		Handler:           handler,
		TLSConfig:         h.tlsConfig,
		ReadHeaderTimeout: settings.ServerSettings.ReadHeaderTimeout(),
		IdleTimeout:       settings.ServerSettings.IdleTimeout(),
	}
	h.mu.Lock()
	h.server, h.conn = server, conn
	h.mu.Unlock()

	// Check if context is already cancelled before starting
	select {
	case <-ctx.Done():
		_ = conn.Close()
		return ctx.Err()
	default:
	}

	if err := server.Serve(conn); err != nil && err != http.ErrServerClosed {
		_ = conn.Close()
		return fmt.Errorf("failed to start HTTP/3 server: %w", err)
	}

	return nil
}

// announce wraps handler so that its responses tell clients about the HTTP/3
// server, which they have no other way to find.
func (h *HTTP3Server) announce(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.RLock()
		server := h.server
		h.mu.RUnlock()
		if server != nil {
			// It fails while the server is not listening, nothing to announce then
			_ = server.SetQUICHeaders(w.Header())
		}
		handler.ServeHTTP(w, r)
	})
}

// Shutdown gracefully shuts down the HTTP/3 server
func (h *HTTP3Server) Shutdown(ctx context.Context) error {
	h.mu.RLock()
	server, conn := h.server, h.conn
	h.mu.RUnlock()
	if server == nil {
		return nil
	}

	done := make(chan error, 1)
	go func() {
		// When ctx expires this closes the connections, but goes on waiting
		// for the handlers.
		err := server.Shutdown(ctx)
		_ = conn.Close()
		done <- err
	}()

	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("failed to shutdown HTTP/3 server: %w", err)
	}
	return nil
}

// Protocol returns the protocol name
func (h *HTTP3Server) Protocol() string {
	return ProtocolH3
}

// CreateServers creates servers based on configuration with fixed priority: h3->h2->h1
func CreateServers(tlsConfig *tls.Config) []Server {
	var servers []Server

	if settings.ServerSettings.EnableHTTPS {
		// Fixed priority: h3 -> h2 -> h1
		if settings.ServerSettings.EnableH3 {
			servers = append(servers, NewHTTP3Server(tlsConfig))
		}
		// Always create HTTPS server (supports both HTTP/2 and HTTP/1.1 via ALPN)
		servers = append(servers, NewHTTPSServer(tlsConfig))
		// Note: In HTTPS mode, we don't add HTTP/1.1 server on the same port
		// as it would conflict with TLS connections
	} else {
		// HTTP/1.1 server only
		servers = append(servers, NewHTTPServer())
	}

	return servers
}

// GetEnabledProtocols returns a list of all supported protocols (including via ALPN) with fixed priority: h3->h2->h1
func GetEnabledProtocols() []string {
	var protocols []string

	if settings.ServerSettings.EnableHTTPS {
		// Fixed priority: h3 -> h2 -> h1
		if settings.ServerSettings.EnableH3 {
			protocols = append(protocols, ProtocolH3)
		}
		if settings.ServerSettings.EnableH2 {
			protocols = append(protocols, ProtocolH2)
		}
		// HTTP/1.1 is always supported in HTTPS mode via ALPN
		protocols = append(protocols, ProtocolH1)
	} else {
		protocols = append(protocols, ProtocolH1)
	}

	return protocols
}
