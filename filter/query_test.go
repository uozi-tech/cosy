package filter

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type row struct {
	ID     int
	Tenant int
	Name   string
	Kind   string
}

func openRows(t *testing.T, rows ...row) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&row{}))
	require.NoError(t, db.Create(&rows).Error)
	return db
}

func queryContext(query url.Values) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/?"+query.Encode(), nil)
	return c
}

func names(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	names := []string{}
	require.NoError(t, db.Model(&row{}).Order("id").Pluck("name", &names).Error)
	return names
}

// Before, an or filter let every row through that matched it.
func TestOrFiltersAreOneCondition(t *testing.T) {
	db := openRows(t,
		row{Tenant: 1, Name: "a", Kind: "x"}, row{Tenant: 1, Name: "b", Kind: "y"}, row{Tenant: 1, Name: "c", Kind: "z"},
		row{Tenant: 2, Name: "foreign", Kind: "x"})
	name, kind := Col("name"), Col("kind")

	for title, tt := range map[string]struct {
		query url.Values
		apply func(c *gin.Context, db *gorm.DB) *gorm.DB
		want  []string
	}{
		"or_eq": {url.Values{"name": {"foreign"}}, func(c *gin.Context, db *gorm.DB) *gorm.DB {
			return QueryToOrEqualSearch(c, db, name, kind)
		}, []string{}},
		"or_eq of two columns": {url.Values{"name": {"foreign"}, "kind": {"x"}}, func(c *gin.Context, db *gorm.DB) *gorm.DB {
			return QueryToOrEqualSearch(c, db, name, kind)
		}, []string{"a"}},
		"or_in": {url.Values{"name[]": {"foreign", "b"}, "kind": {"x"}}, func(c *gin.Context, db *gorm.DB) *gorm.DB {
			return QueryToOrInSearch(c, db, name, kind)
		}, []string{"a", "b"}},
		"or_fussy": {url.Values{"name": {"fore"}, "kind": {"Z"}}, func(c *gin.Context, db *gorm.DB) *gorm.DB {
			return QueryToOrFussySearch(c, db, name, kind)
		}, []string{"c"}},
		"all kinds": {url.Values{"name": {"a"}, "kind": {"z"}}, func(c *gin.Context, db *gorm.DB) *gorm.DB {
			return QueryToOrSearch(c, db, []Column{name}, []Column{kind}, []Column{name})
		}, []string{"a", "c"}},
		"no value": {url.Values{"name": {""}}, func(c *gin.Context, db *gorm.DB) *gorm.DB {
			return QueryToOrSearch(c, db, []Column{name}, []Column{name}, []Column{name})
		}, []string{"a", "b", "c"}},
	} {
		t.Run(title, func(t *testing.T) {
			c := queryContext(tt.query)
			assert.Equal(t, tt.want, names(t, tt.apply(c, db.Where("tenant = ?", 1))))
			assert.Equal(t, tt.want, names(t, tt.apply(c, db).Where("tenant = ?", 1)), "in the other order")
		})
	}
}

// SQLite has no escape character unless the clause names one.
func TestFuzzySearchEscapesWildcards(t *testing.T) {
	db := openRows(t, row{Name: "100%"}, row{Name: "a_b"}, row{Name: "acb"}, row{Name: "wow!"}, row{Name: `back\slash`})
	for value, want := range map[string][]string{
		"%": {"100%"}, "_": {"a_b"}, "!": {"wow!"}, `\`: {`back\slash`}, "A_B": {"a_b"}, "!%": {}, "c": {"acb", `back\slash`},
	} {
		c := queryContext(url.Values{"name": {value}, "search": {value}, "list[]": {value}})
		assert.Equal(t, want, names(t, QueryToFussySearch(c, db, Col("name"))), value)
		assert.Equal(t, want, names(t, QueryToFussySearch(c, db, Col("list", "name"))), value)
		assert.Equal(t, want, names(t, QueryToFussyKeysSearch(c, db, Col("name"))), value)
		assert.Equal(t, want, names(t, QueryToOrFussySearch(c, db, Col("name"))), value)
	}
}

func TestFiltersLimitTheNumberOfValues(t *testing.T) {
	db := openRows(t, row{Name: "1"}, row{Name: "x"})
	values := func(n int) *gin.Context {
		return queryContext(url.Values{"name[]": strings.Split(strings.Repeat("1,", n-1)+"1", ",")})
	}
	for title, tt := range map[string]struct {
		limit int
		apply func(c *gin.Context, db *gorm.DB, col Column) *gorm.DB
	}{
		"in":    {MaxValues, QueryToInSearch},
		"or_in": {MaxValues, func(c *gin.Context, db *gorm.DB, col Column) *gorm.DB { return QueryToOrInSearch(c, db, col) }},
		"fussy": {MaxFuzzyValues, QueryToFussySearch},
	} {
		t.Run(title, func(t *testing.T) {
			assert.Equal(t, []string{"1"}, names(t, tt.apply(values(tt.limit), db, Col("name"))))

			var rows []row
			assert.ErrorIs(t, tt.apply(values(tt.limit+1), db, Col("name")).Find(&rows).Error, ErrTooManyValues)
			assert.Empty(t, rows)
			assert.NoError(t, db.Error, "the shared handle stays usable")
		})
	}
}

type noFilter struct{}

func (noFilter) Filter(_ *gin.Context, db *gorm.DB, _ string, _ *model.ResolvedModelField, _ *model.ResolvedModel) *gorm.DB {
	return db
}

// Run with -race: a filter may be registered while requests look others up.
func TestFiltersCanBeRegisteredWhileInUse(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 8 {
		key := "race[" + strconv.Itoa(i) + "]"
		wg.Go(func() { RegisterFilter(key, noFilter{}) })
		wg.Go(func() { GetFilter(key) })
	}
	wg.Wait()
	assert.Equal(t, noFilter{}, GetFilter("race[0]"))
	assert.Nil(t, GetFilter("missing"))
}
