package cosy

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/uozi-tech/cosy/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type sortHidden struct {
	Inner string `json:"inner"`
}

type sortItem struct {
	model.Model
	Name      string `json:"name"`
	NoTag     string
	Password  string      `json:"-" cosy:"json:password"`
	WriteOnly string      `json:"write_only" gorm:"->:false;<-"`
	Shown     sortHidden  `json:"shown" gorm:"embedded;embeddedPrefix:shown_"`
	Hidden    sortHidden  `json:"-" gorm:"embedded;embeddedPrefix:hidden_"`
	HiddenRef *sortHidden `json:"-" gorm:"embedded;embeddedPrefix:ref_"`
}

// The order of the rows tells what a column holds, so a client cannot sort by
// one that it does not get to see.
func TestSortBySkipsHiddenColumns(t *testing.T) {
	model.RegisterModels(sortItem{})
	model.ResolvedModels()

	order := func(sortBy string, prepare func(core *Ctx[sortItem])) string {
		c, _ := newJSONTestContext(t, http.MethodGet, "/models?order=asc&sort_by="+sortBy, "")
		core := Core[sortItem](c)
		populateColumnMapping(core, model.GetResolvedModel[sortItem]())
		prepare(core)
		db := (&gorm.DB{Config: &gorm.Config{}, Statement: &gorm.Statement{Clauses: map[string]clause.Clause{}}})
		db.Statement.DB = db
		core.sortOrder(db)
		orderBy, ok := db.Statement.Clauses["ORDER BY"].Expression.(clause.OrderBy)
		if !ok {
			return ""
		}
		if orderBy.Columns[0].Desc {
			return orderBy.Columns[0].Column.Name + " desc"
		}
		return orderBy.Columns[0].Column.Name + " asc"
	}
	none := func(*Ctx[sortItem]) {}

	for sortBy, want := range map[string]string{
		"":             "id asc",
		"id":           "id asc",
		"name":         "name asc",
		"no_tag":       "no_tag asc",
		"created_at":   "created_at asc",
		"shown_inner":  "shown_inner asc",
		"password":     "",
		"write_only":   "",
		"hidden_inner": "",
		"ref_inner":    "",
		"unknown":      "",
	} {
		assert.Equal(t, want, order(sortBy, none), sortBy)
	}

	assert.Equal(t, "password asc", order("password", func(core *Ctx[sortItem]) { core.AddColWhiteList("password") }))
}
