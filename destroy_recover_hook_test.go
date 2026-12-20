package cosy

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/spf13/cast"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/sandbox"
	"gorm.io/gorm"
)

type TrashItem struct {
	model.Model
	Name string `json:"name"`
}

// reservedTable is a reserved word in PostgreSQL and MySQL: the trash filter must quote it.
const reservedTable = "order"

func TestDestroyRecoverExecutedHookAndTrashList(t *testing.T) {
	sandbox.NewInstance("app.ini", "pgsql").
		RegisterModels(TrashItem{}).
		Run(func(instance *sandbox.Instance) {
			db := model.UseDB(context.Background())
			var events []string
			failExecuted := false

			g := router.GetEngine().Group("/")
			g.DELETE("/trash_items/:id", func(c *gin.Context) {
				Core[TrashItem](c).WithTransaction().ExecutedHook(func(ctx *Ctx[TrashItem]) {
					events = append(events, "destroy:"+cast.ToString(ctx.OriginModel.ID))
					if failExecuted {
						ctx.AbortWithError(NewError(4001, "executed hook failed"))
					}
				}).Destroy()
			})
			g.PATCH("/trash_items/:id", func(c *gin.Context) {
				Core[TrashItem](c).WithTransaction().ExecutedHook(func(ctx *Ctx[TrashItem]) {
					events = append(events, "recover:"+cast.ToString(ctx.Model.ID))
					if failExecuted {
						ctx.AbortWithError(NewError(4001, "executed hook failed"))
					}
				}).Recover()
			})
			g.GET("/trash_items", func(c *gin.Context) {
				Core[TrashItem](c).AllowTrash().PagingList()
			})
			g.GET("/reserved_items", func(c *gin.Context) {
				Core[TrashItem](c).SetTable(reservedTable).AllowTrash().PagingList()
			})

			item := &TrashItem{Name: "kept"}
			require.NoError(t, db.Create(item).Error)
			id := cast.ToString(item.ID)
			deletedAt := func() *gorm.DeletedAt {
				var got TrashItem
				require.NoError(t, db.Unscoped().First(&got, "id = ?", item.ID).Error)
				return got.DeletedAt
			}
			client := instance.GetClient()

			t.Run("executed hook runs after destroy and recover", func(t *testing.T) {
				events = nil
				resp, err := client.Delete("/trash_items/"+id, nil)
				require.NoError(t, err)
				assert.Equal(t, http.StatusNoContent, resp.StatusCode)
				require.NotNil(t, deletedAt())

				resp, err = client.Patch("/trash_items/"+id, nil)
				require.NoError(t, err)
				assert.Equal(t, http.StatusNoContent, resp.StatusCode)
				assert.Nil(t, deletedAt())

				assert.Equal(t, []string{"destroy:" + id, "recover:" + id}, events)
			})

			t.Run("aborting in the executed hook rolls the destroy back", func(t *testing.T) {
				failExecuted = true
				t.Cleanup(func() { failExecuted = false })
				resp, err := client.Delete("/trash_items/"+id, nil)
				require.NoError(t, err)
				assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
				assert.Nil(t, deletedAt(), "the delete was rolled back")
			})

			t.Run("aborting in the executed hook rolls the recover back", func(t *testing.T) {
				resp, err := client.Delete("/trash_items/"+id, nil)
				require.NoError(t, err)
				require.Equal(t, http.StatusNoContent, resp.StatusCode)

				failExecuted = true
				t.Cleanup(func() { failExecuted = false })
				resp, err = client.Patch("/trash_items/"+id, nil)
				require.NoError(t, err)
				assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
				assert.NotNil(t, deletedAt(), "the recover was rolled back")
			})

			// the sandbox table prefix is a UUID, which is not a valid unquoted identifier
			t.Run("trash list on a prefixed table", func(t *testing.T) {
				var list struct {
					Data []TrashItem `json:"data"`
				}
				resp, err := client.Get("/trash_items?trash=true")
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, resp.StatusCode, resp.BodyText())
				require.NoError(t, resp.To(&list))
				require.Len(t, list.Data, 1)
				assert.Equal(t, item.ID, list.Data[0].ID)

				resp, err = client.Get("/trash_items")
				require.NoError(t, err)
				require.NoError(t, resp.To(&list))
				assert.Empty(t, list.Data, "the deleted item is not listed outside the trash")
			})

			t.Run("trash list on a reserved word table", func(t *testing.T) {
				require.NoError(t, db.Table(reservedTable).AutoMigrate(&TrashItem{}))
				t.Cleanup(func() { _ = db.Migrator().DropTable(reservedTable) })
				now := time.Now()
				require.NoError(t, db.Table(reservedTable).Create(&[]TrashItem{
					{Name: "live"},
					{Name: "trashed", Model: model.Model{DeletedAt: &gorm.DeletedAt{Time: now, Valid: true}}},
				}).Error)

				var list struct {
					Data []TrashItem `json:"data"`
				}
				resp, err := client.Get("/reserved_items?trash=true")
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, resp.StatusCode, resp.BodyText())
				require.NoError(t, resp.To(&list))
				require.Len(t, list.Data, 1)
				assert.Equal(t, "trashed", list.Data[0].Name)
			})
		})
}
