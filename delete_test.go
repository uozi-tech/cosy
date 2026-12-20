package cosy

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/settings"
	"gorm.io/gorm"
)

// Scopes decide whose records a request may touch, wherever they are registered.
func TestGormScopeLimitsDestroyAndRecover(t *testing.T) {
	scopes := map[string]func(tx *gorm.DB) *gorm.DB{
		"plain": tenantScope,
		"that drops the result": func(tx *gorm.DB) *gorm.DB {
			tx.Where("tenant_id = ?", 1)
			return tx
		},
		"in a new session": func(tx *gorm.DB) *gorm.DB {
			return tx.Session(&gorm.Session{}).Where("tenant_id = ?", 1)
		},
	}
	registrations := map[string]func(core *tenantCore, scope func(tx *gorm.DB) *gorm.DB){
		"on the core": func(core *tenantCore, scope func(tx *gorm.DB) *gorm.DB) { core.GormScope(scope) },
		"in a prepare hook": func(core *tenantCore, scope func(tx *gorm.DB) *gorm.DB) {
			core.PrepareHook(func(ctx *tenantCore) { ctx.GormScope(scope) })
		},
		"in a before execute hook": func(core *tenantCore, scope func(tx *gorm.DB) *gorm.DB) {
			core.BeforeExecuteHook(func(ctx *tenantCore) { ctx.GormScope(scope) })
		},
	}
	actions := map[string]struct {
		run           func(core *tenantCore)
		before, after string
	}{
		"destroy":            {(*tenantCore).Destroy, "live", "trash"},
		"permanently delete": {(*tenantCore).PermanentlyDelete, "trash", "gone"},
		"recover":            {(*tenantCore).Recover, "trash", "live"},
	}

	withTenantItems(t, func(items *tenantItems) {
		for actionName, action := range actions {
			for registrationName, register := range registrations {
				for scopeName, scope := range scopes {
					items.Run(actionName+" with a scope "+scopeName+" "+registrationName, func(t *testing.T) {
						var executed, beforeExecute int
						items.handle = func(core *tenantCore) {
							register(core, scope)
							core.BeforeExecuteHook(func(*tenantCore) { beforeExecute++ }).
								ExecutedHook(func(*tenantCore) { executed++ })
							action.run(core)
						}
						own, foreign := items.create(1, "own"), items.create(2, "foreign")
						if action.before == "trash" {
							items.trash(own)
							items.trash(foreign)
						}

						assert.Equal(t, http.StatusNotFound, items.request(http.MethodPost, "/items/"+foreign, nil).StatusCode)
						assert.Equal(t, action.before, items.state(foreign))
						assert.Zero(t, executed, "nothing was executed")
						if registrationName != "in a before execute hook" {
							assert.Zero(t, beforeExecute, "a hook must not act on the record of another tenant")
						}

						assert.Equal(t, http.StatusNoContent, items.request(http.MethodPost, "/items/"+own, nil).StatusCode)
						assert.Equal(t, action.after, items.state(own))
						assert.Equal(t, 1, executed)
					})
				}
			}
		}
	})
}

func TestApiScopesInHooksLimitDestroyAndRecover(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		api := Api[TenantItem]("api_items")
		limit := func(ctx *tenantCore) { ctx.GormScope(tenantScope) }
		api.DestroyHook(limit)
		api.RecoverHook(limit)
		api.InitRouter(router.GetEngine().Group("/"))
		own, foreign := items.create(1, "own"), items.create(2, "foreign")

		assert.Equal(t, http.StatusNotFound, items.request(http.MethodDelete, "/api_items/"+foreign, nil).StatusCode)
		assert.Equal(t, "live", items.state(foreign))
		assert.Equal(t, http.StatusNoContent, items.request(http.MethodDelete, "/api_items/"+own, nil).StatusCode)
		assert.Equal(t, "trash", items.state(own))

		items.trash(foreign)
		assert.Equal(t, http.StatusNotFound, items.request(http.MethodPatch, "/api_items/"+foreign, nil).StatusCode)
		assert.Equal(t, "trash", items.state(foreign))
		assert.Equal(t, http.StatusNoContent, items.request(http.MethodPatch, "/api_items/"+own, nil).StatusCode)
		assert.Equal(t, "live", items.state(own))
	})
}

// Hooks decide by the record, so it has to be there before they run.
func TestPrepareHookSeesTheRecord(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		var seen string
		id := items.create(1, "protected")

		items.handle = func(core *tenantCore) {
			core.PrepareHook(func(ctx *tenantCore) { seen = ctx.OriginModel.Name }).Destroy()
		}
		assert.Equal(t, http.StatusNoContent, items.request(http.MethodDelete, "/items/"+id, nil).StatusCode)
		assert.Equal(t, "protected", seen)

		items.handle = func(core *tenantCore) {
			core.PrepareHook(func(ctx *tenantCore) { seen = "again " + ctx.Model.Name }).Recover()
		}
		assert.Equal(t, http.StatusNoContent, items.request(http.MethodPatch, "/items/"+id, nil).StatusCode)
		assert.Equal(t, "again protected", seen)
	})
}

