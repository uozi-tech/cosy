package model

import (
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
	"gorm.io/gorm/schema"
)

var collection []any

// GenerateAllModel generate all models
func GenerateAllModel() []any {
	return collection
}

// RegisterModels register models
func RegisterModels(models ...any) {
	collection = append(collection, models...)
}

// ClearCollection clear collection for testing purpose
func ClearCollection() {
	collection = make([]any, 0)
}

type ResolvedModelField struct {
	Name         string
	Type         string
	JsonTag      string
	DBName       string
	CosyTag      CosyTag
	Unique       bool
	DefaultValue string
}

type ResolvedModel struct {
	Name          string
	Fields        map[string]*ResolvedModelField
	OrderedFields []*ResolvedModelField
	UniqueIndexes []UniqueIndex
}

// UniqueIndex is a unique index or constraint of the table.
type UniqueIndex struct {
	Name string
	// Where is the condition of a partial index
	Where   string
	Columns []string
}

var (
	// resolvedModels holds the registered models, and others once they are used
	resolvedModels = make(map[reflect.Type]*ResolvedModel)
	// modelsByName holds nil for a name that several registered models have
	modelsByName = make(map[string]reflect.Type)
	mu           sync.RWMutex
)

func deepResolve(r *ResolvedModel, m reflect.Type) {
	for i := 0; i < m.NumField(); i++ {
		field := m.Field(i)
		fieldType := field.Type

		// Check if the field is a pointer to a struct
		if fieldType.Kind() == reflect.Pointer && fieldType.Elem().Kind() == reflect.Struct {
			// If it is, we want to resolve the struct it points to
			fieldType = fieldType.Elem()
		}

		// Continue with the existing logic for anonymous structs
		if fieldType.Kind() == reflect.Struct && field.Anonymous {
			deepResolve(r, fieldType)
			continue
		}

		jsonTag := field.Tag.Get("json")
		jsonTags := strings.Split(jsonTag, ",")
		if len(jsonTags) > 0 {
			jsonTag = jsonTags[0]
		} else {
			jsonTag = ""
		}

		resolvedField := &ResolvedModelField{
			Name:    field.Name,
			Type:    field.Type.String(),
			JsonTag: jsonTag,
			DBName:  schema.NamingStrategy{}.ColumnName("", field.Name),
			CosyTag: NewCosyTag(field.Tag.Get("cosy")),
		}

		gormTags := schema.ParseTagSetting(field.Tag.Get("gorm"), ";")
		if column := gormTags["COLUMN"]; column != "" {
			resolvedField.DBName = column
		}
		resolvedField.DefaultValue = gormTags["DEFAULT"]

		// out-of-order, CamelCase as the key
		r.Fields[field.Name] = resolvedField
		// out-of-order, jsonTagName as the key
		r.Fields[jsonTag] = resolvedField
		// sorted
		r.OrderedFields = append(r.OrderedFields, resolvedField)
	}
}

// resolveUniqueIndexes reads the unique indexes as AutoMigrate does. A field is
// unique if it has one of its own: one that it shares with other columns, or
// that covers only some of the rows, allows the same value twice.
func (r *ResolvedModel) resolveUniqueIndexes(m reflect.Type, cache *sync.Map) error {
	var namer schema.Namer = schema.NamingStrategy{TablePrefix: settings.DataBaseSettings.TablePrefix}
	if db != nil {
		namer = db.NamingStrategy
	}
	parsed, err := schema.Parse(reflect.New(m).Interface(), cache, namer)
	if err != nil {
		return err
	}

	for _, index := range parsed.ParseIndexes() {
		if index.Class != "UNIQUE" {
			continue
		}
		unique := UniqueIndex{Name: index.Name, Where: index.Where}
		for _, field := range index.Fields {
			unique.Columns = append(unique.Columns, field.DBName)
		}
		r.UniqueIndexes = append(r.UniqueIndexes, unique)
	}
	for _, constraint := range parsed.ParseUniqueConstraints() {
		r.UniqueIndexes = append(r.UniqueIndexes, UniqueIndex{Name: constraint.Name, Columns: []string{constraint.Field.DBName}})
	}

	for _, field := range r.OrderedFields {
		field.Unique = slices.ContainsFunc(r.UniqueIndexes, func(index UniqueIndex) bool {
			return index.Where == "" && len(index.Columns) == 1 && index.Columns[0] == field.DBName
		})
	}
	return nil
}

// ViolatedIndex returns the columns of the unique index that the message of a
// duplicate key error is about, or nil if it is not known.
func (r *ResolvedModel) ViolatedIndex(message string) []string {
	// SQLite names the columns: "UNIQUE constraint failed: users.name, users.email"
	if _, list, ok := strings.Cut(message, "UNIQUE constraint failed: "); ok {
		columns := strings.Split(list, ", ")
		for i, column := range columns {
			columns[i] = column[strings.LastIndexByte(column, '.')+1:]
		}
		return columns
	}

	// The others name the index, MySQL after the value, which may be anything
	var columns []string
	last := -1
	for _, index := range r.UniqueIndexes {
		if position := lastIndexOfName(message, index.Name); position > last {
			columns, last = index.Columns, position
		}
	}
	return columns
}

// lastIndexOfName is strings.LastIndex for a name that is not part of another.
func lastIndexOfName(message, name string) int {
	isNamePart := func(i int) bool {
		if i < 0 || i >= len(message) {
			return false
		}
		c := message[i]
		return c == '_' || c == '-' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	position := strings.LastIndex(message, name)
	if position < 0 || isNamePart(position-1) || isNamePart(position+len(name)) {
		return -1
	}
	return position
}

func resolveModel(m reflect.Type, cache *sync.Map) *ResolvedModel {
	r := &ResolvedModel{
		Name:          m.Name(),
		Fields:        make(map[string]*ResolvedModelField),
		OrderedFields: make([]*ResolvedModelField, 0),
	}
	deepResolve(r, m)
	if err := r.resolveUniqueIndexes(m, cache); err != nil {
		logger.Errorf("failed to read the unique indexes of %s: %v", m, err)
	}
	return r
}

// ResolvedModels resolved meta of models
func ResolvedModels() {
	var cache sync.Map
	for _, model := range collection {
		m := reflect.TypeOf(model)

		// Dereference pointer types (e.g. *model.User -> model.User)
		if m.Kind() == reflect.Pointer {
			m = m.Elem()
		}

		r := resolveModel(m, &cache)

		mu.Lock()
		resolvedModels[m] = r
		if known, ok := modelsByName[r.Name]; ok && known != m {
			m = nil
		}
		modelsByName[r.Name] = m
		mu.Unlock()
	}
}

// GetResolvedModel returns the metadata of the model T. If T is not registered
// it is that of the only registered model with the same short name, or else
// read from T itself. It is nil only if T is not a struct.
func GetResolvedModel[T any]() *ResolvedModel {
	m := reflect.TypeFor[T]()

	mu.RLock()
	r, ok := resolvedModels[m]
	if !ok {
		r, ok = resolvedModels[modelsByName[m.Name()]]
	}
	mu.RUnlock()
	if ok || m.Kind() != reflect.Struct {
		return r
	}

	r = resolveModel(m, new(sync.Map))
	mu.Lock()
	defer mu.Unlock()
	if known, ok := resolvedModels[m]; ok {
		return known
	}
	resolvedModels[m] = r
	return r
}
