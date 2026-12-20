//go:build uuid && !cuid2 && !sonyflake_str

package cosy

import (
	"github.com/uozi-tech/cosy/model"
)

func parseID(s string) (model.IDType, bool) {
	return parseTextID(s)
}
