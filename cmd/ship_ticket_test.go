package cmd

import (
	"strings"
	"testing"

	"gitlab-ai/internal/models"
)

func TestCleanTicketReply(t *testing.T) {
	cases := map[string]string{
		"Add runner routing\n## Summary\nx":                          "Add runner routing",
		"Here is the ticket:\n\nAdd runner routing\n## Summary\nx":   "Add runner routing",
		"```markdown\nTitle: Add runner routing\n## Summary\nx\n```": "Add runner routing",
		"**Title:** Add runner routing\nbody":                        "Add runner routing",
		"# Add runner routing\nbody":                                 "Add runner routing",
	}
	for in, want := range cases {
		title, desc := parseContentResponse(cleanTicketReply(in))
		if title != want || desc == "" || strings.Contains(desc, "```") {
			t.Errorf("cleanTicketReply(%q): title=%q desc=%q", in, title, desc)
		}
	}
}

func TestSelectMRDiff(t *testing.T) {
	big := "@@ -1 +1 @@\n" + strings.Repeat("+code\n", 6000)
	diff := &models.DiffResult{
		DiffContent: strings.Join([]string{
			"--- a/go.sum\n+++ b/go.sum\n" + strings.Repeat("+h1:x\n", 2000),
			"--- a/svc/handler.go\n+++ b/svc/handler.go\n" + big,
			"--- a/svc/handler_test.go\n+++ b/svc/handler_test.go\n@@ -1 +1 @@\n+test\n",
		}, "\n\n"),
		Files: []models.DiffFile{
			{NewPath: "go.sum", Additions: 2000},
			{NewPath: "svc/handler.go", Additions: 6000},
			{NewPath: "svc/handler_test.go", Additions: 1},
		},
	}
	selectMRDiff(diff, nil)
	got := diff.DiffContent
	if len(got) > ticketDiffBudget+500 {
		t.Errorf("over budget: %d bytes", len(got))
	}
	if strings.Contains(got, "+h1:x") || !strings.Contains(got, "- go.sum") {
		t.Error("go.sum must be listed by name, not included")
	}
	if !strings.Contains(got, "+test") || !strings.Contains(got, "more diff lines in this file") {
		t.Error("test file must still fit after the big file is cut")
	}

	small := &models.DiffResult{DiffContent: "--- a/x\n+++ b/x\n+1", Files: []models.DiffFile{{NewPath: "x"}}}
	selectMRDiff(small, nil)
	if small.DiffContent != "--- a/x\n+++ b/x\n+1" {
		t.Error("small diff must stay unchanged")
	}
}
