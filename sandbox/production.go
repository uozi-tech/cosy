package sandbox

import (
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/uozi-tech/cosy/settings"
)

// Config is the [cosy_sandbox] section of the configuration file.
type Config struct {
	// AllowRemoteDatabase lets the sandbox use a database on another machine
	// whose name does not say that it is one for tests.
	AllowRemoteDatabase bool
}

var Settings = &Config{}

func init() {
	settings.Register("cosy_sandbox", Settings)
}

// testDatabaseName matches a name with a word that starts with test, such as
// my_app_test, test-2 or testing.
var testDatabaseName = regexp.MustCompile(`(?i)(^|[^a-z])test`)

// checkDatabase refuses a database that may be in production use: the sandbox
// creates and drops tables there, and the tests may do anything.
func checkDatabase(databaseType string, database *settings.DataBase) error {
	if databaseType != "mysql" && databaseType != "pgsql" {
		return nil
	}
	if Settings.AllowRemoteDatabase || isLocalHost(database.Host) || testDatabaseName.MatchString(database.Name) {
		return nil
	}
	return fmt.Errorf("sandbox: refusing to use the database %q on %s, it may be in production use: "+
		"it is neither on this machine nor does it have a name like %q; "+
		"if it is meant for tests, set AllowRemoteDatabase = true in the [cosy_sandbox] section of the configuration",
		database.Name, database.Host, database.Name+"_test")
}

// isLocalHost reports whether host is this machine or, having no domain, a
// service next to it, as in Docker Compose and CI jobs.
func isLocalHost(host string) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified()
	}
	return strings.HasPrefix(host, "/") || // the directory of a Unix socket
		strings.HasSuffix(host, ".localhost") ||
		host == "host.docker.internal" ||
		!strings.ContainsAny(host, ".:,")
}
