package redis

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/settings"
)

// withSettings replaces the Redis settings for the test.
func withSettings(t *testing.T, s settings.RedisConfig) {
	previous, client := *settings.RedisSettings, rdb
	*settings.RedisSettings = s
	t.Cleanup(func() { *settings.RedisSettings, rdb = previous, client })
}

func TestOptions(t *testing.T) {
	withSettings(t, settings.RedisConfig{
		Addr:                "redis.example.com:6379",
		Username:            "app",
		Password:            "secret",
		DB:                  3,
		DialTimeoutSeconds:  1,
		ReadTimeoutSeconds:  2,
		WriteTimeoutSeconds: -1,
	})

	opt, err := options()
	require.NoError(t, err)
	assert.Equal(t, "redis.example.com:6379", opt.Addr)
	assert.Equal(t, "app", opt.Username)
	assert.Equal(t, "secret", opt.Password)
	assert.Equal(t, 3, opt.DB)
	assert.Equal(t, time.Second, opt.DialTimeout)
	assert.Equal(t, 2*time.Second, opt.ReadTimeout)
	assert.Equal(t, time.Duration(0), opt.WriteTimeout, "negative means the default")
	assert.Nil(t, opt.TLSConfig)
}

func TestOptionsTLSRootCert(t *testing.T) {
	withSettings(t, settings.RedisConfig{EnableTLS: true, TLSRootCert: filepath.Join(t.TempDir(), "missing.pem")})
	_, err := options()
	assert.ErrorIs(t, err, os.ErrNotExist)

	require.NoError(t, os.WriteFile(settings.RedisSettings.TLSRootCert, []byte("not a certificate"), 0o600))
	_, err = options()
	assert.ErrorContains(t, err, "no certificate found")
}

// tlsProxy accepts TLS connections for the name redis.test and forwards them to
// the given plain Redis. It returns its address and the PEM file to verify it with.
func tlsProxy(t *testing.T, backend string) (addr, rootCert string) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "redis.test"},
		DNSNames:              []string{"redis.test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	rootCert = filepath.Join(t.TempDir(), "ca.pem")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	require.NoError(t, os.WriteFile(rootCert, block, 0o600))

	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer client.Close()
				server, err := net.Dial("tcp", backend)
				if err != nil {
					return
				}
				defer server.Close()
				go func() { _, _ = io.Copy(server, client) }()
				_, _ = io.Copy(client, server)
			}()
		}
	}()
	return listener.Addr().String(), rootCert
}

func TestInitTLS(t *testing.T) {
	settings.Init("../app.ini")
	s := *settings.RedisSettings
	s.EnableTLS = true
	s.TLSServerName = "redis.test"
	s.Addr, s.TLSRootCert = tlsProxy(t, s.Addr)
	withSettings(t, s)

	Init()
	key := generateRandomKey(10)
	require.NoError(t, Set(key, "over TLS", 10*time.Second))
	defer func() { require.NoError(t, Del(key)) }()
	value, err := Get(key)
	require.NoError(t, err)
	assert.Equal(t, "over TLS", value)

	// the certificate is verified: neither another name nor an unknown CA will do
	for name, change := range map[string]func(){
		"server name": func() { settings.RedisSettings.TLSServerName = "" },
		"root":        func() { settings.RedisSettings.TLSRootCert = "" },
	} {
		t.Run(name, func(t *testing.T) {
			withSettings(t, s)
			change()
			opt, err := options()
			require.NoError(t, err)
			conn, err := tls.Dial("tcp", opt.Addr, opt.TLSConfig)
			if !assert.Error(t, err) {
				_ = conn.Close()
			}
		})
	}
}
