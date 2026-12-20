package cosy

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestUpdateOrder(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		pool, err := items.db.DB()
		require.NoError(t, err)
		a, b, foreign := items.create(1, "a"), items.create(1, "b"), items.create(2, "foreign")
		reset := func() {
			for id, order := range map[string]int{a: 1, b: 2, foreign: 3} {
				require.NoError(t, items.db.Model(&TenantItem{}).Where("id = ?", id).Update("order_id", order).Error)
			}
		}
		orders := func() [3]int {
			var got [3]int
			for i, id := range []string{a, b, foreign} {
				var item TenantItem
				require.NoError(t, items.db.First(&item, "id = ?", id).Error)
				got[i] = item.OrderID
			}
			return got
		}
		unchanged := [3]int{1, 2, 3}
		plain := (*tenantCore).UpdateOrder
		scoped := func(core *tenantCore) { core.GormScope(tenantScope).UpdateOrder() }

		for name, tt := range map[string]struct {
			handle func(core *tenantCore)
			body   gin.H
			status int
			orders [3]int
		}{
			"move b before a":  {plain, gin.H{"target_id": b, "direction": 1, "affected_ids": []string{a}}, http.StatusOK, [3]int{2, 1, 3}},
			"nothing affected": {plain, gin.H{"target_id": b, "direction": 1, "affected_ids": []string{}}, http.StatusOK, unchanged},
			"within the scope": {scoped, gin.H{"target_id": b, "direction": 1, "affected_ids": []string{a}}, http.StatusOK, [3]int{2, 1, 3}},
			"a target outside the scope": {scoped, gin.H{"target_id": foreign, "direction": 1, "affected_ids": []string{}},
				http.StatusOK, unchanged},
			"affected ids outside the scope": {scoped, gin.H{"target_id": b, "direction": 1, "affected_ids": []string{a, foreign}},
				http.StatusOK, [3]int{2, 0, 3}},
			"a scope from a hook": {func(core *tenantCore) {
				core.PrepareHook(func(ctx *tenantCore) { ctx.GormScope(tenantScope) }).UpdateOrder()
			}, gin.H{"target_id": b, "direction": 1, "affected_ids": []string{foreign}}, http.StatusOK, [3]int{1, 1, 3}},
			"in a transaction of the caller": {func(core *tenantCore) { core.WithTransaction().UpdateOrder() },
				gin.H{"target_id": b, "direction": 1, "affected_ids": []string{a}}, http.StatusOK, [3]int{2, 1, 3}},
			"a broken body in a transaction": {func(core *tenantCore) { core.WithTransaction().UpdateOrder() },
				gin.H{"target_id": b, "direction": 5}, http.StatusNotAcceptable, unchanged},
			"no target": {plain, gin.H{"direction": 1, "affected_ids": []string{a}}, http.StatusNotAcceptable, unchanged},
			"a target that is no id": {plain, gin.H{"target_id": []string{a, b}, "direction": 1, "affected_ids": []string{}},
				http.StatusNotAcceptable, unchanged},
			"an affected id that is no id": {plain, gin.H{"target_id": b, "direction": 1, "affected_ids": []any{a, gin.H{"x": 1}}},
				http.StatusNotAcceptable, unchanged},
			"too many affected ids": {plain, gin.H{"target_id": b, "direction": 1,
				"affected_ids": strings.Split(strings.Repeat("1,", maxBatchIDs)+"1", ",")}, http.StatusNotAcceptable, unchanged},
			"the second update fails": {func(core *tenantCore) {
				updates := 0
				core.GormScope(func(tx *gorm.DB) *gorm.DB {
					if updates++; updates == 2 {
						return tx.Where("no_such_column = 1")
					}
					return tx
				}).UpdateOrder()
			}, gin.H{"target_id": b, "direction": 1, "affected_ids": []string{a}}, http.StatusInternalServerError, unchanged},
		} {
			items.Run(name, func(t *testing.T) {
				reset()
				inUse := pool.Stats().InUse
				items.handle = tt.handle
				resp := items.request(http.MethodPost, "/items", tt.body)
				assert.Equal(t, tt.status, resp.StatusCode, resp.BodyText())
				if !assert.LessOrEqual(t, pool.Stats().InUse, inUse, "the connection was not returned") {
					// or the cleanup of the sandbox waits for the open transaction
					_ = pool.Close()
					t.FailNow()
				}
				assert.Equal(t, tt.orders, orders())
			})
		}
	})
}
