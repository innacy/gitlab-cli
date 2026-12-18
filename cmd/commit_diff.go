package cmd

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// commitDiffBudget caps the diff text sent for a commit subject. Large enough
// for real changes, small enough for a fast call on any provider.
const commitDiffBudget = 40000

// alwaysNoise are files whose diff never explains a change.
var alwaysNoise = []string{"go.sum", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "*.min.js", "*.pb.go"}

type stagedFile struct {
	path    string
	changed int  // added + deleted lines
	binary  bool // numstat reports "-"
	test    bool
}

// parseNumstat reads `git diff --cached --numstat` output.
func parseNumstat(out string) []stagedFile {
	var files []stagedFile
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		path := parts[2]
		if i := strings.Index(path, " => "); i >= 0 { // rename: keep the new path
			path = strings.Trim(path[i+4:], "{}")
		}
		add, errA := strconv.Atoi(parts[0])
		del, errD := strconv.Atoi(parts[1])
		files = append(files, stagedFile{
			path:    path,
			changed: add + del,
			binary:  errA != nil || errD != nil,
			test:    isTestPath(path),
		})
	}
	return files
}

func isTestPath(p string) bool {
	base := filepath.Base(p)
	return strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") || strings.HasPrefix(p, "tests/") || strings.Contains(p, "/tests/")
}

func isNoise(path string, patterns []string) bool {
	base := filepath.Base(path)
	for _, p := range append(patterns, alwaysNoise...) {
		if m, _ := filepath.Match(p, path); m {
			return true
		}
		if m, _ := filepath.Match(p, base); m {
			return true
		}
		if dir, ok := strings.CutSuffix(p, "/*"); ok && strings.HasPrefix(path, dir+"/") {
			return true
		}
	}
	return false
}

// selectCommitDiff builds the diff text for the commit prompt. Source files
// come before tests, biggest change first; each file gets a fair share of the
// remaining budget and is cut at a hunk boundary. Files that are noise, binary
// or out of budget are still listed by name so the model knows they changed.
func selectCommitDiff(files []stagedFile, excludes []string, fileDiff func(string) string, budget int) string {
	var picked, skipped []stagedFile
	for _, f := range files {
		if f.binary || isNoise(f.path, excludes) {
			skipped = append(skipped, f)
		} else {
			picked = append(picked, f)
		}
	}
	sort.SliceStable(picked, func(i, j int) bool {
		if picked[i].test != picked[j].test {
			return !picked[i].test
		}
		return picked[i].changed > picked[j].changed
	})

	var sb strings.Builder
	remaining := budget
	for i, f := range picked {
		share := remaining / (len(picked) - i)
		if share < 500 { // too little room to be useful
			skipped = append(skipped, picked[i:]...)
			break
		}
		d := cutAtHunk(fileDiff(f.path), share)
		sb.WriteString(d)
		remaining -= len(d)
	}

	if len(skipped) > 0 {
		sb.WriteString("\nAlso changed (diff not shown):\n")
		for _, f := range skipped {
			sb.WriteString(fmt.Sprintf("- %s\n", f.path))
		}
	}
	return sb.String()
}

// cutAtHunk trims a single-file diff to at most max bytes, ending on a hunk
// boundary so the model never sees a half hunk.
func cutAtHunk(d string, max int) string {
	if len(d) <= max {
		return d
	}
	cut := strings.LastIndex(d[:max], "\n@@")
	if cut <= 0 {
		cut = strings.LastIndex(d[:max], "\n")
	}
	if cut <= 0 {
		cut = max
	}
	omitted := strings.Count(d[cut:], "\n")
	return d[:cut] + fmt.Sprintf("\n... [%d more diff lines in this file]\n", omitted)
}
