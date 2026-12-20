package cosy

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/sandbox"
)

type reloadGroup struct {
	model.Model
	Name string `json:"name"`
}

type reloadItem struct {
	model.Model
	Name    string        `json:"name" cosy:"all:omitempty"`
	Note    string        `json:"note" cosy:"all:omitempty" gorm:"default:'from the database'"`
	Level   int           `json:"level" cosy:"all:omitempty"`
	GroupID *model.IDType `json:"group_id" cosy:"all:omitempty"`
	Group   *reloadGroup  `json:"group" cosy:"item:preload"`
}

type reloadLog struct {
	model.Model
	Text string `json:"text"`
}

// The answer of Create and Modify is the whole row, whatever the statement
// before was about, and so is what the hooks after it find in the database.
func TestCreateAndModifyAnswerWithTheWholeRow(t *testing.T) {
	sandbox.NewInstance("app.ini", "pgsql").
		RegisterModels(reloadItem{}, reloadGroup{}, reloadLog{}).
		Run(func(instance *sandbox.Instance) {
			db := model.UseDB(instance.Context())
			group := reloadGroup{Name: "g"}
			require.NoError(t, db.Create(&group).Error)
			table := db.NamingStrategy.TableName("reloadItem")

			setups := map[string]func(*Ctx[reloadItem]){
				"plain": func(*Ctx[reloadItem]) {},
				"table": func(c *Ctx[reloadItem]) { c.SetTable(table) },
				"alias": func(c *Ctx[reloadItem]) { c.SetTable(fmt.Sprintf("%q AS reload_items", table)) },
				"value set by a hook": func(c *Ctx[reloadItem]) {
					c.PrepareHook(func(ctx *Ctx[reloadItem]) { ctx.Tx = ctx.Tx.Set("request", "1") })
				},
				"condition set by a hook": func(c *Ctx[reloadItem]) {
					c.BeforeExecuteHook(func(ctx *Ctx[reloadItem]) { ctx.Tx = ctx.Tx.Where("level < ?", 100) })
				},
				"transaction and table": func(c *Ctx[reloadItem]) { c.SetTable(table).WithTransaction() },
			}
			core := func(c *gin.Context) *Ctx[reloadItem] {
				core := Core[reloadItem](c)
				setups[c.Query("setup")](core)
				return core.ExecutedHook(func(ctx *Ctx[reloadItem]) {
					if c.Query("setup") != "condition set by a hook" {
						ctx.Tx.Create(&reloadLog{Text: ctx.Model.Name})
					}
				})
			}
			r := router.GetEngine()
			r.POST("/reload", func(c *gin.Context) { core(c).Create() })
			r.POST("/reload/:id", func(c *gin.Context) { core(c).Modify() })

			for setup := range setups {
				t.Run(setup, func(t *testing.T) {
					require.NoError(t, db.Where("1 = 1").Delete(&reloadLog{}).Error)
					query := "?setup=" + url.QueryEscape(setup)
					resp, err := instance.GetClient().Post("/reload"+query, gin.H{"name": "new", "level": 3, "group_id": group.ID})
					require.NoError(t, err)
					require.Equal(t, http.StatusOK, resp.StatusCode, resp.BodyText())
					var created reloadItem
					require.NoError(t, resp.To(&created))
					assert.Equal(t, "from the database", created.Note)
					require.NotNil(t, created.Group)
					assert.Equal(t, "g", created.Group.Name)

					resp, err = instance.GetClient().Post(fmt.Sprintf("/reload/%v", created.ID)+query, gin.H{"name": "changed"})
					require.NoError(t, err)
					require.Equal(t, http.StatusOK, resp.StatusCode, resp.BodyText())
					var changed reloadItem
					require.NoError(t, resp.To(&changed))
					assert.Equal(t, created.ID, changed.ID)
					assert.Equal(t, "changed", changed.Name)
					assert.Equal(t, 3, changed.Level)
					assert.Equal(t, "from the database", changed.Note)
					assert.True(t, created.CreatedAt.Equal(changed.CreatedAt))
					require.NotNil(t, changed.Group)
					assert.Equal(t, "g", changed.Group.Name)

					if setup != "condition set by a hook" {
						var texts []string
						require.NoError(t, db.Model(&reloadLog{}).Pluck("text", &texts).Error)
						assert.ElementsMatch(t, []string{"new", "changed"}, texts)
					}
				})
			}
		})
}
