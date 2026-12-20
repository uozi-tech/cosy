package settings

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fillNested struct {
	Name  string
	Token string `protected:"true"`
}

type fillTarget struct {
	ID      int `protected:"true"`
	Host    string
	Since   time.Time
	Tags    []string
	Nested  fillNested
	Pointer *fillNested
	private int
}

func TestProtectedFillSameType(t *testing.T) {
	pointee := &fillNested{Name: "old", Token: "old-token"}
	target := &fillTarget{
		ID: 1, Host: "old", Tags: []string{"old"}, Pointer: pointee, private: 7,
		Nested: fillNested{Name: "old", Token: "old-token"},
	}
	since := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	require.NoError(t, ProtectedFill(target, &fillTarget{
		ID: 2, Host: "new", Since: since, Tags: []string{"new"},
		Nested:  fillNested{Name: "new", Token: "new-token"},
		Pointer: &fillNested{Name: "new", Token: "new-token"},
	}))
	assert.Equal(t, &fillTarget{
		ID: 1, Host: "new", Since: since, Tags: []string{"new"}, private: 7,
		Nested:  fillNested{Name: "new", Token: "old-token"},
		Pointer: &fillNested{Name: "new", Token: "old-token"},
	}, target)
	assert.Same(t, pointee, target.Pointer)

	require.NoError(t, ProtectedFill(target, &fillTarget{Host: "newer"}))
	assert.Equal(t, "newer", target.Host)
	assert.Equal(t, "old-token", target.Pointer.Token, "an omitted object must not drop the protected field")

	empty := &fillTarget{}
	require.NoError(t, ProtectedFill(empty, &fillTarget{Pointer: &fillNested{Name: "new", Token: "new-token"}}))
	assert.Equal(t, &fillNested{Name: "new"}, empty.Pointer)
}

func TestProtectedFillMatchesFieldsByName(t *testing.T) {
	target := &fillTarget{ID: 1, Host: "old", Tags: []string{"kept"}, Nested: fillNested{Name: "old", Token: "old-token"}}
	source := &struct {
		Extra  bool
		Nested struct{ Token, Name string }
		Host   string
		ID     int
	}{Extra: true, Host: "new", ID: 2}
	source.Nested.Name, source.Nested.Token = "new", "new-token"

	require.NoError(t, ProtectedFill(&target, source))
	assert.Equal(t, &fillTarget{
		ID: 1, Host: "new", Tags: []string{"kept"}, Nested: fillNested{Name: "new", Token: "old-token"},
	}, target)
}

func TestProtectedFillReportsWhatItCannotCopy(t *testing.T) {
	type list struct {
		Title string
		Items []fillNested
	}
	for name, tt := range map[string]struct {
		target, source any
		message        string
	}{
		"field type": {&Server{Host: "old"}, &struct {
			Host string
			Port int
		}{Host: "new", Port: 1}, "Port: cannot assign int to uint"},
		"nested field type": {&fillTarget{Host: "old"}, &struct {
			Host   string
			Nested struct{ Name int }
		}{Host: "new"}, "Nested.Name: cannot assign int to string"},
		"protected in a slice": {&list{Title: "old"}, &list{Title: "new"}, "Items: the protected fields"},
		"target by value":      {Server{}, &Server{}, "pointers to structs"},
		"nil source":           {&Server{}, (*Server)(nil), "pointers to structs"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, ProtectedFill(tt.target, tt.source), tt.message)
			switch target := tt.target.(type) {
			case *Server:
				assert.Contains(t, []string{"", "old"}, target.Host)
			case *fillTarget:
				assert.Equal(t, "old", target.Host)
			case *list:
				assert.Equal(t, "old", target.Title)
			}
		})
	}
}

func TestProtectedFillKeepsBuiltInSecrets(t *testing.T) {
	app := &App{JwtSecret: "kept"}
	require.NoError(t, ProtectedFill(app, &App{PageSize: 50}))
	assert.Equal(t, &App{PageSize: 50, JwtSecret: "kept"}, app)

	database := &DataBase{Password: "kept"}
	require.NoError(t, ProtectedFill(database, &DataBase{Host: "new", Password: "new"}))
	assert.Equal(t, &DataBase{Host: "new", Password: "kept"}, database)

	redis := &RedisConfig{Password: "kept"}
	require.NoError(t, ProtectedFill(redis, &RedisConfig{Addr: "new", Password: "new"}))
	assert.Equal(t, &RedisConfig{Addr: "new", Password: "kept"}, redis)

	sls := &SLS{AccessKeySecret: "kept"}
	require.NoError(t, ProtectedFill(sls, &SLS{AccessKeyId: "new", AccessKeySecret: "new"}))
	assert.Equal(t, &SLS{AccessKeyId: "new", AccessKeySecret: "kept"}, sls)

	intake := &LogIntake{Token: "kept"}
	require.NoError(t, ProtectedFill(intake, &LogIntake{URL: "new", Token: "new"}))
	assert.Equal(t, &LogIntake{URL: "new", Token: "kept"}, intake)
}
