package cosy

import (
	"context"
	"math"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/sandbox"
	"github.com/uozi-tech/cosy/settings"
)

func withMaxPageSize(t *testing.T, n int) {
	t.Helper()
	previous := settings.AppSettings.MaxPageSize
	settings.AppSettings.MaxPageSize = n
	t.Cleanup(func() { settings.AppSettings.MaxPageSize = previous })
}

func TestGetPagingParams(t *testing.T) {
	defaultSize := settings.AppSettings.PageSize
	for query, want := range map[string][3]int{ // page, offset, page size
		"":                                {1, 0, defaultSize},
		"page=3&page_size=10":             {3, 20, 10},
		"page=0&page_size=0":              {1, 0, 0},
		"page=-2&page_size=10":            {1, 0, 10},
		"page=x&page_size=x":              {1, 0, 0},
		"page_size=-1":                    {1, 0, 100},
		"page=2&page_size=101":            {2, 100, 100},
		"page=2&page_size=99999999999999": {2, 100, 100},
	} {
		t.Run(query, func(t *testing.T) {
			withMaxPageSize(t, 100)
			c, _ := newJSONTestContext(t, http.MethodGet, "/models?"+query, "")
			page, offset, pageSize := GetPagingParams(c)
			assert.Equal(t, want, [3]int{page, offset, pageSize})
		})
	}

	t.Run("the offset does not overflow", func(t *testing.T) {
		c, _ := newJSONTestContext(t, http.MethodGet, "/models?page=9223372036854775807&page_size=1000", "")
		_, offset, _ := GetPagingParams(c)
		assert.Greater(t, offset, math.MaxInt-1000)
	})
}

func TestPagingListCapsThePageSize(t *testing.T) {
	sandbox.NewInstance("app.ini", "pgsql").RegisterModels(TxItem{}).Run(func(instance *sandbox.Instance) {
		withMaxPageSize(t, 2)
		// also the size without page_size, which the cap leaves alone
		previous := settings.AppSettings.PageSize
		settings.AppSettings.PageSize = 1
		t.Cleanup(func() { settings.AppSettings.PageSize = previous })

		require.NoError(t, model.UseDB(context.Background()).Create(&[]TxItem{{Name: "a"}, {Name: "b"}, {Name: "c"}}).Error)
		router.GetEngine().GET("/items", func(c *gin.Context) { Core[TxItem](c).PagingList() })
		router.GetEngine().GET("/none", func(c *gin.Context) { Core[TxItem](c).EmptyPagingList() })

		for query, want := range map[string]struct {
			rows       int
			pagination model.Pagination
		}{
			"":                                       {1, model.Pagination{Total: 3, PerPage: 1, CurrentPage: 1, TotalPages: 3}},
			"?page_size=0":                           {0, model.Pagination{Total: 3, PerPage: 0, CurrentPage: 1, TotalPages: 1}},
			"?page_size=-1":                          {2, model.Pagination{Total: 3, PerPage: 2, CurrentPage: 1, TotalPages: 2}},
			"?page_size=50&page=2":                   {1, model.Pagination{Total: 3, PerPage: 2, CurrentPage: 2, TotalPages: 2}},
			"?page=-1":                               {1, model.Pagination{Total: 3, PerPage: 1, CurrentPage: 1, TotalPages: 3}},
			"?page=9223372036854775807&page_size=50": {0, model.Pagination{Total: 3, PerPage: 2, CurrentPage: math.MaxInt, TotalPages: 2}},
		} {
			resp, err := instance.GetClient().Get("/items" + query)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, resp.StatusCode, resp.BodyText())
			var list struct {
				Data       []TxItem         `json:"data"`
				Pagination model.Pagination `json:"pagination"`
			}
			require.NoError(t, resp.To(&list))
			assert.Len(t, list.Data, want.rows, query)
			assert.Equal(t, want.pagination, list.Pagination, query)
		}

		resp, err := instance.GetClient().Get("/none?page_size=-1")
		require.NoError(t, err)
		var empty model.DataList
		require.NoError(t, resp.To(&empty))
		assert.Equal(t, 2, empty.Pagination.PerPage)
	})
}
