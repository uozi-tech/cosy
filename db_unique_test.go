package cosy

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/sandbox"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type uniqueItem struct {
	model.Model
	Email  string `json:"email" cosy:"all:omitempty" gorm:"column:email_address;type:varchar(64);uniqueIndex"`
	Tenant string `json:"tenant" cosy:"all:omitempty" gorm:"type:varchar(64);uniqueIndex:idx_unique_item_name"`
	Name   string `json:"name" cosy:"all:omitempty" gorm:"type:varchar(64);uniqueIndex:idx_unique_item_name"`
	Slug   string `json:"slug" cosy:"all:omitempty" gorm:"type:varchar(64);uniqueIndex:idx_unique_item_slug,where:deleted_at IS NULL"`
	Owner  int    `json:"-" gorm:"uniqueIndex:idx_unique_item_owner"`
	Title  string `json:"title" cosy:"all:omitempty" gorm:"type:varchar(64);uniqueIndex:idx_unique_item_owner"`
	Level  int    `json:"level" cosy:"add:omitempty,db_unique;update:omitempty"`
}

func TestUniqueIndexesOfCreateAndModify(t *testing.T) {
	sandbox.NewInstance("app.ini", "pgsql").
		RegisterModels(uniqueItem{}).
		Run(func(instance *sandbox.Instance) {
			db := model.UseDB(instance.Context())
			var beforeExecute func(*Ctx[uniqueItem])
			hook := func(c *Ctx[uniqueItem]) {
				c.BeforeExecuteHook(func(ctx *Ctx[uniqueItem]) {
					if beforeExecute != nil {
						beforeExecute(ctx)
					}
				})
				if c.Query("transaction") != "" {
					c.WithTransaction()
				}
			}
			api := Api[uniqueItem]("items")
			api.CreateHook(hook)
			api.ModifyHook(hook)
			api.InitRouter(router.GetEngine().Group("/"))

			owner := 0
			insert := func(item uniqueItem) uniqueItem {
				owner++
				item.Owner = owner
				fill := func(text *string) {
					if *text == "" {
						*text = fmt.Sprint("free ", owner)
					}
				}
				fill(&item.Email)
				fill(&item.Name)
				fill(&item.Slug)
				require.NoError(t, db.Create(&item).Error)
				return item
			}
			first := insert(uniqueItem{Email: "a@x", Tenant: "t1", Name: "n1", Slug: "s1", Level: 7})
			second := insert(uniqueItem{Email: "b@x", Tenant: "t2", Name: "n2", Slug: "s2"})
			deleted := insert(uniqueItem{Slug: "deleted"})
			require.NoError(t, db.Delete(&deleted).Error)

			send := func(path string, body gin.H, status int, conflicts ...string) {
				t.Helper()
				resp, err := instance.GetClient().Post(path, body)
				require.NoError(t, err)
				require.Equal(t, status, resp.StatusCode, resp.BodyText())
				if len(conflicts) == 0 {
					return
				}
				var answer ValidateError
				require.NoError(t, resp.To(&answer))
				want := make(map[string]any)
				for _, conflict := range conflicts {
					want[conflict] = "db_unique"
				}
				assert.Equal(t, want, answer.Errors)
				assert.Equal(t, "validate", answer.Scope)
			}
			firstPath, secondPath := fmt.Sprintf("/items/%v", first.ID), fmt.Sprintf("/items/%v", second.ID)

			// Columns that are unique together
			send("/items", gin.H{"email": "c@x", "tenant": "t1", "name": "n1"}, http.StatusNotAcceptable, "tenant", "name")
			send("/items", gin.H{"email": "c@x", "tenant": "t1", "name": "n2", "slug": "s3"}, http.StatusOK)
			send(secondPath, gin.H{"tenant": "t2", "name": "n2"}, http.StatusOK)
			send(secondPath, gin.H{"tenant": "t1"}, http.StatusNotAcceptable, "tenant")
			send(firstPath, gin.H{"email": "a@x", "name": "n2"}, http.StatusNotAcceptable, "name")
			send(firstPath, gin.H{"email": "b@x", "tenant": "t1"}, http.StatusNotAcceptable, "email")

			// A rule that contains db_unique, sent as another type
			send("/items", gin.H{"level": "7"}, http.StatusNotAcceptable, "level")

			// Not checked before the write
			send(secondPath, gin.H{"slug": "deleted"}, http.StatusOK)
			send(secondPath, gin.H{"slug": "s1"}, http.StatusNotAcceptable, "slug")

			// Taken after the check
			for _, query := range []string{"", "?transaction=1"} {
				take := func(item uniqueItem) func(*Ctx[uniqueItem]) {
					return func(*Ctx[uniqueItem]) { insert(item) }
				}
				beforeExecute = take(uniqueItem{Email: "race" + query})
				send("/items"+query, gin.H{"email": "race" + query, "title": "t" + query}, http.StatusNotAcceptable, "email")
				beforeExecute = take(uniqueItem{Tenant: "race", Name: "race" + query})
				send(firstPath+query, gin.H{"tenant": "race", "name": "race" + query}, http.StatusNotAcceptable, "tenant", "name")
				beforeExecute = nil
			}

			// The other column is set by a hook, and an index the client has no
			// part in is not its mistake
			beforeExecute = func(ctx *Ctx[uniqueItem]) {
				ctx.Model.Owner = 1
				ctx.AddSelectedFields("owner")
			}
			send(secondPath, gin.H{"title": ""}, http.StatusNotAcceptable, "title")
			send(secondPath, gin.H{"email": "b@x"}, http.StatusInternalServerError)
			beforeExecute = nil

			var kept uniqueItem
			require.NoError(t, db.First(&kept, "id = ?", first.ID).Error)
			assert.Equal(t, []string{"a@x", "t1", "n1", "s1"}, []string{kept.Email, kept.Tenant, kept.Name, kept.Slug})
		})
}

func TestViolatedUniqueOnSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&uniqueItem{}))
	require.NoError(t, db.Create(&uniqueItem{Tenant: "t", Name: "n"}).Error)

	context, _ := newJSONTestContext(t, http.MethodPost, "/items", `{}`)
	core := Core[uniqueItem](context)
	core.Tx = db
	core.Payload = map[string]any{"tenant": "t", "name": "n", "title": ""}
	err = db.Create(&uniqueItem{Email: "other", Tenant: "t", Name: "n", Slug: "other", Owner: 2}).Error
	require.Error(t, err)
	assert.Equal(t, gin.H{"tenant": "db_unique", "name": "db_unique"}, core.violatedUnique(err))

	assert.Empty(t, core.violatedUnique(db.Exec("SELECT * FROM missing").Error))
	assert.Empty(t, core.violatedUnique(gorm.ErrDuplicatedKey))
}
