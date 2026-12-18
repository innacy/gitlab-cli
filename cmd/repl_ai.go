package cmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gitlab-ai/internal/models"
	"gitlab-ai/pkg/ai"
	"gitlab-ai/pkg/output"
)

// ─── AI Client Setup ─────────────────────────────────────────────────────────

func (r *replState) ensureAI() error {
	if r.aiClient != nil {
		return nil
	}

	resolved := r.cfg.AI.Resolve()
	apiKey := resolved.APIKey

	timeout := time.Duration(r.cfg.AI.TimeoutSeconds) * time.Second

	switch resolved.Provider {
	case "anthropic":
		cfg := r.cfg.AI.Anthropic
		if apiKey == "" {
			return fmt.Errorf("Anthropic API key not configured.\n  Set 'ai.anthropic.api_key' in config.yaml\n  Or export %s environment variable.\n  Get your key at: https://console.anthropic.com/settings/keys", cfg.APIKeyEnv)
		}
		primary := ai.NewAnthropicClient(apiKey, cfg.Model, cfg.MaxTokens, timeout)
		primary.BaseURL = cfg.BaseURL
		if cfg.FallbackModel != "" {
			fallback := ai.NewAnthropicClient(apiKey, cfg.FallbackModel, cfg.MaxTokens, timeout)
			fallback.BaseURL = cfg.BaseURL
			r.aiClient = ai.NewFallbackClient(primary, fallback)
		} else {
			r.aiClient = primary
		}

	case "gemini":
		cfg := r.cfg.AI.Gemini
		if apiKey == "" {
			return fmt.Errorf("Gemini API key not configured.\n  Set 'ai.gemini.api_key' in config.yaml\n  Or export %s environment variable.\n  Get your key at: https://aistudio.google.com/apikey", cfg.APIKeyEnv)
		}
		primary := ai.NewGeminiClient(apiKey, cfg.Model, cfg.MaxTokens, timeout)
		primary.BaseURL = cfg.BaseURL
		if cfg.FallbackModel != "" {
			fallback := ai.NewGeminiClient(apiKey, cfg.FallbackModel, cfg.MaxTokens, timeout)
			fallback.BaseURL = cfg.BaseURL
			r.aiClient = ai.NewFallbackClient(primary, fallback)
		} else {
			r.aiClient = primary
		}

	case "nvidia":
		cfg := r.cfg.AI.Nvidia
		if apiKey == "" {
			return fmt.Errorf("NVIDIA API key not configured.\n  Set 'ai.nvidia.api_key' in config.yaml\n  Or export %s environment variable.\n  Get your key at: https://build.nvidia.com/", cfg.APIKeyEnv)
		}
		opts := ai.NvidiaOpts{
			Temperature:     cfg.Temperature,
			TopP:            cfg.TopP,
			EnableThinking:  cfg.EnableThinking,
			ReasoningBudget: cfg.ReasoningBudget,
			Stream:          false,
		}
		primary := ai.NewNvidiaClient(apiKey, cfg.Model, cfg.MaxTokens, timeout, opts)
		primary.BaseURL = cfg.BaseURL
		if cfg.FallbackModel != "" {
			fallback := ai.NewNvidiaClient(apiKey, cfg.FallbackModel, cfg.MaxTokens, timeout, opts)
			fallback.BaseURL = cfg.BaseURL
			r.aiClient = ai.NewFallbackClient(primary, fallback)
		} else {
			r.aiClient = primary
		}

	case "claude-code":
		cfg := r.cfg.AI.ClaudeCode
		r.aiClient = ai.NewClaudeCodeClient(cfg.Binary, cfg.Model, timeout)

	default:
		return fmt.Errorf("unknown AI provider: %q (supported: anthropic, gemini, nvidia, claude-code)", r.cfg.AI.Provider)
	}

	return nil
}

// ─── AI Operations ───────────────────────────────────────────────────────────

