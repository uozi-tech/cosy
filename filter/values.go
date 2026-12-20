package filter

import (
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// MaxValues is how many values an in filter takes.
	MaxValues = 1000
	// MaxFuzzyValues is how many values a fuzzy filter takes. The database
	// compares each of them with every row.
	MaxFuzzyValues = 100
)

// ErrTooManyValues is the error of a query with more values in a filter than
// MaxValues or MaxFuzzyValues.
var ErrTooManyValues = errors.New("too many values in a filter")

// tooManyValues makes the query fail. Leaving values out would return a result
// that looks complete.
func tooManyValues(db *gorm.DB) *gorm.DB {
	db = db.Scopes() // an instance of its own, if db is shared
	_ = db.AddError(ErrTooManyValues)
	return db
}

// queryValues returns the values of ?key[]=a&key[]=b or ?key=a&key=b, or none
// for a single empty one.
func queryValues(c *gin.Context, key string) []string {
	values := c.QueryArray(key + "[]")
	if len(values) == 0 {
		values = c.QueryArray(key)
	}
	if len(values) == 1 && values[0] == "" {
		return nil
	}
	return values
}

func quoteColumn(db *gorm.DB, column string) string {
	var sb strings.Builder
	stmt := db.Statement
	stmt.QuoteTo(&sb, clause.Column{Table: stmt.Table, Name: column})
	return sb.String()
}
