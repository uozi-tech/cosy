package cosy

import (
	"reflect"
	"strings"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func (c *Ctx[T]) sortOrder(db *gorm.DB) *gorm.DB {
	if c.itemKey == "" {
		return db
	}

	order := c.DefaultQuery("order", "desc")
	if order != "desc" && order != "asc" {
		order = "desc"
	}

	sortBy := c.DefaultQuery("sort_by", c.itemKey)

	if sortBy == "" {
		sortBy = c.itemKey
	}

	sortBy = c.resolveColumn(sortBy)

	if sortBy != c.itemKey && !c.columnWhiteList[sortBy] {
		s, _ := schema.Parse(c.Model, &sync.Map{}, schema.NamingStrategy{})
		if field, ok := s.FieldsByDBName[sortBy]; !ok || isHidden(s, field) {
			return db
		}
	}

	var sb strings.Builder
	sb.WriteString(sortBy)
	sb.WriteString(" ")
	sb.WriteString(order)

	return db.Order(sb.String())
}

// isHidden reports whether a response leaves the field out. The order of the rows
// would reveal what it holds.
func isHidden(s *schema.Schema, field *schema.Field) bool {
	if !field.Readable {
		return true
	}
	// BindNames leads through the embedded structs, which can be hidden as a whole
	owner := s.ModelType
	for _, name := range field.BindNames {
		f, _ := owner.FieldByName(name)
		if f.Tag.Get("json") == "-" {
			return true
		}
		if owner = f.Type; owner.Kind() == reflect.Pointer {
			owner = owner.Elem()
		}
	}
	return false
}

func (c *Ctx[T]) paginate(db *gorm.DB) *gorm.DB {
	_, offset, pageSize := GetPagingParams(c.Context)
	return db.Offset(offset).Limit(pageSize)
}
