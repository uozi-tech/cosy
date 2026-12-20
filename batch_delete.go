package cosy

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/uozi-tech/cosy/model"
	"gorm.io/gorm/clause"
)

type batchDeleteStruct[T any] struct {
	IDs []string `json:"ids"`
}

func (c *Ctx[T]) PermanentlyBatchDelete() {
	c.permanentlyDelete = true
	c.BatchDestroy()
}

func (c *Ctx[T]) BatchDestroy() {
	NewProcessChain(c).
		SetPrepare(func(ctx *Ctx[T]) {
			var batchDeleteData batchDeleteStruct[T]
			if !BindAndValid(c.Context, &batchDeleteData) {
				c.Abort()
				return
			}
			if len(batchDeleteData.IDs) > maxBatchIDs {
				c.JSON(http.StatusNotAcceptable, NewValidateError(gin.H{"ids": batchIDsTooMany}))
				c.Abort()
				return
			}
			c.BatchEffectedIDs = batchDeleteData.IDs
			if len(c.BatchEffectedIDs) == 0 {
				c.JSON(http.StatusNoContent, nil)
				c.Abort()
				return
			}
			if _, ok := c.batchIDs(); !ok {
				return
			}
			prepareHook(ctx)
		}).
		SetBeforeExecute(beforeExecuteHook).
		SetGormAction(func(ctx *Ctx[T]) {
			ids, ok := c.batchIDs()
			if !ok {
				return
			}
			if c.deletesPermanently() {
				ctx.Tx = unscopedSession(ctx.Tx)
			}
			// Not Delete(&c.OriginModel, ids): GORM drops that condition when a
			// hook has left no ids, and everything in the scopes would go.
			err := ctx.scopedWrite().
				Where(clause.IN{Column: clause.PrimaryColumn, Values: lo.ToAnySlice(ids)}).
				Delete(&c.OriginModel).Error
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

func (c *Ctx[T]) BatchRecover() {
	NewProcessChain(c).
		SetPrepare(func(ctx *Ctx[T]) {
			var batchDeleteData batchDeleteStruct[T]
			if !BindAndValid(c.Context, &batchDeleteData) {
				c.Abort()
				return
			}
			if len(batchDeleteData.IDs) > maxBatchIDs {
				c.JSON(http.StatusNotAcceptable, NewValidateError(gin.H{"ids": batchIDsTooMany}))
				c.Abort()
				return
			}
			c.BatchEffectedIDs = batchDeleteData.IDs

			if len(c.BatchEffectedIDs) == 0 {
				c.JSON(http.StatusNoContent, nil)
				c.Abort()
				return
			}
			if _, ok := c.batchIDs(); !ok {
				return
			}
			prepareHook(ctx)
		}).
		SetBeforeExecute(beforeExecuteHook[T]).
		SetGormAction(func(ctx *Ctx[T]) {
			ids, ok := c.batchIDs()
			if !ok {
				return
			}
			ctx.Tx = unscopedSession(ctx.Tx)
			result := ctx.scopedWrite().
				Where(c.itemKey+" in ?", ids).Model(&c.Model)

			var err error
			resolvedModel := model.GetResolvedModel[T]()
			if deletedAt, ok := resolvedModel.Fields["DeletedAt"]; !ok ||
				(deletedAt.DefaultValue == "" || deletedAt.DefaultValue == "null") {
				err = result.Update("deleted_at", nil).Error
			} else {
				err = result.Update("deleted_at", 0).Error
			}

			if err != nil {
				ctx.AbortWithError(err)
				return
			}
		}).
		SetExecuted(executedHook[T]).
		SetResponse(func(ctx *Ctx[T]) {
			ctx.JSON(http.StatusNoContent, nil)
		}).
		DestroyOrRecover()
}

// batchIDs returns the ids of a batch. It answers 406 and returns false if one
// of them is malformed.
func (c *Ctx[T]) batchIDs() ([]model.IDType, bool) {
	ids, ok := toBatchIDs(c.BatchEffectedIDs)
	if !ok {
		c.JSON(http.StatusNotAcceptable, NewValidateError(gin.H{"ids": "invalid"}))
		c.Abort()
	}
	return ids, ok
}
