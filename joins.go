package cosy

import (
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// resolveJoinsWithScopes resolve joins into gorm scopes
func (c *Ctx[T]) resolveJoinsWithScopes() {
	if len(c.joins) == 0 {
		return
	}

	c.GormScope(c.resolveJoins)
}

// ownColumn is a column of the queried table. With joins it names the table, as
// the joined ones may have a column of that name. Without them it does not, so
// that a table like "users u" works, whose alias GORM does not recognize.
func (c *Ctx[T]) ownColumn(name string) clause.Column {
	if len(c.joins) == 0 || strings.Contains(name, ".") {
		return clause.Column{Name: name, Raw: true}
	}
	return clause.Column{Table: clause.CurrentTable, Name: name}
}

func (c *Ctx[T]) resolveJoins(tx *gorm.DB) *gorm.DB {
	for _, v := range c.joins {
		tx = tx.Joins(v)
	}
	return tx
}
