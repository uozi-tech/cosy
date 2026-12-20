package filter

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func QueriesToInSearch(c *gin.Context, db *gorm.DB, cols ...Column) *gorm.DB {
	for _, col := range cols {
		db = QueryToInSearch(c, db, col)
	}
	return db
}

func QueryToInSearch(c *gin.Context, db *gorm.DB, col Column) *gorm.DB {
	values := queryValues(c, col.QueryKey)
	if len(values) == 0 {
		return db
	}
	if len(values) > MaxValues {
		return tooManyValues(db)
	}
	return db.Where(quoteColumn(db, col.DBColumn)+" IN ?", values)
}

// QueryToOrInSearch adds the filters as one condition, see QueryToOrSearch.
func QueryToOrInSearch(c *gin.Context, db *gorm.DB, cols ...Column) *gorm.DB {
	return QueryToOrSearch(c, db, nil, cols, nil)
}
