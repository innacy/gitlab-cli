package ai

import (
	"slices"
	"testing"
)

func TestStripThinking(t *testing.T) {
	cases := map[string]string{
		"<think>plan\nmore</think>\n## Summary\nx": "## Summary\nx",
		"reasoning without open</think>answer":     "answer",
		"plain answer":                             "plain answer",
	}
	for in, want := range cases {
		if got := stripThinking(in); got != want {
			t.Errorf("stripThinking(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClaudeArgs(t *testing.T) {
	args := claudeArgs("sys", "sonnet")
	for _, want := range []string{"-p", "--system-prompt", "sys", "--model", "sonnet", "--strict-mcp-config"} {
		if !slices.Contains(args, want) {
			t.Errorf("claudeArgs missing %q: %v", want, args)
		}
	}
	if slices.Contains(claudeArgs("", ""), "--model") {
		t.Error("empty model must not pass --model")
	}
}
