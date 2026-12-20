package valid

import (
	"context"
	"reflect"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/spf13/cast"
	"github.com/uozi-tech/cosy/internal/structcodec"
	"github.com/uozi-tech/cosy/model"
	"gorm.io/gorm/clause"
)

func resolveColumn(columns map[string]string, key string) string {
	if column, ok := columns[key]; ok && column != "" {
		return column
	}

	return key
}

// DbUnique returns the columns whose value in payload another row of the table
// already has, deleted rows included. Each column is checked on its own, and
// one that payload does not set is skipped. The row with the "id" of payload is
// the one that is modified and does not count.
//
// The check runs before the write, so it cannot rule out a conflict. Only a
// unique index in the database can.
func DbUnique[T any](ctx context.Context, payload gin.H, columns []string, columnMapping map[string]string) (conflicts []string, err error) {
	for i, key := range columns {
		if slices.Contains(columns[:i], key) {
			continue
		}
		value, ok := storedValue[T](key, payload[key])
		if !ok {
			continue
		}
		taken, err := isTaken[T](ctx, payload["id"], clause.Eq{Column: resolveColumn(columnMapping, key), Value: value})
		if err != nil {
			return nil, err
		}
		if taken {
			conflicts = append(conflicts, key)
		}
	}

	return conflicts, nil
}

// DbUniqueTogether checks payload against the unique indexes of the model that
// span several columns, and returns the keys of payload that belong to one
// whose values another row already has. id is the row that is modified, whose
// columns stay as they are unless payload sets them, or zero for a new row: it
// is checked only if payload sets all of the columns, because a hook may set
// the others. A partial index is left to the database.
func DbUniqueTogether[T any](ctx context.Context, payload gin.H, id any, columnMapping map[string]string) (conflicts []string, err error) {
	keys := make(map[string]string, len(payload))
	for key := range payload {
		keys[resolveColumn(columnMapping, key)] = key
	}

	for _, index := range model.GetResolvedModel[T]().UniqueIndexes {
		if len(index.Columns) < 2 || index.Where != "" {
			continue
		}
		var sent []string
		conditions := make([]clause.Expression, 0, len(index.Columns))
		for _, column := range index.Columns {
			key, isSent := keys[column]
			if isSent {
				if value, ok := storedValue[T](key, payload[key]); ok {
					sent = append(sent, key)
					conditions = append(conditions, clause.Eq{Column: column, Value: value})
				}
			} else if !isZeroID(id) {
				current := model.UseDB(ctx).Model(new(T)).Unscoped().Select(column).Where("id = ?", id)
				conditions = append(conditions, clause.Expr{SQL: "? = (?)", Vars: []any{clause.Column{Name: column}, current}})
			}
		}
		if len(sent) == 0 || len(conditions) < len(index.Columns) {
			continue
		}
		taken, err := isTaken[T](ctx, id, conditions...)
		if err != nil {
			return nil, err
		}
		if taken {
			conflicts = append(conflicts, sent...)
		}
	}

	return conflicts, nil
}

// storedValue returns the value that is going to be stored for a key of the
// payload. ok is false if it is null or the decoder rejects it.
func storedValue[T any](key string, value any) (stored any, ok bool) {
	if value == nil {
		return nil, false
	}
	field := structcodec.FieldsOf(reflect.TypeFor[T]()).Type(key)
	if field == nil {
		return value, true
	}
	stored, err := structcodec.Convert(field, value)
	if err != nil {
		return nil, false
	}
	if pointer := reflect.ValueOf(stored); pointer.Kind() == reflect.Pointer && pointer.IsNil() {
		return nil, false
	}
	return stored, true
}

// isTaken reports whether a row other than the one with the id meets the
// conditions.
func isTaken[T any](ctx context.Context, id any, conditions ...clause.Expression) (bool, error) {
	query := model.UseDB(ctx).Model(new(T)).Unscoped().Select("1").Clauses(clause.Where{Exprs: conditions})
	if !isZeroID(id) {
		query = query.Where("id <> ?", id)
	}
	var one int
	query = query.Limit(1).Find(&one)
	return query.RowsAffected > 0, query.Error
}

func isZeroID(id any) bool {
	text := cast.ToString(id)
	return text == "" || text == "0"
}
