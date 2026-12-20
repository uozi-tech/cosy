package valid

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	postgres "github.com/uozi-tech/cosy-driver-postgres"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/sonyflake"
	"gorm.io/gorm"
)

type uniqueMember struct {
	model.Model
	Name   string  `json:"name" gorm:"type:varchar(64);uniqueIndex"`
	Email  string  `json:"emailAddress" gorm:"column:email_address;type:varchar(64);uniqueIndex"`
	Number int     `json:"number" gorm:"uniqueIndex"`
	Tenant string  `json:"tenant" gorm:"type:varchar(64);uniqueIndex:idx_unique_member_tenant"`
	Code   *string `json:"code" gorm:"type:varchar(64);uniqueIndex:idx_unique_member_tenant"`
	Slug   string  `json:"slug" gorm:"type:varchar(64);uniqueIndex:idx_unique_member_slug,where:deleted_at IS NULL"`
	Branch string  `json:"branch" gorm:"type:varchar(64);uniqueIndex:idx_unique_member_slug"`
}

var uniqueMemberColumns = map[string]string{"emailAddress": "email_address"}

func withUniqueMembers(t *testing.T) *gorm.DB {
	t.Helper()
	model.ClearCollection()
	model.RegisterModels(uniqueMember{})
	settings.Init("../app.ini")
	sonyflake.Init()
	settings.DataBaseSettings.TablePrefix = "db_unique_keys_test_"
	db := model.Init(postgres.Open(settings.DataBaseSettings))
	require.NoError(t, db.Where("1 = 1").Unscoped().Delete(&uniqueMember{}).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Migrator().DropTable(&uniqueMember{}))
		model.ClearCollection()
	})

	code := func(text string) *string { return &text }
	require.NoError(t, db.Create(&[]uniqueMember{
		{Name: "a", Email: "a@x", Number: 1, Tenant: "t1", Code: code("c1"), Slug: "s1"},
		{Name: "b", Email: "b@x", Number: 2, Tenant: "t1", Code: code("c2"), Slug: "s2"},
		{Name: "123", Email: "c@x", Number: 3, Tenant: "t2", Code: code("c1"), Slug: "s3"},
		{Name: "gone", Email: "gone@x", Number: 4, Tenant: "t3", Slug: "s4"},
	}).Error)
	require.NoError(t, db.Delete(&uniqueMember{}, "name = ?", "gone").Error)
	return db
}

func memberID(t *testing.T, db *gorm.DB, name string) model.IDType {
	t.Helper()
	var member uniqueMember
	require.NoError(t, db.Unscoped().First(&member, "name = ?", name).Error)
	return member.ID
}

func TestDbUniqueChecksEveryColumnOnItsOwn(t *testing.T) {
	db := withUniqueMembers(t)
	a, b := memberID(t, db, "a"), memberID(t, db, "b")
	columns := []string{"name", "emailAddress", "number"}

	for name, tt := range map[string]struct {
		payload gin.H
		want    []string
	}{
		"new and free":                        {gin.H{"name": "n", "emailAddress": "n@x", "number": float64(9)}, nil},
		"new, columns of two rows":            {gin.H{"name": "a", "emailAddress": "b@x"}, []string{"name", "emailAddress"}},
		"columns that are not sent":           {gin.H{"name": "a"}, []string{"name"}},
		"null":                                {gin.H{"name": "a", "emailAddress": nil}, []string{"name"}},
		"itself":                              {gin.H{"id": a, "name": "a", "emailAddress": "a@x"}, nil},
		"one its own, one of a later row":     {gin.H{"id": a, "name": "a", "emailAddress": "b@x"}, []string{"emailAddress"}},
		"one its own, one of an earlier row":  {gin.H{"id": b, "name": "b", "emailAddress": "a@x"}, []string{"emailAddress"}},
		"a new row has no id":                 {gin.H{"id": *new(model.IDType), "name": "a"}, []string{"name"}},
		"a deleted row still has its name":    {gin.H{"name": "gone"}, []string{"name"}},
		"number for a string":                 {gin.H{"name": float64(123)}, []string{"name"}},
		"string for a number":                 {gin.H{"number": "0x2"}, []string{"number"}},
		"not decodable, the decoder tells so": {gin.H{"number": "two"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			conflicts, err := DbUnique[uniqueMember](t.Context(), tt.payload, append(columns, columns...), uniqueMemberColumns)
			require.NoError(t, err)
			assert.Equal(t, tt.want, conflicts)
		})
	}
}

func TestDbUniqueTogether(t *testing.T) {
	db := withUniqueMembers(t)
	a, third := memberID(t, db, "a"), memberID(t, db, "123")
	var none model.IDType

	for name, tt := range map[string]struct {
		id      model.IDType
		payload gin.H
		want    []string
	}{
		"new, both taken":                {none, gin.H{"tenant": "t1", "code": "c1"}, []string{"tenant", "code"}},
		"new, each taken":                {none, gin.H{"tenant": "t2", "code": "c2"}, nil},
		"new, one is set by a hook":      {none, gin.H{"tenant": "t1"}, nil},
		"null is never taken":            {none, gin.H{"tenant": "t1", "code": nil}, nil},
		"itself":                         {a, gin.H{"tenant": "t1", "code": "c1"}, nil},
		"modified to another row":        {a, gin.H{"tenant": "t1", "code": "c2"}, []string{"tenant", "code"}},
		"one column, the other is kept":  {a, gin.H{"tenant": "t2"}, []string{"tenant"}},
		"one column, still free":         {a, gin.H{"tenant": "t3"}, nil},
		"the other column":               {third, gin.H{"tenant": "t1"}, []string{"tenant"}},
		"no column of the index":         {a, gin.H{"name": "b"}, nil},
		"a partial index is left to SQL": {none, gin.H{"slug": "s1", "branch": ""}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			conflicts, err := DbUniqueTogether[uniqueMember](t.Context(), tt.payload, tt.id, uniqueMemberColumns)
			require.NoError(t, err)
			assert.Equal(t, tt.want, conflicts)
		})
	}
}
