package geoip

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"net/netip"
	"sync"

	"github.com/oschwald/geoip2-golang/v2"
	"github.com/ulikunitz/xz"
	"github.com/uozi-tech/cosy/logger"
)

//go:embed GeoLite2-Country.mmdb.xz
var compressed []byte

// database decompresses the embedded database on first use
var database = sync.OnceValues(func() (*geoip2.Reader, error) {
	reader, err := xz.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("geoip: decompress the database: %w", err)
	}

	dbBytes, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("geoip: decompress the database: %w", err)
	}

	db, err := geoip2.OpenBytes(dbBytes)
	if err != nil {
		return nil, fmt.Errorf("geoip: open the database: %w", err)
	}
	return db, nil
})

// Load loads the database, which takes some 300 ms. The first ParseIP does it
// otherwise; call Load at the start to keep that from a request.
func Load() error {
	_, err := database()
	return err
}

// ParseIP returns the ISO code of the country an IP address belongs to, an
// empty string if the database has none, and "Unknown" if the address is not
// valid or the lookup fails.
func ParseIP(input string) string {
	ip, err := netip.ParseAddr(input)
	if err != nil {
		logger.Error(err)
		return "Unknown"
	}
	db, err := database()
	if err != nil {
		logger.Error(err)
		return "Unknown"
	}
	record, err := db.Country(ip)
	if err != nil {
		logger.Error(err)
		return "Unknown"
	}

	return record.Country.ISOCode
}
