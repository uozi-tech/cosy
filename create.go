package cosy

import (
	"net/http"

	"github.com/uozi-tech/cosy/map2struct"
	"gorm.io/gorm/clause"
)

func (c *Ctx[T]) Create() {
	NewProcessChain(c).
		SetPrepare(func(ctx *Ctx[T]) {
			createHook[T]()(ctx)
			prepareHook(ctx)
		}).
		SetValidate(validateWrite[T]).
		SetBeforeDecode(beforeDecodeHook).
		SetDecode(func(ctx *Ctx[T]) {
			if err := map2struct.WeakDecode(c.Payload, &c.Model); err != nil {
				ctx.abortDecodeError(err)
				return
			}
		}).
		SetBeforeExecute(beforeExecuteHook).
		SetGormAction(func(ctx *Ctx[T]) {
			var err error
			if c.skipAssociationsOnCreate {
				err = c.Tx.Omit(clause.Associations).Create(&c.Model).Error
			} else {
				err = c.Tx.Create(&c.Model).Error
			}
			if err != nil {
				ctx.abortWriteError(err)
				return
			}
			tx := c.Tx.Preload(clause.Associations)
			tx = c.resolvePreload(tx)
			tx = c.resolveJoins(tx)
			tx.Table(c.table, c.tableArgs...).First(&c.Model)
		}).
		SetExecuted(executedHook).
		SetResponse(func(ctx *Ctx[T]) {
			if c.nextHandler != nil {
				(*c.nextHandler)(c.Context)
			} else {
				c.JSON(http.StatusOK, c.Model)
			}
		}).CreateOrModify()
}

func (c *Ctx[T]) WithAssociations() *Ctx[T] {
	c.skipAssociationsOnCreate = false
	return c
}
