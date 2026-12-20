//go:build cuid2 || uuid

package cosy

import "github.com/uozi-tech/cosy/model"

// toBatchIDs returns the ids of a batch as they are. They only ever are values
// of an IN condition, and with SetItemKey they may be text of any kind.
func toBatchIDs(ids []string) ([]model.IDType, bool) {
	return ids, true
}
