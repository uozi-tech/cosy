package cosy

import (
	"net/http"

	"github.com/uozi-tech/cosy/model"
	"gorm.io/gorm"
)

func (c *Ctx[T]) Get() {
	NewProcessChain(c).
		SetPrepare(func(ctx *Ctx[T]) {
			if !c.loadParamID() {
				return
			}
			getHook[T]()(ctx)
			prepareHook(ctx)
		}).
		SetBeforeExecute(beforeExecuteHook[T]).
		SetGormAction(func(ctx *Ctx[T]) {
			db := c.applyGormScopes(c.Tx)
			if c.table != "" {
				db = db.Table(c.table, c.tableArgs...)
			}
			db = c.resolvePreload(db)
			db = c.resolveJoins(db)

			// scan into custom struct
			if c.scan != nil {
				r := c.scan(c.scanOneRecord(db))
				if err, ok := r.(error); ok {
					ctx.AbortWithError(err)
					return
				}
				c.DefaultResponseData = r
				c.ResultData = r
				return
			}

			err := db.First(&c.Model, "? = ?", c.ownColumn("id"), c.ID).Error
			if err != nil {
				ctx.AbortWithError(err)
				return
			}

			// make query result available before ExecutedHook
			if c.transformer == nil {
				c.DefaultResponseData = c.Model
				c.ResultData = c.Model
				return
			}
			transformed := c.transformer(&c.Model)
			c.DefaultResponseData = transformed
			c.ResultData = transformed
		}).
		SetExecuted(executedHook[T]).
		SetResponse(func(ctx *Ctx[T]) {
			c.dispatchQueryResponse(func(ctx *Ctx[T]) {
				c.JSON(http.StatusOK, c.ResultData)
			})
		}).GetOrGetList()

}

// scanOneRecord limits the query of a scan function to the record of c.ID, which
// must not be deleted. On a route that has no :id, and no hook that sets c.ID, the
// function selects on its own.
func (c *Ctx[T]) scanOneRecord(db *gorm.DB) *gorm.DB {
	var none model.IDType
	if c.ID == none && c.Param("id") == "" {
		return db
	}
	// As a scope it runs after the function, which may ask for Unscoped. Giving
	// the query a Model instead would change the columns it selects.
	return db.Where(c.matchesID()).Scopes(func(tx *gorm.DB) *gorm.DB {
		stmt := &gorm.Statement{DB: tx}
		if err := stmt.Parse(new(T)); err != nil {
			_ = tx.AddError(err)
			return tx
		}
		for _, softDelete := range stmt.Schema.QueryClauses {
			tx.Statement.AddClause(softDelete)
		}
		return tx
	})
}
