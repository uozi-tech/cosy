//go:build !cuid2 && !uuid && !sonyflake_str

package cosy

import (
	"github.com/uozi-tech/cosy/model"
)

func parseID(s string) (model.IDType, bool) {
	return parseDecimalID(s)
}
