package cosy

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/elliotchance/orderedmap/v3"
	"github.com/gin-gonic/gin"
	"github.com/spf13/cast"
	"github.com/uozi-tech/cosy/filter"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/settings"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errInvalidFilter = WithHTTPStatus(NewError(http.StatusBadRequest, "invalid filter value"), http.StatusBadRequest)

type ListService[T any] struct {
	ctx              *Ctx[T]
	disableSortOrder bool
	in               []string
	eq               []string
	fussy            []string
	orIn             []string
	orEq             []string
	orFussy          []string
	search           []string
	between          []string
	customFilters    *orderedmap.OrderedMap[string, string]
}

// GetPagingParams get paging params
func GetPagingParams(c *gin.Context) (page, offset, pageSize int) {
	page = max(cast.ToInt(c.Query("page")), 1)
	pageSize = settings.AppSettings.PageSize
	if requested := c.Query("page_size"); requested != "" {
		pageSize = settings.AppSettings.EffectivePageSize(cast.ToInt(requested))
	}
	if pageSize > 0 {
		// beyond the last page either way, but the product must not overflow
		offset = min(page-1, math.MaxInt/pageSize) * pageSize
	}
	return
}

// combineStdSelectorRequest combine std selector request
func (c *Ctx[T]) combineStdSelectorRequest() {
	StdSelectorInitID := c.QueryArray("id[]")

	if len(StdSelectorInitID) == 0 {
		return
	}

	c.GormScope(func(tx *gorm.DB) *gorm.DB {
		if len(StdSelectorInitID) > filter.MaxValues {
			_ = tx.AddError(filter.ErrTooManyValues)
			return tx
		}
		var sb strings.Builder
		_, err := fmt.Fprintf(&sb, "%s IN ?", c.itemKey)
		if err != nil {
			logger.Error(err)
			return tx
		}
		return tx.Where(sb.String(), StdSelectorInitID)
	})
}

// result get result
func (c *Ctx[T]) result() *gorm.DB {
	var dbModel T
	result := model.UseDB(c.Context)

	if c.allowTrash && cast.ToBool(c.Query("trash")) {
		// clause.CurrentTable resolves to the statement's table when the SQL is built (the model's table, or the
		// table / alias given to SetTable) and is quoted by the dialect, so prefixed table names and reserved
		// words work on every database.
		deletedAt := clause.Column{Table: clause.CurrentTable, Name: "deleted_at"}
		resolvedModel := model.GetResolvedModel[T]()
		if field, ok := resolvedModel.Fields["DeletedAt"]; !ok ||
			(field.DefaultValue == "" || field.DefaultValue == "null") {
			result = result.Unscoped().Where("? IS NOT NULL", deletedAt)
		} else {
			result = result.Unscoped().Where("? != 0", deletedAt)
		}
	}

	result = result.Model(&dbModel)

	c.handleTable()

	c.combineStdSelectorRequest()

	return c.applyGormScopes(result)
}

// resolveData resolve data
func (c *Ctx[T]) resolveData(result *gorm.DB) (data any, err error) {
	// has scanner
	if c.scan != nil {
		data = c.scan(result)
		if err, ok := data.(error); ok {
			return data, err
		}
		return data, result.Error
	}

	models := make([]*T, 0)
	err = result.Find(&models).Error

	// no transformer
	if c.transformer == nil {
		return models, err
	}

	// use transformer
	transformed := make([]any, 0)
	for k := range models {
		transformed = append(transformed, c.transformer(models[k]))
	}
	return transformed, err
}

// listError makes a value that its column cannot take the mistake of the client.
func listError(err error) error {
	tooMany := errors.Is(err, filter.ErrTooManyValues)
	// SQLSTATE class 22 is a data exception, e.g. ?user_id=abc in PostgreSQL
	state, ok := errors.AsType[interface {
		error
		SQLState() string
	}](err)
	if tooMany || ok && strings.HasPrefix(state.SQLState(), "22") {
		return fmt.Errorf("%w: %w", errInvalidFilter, err)
	}
	return err
}

// ListAllData return list all data. If the query fails, the error is the last
// one in c.Errors; List responds with it.
func (c *Ctx[T]) ListAllData() (data any) {
	data, err := c.resolveData(c.result())
	if err != nil {
		_ = c.Error(err)
	}
	return data
}

// PagingListData return paging list data. If a query fails, the error is the last
// one in c.Errors; PagingList responds with it.
func (c *Ctx[T]) PagingListData() *model.DataList {
	data, err := c.pagingListData()
	if err != nil {
		_ = c.Error(err)
	}
	return data
}

func (c *Ctx[T]) pagingListData() (*model.DataList, error) {
	result := c.result()

	scopesResult := result.Scopes(c.paginate)

	var err error
	data := &model.DataList{}
	data.Data, err = c.resolveData(scopesResult)

	var totalRecords int64
	if err == nil {
		delete(result.Statement.Clauses, "ORDER BY")
		delete(result.Statement.Clauses, "LIMIT")
		err = result.Count(&totalRecords).Error
	}

	page, _, pageSize := GetPagingParams(c.Context)
	data.Pagination = model.Pagination{
		Total:       totalRecords,
		PerPage:     pageSize,
		CurrentPage: page,
		TotalPages:  model.TotalPage(totalRecords, pageSize),
	}
	return data, err
}

func (c *Ctx[T]) prepareListHook(ctx *Ctx[T]) {
	getListHook[T]()(ctx)
	ctx.resolvePreloadWithScope()
	ctx.resolveJoinsWithScopes()
	prepareHook(ctx)
}

// PagingList return paging list
func (c *Ctx[T]) PagingList() {
	NewProcessChain(c).
		SetPrepare(c.prepareListHook).
		SetBeforeExecute(beforeExecuteHook[T]).
		SetGormAction(func(ctx *Ctx[T]) {
			data, err := c.pagingListData()
			if c.abort {
				return // the scan function has responded
			}
			if err != nil {
				ctx.AbortWithError(listError(err))
				return
			}
			defaultData := model.DataList{
				Data:       data.Data,
				Pagination: data.Pagination,
			}
			c.DefaultResponseData = defaultData
			c.ResultData = defaultData
		}).
		SetExecuted(executedHook[T]).
		SetResponse(func(ctx *Ctx[T]) {
			c.dispatchQueryResponse(func(ctx *Ctx[T]) {
				c.JSON(http.StatusOK, c.ResultData)
			})
		}).
		GetOrGetList()
}

// EmptyPagingList return empty list
func (c *Ctx[T]) EmptyPagingList() {
	_, _, pageSize := GetPagingParams(c.Context)

	data := &model.DataList{Data: make([]any, 0)}
	data.Pagination.PerPage = pageSize
	c.JSON(http.StatusOK, data)
}

// List return all list data
func (c *Ctx[T]) List() {
	NewProcessChain(c).
		SetPrepare(c.prepareListHook).
		SetBeforeExecute(beforeExecuteHook[T]).
		SetGormAction(func(ctx *Ctx[T]) {
			data, err := c.resolveData(c.result())
			if c.abort {
				return // the scan function has responded
			}
			if err != nil {
				ctx.AbortWithError(listError(err))
				return
			}
			defaultData := model.DataList{
				Data: data,
			}
			c.DefaultResponseData = defaultData
			c.ResultData = defaultData
		}).
		SetExecuted(executedHook[T]).
		SetResponse(func(ctx *Ctx[T]) {
			c.dispatchQueryResponse(func(ctx *Ctx[T]) {
				c.JSON(http.StatusOK, c.ResultData)
			})
		}).
		GetOrGetList()
}
