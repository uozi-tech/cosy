package model

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/model/internal/samename"
)

// withResolvedModels resolves only the given models, for the time of a test.
func withResolvedModels(t *testing.T, models ...any) {
	t.Helper()
	previousCollection, previousModels, previousNames := collection, resolvedModels, modelsByName
	t.Cleanup(func() { collection, resolvedModels, modelsByName = previousCollection, previousModels, previousNames })
	collection, resolvedModels, modelsByName = nil, make(map[reflect.Type]*ResolvedModel), make(map[string]reflect.Type)
	RegisterModels(models...)
	ResolvedModels()
}

func TestModelsWithTheSameNameDoNotReplaceEachOther(t *testing.T) {
	for _, models := range [][]any{{User{}, samename.User{}}, {&samename.User{}, &User{}}} {
		withResolvedModels(t, models...)
		assert.Contains(t, GetResolvedModel[User]().Fields, "email")
		assert.NotContains(t, GetResolvedModel[User]().Fields, "nickname")
		assert.Contains(t, GetResolvedModel[samename.User]().Fields, "nickname")
		assert.NotContains(t, GetResolvedModel[samename.User]().Fields, "email")
	}
}

func TestGetResolvedModelOfAnUnregisteredType(t *testing.T) {
	withResolvedModels(t, User{})
	assert.Same(t, GetResolvedModel[User](), GetResolvedModel[samename.User](), "the only model of that name")

	type Unknown struct {
		Title string `json:"title" cosy:"add:required"`
	}
	resolved := GetResolvedModel[Unknown]()
	require.NotNil(t, resolved, "hooks read it without a check")
	assert.Equal(t, "required", resolved.Fields["title"].CosyTag.add)
	assert.Same(t, resolved, GetResolvedModel[Unknown]())

	withResolvedModels(t, User{}, samename.User{})
	type User struct {
		Title string `json:"title"`
	}
	assert.Contains(t, GetResolvedModel[User]().Fields, "title", "two models have that name")
	assert.Nil(t, GetResolvedModel[string]())
}

type indexedModel struct {
	ID       uint   `json:"id" gorm:"primaryKey"`
	Email    string `json:"email" gorm:"uniqueIndex;default:'a:b'"`
	Phone    string `json:"phone" gorm:"column:phone_number;unique"`
	Tenant   string `json:"tenant" gorm:"uniqueIndex:idx_tenant_name,priority:1"`
	Name     string `json:"name" gorm:"uniqueIndex:idx_tenant_name,priority:2"`
	Year     int    `json:"year" gorm:"index:,unique,composite:period"`
	Month    int    `json:"month" gorm:"index:,unique,composite:period;uniqueIndex:only_month"`
	Slug     string `json:"slug" gorm:"uniqueIndex:idx_slug,where:deleted_at IS NULL"`
	Comment  string `json:"comment" gorm:"index;comment:not unique by default"`
	Category string `json:"category" gorm:"not null"`
}

func TestResolvedModelKnowsItsUniqueIndexes(t *testing.T) {
	withResolvedModels(t, indexedModel{})
	resolved := GetResolvedModel[indexedModel]()

	unique := make(map[string]bool)
	for _, field := range resolved.OrderedFields {
		if field.Unique {
			unique[field.JsonTag] = true
		}
	}
	assert.Equal(t, map[string]bool{"email": true, "phone": true, "month": true}, unique,
		"a column is unique only if an index is about it alone, and about every row")

	assert.ElementsMatch(t, []UniqueIndex{
		{Name: "idx_indexed_models_email", Columns: []string{"email"}},
		{Name: "uni_indexed_models_phone_number", Columns: []string{"phone_number"}},
		{Name: "idx_tenant_name", Columns: []string{"tenant", "name"}},
		{Name: "idx_indexed_models_period", Columns: []string{"year", "month"}},
		{Name: "only_month", Columns: []string{"month"}},
		{Name: "idx_slug", Where: "deleted_at IS NULL", Columns: []string{"slug"}},
	}, resolved.UniqueIndexes)

	assert.Equal(t, "'a:b'", resolved.Fields["email"].DefaultValue)
	assert.Equal(t, "phone_number", resolved.Fields["phone"].DBName)
	assert.Empty(t, resolved.Fields["comment"].DefaultValue)
}

func TestViolatedIndex(t *testing.T) {
	withResolvedModels(t, indexedModel{})
	resolved := GetResolvedModel[indexedModel]()
	for message, want := range map[string][]string{
		`ERROR: duplicate key value violates unique constraint "idx_tenant_name" (SQLSTATE 23505)`:      {"tenant", "name"},
		`错误: 重复键违反唯一约束"uni_indexed_models_phone_number" (SQLSTATE 23505)`:                               {"phone_number"},
		`Error 1062 (23000): Duplicate entry 'a-b' for key 'indexed_models.idx_tenant_name'`:            {"tenant", "name"},
		`Error 1062 (23000): Duplicate entry 'idx_tenant_name' for key 'idx_indexed_models_email'`:      {"email"},
		`UNIQUE constraint failed: indexed_models.tenant, indexed_models.name`:                          {"tenant", "name"},
		`UNIQUE constraint failed: indexed_models.slug`:                                                 {"slug"},
		`ERROR: duplicate key value violates unique constraint "idx_tenant_name_2" (SQLSTATE 23505)`:    nil,
		`ERROR: duplicate key value violates unique constraint "indexed_models_pkey" (SQLSTATE 23505)`:  nil,
		`ERROR: duplicate key value violates unique constraint "some_idx_tenant_name" (SQLSTATE 23505)`: nil,
	} {
		assert.Equal(t, want, resolved.ViolatedIndex(message), message)
	}
}
