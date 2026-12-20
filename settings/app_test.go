package settings

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAppEffectivePageSize(t *testing.T) {
	tests := []struct {
		name            string
		app             App
		requested, want int
	}{
		{"none asked", App{PageSize: 20}, 0, 20},
		{"asked", App{PageSize: 20}, 50, 50},
		{"at the default cap", App{PageSize: 20}, 1000, 1000},
		{"above the default cap", App{PageSize: 20}, 1001, 1000},
		{"everything", App{PageSize: 20}, -1, 1000},
		{"above a configured cap", App{PageSize: 20, MaxPageSize: 100}, 101, 100},
		{"everything with a configured cap", App{PageSize: 20, MaxPageSize: 100}, -1, 100},
		{"default size above the cap", App{PageSize: 200, MaxPageSize: 100}, 0, 200},
		{"asking for the default size above the cap", App{PageSize: 200, MaxPageSize: 100}, 200, 200},
		{"no cap", App{PageSize: 20, MaxPageSize: -1}, 5000, 5000},
		{"everything without a cap", App{PageSize: 20, MaxPageSize: -1}, -1, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.app.EffectivePageSize(tt.requested))
		})
	}
}
