package filter

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// QueryToOrSearch adds the or_eq, or_in and or_fussy filters of a request as one
// condition: a row has to match any of them. They are in parentheses, because an
// OR next to the other conditions would let rows through that those exclude,
// e.g. a GormScope that limits the rows to a tenant.
func QueryToOrSearch(c *gin.Context, db *gorm.DB, equal, in, fussy []Column) *gorm.DB {
	group := db.Session(&gorm.Session{NewDB: true})
	for _, col := range equal {
		if value := c.Query(col.QueryKey); value != "" {
			group = group.Or(quoteColumn(db, col.DBColumn)+" = ?", value)
		}
	}
	for _, col := range in {
		values := queryValues(c, col.QueryKey)
		if len(values) > MaxValues {
			return tooManyValues(db)
		}
		if len(values) > 0 {
			group = group.Or(quoteColumn(db, col.DBColumn)+" IN ?", values)
		}
	}
	for _, col := range fussy {
		if value := c.Query(col.QueryKey); value != "" {
			group = group.Or(quoteColumn(db, col.DBColumn)+fuzzyLike(), fuzzyPattern(value))
		}
	}
	return db.Where(group)
}