func (r *replState) reviewWithAI(mr *models.MergeRequestInfo, projectContext string) (ai.ChatResult, error) {
	ctx := context.Background()

	systemPrompt := ai.BuildSystemPrompt()
	if projectContext != "" {
		systemPrompt += "\n\n## Project Context\n" +
			"Use the following project knowledge (code structure, past reviews, tickets) " +
			"to provide more accurate, context-aware reviews:\n\n" + projectContext
	}

	userPrompt := ai.BuildReviewPrompt(mr, r.cfg.Review.Template.Sections)

	return r.aiClient.Chat(ctx, systemPrompt, userPrompt)
}

func (r *replState) generateMRDescription(projectPath, sourceBranch, targetBranch string) (description string, commits []string, err error) {
	diff, err := r.provider.MRs().GetBranchDiffFull(projectPath, targetBranch, sourceBranch)
	if err != nil {
		commits, simpleErr := r.provider.MRs().GetBranchDiff(projectPath, targetBranch, sourceBranch)
		if simpleErr != nil {
			return "", nil, simpleErr
		}
		return r.generateMRDescriptionFromCommits(sourceBranch, targetBranch, commits)
	}

	if len(diff.Commits) == 0 && len(diff.Files) == 0 {
		return fmt.Sprintf("Merge %s into %s\n\nNo new commits.", sourceBranch, targetBranch), nil, nil
	}

	ctx := context.Background()
	systemPrompt := "You are a senior engineer writing merge request descriptions for code reviewers. You are precise, concise and never speculate beyond the provided commits and diff. Follow the requested output structure exactly."

	// Tier 1: Direct AI with full-diff prompt
	if aiErr := r.ensureAI(); aiErr == nil {
		prompt := ai.BuildMRDescriptionPromptFull(sourceBranch, targetBranch, diff)
		if chatResult, chatErr := r.aiClient.Chat(ctx, systemPrompt, prompt); chatErr == nil {
			return chatResult.Text, diff.Commits, nil
		} else {
			output.PrintWarning(fmt.Sprintf("Primary AI failed: %v", chatErr))
		}
	} else {
		output.PrintWarning(fmt.Sprintf("Primary AI unavailable: %v", aiErr))
	}

	// Tier 2: Raw template fallback
	output.PrintWarning("Using template-based description (no AI available)")
	return ai.BuildTemplateDescription(sourceBranch, targetBranch, diff), diff.Commits, nil
}

func (r *replState) generateMRDescriptionFromCommits(sourceBranch, targetBranch string, commits []string) (string, []string, error) {
	if len(commits) == 0 {
		return fmt.Sprintf("Merge %s into %s\n\nNo new commits.", sourceBranch, targetBranch), commits, nil
	}

	ctx := context.Background()
	systemPrompt := "You are a senior engineer writing merge request descriptions for code reviewers. You are precise, concise and never speculate beyond the provided commits and diff. Follow the requested output structure exactly."

	// Tier 1: Direct AI with commit-based prompt
	if aiErr := r.ensureAI(); aiErr == nil {
		prompt := ai.BuildMRDescriptionPrompt(sourceBranch, targetBranch, commits)
		if chatResult, chatErr := r.aiClient.Chat(ctx, systemPrompt, prompt); chatErr == nil {
			return chatResult.Text, commits, nil
		}
	}

	// Tier 2: Raw commit list
	rawDesc := fmt.Sprintf("## Overview\n\nMerge `%s` into `%s`.\n\n## Changes\n\n- %s\n",
		sourceBranch, targetBranch, strings.Join(commits, "\n- "))
	return rawDesc, commits, nil
}

func (r *replState) enhanceTicketDescription(userContext string) (string, string, error) {
	ctx := context.Background()
	systemPrompt := "You are a technical writer that creates precise, actionable GitLab tickets. Be concise — no filler, no extra detail."
	prompt := ai.BuildTicketDescriptionPrompt(userContext)

	chatResult, err := r.aiClient.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		return "", "", err
	}
	response := chatResult.Text

	response = strings.TrimSpace(response)
	lines := strings.SplitN(response, "\n", 2)

	title := strings.TrimSpace(lines[0])
	title = strings.TrimPrefix(title, "# ")
	title = strings.TrimPrefix(title, "## ")
	title = strings.TrimSpace(output.Cut(title, 72))

	description := ""
	if len(lines) > 1 {
		description = strings.TrimSpace(lines[1])
	}

	return title, description, nil
}

