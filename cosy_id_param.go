package cosy

import (
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/uozi-tech/cosy/model"
)

var errInvalidID = WithHTTPStatus(NewError(http.StatusBadRequest, "invalid id"), http.StatusBadRequest)

// GetParamID returns the :id of the path, or the zero value if the route has
// none or it cannot be the id of a record.
func (c *Ctx[T]) GetParamID() model.IDType {
	id, _ := parseID(c.Param("id"))
	return id
}

// loadParamID sets c.ID to the :id of the path. It answers 400 and returns
// false if that cannot be the id of a record. A route without :id is fine, its
// hooks may set c.ID.
func (c *Ctx[T]) loadParamID() bool {
	param := c.Param("id")
	id, ok := parseID(param)
	if !ok && param != "" {
		c.AbortWithError(errInvalidID)
		return false
	}
	c.ID = id
	return true
}

// parseDecimalID accepts a number in its usual form only. 01, +1, 0x1 and 1.0
// are aliases of 1 that get past a check comparing the text of an id.
func parseDecimalID(s string) (uint64, bool) {
	id, err := strconv.ParseUint(s, 10, 64)
	if err != nil || strconv.FormatUint(id, 10) != s {
		return 0, false
	}
	return id, true
}

// parseTextID accepts letters, digits and -_.:@, not only what the model
// generates, because projects also assign ids of their own (a slug, the id of a
// cloud resource). Spaces, quotes, brackets and operators are what SQL needs.
func parseTextID(s string) (string, bool) {
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_.:@", r) {
			return "", false
		}
	}
	return s, s != ""
}
