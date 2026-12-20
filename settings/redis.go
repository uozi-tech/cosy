package settings

type RedisConfig struct {
	Addr string
	// Username is the ACL user to log in as, empty means the default user. It
	// has no effect without a Password.
	Username string
	// Password is left out when the section is encoded as JSON, e.g. by an API
	// that shows the settings. The json_settings build loads and saves it
	// regardless, it goes by the field names.
	Password string `json:"-" protected:"true"`
	DB       int
	Prefix   string
	// EnableTLS connects over TLS and verifies the certificate of the server.
	EnableTLS bool
	// TLSRootCert is the path of a PEM file with the CA certificates to verify
	// the server with. Empty means those of the system.
	TLSRootCert string
	// TLSServerName is the name the certificate has to be valid for. Empty
	// means the host in Addr.
	TLSServerName string
	// DialTimeoutSeconds, ReadTimeoutSeconds and WriteTimeoutSeconds limit how
	// long connecting, waiting for a reply and sending a command may take. 0
	// or negative uses the default of go-redis: 5 seconds, for writing the same
	// as for reading.
	DialTimeoutSeconds  int
	ReadTimeoutSeconds  int
	WriteTimeoutSeconds int
}

var RedisSettings = &RedisConfig{}
