package cosy

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/settings"
)

// textIDs tells the builds that store ids as text from those that store numbers.
func textIDs() bool {
	var id model.IDType
	_, ok := any(id).(string)
	return ok
}

func TestGetParamID(t *testing.T) {
	get := func(param string) model.IDType {
		return Core[validationContractModel](&gin.Context{Params: gin.Params{{Key: "id", Value: param}}}).GetParamID()
	}
	var none model.IDType

	valid := []string{"1", "42", "366541863129808896"}
	malformed := []string{"", "1=1", "1 OR 1=1", "'", "a b", "a(b)", "1;", "a,b", "a\x00", "\xff", "a/b", "%"}
	if textIDs() {
		// ids a project assigns itself are valid as well
		valid = append(valid, "01a29315-7c1e-7b6e-8f2a-000000000001", "tz4a98xxat96iws9zmbrgj3a", "rm-bp1.a_b:c@d", "标签")
	} else {
		malformed = append(malformed, "01", "0x1", "0b1", "1_0", "1.0", "+1", "-1", "1e3", " 1", "abc",
			"18446744073709551616")
	}
	for _, param := range valid {
		assert.Equal(t, param, fmt.Sprint(get(param)))
	}
	for _, param := range malformed {
		assert.Equal(t, none, get(param), "%q", param)
	}
}

// A condition in the place of an id must neither run as SQL nor tell true from
// false by the response.
func TestIDIsNeverSQL(t *testing.T) {
	withTenantItems(t, func(items *tenantItems) {
		kept := items.create(1, "kept")
		table := settings.DataBaseSettings.TablePrefix + "tenant_items"
		for name, action := range map[string]func(core *tenantCore){
			"get":                           (*tenantCore).Get,
			"destroy":                       (*tenantCore).Destroy,
			"recover":                       (*tenantCore).Recover,
			"destroy in a table":            func(core *tenantCore) { core.SetTable(table).Destroy() },
			"permanently delete in a table": func(core *tenantCore) { core.SetTable(table).PermanentlyDelete() },
			"recover in a table":            func(core *tenantCore) { core.SetTable(table).Recover() },
			"modify":                        func(core *tenantCore) { core.SetValidRules(gin.H{"name": "required"}).Modify() },
		} {
			for _, id := range []string{"1=1", "1=0", "1 OR 1=1", "'", "1;SELECT 1", "name LIKE '%'", "id"} {
				items.handle = action
				resp := items.request(http.MethodPost, "/items/"+url.PathEscape(id), gin.H{"name": "changed"})
				want := http.StatusBadRequest
				if _, ok := parseID(id); ok {
					want = http.StatusNotFound // a word may be the id of a record where ids are text
				}
				assert.Equal(t, want, resp.StatusCode, "%s %s: %s", name, id, resp.BodyText())
				assert.Equal(t, "live", items.state(kept))
			}
		}
	})
}

// An alias of an id gets past a hook that compares the text.
func TestBatchRejectsMalformedIDs(t *testing.T) {
	if textIDs() {
		t.Skip("an id that is text has no alias")
	}
	withTenantItems(t, func(items *tenantItems) {
		id := items.create(1, "item")
		for name, action := range map[string]func(core *tenantCore){
			"destroy": (*tenantCore).BatchDestroy,
			"recover": (*tenantCore).BatchRecover,
			"modify": func(core *tenantCore) {
				core.SetValidRules(gin.H{"name": "required"}).AddSelectedFields("name").BatchModify()
			},
		} {
			for _, alias := range []string{"0" + id, id + ".0", "+" + id, "abc", ""} {
				reached := false
				items.handle = func(core *tenantCore) {
					core.BeforeExecuteHook(func(*tenantCore) { reached = true })
					action(core)
				}
				resp := items.request(http.MethodPost, "/items", gin.H{"ids": []string{alias}, "data": gin.H{"name": "x"}})
				assert.Equal(t, http.StatusNotAcceptable, resp.StatusCode, "%s %q: %s", name, alias, resp.BodyText())
				var body ValidateError
				assert.NoError(t, resp.To(&body))
				assert.Equal(t, gin.H{"ids": "invalid"}, gin.H(body.Errors))
				assert.False(t, reached)
				assert.Equal(t, "live", items.state(id))
			}
		}
	})
}
