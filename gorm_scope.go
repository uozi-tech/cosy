package cosy

import "gorm.io/gorm"

// applyGormScopes returns result with the GormScopes applied. Use what it
// returns: a scope may hand back another *gorm.DB.
func (c *Ctx[T]) applyGormScopes(result *gorm.DB) *gorm.DB {
	// Without functions this only makes sure that result can be changed in
	// place, so that a scope is not lost which calls tx.Where(...) and returns tx.
	result = result.Scopes()
	if len(c.gormScopes) > 0 {
		for _, v := range c.gormScopes {
			result = v(result)
		}
	}
	if !c.listService.disableSortOrder {
		result = result.Scopes(c.sortOrder)
	}
	return result
}
