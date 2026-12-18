package ai

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ClaudeCodeClient runs the local `claude` CLI in headless print mode, so it
// uses the developer's Claude Code login instead of an API key.
type ClaudeCodeClient struct {
	Binary  string // defaults to "claude" on PATH
	model   string // optional; empty uses the CLI's default model
	timeout time.Duration
}

func NewClaudeCodeClient(binary, model string, timeout time.Duration) *ClaudeCodeClient {
	if binary == "" {
		binary = "claude"
	}
	return &ClaudeCodeClient{Binary: binary, model: model, timeout: timeout}
}

func (c *ClaudeCodeClient) ProviderName() string { return "claude-code" }

// claudeArgs builds the CLI arguments. Tools and MCP servers are off: this is
// plain text generation, the prompt already contains the diff.
func claudeArgs(systemPrompt, model string) []string {
	args := []string{"-p", "--output-format", "text", "--tools", "",
		"--strict-mcp-config", "--no-session-persistence"}
	if systemPrompt != "" {
		args = append(args, "--system-prompt", systemPrompt)
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

func (c *ClaudeCodeClient) Chat(ctx context.Context, systemPrompt, userMessage string) (ChatResult, error) {
	start := time.Now()
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, c.Binary, claudeArgs(systemPrompt, c.model)...)
	cmd.Stdin = strings.NewReader(userMessage) // stdin: diffs can exceed argv limits
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	if err := cmd.Run(); err != nil {
		return ChatResult{}, fmt.Errorf("claude CLI failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	text := strings.TrimSpace(stdout.String())
	if text == "" {
		return ChatResult{}, fmt.Errorf("empty response from claude CLI")
	}
	model := c.model
	if model == "" {
		model = "claude-code default"
	}
	return ChatResult{Text: text, Model: model, DurationMs: time.Since(start).Milliseconds()}, nil
}
