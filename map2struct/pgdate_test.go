package map2struct

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWeakDecodePGDate(t *testing.T) {
	type target struct {
		Date    pgtype.Date  `json:"date"`
		DatePtr *pgtype.Date `json:"date_ptr"`
	}
	day := time.Date(2024, 2, 3, 0, 0, 0, 0, time.UTC)
	want := pgtype.Date{Time: day, Valid: true}
	previous := pgtype.Date{Time: day.AddDate(-1, 0, 0), Valid: true}
	text := "2024-02-03"

	tests := []struct {
		name  string
		input any
		date  pgtype.Date
		ptr   *pgtype.Date
	}{
		{"string", text, want, &want},
		{"string pointer", &text, want, &want},
		{"time", day, want, &want},
		{"time pointer", &day, want, &want},
		{"date", want, want, &want},
		{"date pointer", &want, want, &want},
		{"fields", map[string]any{"Time": day, "Valid": true}, want, &want},
		{"null", nil, previous, &previous},
		{"nil pointer", (*string)(nil), previous, &previous},
		{"infinity", "infinity", pgtype.Date{InfinityModifier: pgtype.Infinity, Valid: true}, &pgtype.Date{InfinityModifier: pgtype.Infinity, Valid: true}},
		{"-infinity", "-infinity", pgtype.Date{InfinityModifier: pgtype.NegativeInfinity, Valid: true}, &pgtype.Date{InfinityModifier: pgtype.NegativeInfinity, Valid: true}},
		{"empty string clears", "", pgtype.Date{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			current := previous
			got := target{Date: previous, DatePtr: &current}
			require.NoError(t, WeakDecode(map[string]any{"date": tt.input, "date_ptr": tt.input}, &got))
			assert.Equal(t, tt.date, got.Date)
			assert.Equal(t, tt.ptr, got.DatePtr)
		})
	}

	for _, field := range []string{"date", "date_ptr"} {
		for _, input := range []any{"2024-13-99", "tomorrow", true} {
			err := WeakDecode(map[string]any{field: input}, &target{})
			assert.ErrorContains(t, err, field, "%s: %v", field, input)
		}
	}
}
