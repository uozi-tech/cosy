package cosy

import (
	"net/http"

	"github.com/spf13/cast"
	"github.com/uozi-tech/cosy/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (c *Ctx[T]) PermanentlyDelete() {
	c.permanentlyDelete = true
	c.Destroy()
}

func (c *Ctx[T]) Destroy() {
	checkScopes := c.recordScopeCheck(0)

	NewProcessChain(c).
		SetPrepare(func(ctx *Ctx[T]) {
			if !c.loadParamID() {
				return
			}
			if c.deletesPermanently() {
				c.Tx = unscopedSession(c.Tx)
			}
			// Hooks decide by the record, so they get it before the scopes they
			// may register are known.
			if !c.takeRecord(c.Tx.Session(&gorm.Session{}), &c.OriginModel) {
				return
			}
			prepareHook(ctx)
			checkScopes()
		}).
		SetBeforeExecute(beforeExecuteHook).
		SetGormAction(func(ctx *Ctx[T]) {
			checkScopes()
			if c.abort {
				return
			}
			err := c.scopedWrite().Delete(&c.OriginModel).Error
			if err != nil {
				ctx.AbortWithError(err)
				return
			}
		}).
		SetExecuted(executedHook).
		SetResponse(func(ctx *Ctx[T]) {
			ctx.JSON(http.StatusNoContent, nil)
		}).
		DestroyOrRecover()
}

func (c *Ctx[T]) Recover() {
	checkScopes := c.recordScopeCheck(len(c.gormScopes))

	NewProcessChain(c).
		SetPrepare(func(ctx *Ctx[T]) {
			if !c.loadParamID() {
				return
			}
			c.Tx = unscopedSession(c.Tx)
			if !c.takeRecord(c.applyGormScopes(c.Tx.Session(&gorm.Session{})), &c.Model) {
				return
			}
			prepareHook(ctx)
			checkScopes()
		}).
		SetBeforeExecute(beforeExecuteHook).
		SetGormAction(func(ctx *Ctx[T]) {
			checkScopes()
			if c.abort {
				return
			}
			var err error
			resolvedModel := model.GetResolvedModel[T]()
			if deletedAt, ok := resolvedModel.Fields["DeletedAt"]; !ok ||
				(deletedAt.DefaultValue == "" || deletedAt.DefaultValue == "null") {
				err = c.scopedWrite().Model(&c.Model).Update("deleted_at", nil).Error
			} else {
				err = c.scopedWrite().Model(&c.Model).Update("deleted_at", 0).Error
			}

			if err != nil {
				ctx.AbortWithError(err)
				return
			}
		}).
		SetExecuted(executedHook).
		SetResponse(func(ctx *Ctx[T]) {
			ctx.JSON(http.StatusNoContent, nil)
		}).
		DestroyOrRecover()
}

// unscopedSession includes the trash. What Unscoped returns collects the
// conditions of every query run on it: a hook that looked something up on ctx.Tx
// would otherwise make the write after it miss the record.
func unscopedSession(tx *gorm.DB) *gorm.DB {
	return tx.Unscoped().Session(&gorm.Session{})
}

// deletesPermanently reports whether the delete bypasses the trash, because the
// handler says so or because it lets the client choose.
func (c *Ctx[T]) deletesPermanently() bool {
	return c.permanentlyDelete || c.allowPermanentDelete && cast.ToBool(c.Query("permanent"))
}

// matchesID is the condition for the record of c.ID. The value is always bound:
// GORM runs a string that is passed as a condition of its own as SQL. The column
// names the table, because scopes and scan functions may join others.
func (c *Ctx[T]) matchesID() clause.Expression {
	return clause.Eq{Column: clause.Column{Table: clause.CurrentTable, Name: "id"}, Value: c.ID}
}

// takeRecord reads the record of c.ID, or aborts and returns false.
func (c *Ctx[T]) takeRecord(tx *gorm.DB, record *T) bool {
	if c.table != "" {
		tx = tx.Table(c.table, c.tableArgs...)
	}
	if err := tx.Take(record, c.matchesID()).Error; err != nil {
		c.AbortWithError(err)
		return false
	}
	return true
}

// recordScopeCheck returns a function that aborts with 404 if a GormScope hides
// the record of c.ID, as if there was none. It has to run after each stage whose
// hooks can register scopes, and queries only if one did. The record is known to
// pass the first checked scopes.
func (c *Ctx[T]) recordScopeCheck(checked int) func() {
	return func() {
		if c.abort || len(c.gormScopes) == checked {
			return
		}
		checked = len(c.gormScopes)
		var record T
		c.takeRecord(c.applyGormScopes(c.Tx.Session(&gorm.Session{})), &record)
	}
}

// scopedWrite is c.Tx limited by the GormScopes, for the table of SetTable.
func (c *Ctx[T]) scopedWrite() *gorm.DB {
	// The write must not change c.Tx itself, executed hooks go on using it.
	c.Tx = c.Tx.Session(&gorm.Session{})
	tx := c.applyGormScopes(c.Tx)
	if c.table != "" {
		tx = tx.Table(c.table, c.tableArgs...)
	}
	return tx
}
