package model

import (
	"errors"

	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/uozi-tech/cosy/logger"
	"gorm.io/gorm"
)

// WarningError is what a migration returns that the application can start
// without, see ContinueOnMigrationWarning.
type WarningError struct {
	Message string
}

func (e *WarningError) Error() string {
	return e.Message
}

// WarringError is the misspelled name of WarningError.
//
// Deprecated: Use WarningError.
type WarringError = WarningError

var (
	migrationsBeforeAutoMigrate []*gormigrate.Migration
	migrationsAfterAutoMigrate  []*gormigrate.Migration
	continueOnMigrationWarning  bool
)

// ContinueOnMigrationWarning sets whether the start goes on after a migration
// has failed with a WarningError. By default any failed migration stops it. If
// enabled the error is logged, and the migration as well as those registered
// after it for the same stage are left for the next start. Call it before the
// database is initialized.
func ContinueOnMigrationWarning(enabled bool) {
	continueOnMigrationWarning = enabled
}

func migrate(db *gorm.DB, migrations []*gormigrate.Migration) {
	if len(migrations) == 0 {
		return
	}
	m := gormigrate.New(db, gormigrate.DefaultOptions, migrations)

	err := m.Migrate()
	if err == nil {
		return
	}
	if _, isWarning := errors.AsType[*WarningError](err); isWarning && continueOnMigrationWarning {
		logger.Warnf("Migration warning, the migrations after it are skipped: %v", err)
		return
	}
	logger.Fatalf("Migration failed: %v", err)
}

func RegisterMigrationsBeforeAutoMigrate(m []*gormigrate.Migration) {
	migrationsBeforeAutoMigrate = append(migrationsBeforeAutoMigrate, m...)
}

// RegisterMigration register migration
func RegisterMigration(m []*gormigrate.Migration) {
	migrationsAfterAutoMigrate = append(migrationsAfterAutoMigrate, m...)
}
