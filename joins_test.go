package cosy

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/uozi-tech/cosy/settings"
)

// A joined table may have an id and other columns of the same name, here it is
// the same table once more.
func TestQueriesWithJoinsNameTheirColumns(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		table := settings.DataBaseSettings.TablePrefix + "tenant_items"
		names := map[string]string{}
		for _, name := range []string{"a", "b", "c"} {
			names[items.create(1, name)] = name
		}
		// the ids of cuid2 are in no particular order
		ids := slices.Sorted(maps.Keys(names))
		byID := []string{names[ids[0]], names[ids[1]], names[ids[2]]}
		join := "JOIN \"" + table + "\" AS other ON other.name = 'a'"

		list := func(t *testing.T, query string) []string {
			return listNames(t, items.request(http.MethodGet, "/items"+query, nil))
		}
		for name, core := range map[string]func(core *tenantCore) *tenantCore{
			"join":                      func(core *tenantCore) *tenantCore { return core.SetJoins(join) },
			"join and a named item key": func(core *tenantCore) *tenantCore { return core.SetJoins(join).SetItemKey("\"" + table + "\".id") },
			"no join":                   func(core *tenantCore) *tenantCore { return core },
		} {
			items.Run(name, func(t *testing.T) {
				items.handle = func(ctx *tenantCore) { core(ctx).PagingList() }
				assert.Equal(t, []string{byID[2], byID[1], byID[0]}, list(t, ""))
				assert.Equal(t, byID, list(t, "?order=asc"))
				assert.Equal(t, []string{"a", "b", "c"}, list(t, "?sort_by=name&order=asc"))
				assert.Equal(t, []string{byID[2], byID[0]}, list(t, "?id[]="+ids[0]+"&id[]="+ids[2]))

				items.handle = func(ctx *tenantCore) { core(ctx).Get() }
				resp := items.request(http.MethodGet, "/items/"+ids[1], nil)
				assert.Equal(t, http.StatusOK, resp.StatusCode, resp.BodyText())
				assert.Contains(t, resp.BodyText(), `"name":"`+byID[1]+`"`)
			})
		}
	})
}
