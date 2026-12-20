package filter

import (
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/model"
	"gorm.io/gorm"
)

type Filter interface {
	Filter(c *gin.Context, db *gorm.DB, key string, field *model.ResolvedModelField, model *model.ResolvedModel) *gorm.DB
}

// FilterMap holds the custom filters. Use RegisterFilter and GetFilter: accessing
// the map itself is not safe while requests are served.
var FilterMap = make(map[string]Filter)

var filterMapMu sync.RWMutex

// RegisterFilter registers a custom filter under the name used in the cosy tag.
func RegisterFilter(key string, filter Filter) {
	filterMapMu.Lock()
	defer filterMapMu.Unlock()
	FilterMap[key] = filter
}

// GetFilter returns the custom filter registered under key, or nil.
func GetFilter(key string) Filter {
	filterMapMu.RLock()
	defer filterMapMu.RUnlock()
	return FilterMap[key]
}
