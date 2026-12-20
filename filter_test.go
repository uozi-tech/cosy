package cosy

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/filter"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/sandbox"
	"gorm.io/gorm"
)

type orItem struct {
	model.Model
	TenantID int    `json:"tenant_id" cosy:"list:eq"`
	Name     string `json:"name" cosy:"list:or_eq"`
	Kind     string `json:"kind" cosy:"list:or_in"`
	Note     string `json:"longNote" cosy:"list:or_fussy"`
}

// The or_* filters widen each other, never what a scope or another filter lets
// through.
func TestOrFiltersStayWithinTheScope(t *testing.T) {
	sandbox.NewInstance("app.ini", "pgsql").RegisterModels(orItem{}).Run(func(instance *sandbox.Instance) {
		db := model.UseDB(t.Context())
		require.NoError(t, db.Create(&[]orItem{
			{TenantID: 1, Name: "a", Kind: "x", Note: "first"},
			{TenantID: 1, Name: "b", Kind: "y", Note: "second"},
			{TenantID: 1, Name: "c", Kind: "z", Note: "third"},
			{TenantID: 2, Name: "foreign", Kind: "x", Note: "first"},
		}).Error)
		scope := func(tx *gorm.DB) *gorm.DB { return tx.Where("tenant_id = ?", 1) }
		g := router.GetEngine().Group("/")
		api := Api[orItem]("by_tag")
		api.GetListHook(func(ctx *Ctx[orItem]) { ctx.GormScope(scope) })
		api.InitRouter(g)
		g.GET("/by_hand", func(c *gin.Context) {
			Core[orItem](c).GormScope(scope).GormScope(func(tx *gorm.DB) *gorm.DB {
				return filter.QueryToOrEqualSearch(c, tx, filter.Col("by_name", "name"), filter.Col("by_kind", "kind"))
			}).PagingList()
		})

		for query, want := range map[string][]string{
			"by_tag":                                    {"c", "b", "a"},
			"by_tag?name=foreign":                       {},
			"by_tag?kind[]=x&kind[]=y":                  {"b", "a"},
			"by_tag?longNote=first":                     {"a"},
			"by_tag?name=foreign&kind=y&longNote=first": {"b", "a"},
			"by_tag?name=c&kind=y":                      {"c", "b"},
			"by_tag?tenant_id=2&name=foreign":           {},
			"by_tag?tenant_id=2&name=foreign&kind=x":    {},
			"by_tag?name=&kind=&longNote=":              {"c", "b", "a"},
			"by_hand?by_name=foreign":                   {},
			"by_hand?by_name=foreign&by_kind=x":         {"a"},
			"by_hand":                                   {"c", "b", "a"},
		} {
			separator := "?"
			if strings.Contains(query, "?") {
				separator = "&"
			}
			resp, err := instance.GetClient().Get("/" + query + separator + "sort_by=name")
			require.NoError(t, err)
			assert.Equal(t, want, listNames(t, resp), query)
		}
	})
}

// %, _ and the escape character are text in a search.
func TestFuzzySearchTakesWildcardsLiterally(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		for _, name := range []string{"100%", "a_b", "acb", "wow!", `back\slash`} {
			items.create(1, name)
		}
		for name, handle := range map[string]func(core *tenantCore){
			"name":   func(core *tenantCore) { core.SetFussy("name").PagingList() },
			"name[]": func(core *tenantCore) { core.SetFussy("name").PagingList() },
			"search": func(core *tenantCore) { core.SetSearchFussyKeys("name").PagingList() },
			"or":     func(core *tenantCore) { core.SetOrFussy("name").PagingList() },
		} {
			items.handle = handle
			key := name
			if name == "or" {
				key = "name"
			}
			for value, want := range map[string][]string{
				"%": {"100%"}, "_": {"a_b"}, "!": {"wow!"}, `\`: {`back\slash`}, "A_B": {"a_b"}, "!%": {}, "cb": {"acb"},
			} {
				resp := items.request(http.MethodGet, "/items?"+url.Values{key: {value}}.Encode(), nil)
				assert.Equal(t, want, listNames(t, resp), "%s=%s", name, value)
			}
		}
	})
}
