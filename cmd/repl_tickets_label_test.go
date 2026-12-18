package cmd

import (
	"slices"
	"strings"
	"testing"
)

func TestParseLabelSuggestion(t *testing.T) {
	avail := []string{"bug", "Backend", "UI", "docs", "chore", "Type::Bug", "Type::Enhancement", "Priority::High", "Priority::Critical"}
	tests := []struct {
		name      string
		reply     string
		wantLbls  []string
		wantNew   string
		wantColor string
		wantErr   bool
	}{
		{"exact", `{"labels":["bug","UI"],"reason":"x"}`, []string{"bug", "UI"}, "", "", false},
		{"fenced + case-insensitive", "```json\n{\"labels\":[\"backend\"]}\n```", []string{"Backend"}, "", "", false},
		{"hallucinated dropped", `{"labels":["bug","made-up"]}`, []string{"bug"}, "", "", false},
		{"capped at 4", `{"labels":["bug","Backend","UI","docs","chore"]}`, []string{"bug", "Backend", "UI", "docs"}, "", "", false},
		{"dedupes same scope", `{"labels":["Type::Bug","Type::Enhancement","Priority::High","Priority::Critical"]}`, []string{"Type::Bug", "Priority::High"}, "", "", false},
		{"new label ignored when match", `{"labels":["docs"],"new_label":"x"}`, []string{"docs"}, "", "", false},
		{"new label with color", `{"labels":[],"new_label":"perf","color":"#FF0000"}`, nil, "perf", "#FF0000", false},
		{"bad color defaults", `{"labels":["nope"],"new_label":"perf","color":"red"}`, nil, "perf", defaultNewLabelColor, false},
		{"garbage", `not json`, nil, "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseLabelSuggestion(tt.reply, avail)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !slices.Equal(got.Labels, tt.wantLbls) || got.NewLabel != tt.wantNew || (tt.wantNew != "" && got.Color != tt.wantColor) {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestScopedLabels(t *testing.T) {
	t.Run("groups allowed scopes and excludes workflow and Priority::Low", func(t *testing.T) {
		avail := []string{
			"Type::Bug", "Type::Enhancement",
			"Priority::Critical", "Priority::High", "Priority::Medium", "Priority::Low",
			"Security::High",
			"Component::Backend",
			"Status::In Progress", "Stage::Review", "Release::v1",
			"unscoped",
		}
		got := scopedLabels(avail)
		if !slices.Equal(got["Type"], []string{"Type::Bug", "Type::Enhancement"}) {
			t.Errorf("Type = %v", got["Type"])
		}
		if !slices.Equal(got["Priority"], []string{"Priority::Critical", "Priority::High", "Priority::Medium"}) {
			t.Errorf("Priority = %v (Priority::Low must be excluded)", got["Priority"])
		}
		if !slices.Equal(got["Security"], []string{"Security::High"}) {
			t.Errorf("Security = %v", got["Security"])
		}
		if !slices.Equal(got["Component"], []string{"Component::Backend"}) {
			t.Errorf("Component = %v", got["Component"])
		}
		if len(got) != 4 {
			t.Errorf("unexpected extra scopes in %v", got)
		}
	})

	t.Run("empty for unscoped project", func(t *testing.T) {
		got := scopedLabels([]string{"bug", "Backend", "UI"})
		if len(got) != 0 {
			t.Errorf("expected empty map, got %v", got)
		}
	})
}

func TestScopedLabelPrompt(t *testing.T) {
	groups := map[string][]string{
		"Type":      {"Type::Bug", "Type::Enhancement"},
		"Priority":  {"Priority::High", "Priority::Medium"},
		"Component": {"Component::Backend"},
	}

	t.Run("skips scopes already on ticket", func(t *testing.T) {
		sys, list := scopedLabelPrompt(groups, []string{"Type::Bug"})
		if strings.Contains(list, "Type::") || strings.Contains(sys, "- Type:") {
			t.Errorf("Type scope should be omitted when already set:\nsys=%s\nlist=%s", sys, list)
		}
		if !strings.Contains(list, "Priority::High") || !strings.Contains(list, "Component::Backend") {
			t.Errorf("missing remaining scopes in list:\n%s", list)
		}
	})

	t.Run("empty list when all scopes already set", func(t *testing.T) {
		_, list := scopedLabelPrompt(groups, []string{"Type::Bug", "Priority::High", "Component::Backend"})
		if list != "" {
			t.Errorf("expected empty list, got %q", list)
		}
	})
}
