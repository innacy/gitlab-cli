package cmd

import (
	"testing"
	"time"

	"gitlab-ai/internal/models"
)

func d(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func TestPickCurrent(t *testing.T) {
	periods := []models.DatedPeriod{
		{ID: 1, Title: "Planning2026", Start: d("2026-01-01"), Due: d("2026-12-31")},
		{ID: 2, Title: "Sprint", Start: d("2026-12-01"), Due: d("2026-12-20")},
		{ID: 3, Title: "No dates"},
		{ID: 4, Start: d("2026-12-28"), Due: d("2027-01-24")},
	}
	cases := []struct {
		day  string
		want int // 0 = nil
	}{
		{"2026-12-17", 2}, // shortest window wins over the yearly milestone
		{"2026-12-20", 2}, // due date is inclusive
		{"2026-12-21", 1},
		{"2026-12-28", 4}, // start date is inclusive
		{"2027-02-01", 0}, // nothing covers it: caller warns and skips
	}
	for _, c := range cases {
		got := pickCurrent(periods, d(c.day).Add(15*time.Hour)) // time of day must not matter
		if (got == nil && c.want != 0) || (got != nil && got.ID != c.want) {
			t.Errorf("%s: got %+v, want id %d", c.day, got, c.want)
		}
	}
}
