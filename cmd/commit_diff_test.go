package cmd

import (
	"strings"
	"testing"
)

func TestSelectCommitDiff(t *testing.T) {
	numstat := "5\t1\tpkg/a_test.go\n" +
		"200\t10\tpkg/handler.go\n" +
		"900\t900\tgo.sum\n" +
		"-\t-\tlogo.png\n" +
		"3\t0\tvendor/x/y.go\n"
	big := "diff --git a/pkg/handler.go\n@@ -1 +1 @@\n" + strings.Repeat("+line\n", 300) +
		"@@ -50 +50 @@\n" + strings.Repeat("+tail\n", 300)
	diffs := map[string]string{
		"pkg/handler.go": big,
		"pkg/a_test.go":  "diff --git a/pkg/a_test.go\n@@ -1 +1 @@\n+test\n",
	}
	got := selectCommitDiff(parseNumstat(numstat), []string{"vendor/*"},
		func(p string) string { return diffs[p] }, 3000)

	if strings.Index(got, "pkg/handler.go") > strings.Index(got, "pkg/a_test.go") {
		t.Error("source file must come before test file")
	}
	if !strings.Contains(got, "more diff lines in this file") {
		t.Error("oversized file must be cut with a marker")
	}
	for _, f := range []string{"- go.sum", "- logo.png", "- vendor/x/y.go"} {
		if !strings.Contains(got, f) {
			t.Errorf("noise/binary file %q must be listed by name", f)
		}
	}
	if strings.Contains(got, "+tail") && len(got) > 3000+200 {
		t.Errorf("budget exceeded: %d bytes", len(got))
	}
}

func TestCutAtHunk(t *testing.T) {
	d := "h\n@@ a @@\n+1\n+2\n@@ b @@\n+3\n+4\n"
	got := cutAtHunk(d, 20)
	if strings.Contains(got, "@@ b @@") || !strings.Contains(got, "+2") {
		t.Errorf("cut must end before the second hunk, got %q", got)
	}
	if cutAtHunk(d, 1000) != d {
		t.Error("small diff must pass through unchanged")
	}
}
