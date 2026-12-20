//go:build !cuid2 && !uuid

package cosy

import (
	"github.com/uozi-tech/cosy/model"
)

// toBatchIDs converts the ids of a batch. It returns false if one of them is
// malformed.
func toBatchIDs(ids []string) ([]model.IDType, bool) {
	batchIDs := make([]model.IDType, 0, len(ids))
	for _, id := range ids {
		batchID, ok := parseID(id)
		if !ok {
			return nil, false
		}
		batchIDs = append(batchIDs, batchID)
	}

	return batchIDs, true
}
