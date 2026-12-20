package cosy

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/uozi-tech/cosy/settings"
	"gorm.io/gorm"
)

func TestGetWithScanReadsTheRecordOfThePath(t *testing.T) {
	type row struct {
		Name  string `json:"name"`
		Extra string `json:"extra"` // not a column
	}
	withTenantItems(t, func(items *tenantItems) {
		table := settings.DataBaseSettings.TablePrefix + "tenant_items"
		items.create(1, "other")
		id := items.create(1, "wanted")
		trashed := items.create(1, "trashed")
		items.trash(trashed)

		scan := func(tx *gorm.DB) []row {
			rows := make([]row, 0)
			tx.Scan(&rows)
			return rows
		}
		find := func(tx *gorm.DB) any {
			var item struct {
				TenantItem
				Extra string `json:"extra"`
			}
			if err := tx.First(&item).Error; err != nil {
				return err
			}
			return []row{{Name: item.Name}}
		}
		scanJoined := func(tx *gorm.DB) any { return scan(tx.Select("item.*")) }
		withTrash := func(tx *gorm.DB) any { return scan(tx.Unscoped()) }
		join := "JOIN \"" + table + "\" AS other ON other.name = 'other'"

		for name, tt := range map[string]struct {
			handle func(core *tenantCore)
			id     string
			status int
			names  []string
		}{
			"scan": {func(core *tenantCore) { core.SetTable(table).SetScan(scan).Get() }, id, http.StatusOK, []string{"wanted"}},
			"scan with a join": {func(core *tenantCore) {
				core.SetTable("\"" + table + "\" AS item").SetItemKey("item.id").SetJoins(join).SetScan(scanJoined).Get()
			}, id, http.StatusOK, []string{"wanted"}},
			"scan with an alias": {func(core *tenantCore) {
				core.SetTable("(?) AS item", items.db.Model(&TenantItem{})).SetScan(scan).Get()
			}, id, http.StatusOK, []string{"wanted"}},
			"scan of trash": {func(core *tenantCore) { core.SetTable(table).SetScan(scan).Get() }, trashed, http.StatusOK, []string{}},
			"scan of trash on purpose": {func(core *tenantCore) { core.SetTable(table).SetScan(withTrash).Get() }, trashed,
				http.StatusOK, []string{"trashed"}},
			"scan of the id zero": {func(core *tenantCore) { core.SetTable(table).SetScan(scan).Get() }, "0", http.StatusOK, []string{}},
			"first":               {func(core *tenantCore) { core.SetTable(table).SetScan(find).Get() }, id, http.StatusOK, []string{"wanted"}},
			"first of trash":      {func(core *tenantCore) { core.SetTable(table).SetScan(find).Get() }, trashed, http.StatusNotFound, nil},
		} {
			items.Run(name, func(t *testing.T) {
				items.handle = tt.handle
				resp := items.request(http.MethodGet, "/items/"+tt.id, nil)
				assert.Equal(t, tt.status, resp.StatusCode, resp.BodyText())
				if tt.status != http.StatusOK {
					return
				}
				var rows []row
				assert.NoError(t, resp.To(&rows))
				names := []string{}
				for _, row := range rows {
					names = append(names, row.Name)
				}
				assert.Equal(t, tt.names, names)
			})
		}

		items.Run("a route without an id", func(t *testing.T) {
			items.handle = func(core *tenantCore) { core.SetTable(table).SetScan(scan).Get() }
			var rows []row
			assert.NoError(t, items.request(http.MethodGet, "/items", nil).To(&rows))
			assert.Len(t, rows, 3, "the scan function selects on its own")
		})
		items.Run("an id from a hook", func(t *testing.T) {
			items.handle = func(core *tenantCore) {
				core.SetTable(table).PrepareHook(func(ctx *tenantCore) { ctx.ID, _ = parseID(id) }).SetScan(scan).Get()
			}
			var rows []row
			assert.NoError(t, items.request(http.MethodGet, "/items", nil).To(&rows))
			assert.Equal(t, []row{{Name: "wanted"}}, rows)
		})
	})
}