// The conditions of the action must not leak into what an executed hook does,
// nor those of one query of the hook into the next.
func TestExecutedHookGetsACleanTx(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		require.NoError(t, items.db.AutoMigrate(&TxItem{}))
		for name, tt := range map[string]struct {
			action func(core *tenantCore)
			before string
		}{
			"destroy":                  {(*tenantCore).Destroy, "live"},
			"permanently delete":       {(*tenantCore).PermanentlyDelete, "live"},
			"recover":                  {(*tenantCore).Recover, "trash"},
			"batch destroy":            {(*tenantCore).BatchDestroy, "live"},
			"permanently batch delete": {(*tenantCore).PermanentlyBatchDelete, "live"},
			"batch recover":            {(*tenantCore).BatchRecover, "trash"},
		} {
			items.Run(name, func(t *testing.T) {
				items.handle = func(core *tenantCore) {
					core.WithTransaction().GormScope(tenantScope).ExecutedHook(func(ctx *tenantCore) {
						assert.NoError(t, ctx.Tx.Create(&TxItem{Name: name}).Error)
						assert.NoError(t, ctx.Tx.Model(&TenantItem{}).Where("tenant_id = ?", 2).Update("name", name).Error)
					})
					tt.action(core)
				}
				foreign, id := items.create(2, "foreign"), items.create(1, "item")
				if tt.before == "trash" {
					items.trash(id)
				}
				resp := items.request(http.MethodPost, "/items/"+id, gin.H{"ids": []string{id}})
				require.Equal(t, http.StatusNoContent, resp.StatusCode, resp.BodyText())

				var log TxItem
				require.NoError(t, items.db.Take(&log, "name = ?", name).Error)
				var updated TenantItem
				require.NoError(t, items.db.Take(&updated, "id = ?", foreign).Error)
				assert.Equal(t, name, updated.Name)
			})
		}
	})
}

func TestDestroyAndRecoverUseTheTableOfSetTable(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		archive := settings.DataBaseSettings.TablePrefix + "archive"
		require.NoError(t, items.db.Table(archive).AutoMigrate(&TenantItem{}))
		id := items.create(1, "item")
		var item TenantItem
		require.NoError(t, items.db.First(&item, "id = ?", id).Error)
		require.NoError(t, items.db.Table(archive).Create(&item).Error)
		archived := func(where string) int64 {
			var count int64
			require.NoError(t, items.db.Unscoped().Table(archive).Where("id = ?", id).Where(where).Count(&count).Error)
			return count
		}

		run := func(action func(core *tenantCore), id string) int {
			items.handle = func(core *tenantCore) { action(core.SetTable(archive)) }
			return items.request(http.MethodPost, "/items/"+id, nil).StatusCode
		}
		assert.Equal(t, http.StatusNoContent, run((*tenantCore).Destroy, id))
		assert.EqualValues(t, 1, archived("deleted_at IS NOT NULL"))
		assert.Equal(t, http.StatusNotFound, run((*tenantCore).Destroy, id), "it is in the trash already")
		assert.Equal(t, http.StatusNoContent, run((*tenantCore).Recover, id))
		assert.EqualValues(t, 1, archived("deleted_at IS NULL"))
		assert.Equal(t, http.StatusNoContent, run((*tenantCore).PermanentlyDelete, id))
		assert.Zero(t, archived("1 = 1"))
		assert.Equal(t, "live", items.state(id), "the table of the model is another one")
	})
}

// A hook may take ids away. With none left, only the scope remained as the
// condition and everything in it was deleted.
func TestBatchWithoutIDsTouchesNothing(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		for name, action := range map[string]func(core *tenantCore){
			"destroy":            (*tenantCore).BatchDestroy,
			"permanently delete": (*tenantCore).PermanentlyBatchDelete,
		} {
			items.Run(name, func(t *testing.T) {
				items.handle = func(core *tenantCore) {
					core.GormScope(tenantScope).BeforeExecuteHook(func(ctx *tenantCore) { ctx.BatchEffectedIDs = nil })
					action(core)
				}
				first, second := items.create(1, "first"), items.create(1, "second")
				resp := items.request(http.MethodDelete, "/items", gin.H{"ids": []string{first}})
				assert.Equal(t, http.StatusNoContent, resp.StatusCode, resp.BodyText())
				assert.Equal(t, "live", items.state(first))
				assert.Equal(t, "live", items.state(second))
			})
		}
	})
}
