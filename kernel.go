package cosy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"github.com/gin-gonic/gin"
	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/uozi-tech/cosy/cron"
	"github.com/uozi-tech/cosy/kernel"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/redis"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/sonyflake"
)

var (
	// TCPAddr is the address the server listens on. It is nil when SetListener
	// was given something other than a TCP listener, e.g. a unix socket.
	TCPAddr      *net.TCPAddr
	listener     net.Listener
	tlsCertCache atomic.Value // Stores tls.Certificate
)

// loadAndCacheCertificate loads TLS certificate from disk and stores it in cache
func loadAndCacheCertificate(certFile, keyFile string) error {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}
	tlsCertCache.Store(&cert)
	logger.Info("SSL certificate loaded and cached successfully")
	return nil
}

// ReloadTLSCertificate reloads the TLS certificate from disk
func ReloadTLSCertificate() error {
	return loadAndCacheCertificate(settings.ServerSettings.SSLCert, settings.ServerSettings.SSLKey)
}

// SetListener Set the listener
func SetListener(l net.Listener) {
	listener = l
}

// Boot the server. It returns after a graceful shutdown. When the server cannot
// start, fails later or does not shut down in time, it exits with status 1.
func Boot(confPath string) {
	if err := boot(confPath); err != nil {
		os.Exit(1)
	}
}

// boot returns errors instead of exiting on them, because that would skip the
// deferred functions and with them the logs that have not been sent yet.
func boot(confPath string) (err error) {
	// Create a context that listens for the interrupt signal from the OS.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Initialize settings package
	settings.Init(confPath)

	// Set gin mode
	gin.SetMode(settings.ServerSettings.RunMode)

	// Initialize logger package
	logger.Init(settings.ServerSettings.RunMode)
	defer logger.Sync()
	defer func() {
		if err != nil {
			logger.Error(err)
		}
	}()

	// Initialize audit SLS producer when SLS is configured.
	if settings.SLSSettings.Enable() {
		if err := logger.InitAuditSLSProducer(ctx); err != nil {
			logger.Warnf("Failed to initialize audit SLS producer: %v", err)
		} else {
			logger.Info("Audit SLS producer initialized")
		}
	}

	// If redis settings addr is not empty, init redis
	if settings.RedisSettings.Addr != "" {
		redis.Init()
	}

	// Initialize sonyflake
	sonyflake.Init()

	// Start cron
	cron.Start()
	defer cron.Stop()

	// Gin router initialization
	if err := router.Init(); err != nil {
		return err
	}

	// Kernel boot
	kernel.Boot(ctx)

	addr := fmt.Sprintf("%s:%d", settings.ServerSettings.Host, settings.ServerSettings.Port)

	// If the listener is nil, create a new listener, otherwise use the preset listener.
	if listener == nil {
		listener, err = net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("listen: %w", err)
		}
	}

	// Preload certificate to cache if HTTPS is enabled
	var tlsConfig *tls.Config
	if settings.ServerSettings.EnableHTTPS {
		if err := loadAndCacheCertificate(settings.ServerSettings.SSLCert, settings.ServerSettings.SSLKey); err != nil {
			return fmt.Errorf("failed to load initial SSL certificate: %w", err)
		}

		// Create TLS config with GetCertificate function for certificate hot-reloading
		tlsConfig = &tls.Config{
			GetCertificate: func(info *tls.ClientHelloInfo) (*tls.Certificate, error) {
				certVal, ok := tlsCertCache.Load().(*tls.Certificate)
				if !ok {
					logger.Error("No valid certificate found in cache")
					return nil, errors.New("no valid certificate available")
				}
				return certVal, nil
			},
		}
	}

	// Create and initialize server factory with protocol support
	serverFactory := kernel.NewServerFactory(router.GetEngine(), tlsConfig)
	if err := serverFactory.Initialize(); err != nil {
		return fmt.Errorf("failed to initialize server factory: %w", err)
	}

	TCPAddr, _ = listener.Addr().(*net.TCPAddr)

	if err := serverFactory.Start(ctx, listener); err != nil {
		if ctx.Err() != nil {
			// If we receive shutdown signal before server starts, just exit
			logger.Info("Received shutdown signal before server started")
			return nil
		}
		return err
	}

	// Listen for the interrupt signal, or for a server that stops without one.
	var serverErr error
	select {
	case <-ctx.Done():
	case serverErr = <-serverFactory.Failed():
	}

	// Restore default behavior on the interrupt signal and notify user of shutdown.
	stop()
	logger.Info("shutting down gracefully, press Ctrl+C again to force")

	// ctx is already cancelled by the signal, so the drain budget hangs off a
	// fresh context rather than off ctx.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), settings.ServerSettings.ShutdownTimeout())
	defer cancel()
	if err := serverFactory.Shutdown(shutdownCtx); err != nil {
		return errors.Join(serverErr, fmt.Errorf("server forced to shutdown: %w", err))
	}
	if serverErr != nil {
		return serverErr
	}

	logger.Info("Server exited")
	return nil
}

// RegisterInitFunc Register init functions, this function should be called before kernel boot.
func RegisterInitFunc(f ...func()) {
	kernel.RegisterInitFunc(f...)
}

// RegisterGoroutine Register syncs functions, this function should be called before kernel boot.
func RegisterGoroutine(f ...func(context.Context)) {
	kernel.RegisterGoroutine(f...)
}

func RegisterMigrationsBeforeAutoMigrate(m []*gormigrate.Migration) {
	model.RegisterMigrationsBeforeAutoMigrate(m)
}

// RegisterMigration Register a migration
func RegisterMigration(m []*gormigrate.Migration) {
	model.RegisterMigration(m)
}
