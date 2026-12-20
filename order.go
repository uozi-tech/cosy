package cosy

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (c *Ctx[T]) UpdateOrder() {
	var json struct {
		TargetID    any   `json:"target_id"`
		Direction   int   `json:"direction" binding:"oneof=-1 1"`
		AffectedIDs []any `json:"affected_ids"`
	}

	NewProcessChain(c).
		SetPrepare(func(ctx *Ctx[T]) {
			if !BindAndValid(c.Context, &json) {
				c.Abort()
				return
			}
			errs := make(gin.H)
			switch json.TargetID.(type) {
			case string, float64:
			default:
				errs["target_id"] = "invalid"
			}
			if rule := checkBatchIDs(json.AffectedIDs); rule != "" {
				errs["affected_ids"] = rule
			}
			if len(errs) > 0 {
				c.JSON(http.StatusNotAcceptable, NewValidateError(errs))
				c.Abort()
				return
			}
			// Either both updates take effect or none.
			c.WithTransaction()
			prepareHook(ctx)
		}).
		SetBeforeExecute(beforeExecuteHook).
		SetGormAction(func(ctx *Ctx[T]) {
			affectedLen := len(json.AffectedIDs)

			// update target
			err := c.scopedWrite().Model(&c.Model).Where("id = ?", json.TargetID).
				Update("order_id", gorm.Expr("order_id + ?", affectedLen*(-json.Direction))).Error

			if err != nil {
				ctx.AbortWithError(err)
				return
			}

			// update affected
			err = c.scopedWrite().Model(&c.Model).Where("id in ?", json.AffectedIDs).
				Update("order_id", gorm.Expr("order_id + ?", json.Direction)).Error

			if err != nil {
				ctx.AbortWithError(err)
				return
			}
		}).
		SetExecuted(executedHook).
		SetResponse(func(ctx *Ctx[T]) {
			c.JSON(http.StatusOK, json)
		}).
		CreateOrModify()
}
