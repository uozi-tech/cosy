package cosy

import (
	"database/sql"
	"errors"

	"gorm.io/gorm"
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
	_ = c.endTransaction(gorm.TxCommitter.Rollback)
}

// commitTransaction commits the transaction of WithTransaction, unless it has
// ended already.
func (c *Ctx[T]) commitTransaction() error {
	return c.endTransaction(gorm.TxCommitter.Commit)
}

func (c *Ctx[T]) endTransaction(end func(gorm.TxCommitter) error) error {
	if !c.useTransaction || c.transactionEnded {
		return nil
	}
	c.transactionEnded = true

	err := c.endTransactionOf(c.transaction, end)
	// A hook may have put a transaction of its own in Tx and rely on cosy to
	// end it.
	if c.Tx.Statement.ConnPool != c.transaction.Statement.ConnPool {
		err = errors.Join(c.endTransactionOf(c.Tx, end), err)
	}
	return err
}

func (c *Ctx[T]) endTransactionOf(tx *gorm.DB, end func(gorm.TxCommitter) error) error {
	// Not tx.Commit().Error: that also holds what earlier queries left there.
	committer, ok := tx.Statement.ConnPool.(gorm.TxCommitter)
	if !ok {
		return nil
	}
	err := end(committer)
	// A hook may have ended it with ctx.Tx.Commit() or ctx.Tx.Rollback(). With a
	// canceled context it was the driver, and the changes are lost.
	if errors.Is(err, sql.ErrTxDone) && tx.Statement.Context.Err() == nil {
		return nil
	}
	return err
}
