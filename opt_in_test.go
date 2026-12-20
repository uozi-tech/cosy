package cosy

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/uozi-tech/cosy/router"
)

func TestPermanentParameterNeedsOptIn(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		for name, tt := range map[string]struct {
			handle        func(core *tenantCore)
			before, after string
			status        int
		}{
			"destroy moves to the trash":         {(*tenantCore).Destroy, "live", "trash", http.StatusNoContent},
			"destroy does not empty the trash":   {(*tenantCore).Destroy, "trash", "trash", http.StatusNotFound},
			"allowed destroy":                    {func(core *tenantCore) { core.AllowPermanentDelete().Destroy() }, "live", "gone", http.StatusNoContent},
			"allowed destroy of trash":           {func(core *tenantCore) { core.AllowPermanentDelete().Destroy() }, "trash", "gone", http.StatusNoContent},
			"batch destroy moves to the trash":   {(*tenantCore).BatchDestroy, "live", "trash", http.StatusNoContent},
			"batch destroy leaves the trash":     {(*tenantCore).BatchDestroy, "trash", "trash", http.StatusNoContent},
			"allowed batch destroy":              {func(core *tenantCore) { core.AllowPermanentDelete().BatchDestroy() }, "trash", "gone", http.StatusNoContent},
			"permanently delete needs no opt-in": {(*tenantCore).PermanentlyDelete, "trash", "gone", http.StatusNoContent},
			"permanently batch delete neither":   {(*tenantCore).PermanentlyBatchDelete, "live", "gone", http.StatusNoContent},
		} {
			items.Run(name, func(t *testing.T) {
				items.handle = tt.handle
				id := items.create(1, "item")
				if tt.before == "trash" {
					items.trash(id)
				}
				resp := items.request(http.MethodDelete, "/items/"+id+"?permanent=true", gin.H{"ids": []string{id}})
				assert.Equal(t, tt.status, resp.StatusCode, resp.BodyText())
				assert.Equal(t, tt.after, items.state(id))
			})
		}

		items.Run("allowed without the parameter", func(t *testing.T) {
			items.handle = func(core *tenantCore) { core.AllowPermanentDelete().Destroy() }
			id := items.create(1, "item")
			assert.Equal(t, http.StatusNoContent, items.request(http.MethodDelete, "/items/"+id, nil).StatusCode)
			assert.Equal(t, "trash", items.state(id))
		})
	})
}

func TestTrashParameterNeedsOptIn(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		items.create(1, "live")
		items.trash(items.create(1, "trashed"))

		for name, tt := range map[string]struct {
			handle func(core *tenantCore)
			names  []string
		}{
			"paging list":         {(*tenantCore).PagingList, []string{"live"}},
			"list":                {(*tenantCore).List, []string{"live"}},
			"allowed paging list": {func(core *tenantCore) { core.AllowTrash().PagingList() }, []string{"trashed"}},
			"allowed list":        {func(core *tenantCore) { core.AllowTrash().List() }, []string{"trashed"}},
			"allowed in a hook": {func(core *tenantCore) {
				core.PrepareHook(func(ctx *tenantCore) { ctx.AllowTrash() }).PagingList()
			}, []string{"trashed"}},
		} {
			items.Run(name, func(t *testing.T) {
				items.handle = tt.handle
				assert.Equal(t, tt.names, listNames(t, items.request(http.MethodGet, "/items?trash=true", nil)))
				assert.Equal(t, []string{"live"}, listNames(t, items.request(http.MethodGet, "/items", nil)))
			})
		}
	})
}

func TestApiAllowsTrashAndPermanentDelete(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		g := router.GetEngine().Group("/")
		Api[TenantItem]("closed").InitRouter(g)
		Api[TenantItem]("open").AllowTrash().AllowPermanentDelete().InitRouter(g)
		items.create(1, "live")
		id := items.create(1, "trashed")
		items.trash(id)

		assert.Equal(t, []string{"live"}, listNames(t, items.request(http.MethodGet, "/closed?trash=true", nil)))
		assert.Equal(t, http.StatusNotFound, items.request(http.MethodDelete, "/closed/"+id+"?permanent=true", nil).StatusCode)
		assert.Equal(t, "trash", items.state(id))

		assert.Equal(t, []string{"trashed"}, listNames(t, items.request(http.MethodGet, "/open?trash=true", nil)))
		assert.Equal(t, http.StatusNoContent, items.request(http.MethodDelete, "/open/"+id+"?permanent=true", nil).StatusCode)
		assert.Equal(t, "gone", items.state(id))
	})
}
