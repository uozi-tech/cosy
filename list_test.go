package cosy

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/filter"
	"github.com/uozi-tech/cosy/model"
	"gorm.io/gorm"
)

// A database that fails looked like a table without rows.
func TestListReportsErrors(t *testing.T) {
	fail := func(tx *gorm.DB) *gorm.DB { return tx.Where("no_such_column = 1") }
	findAll := func(tx *gorm.DB) any {
		items := make([]TenantItem, 0)
		tx.Find(&items)
		return items
	}
	withTenantItems(t, func(items *tenantItems) {
		items.create(1, "item")
		for name, tt := range map[string]struct {
			handle func(core *tenantCore)
			status int
		}{
			"paging list":           {func(core *tenantCore) { core.GormScope(fail).PagingList() }, http.StatusInternalServerError},
			"list":                  {func(core *tenantCore) { core.GormScope(fail).List() }, http.StatusInternalServerError},
			"paging list with scan": {func(core *tenantCore) { core.GormScope(fail).SetScan(findAll).PagingList() }, http.StatusInternalServerError},
			"list with scan":        {func(core *tenantCore) { core.GormScope(fail).SetScan(findAll).List() }, http.StatusInternalServerError},
			"scan returns an error": {func(core *tenantCore) {
				core.SetScan(func(*gorm.DB) error { return WithHTTPStatus(NewError(1, "no"), http.StatusConflict) }).List()
			}, http.StatusConflict},
			"only the count fails": {func(core *tenantCore) {
				core.SetScan(func(tx *gorm.DB) any {
					data := findAll(tx)
					tx.Where("no_such_column = 1")
					return data
				}).PagingList()
			}, http.StatusInternalServerError},
			"scan has answered": {func(core *tenantCore) {
				core.SetScan(func(tx *gorm.DB) any {
					core.AbortWithError(WithHTTPStatus(NewError(1, "no"), http.StatusConflict))
					return tx.Where("no_such_column = 1").Find(&[]TenantItem{}).Error
				}).PagingList()
			}, http.StatusConflict},
			"a transaction": {func(core *tenantCore) { core.WithTransaction().GormScope(fail).PagingList() }, http.StatusInternalServerError},
		} {
			items.Run(name, func(t *testing.T) {
				executed := false
				items.handle = func(core *tenantCore) {
					core.ExecutedHook(func(*tenantCore) { executed = true })
					tt.handle(core)
				}
				resp := items.request(http.MethodGet, "/items", nil)
				assert.Equal(t, tt.status, resp.StatusCode, resp.BodyText())
				var body Error
				assert.NoError(t, resp.To(&body), "one response: %s", resp.BodyText())
				assert.False(t, executed)
			})
		}

		// These return the data only.
		for name, list := range map[string]func(core *tenantCore) any{
			"list all data":    func(core *tenantCore) any { return core.ListAllData() },
			"paging list data": func(core *tenantCore) any { return core.PagingListData() },
		} {
			items.Run(name, func(t *testing.T) {
				items.handle = func(core *tenantCore) {
					list(core.GormScope(fail))
					assert.Len(t, core.Errors, 1)
					core.JSON(http.StatusOK, nil)
				}
				assert.Equal(t, http.StatusOK, items.request(http.MethodGet, "/items", nil).StatusCode)
			})
		}
	})
}

// PostgreSQL reports a value that does not fit the column, which is the
// client's mistake.
func TestListAnswersABadFilterValue(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		items.create(1, "item")
		items.handle = func(core *tenantCore) {
			core.SetEqual("tenant_id").SetIn("order_id").SetBetween("created_at").SetFussy("name").PagingList()
		}
		for _, query := range []string{"tenant_id=abc", "order_id[]=x", "tenant_id=99999999999999999999",
			"created_at[]=yesterday&created_at[]=x", "order_id[]=1" + strings.Repeat("&order_id[]=1", filter.MaxValues),
			"id[]=1" + strings.Repeat("&id[]=1", filter.MaxValues),
			"name[]=a" + strings.Repeat("&name[]=a", filter.MaxFuzzyValues)} {
			resp := items.request(http.MethodGet, "/items?"+query, nil)
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "%.60s: %s", query, resp.BodyText())
			assert.NotContains(t, resp.BodyText(), "SQLSTATE")
		}
		assert.Equal(t, []string{"item"}, listNames(t, items.request(http.MethodGet, "/items?tenant_id=1", nil)))
	})
}

// A scope that returns another *gorm.DB used to be ignored by lists.
func TestListUsesWhatAScopeReturns(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		items.create(1, "own")
		items.create(2, "foreign")
		for name, scope := range map[string]func(tx *gorm.DB) *gorm.DB{
			"new session":       func(tx *gorm.DB) *gorm.DB { return tx.Session(&gorm.Session{}).Where("tenant_id = ?", 1) },
			"debug":             func(tx *gorm.DB) *gorm.DB { return tx.Debug().Where("tenant_id = ?", 1) },
			"last is a session": func(tx *gorm.DB) *gorm.DB { return tx.Where("tenant_id = ?", 1).Session(&gorm.Session{}) },
			"dropped result": func(tx *gorm.DB) *gorm.DB {
				tx.Where("tenant_id = ?", 1)
				return tx
			},
		} {
			for action, list := range map[string]func(core *tenantCore){
				"paging list":             (*tenantCore).PagingList,
				"paging list in no order": func(core *tenantCore) { core.WithoutSortOrder().PagingList() },
				"list":                    (*tenantCore).List,
			} {
				items.Run(action+" "+name, func(t *testing.T) {
					items.handle = func(core *tenantCore) { list(core.GormScope(scope)) }
					resp := items.request(http.MethodGet, "/items", nil)
					assert.Equal(t, []string{"own"}, listNames(t, resp))
					var page model.DataList
					require.NoError(t, resp.To(&page))
					if action != "list" {
						assert.EqualValues(t, 1, page.Pagination.Total)
					}
				})
			}
		}
	})
}

func TestListErrorKeepsTheCause(t *testing.T) {
	err := listError(filter.ErrTooManyValues)
	assert.ErrorIs(t, err, filter.ErrTooManyValues)
	plain := errors.New("connection refused")
	assert.Equal(t, plain, listError(plain))
}
