package filter

import (
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/model"
	"gorm.io/gorm"
)

var (
	fuzzyLikeClause string
	fuzzyLikeOnce   sync.Once
)

// The wildcards of LIKE are text in a search. SQLite has no escape character by
// default and a backslash is written differently in MySQL, so the clause names
// another one.
var escapeLike = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func fuzzyPattern(value string) string {
	return "%" + escapeLike.Replace(value) + "%"
}

// resolveFuzzyClause picks the fuzzy-match clause for a given dialect name.
// PostgreSQL's LIKE is case-sensitive, so ILIKE keeps behavior consistent with
// MySQL / SQLite (whose LIKE is case-insensitive by default).
func resolveFuzzyClause(dialect string) string {
	if dialect == "postgres" {
		return " ILIKE ? ESCAPE '!'"
	}
	return " LIKE ? ESCAPE '!'"
}

// fuzzyLike returns the fuzzy match clause for the active dialect, resolved
// once per process so callers pay no per-query cost.
func fuzzyLike() string {
	fuzzyLikeOnce.Do(func() {
		fuzzyLikeClause = resolveFuzzyClause(model.DialectName())
	})
	return fuzzyLikeClause
}

func QueryToFussySearch(c *gin.Context, db *gorm.DB, col Column) *gorm.DB {
	if qArr := c.QueryArray(col.QueryKey + "[]"); qArr != nil {
		db = applyFuzzyCondition(db, col.DBColumn, qArr)
	} else if q := c.Query(col.QueryKey); q != "" {
		db = applyFuzzyCondition(db, col.DBColumn, []string{q})
	}
	return db
}

func applyFuzzyCondition(tx *gorm.DB, column string, values []string) *gorm.DB {
	if len(values) > MaxFuzzyValues {
		return tooManyValues(tx)
	}

	condition := quoteColumn(tx, column) + fuzzyLike()
	group := tx.Session(&gorm.Session{NewDB: true})
	for _, value := range values {
		group = group.Or(condition, fuzzyPattern(value))
	}

	return tx.Where(group)
}

func QueryToFussyKeysSearch(c *gin.Context, tx *gorm.DB, cols ...Column) *gorm.DB {
	value := c.Query("search")
	if value == "" {
		return tx
	}

	pattern := fuzzyPattern(value)
	group := tx.Session(&gorm.Session{NewDB: true})
	for _, col := range cols {
		group = group.Or(quoteColumn(tx, col.DBColumn)+fuzzyLike(), pattern)
	}

	return tx.Where(group)
}

// QueryToOrFussySearch adds the filters as one condition, see QueryToOrSearch.
func QueryToOrFussySearch(c *gin.Context, db *gorm.DB, cols ...Column) *gorm.DB {
	return QueryToOrSearch(c, db, nil, nil, cols)
}
