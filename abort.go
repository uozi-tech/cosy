package cosy

import (
	"database/sql"
	"errors"
)

func (c *Ctx[T]) AbortWithError(err error) {
	c.Abort()
	errHandler(c.Context, err)
}

func (c *Ctx[T]) Abort() {
	c.abort = true
	c.RollbackTransaction()
}

// RollbackTransaction rolls the transaction of WithTransaction back, unless it
// has ended already.
func (c *Ctx[T]) RollbackTransaction() {
	if !c.useTransaction || c.transactionEnded {
		return
	}
	c.transactionEnded = true
	c.transaction.Rollback()
}

// commitTransaction commits the transaction of WithTransaction, unless it has
// ended already.
func (c *Ctx[T]) commitTransaction() error {
	if !c.useTransaction || c.transactionEnded {
		return nil
	}
	c.transactionEnded = true
	err := c.transaction.Commit().Error
	// A hook may have ended it with ctx.Tx.Commit() or ctx.Tx.Rollback(). With a
	// canceled context it was the driver, and the changes are lost.
	if errors.Is(err, sql.ErrTxDone) && c.transaction.Statement.Context.Err() == nil {
		return nil
	}
	return err
}
