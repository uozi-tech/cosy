package cosy

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/spf13/cast"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/sandbox"
	"gorm.io/gorm"
)

// TenantItem belongs to a tenant. A request acts for tenant 1.
type TenantItem struct {
	model.Model
	TenantID int    `json:"tenant_id"`
	Name     string `json:"name"`
	OrderID  int    `json:"order_id"`
}

func tenantScope(tx *gorm.DB) *gorm.DB { return tx.Where("tenant_id = ?", 1) }

type tenantItems struct {
	*testing.T
	db      *gorm.DB
	request func(method, path string, body gin.H) *sandbox.Response
	handle  func(ctx *Ctx[TenantItem])
}

type tenantCore = Ctx[TenantItem]

// withTenantItems runs a test with the table of TenantItem. Every request to
// /items and /items/:id reaches handle.
func withTenantItems(t *testing.T, test func(t *tenantItems)) {
	t.Helper()
	sandbox.NewInstance("app.ini", "pgsql").RegisterModels(TenantItem{}).Run(func(instance *sandbox.Instance) {
		items := &tenantItems{T: t, db: model.UseDB(context.Background())}
		items.request = func(method, path string, body gin.H) *sandbox.Response {
			t.Helper()
			var payload any
			if body != nil {
				payload = body
			}
			resp, err := instance.GetClient().Request(method, path, payload)
			require.NoError(t, err)
			return resp
		}
		run := func(c *gin.Context) { items.handle(Core[TenantItem](c)) }
		router.GetEngine().Any("/items", run)
		router.GetEngine().Any("/items/:id", run)
		test(items)
	})
}

func (t *tenantItems) create(tenantID int, name string) string {
	t.Helper()
	item := TenantItem{TenantID: tenantID, Name: name}
	require.NoError(t, t.db.Create(&item).Error)
	return cast.ToString(item.ID)
}

func (t *tenantItems) trash(id string) {
	t.Helper()
	require.NoError(t, t.db.Delete(&TenantItem{}, "id = ?", id).Error)
}

// state tells whether the record is live, in the trash or gone.
func (t *tenantItems) state(id string) string {
	t.Helper()
	var items []TenantItem
	require.NoError(t, t.db.Unscoped().Find(&items, "id = ?", id).Error)
	switch {
	case len(items) == 0:
		return "gone"
	case items[0].DeletedAt != nil && items[0].DeletedAt.Valid:
		return "trash"
	default:
		return "live"
	}
}

// listNames returns the names in a list response.
func listNames(t *testing.T, resp *sandbox.Response) []string {
	t.Helper()
	var list struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.BodyText())
	require.NoError(t, resp.To(&list))
	names := []string{}
	for _, item := range list.Data {
		names = append(names, item.Name)
	}
	return names
}