func (r *replState) ticketFromBranchContext(project string) (string, string) {
	sourceBranch, baseBranch := r.promptForBranchPair(project)
	if sourceBranch == "" || baseBranch == "" {
		return "", ""
	}

	s := output.NewLoader(" Fetching branch diff for ticket context...")
	s.Start()

	commits, err := r.provider.MRs().GetBranchDiff(project, baseBranch, sourceBranch)
	s.Stop()

	if err != nil {
		output.PrintWarning(fmt.Sprintf("Could not fetch commits: %v", err))
		return "", ""
	}

	if len(commits) == 0 {
		output.PrintWarning("No commits found between branches.")
		return "", ""
	}

	branchContext := fmt.Sprintf("Branch: %s (based on %s)\n\nCommits:\n%s",
		sourceBranch, baseBranch, strings.Join(commits, "\n"))

	diff, diffErr := r.provider.MRs().GetBranchDiffFull(project, baseBranch, sourceBranch)
	if diffErr == nil && diff != nil {
		branchContext += fmt.Sprintf("\n\nFiles changed: %d (+%d -%d)", len(diff.Files), diff.TotalAdditions, diff.TotalDeletions)
		for _, f := range diff.Files {
			status := "modified"
			if f.NewFile {
				status = "added"
			} else if f.Deleted {
				status = "deleted"
			}
			branchContext += fmt.Sprintf("\n- %s (%s)", f.NewPath, status)
		}
	}

	if err := r.ensureAI(); err != nil {
		output.PrintWarning(fmt.Sprintf("AI not available: %v — using commits as context", err))
		title := branchToMRTitle(sourceBranch)
		return title, branchContext
	}

	s = output.NewLoader(" Generating ticket from branch context...")
	s.Start()

	title, description, aiErr := r.enhanceTicketDescription(branchContext)
	s.Stop()

	if aiErr != nil {
		output.PrintWarning(fmt.Sprintf("AI generation failed: %v", aiErr))
		return branchToMRTitle(sourceBranch), branchContext
	}

	output.PrintSuccess("AI-generated ticket from branch context ready")
	return title, description
}

func (r *replState) askAI(prompt string) (string, error) {
	ctx := context.Background()

	systemPrompt := `You are a helpful AI assistant integrated into the gitlab-ai CLI tool. Answer questions clearly and concisely.

This CLI tool provides the following commands:
` + commandListText() + `
Tips you can share:
- Tab auto-completes commands and project names.
- Arrow keys navigate history. Ctrl+R searches history.
- The session auto-starts on first command that needs GitLab access.
- Most commands support interactive mode: omit optional args and you'll get prompts with suggestions.
- mr-review without an MR number shows top 5 open MRs to choose from.
- mr-open without a branch shows top 5 active branches to choose from.
- After mr-review, you're prompted to optionally post the review as a comment.
- create-ticket-desc picks a ticket, finds its linked MRs, and updates the description.
- Any unrecognized input is sent to AI as a question.

When users ask about commands, capabilities, or how to use this tool, provide helpful guidance based on these commands. For all other questions, answer as a general-purpose AI assistant.`
	result, err := r.aiClient.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		return "", err
	}
	return result.Text, nil
}

// ─── Chat Handler ────────────────────────────────────────────────────────────

func (r *replState) handleChat(input string) {
	if err := r.ensureAI(); err != nil {
		output.PrintError(err.Error())
		return
	}

	s := output.NewLoader(" Thinking...")
	s.Start()

	response, err := r.askAI(input)
	s.Stop()

	if err != nil {
		output.PrintError(fmt.Sprintf("AI error: %v", err))
		return
	}

	fmt.Println()
	fmt.Println(response)
}
