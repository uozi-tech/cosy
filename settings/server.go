package settings

import "time"

type Server struct {
	Host        string `json:"host"`
	Port        uint   `json:"port"`
	RunMode     string `json:"run_mode"`
	BaseUrl     string `json:"base_url"`
	EnableHTTPS bool   `json:"enable_https"`
	SSLCert     string `json:"ssl_cert"`
	SSLKey      string `json:"ssl_key"`
	EnableH2    bool   `json:"enable_h2"`
	EnableH3    bool   `json:"enable_h3"`
	// PayloadMaxBytes limits the size of request bodies; the router applies it
	// to every route and the CRUD pipeline / BindAndValid enforce it again.
	// 0 uses the built-in default (10 MiB), a negative value disables the
	// limit.
	PayloadMaxBytes int64 `json:"payload_max_bytes"`
	// ShutdownTimeoutSeconds caps how long graceful shutdown waits for in-flight
	// requests after the interrupt signal, before the server is torn down under
	// them. 0 uses the built-in default (15s); so does a negative value, which
	// is not a way to wait forever.
	ShutdownTimeoutSeconds int `json:"shutdown_timeout_seconds"`
	// DisablePayloadTrim turns off the default trimming of incoming strings
	// (leading/trailing whitespace and invisible characters such as U+FEFF)
	// in the CRUD pipeline and BindAndValid. Prefer exempting single fields
	// with the notrim rule.
	DisablePayloadTrim bool `json:"disable_payload_trim"`
	// TrustedProxies lists the IP addresses and CIDR ranges of the reverse
	// proxies in front of the server. gin's ClientIP() only believes
	// X-Forwarded-For and X-Real-IP when one of them sent the request. Empty
	// trusts nobody, ClientIP() is then always the address of the peer.
	TrustedProxies []string `json:"trusted_proxies"`
	// ReadHeaderTimeoutSeconds limits how long a client may take to send the
	// headers of a request, IdleTimeoutSeconds how long a kept-alive connection
	// may wait for the next one. 0 uses the built-in defaults (10s and 120s), a
	// negative value disables the timeout.
	ReadHeaderTimeoutSeconds int `json:"read_header_timeout_seconds"`
	IdleTimeoutSeconds       int `json:"idle_timeout_seconds"`
	// ReadTimeoutSeconds limits how long a client may take to send a whole
	// request, WriteTimeoutSeconds how long a handler may take to answer it.
	// Neither is on by default: they cut off slow uploads, and downloads,
	// server-sent events and other long responses.
	ReadTimeoutSeconds  int `json:"read_timeout_seconds"`
	WriteTimeoutSeconds int `json:"write_timeout_seconds"`
}

// DefaultRunMode is the run mode when nothing sets Server.RunMode. The other
// modes show clients error details and log SQL with its values, so they have to
// be asked for.
const DefaultRunMode = "release"

var ServerSettings = &Server{
	RunMode:  DefaultRunMode,
	EnableH2: true,
}

// DefaultPayloadMaxBytes is the request-body cap applied when
// Server.PayloadMaxBytes is 0.
const DefaultPayloadMaxBytes int64 = 10 << 20 // 10 MiB

// DefaultShutdownTimeout is the graceful-shutdown budget applied when
// Server.ShutdownTimeoutSeconds is 0. It has to stay well under the 30s
// terminationGracePeriodSeconds Kubernetes defaults to, because a preStop hook
// spends part of that budget before SIGTERM is even delivered; anything the
// grace period does not cover is taken by SIGKILL instead.
const DefaultShutdownTimeout = 15 * time.Second

const (
	// DefaultReadHeaderTimeout is applied when Server.ReadHeaderTimeoutSeconds
	// is 0.
	DefaultReadHeaderTimeout = 10 * time.Second
	// DefaultIdleTimeout is applied when Server.IdleTimeoutSeconds is 0. It is
	// longer than the 60s for which nginx and most load balancers keep a
	// connection to the server open: if the server closed it first, a request
	// they are just sending would fail.
	DefaultIdleTimeout = 120 * time.Second
)

// PayloadLimit returns the effective request-body cap in bytes: PayloadMaxBytes
// when set, DefaultPayloadMaxBytes when 0, and a negative value (no limit)
// when PayloadMaxBytes is negative.
func (s *Server) PayloadLimit() int64 {
	if s.PayloadMaxBytes != 0 {
		return s.PayloadMaxBytes
	}
	return DefaultPayloadMaxBytes
}

// ShutdownTimeout returns the effective graceful-shutdown budget:
// ShutdownTimeoutSeconds when positive, DefaultShutdownTimeout otherwise.
// Negative deliberately does not mean "unbounded" the way it does for
// PayloadLimit: one hung stream would then keep Shutdown from ever returning,
// and only Kubernetes sends the SIGKILL that would end that wait. A deployment
// that needs a long drain says so with a large positive value.
func (s *Server) ShutdownTimeout() time.Duration {
	if s.ShutdownTimeoutSeconds > 0 {
		return time.Duration(s.ShutdownTimeoutSeconds) * time.Second
	}
	return DefaultShutdownTimeout
}

// ReadHeaderTimeout returns the effective limit for reading request headers,
// negative meaning none.
func (s *Server) ReadHeaderTimeout() time.Duration {
	if s.ReadHeaderTimeoutSeconds != 0 {
		return time.Duration(s.ReadHeaderTimeoutSeconds) * time.Second
	}
	return DefaultReadHeaderTimeout
}

// IdleTimeout returns the effective limit for idle connections, negative
// meaning none.
func (s *Server) IdleTimeout() time.Duration {
	if s.IdleTimeoutSeconds != 0 {
		return time.Duration(s.IdleTimeoutSeconds) * time.Second
	}
	return DefaultIdleTimeout
}

// ReadTimeout returns the limit for reading a whole request, zero or negative
// meaning none.
func (s *Server) ReadTimeout() time.Duration {
	return time.Duration(s.ReadTimeoutSeconds) * time.Second
}

// WriteTimeout returns the limit for answering a request, zero or negative
// meaning none.
func (s *Server) WriteTimeout() time.Duration {
	return time.Duration(s.WriteTimeoutSeconds) * time.Second
}
