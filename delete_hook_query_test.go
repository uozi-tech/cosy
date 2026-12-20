package cosy

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/spf13/cast"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/sandbox"
	"gorm.io/gorm"
)

// The conditions of a query in a hook used to stay on ctx.Tx, so that the write
// after it found nothing and the request still answered success.
func TestWritesAfterAQueryInAHook(t *testing.T) {
	sandbox.NewInstance("app.ini", "pgsql").RegisterModels(TxItem{}).Run(func(instance *sandbox.Instance) {
		db := model.UseDB(context.Background())
		const other = "other_items"
		require.NoError(t, db.Table(other).AutoMigrate(&TxItem{}))
		t.Cleanup(func() { _ = db.Migrator().DropTable(other) })

		lookUp := func(ctx *Ctx[TxItem]) {
			var count int64
			assert.NoError(t, ctx.Tx.Model(&TxItem{}).Where("name = ?", "nobody").Count(&count).Error)
		}
		var table string
		core := func(c *gin.Context) *Ctx[TxItem] {
			ctx := Core[TxItem](c).PrepareHook(lookUp).BeforeExecuteHook(lookUp)
			if table != "" {
				ctx.SetTable(table)
			}
			return ctx
		}
		g := router.GetEngine().Group("/")
		g.PATCH("/items/:id", func(c *gin.Context) { core(c).Recover() })
		g.DELETE("/items/:id", func(c *gin.Context) { core(c).PermanentlyDelete() })
		g.PATCH("/items", func(c *gin.Context) { core(c).BatchRecover() })
		g.DELETE("/items", func(c *gin.Context) { core(c).PermanentlyBatchDelete() })

		for _, table = range []string{"", other} {
			query := func() *gorm.DB {
				if table != "" {
					return db.Table(table)
				}
				return db.Model(&TxItem{})
			}
			for _, batch := range []bool{false, true} {
				item := TxItem{Name: "x"}
				require.NoError(t, query().Create(&item).Error)
				require.NoError(t, query().Where("id = ?", item.ID).Update("deleted_at", gorm.Expr("now()")).Error)
				path, body := "/items/"+cast.ToString(item.ID), gin.H(nil)
				if batch {
					path, body = "/items", gin.H{"ids": []string{cast.ToString(item.ID)}}
				}
				count := func(condition string) (n int64) {
					require.NoError(t, query().Unscoped().Where("id = ?", item.ID).Where(condition).Count(&n).Error)
					return n
				}

				resp, err := instance.GetClient().Patch(path, body)
				require.NoError(t, err)
				assert.Equal(t, http.StatusNoContent, resp.StatusCode, resp.BodyText())
				assert.EqualValues(t, 1, count("deleted_at IS NULL"), "recover, table %q, batch %v", table, batch)

				resp, err = instance.GetClient().Delete(path, body)
				require.NoError(t, err)
				assert.Equal(t, http.StatusNoContent, resp.StatusCode, resp.BodyText())
				assert.EqualValues(t, 0, count("1 = 1"), "delete, table %q, batch %v", table, batch)
			}
		}
	})
}
