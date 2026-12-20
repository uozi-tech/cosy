package cosy

import (
	"github.com/uozi-tech/cosy/filter"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/model"
	"gorm.io/gorm"
)

func (c *Ctx[T]) resolveFilterColumns(keys ...string) []filter.Column {
	cols := make([]filter.Column, 0, len(keys))
	for _, key := range keys {
		cols = append(cols, filter.Col(key, c.resolveColumn(key)))
	}

	return cols
}

func (c *Ctx[T]) SetFussy(keys ...string) *Ctx[T] {
	c.listService.fussy = append(c.listService.fussy, keys...)
	for _, col := range c.resolveFilterColumns(keys...) {
		c.gormScopes = append(c.gormScopes, func(tx *gorm.DB) *gorm.DB {
			return filter.QueryToFussySearch(c.Context, tx, col)
		})
	}
	return c
}

func (c *Ctx[T]) SetSearchFussyKeys(keys ...string) *Ctx[T] {
	c.listService.search = append(c.listService.search, keys...)
	cols := c.resolveFilterColumns(keys...)
	c.gormScopes = append(c.gormScopes, func(tx *gorm.DB) *gorm.DB {
		return filter.QueryToFussyKeysSearch(c.Context, tx, cols...)
	})
	return c
}

func (c *Ctx[T]) SetEqual(keys ...string) *Ctx[T] {
	c.listService.eq = append(c.listService.eq, keys...)
	cols := c.resolveFilterColumns(keys...)
	c.gormScopes = append(c.gormScopes, func(tx *gorm.DB) *gorm.DB {
		return filter.QueryToEqualSearch(c.Context, tx, cols...)
	})
	return c
}

func (c *Ctx[T]) SetIn(keys ...string) *Ctx[T] {
	c.listService.in = append(c.listService.in, keys...)
	cols := c.resolveFilterColumns(keys...)
	c.gormScopes = append(c.gormScopes, func(tx *gorm.DB) *gorm.DB {
		return filter.QueriesToInSearch(c.Context, tx, cols...)
	})
	return c
}

func (c *Ctx[T]) SetInWithKey(value string, key string) *Ctx[T] {
	col := filter.Col(value, key)
	c.gormScopes = append(c.gormScopes, func(tx *gorm.DB) *gorm.DB {
		return filter.QueryToInSearch(c.Context, tx, col)
	})
	return c
}

func (c *Ctx[T]) SetOrFussy(keys ...string) *Ctx[T] {
	c.addOrFilters()
	c.listService.orFussy = append(c.listService.orFussy, keys...)
	return c
}

func (c *Ctx[T]) SetOrEqual(keys ...string) *Ctx[T] {
	c.addOrFilters()
	c.listService.orEq = append(c.listService.orEq, keys...)
	return c
}

func (c *Ctx[T]) SetBetween(keys ...string) *Ctx[T] {
	c.listService.between = append(c.listService.between, keys...)
	cols := c.resolveFilterColumns(keys...)
	c.gormScopes = append(c.gormScopes, func(tx *gorm.DB) *gorm.DB {
		return filter.QueriesToBetweenSearch(c.Context, tx, cols...)
	})
	return c
}

func (c *Ctx[T]) SetBetweenWithKey(value string, key string) *Ctx[T] {
	col := filter.Col(value, key)
	c.gormScopes = append(c.gormScopes, func(tx *gorm.DB) *gorm.DB {
		return filter.QueryToBetweenSearch(c.Context, tx, col)
	})
	return c
}

func (c *Ctx[T]) SetOrIn(keys ...string) *Ctx[T] {
	c.addOrFilters()
	c.listService.orIn = append(c.listService.orIn, keys...)
	return c
}

// addOrFilters registers the scope for the keys of SetOrEqual, SetOrIn and
// SetOrFussy. It is one for all of them, because they form one condition.
func (c *Ctx[T]) addOrFilters() {
	l := c.listService
	if len(l.orEq)+len(l.orIn)+len(l.orFussy) > 0 {
		return
	}
	c.gormScopes = append(c.gormScopes, func(tx *gorm.DB) *gorm.DB {
		return filter.QueryToOrSearch(c.Context, tx, c.resolveFilterColumns(l.orEq...),
			c.resolveFilterColumns(l.orIn...), c.resolveFilterColumns(l.orFussy...))
	})
}

func (c *Ctx[T]) SetCustomFilter(key string, filterName string) *Ctx[T] {
	customFilter := filter.GetFilter(filterName)
	if customFilter == nil {
		logger.Errorf("Filter not found: %s", filterName)
		return c
	}
	c.listService.customFilters.Set(key, filterName)
	c.gormScopes = append(c.gormScopes, func(tx *gorm.DB) *gorm.DB {
		resolvedModel := model.GetResolvedModel[T]()
		return customFilter.Filter(c.Context, tx, key, resolvedModel.Fields[key], resolvedModel)
	})
	return c
}
