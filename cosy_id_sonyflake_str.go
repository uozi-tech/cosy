//go:build sonyflake_str && !cuid2 && !uuid

package cosy

import (
	"github.com/uozi-tech/cosy/model"
)

func parseID(s string) (model.IDType, bool) {
	if _, ok := parseDecimalID(s); !ok {
		return "", false
	}
	return model.IDType(s), true
}
