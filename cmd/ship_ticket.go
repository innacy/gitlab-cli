package cmd

import (
	"fmt"
	"strings"

	"gitlab-ai/internal/models"
	"gitlab-ai/pkg/audit"
	"gitlab-ai/pkg/output"
	"gitlab-ai/pkg/platform"
)

// ticketDiffBudget matches the per-MR cap in BuildMultiMRTicketContentPrompt,
// minus room for the "Also changed" list, so its blind cut never triggers.
const ticketDiffBudget = 24000

// selectMRDiff applies the commit-message diff selection (noise dropped,
// source before tests, fair share per file, hunk-boundary cuts) to an MR diff
// from the GitLab API. DiffContent is the per-file patches joined in Files
// order; if that shape does not hold, the diff is returned unchanged.
func selectMRDiff(diff *models.DiffResult, excludes []string) {
	parts := strings.Split(diff.DiffContent, "\n\n--- a/")
	if len(parts) != len(diff.Files) || len(diff.DiffContent) <= ticketDiffBudget {
		return
	}
	byPath := make(map[string]string, len(parts))
	files := make([]stagedFile, len(diff.Files))
	for i, f := range diff.Files {
		p := parts[i]
		if i > 0 {
			p = "--- a/" + p
		}
		byPath[f.NewPath] = p + "\n"
		files[i] = stagedFile{path: f.NewPath, changed: f.Additions + f.Deletions, test: isTestPath(f.NewPath)}
	}
	diff.DiffContent = selectCommitDiff(files, excludes, func(p string) string { return byPath[p] }, ticketDiffBudget)
}

// cleanTicketReply drops what models put before the title (reasoning,
// "Here is the ticket:", code fences) and "Title:"/markdown decoration, so
// parseContentResponse sees the title on the first line.
func cleanTicketReply(reply string) string {
	lines := strings.Split(strings.TrimSpace(reply), "\n")
	for len(lines) > 1 {
		l := strings.TrimSpace(lines[0])
		if l == "" || strings.HasPrefix(l, "```") || strings.HasSuffix(l, ":") {
			lines = lines[1:]
			continue
		}
		break
	}
	title := strings.TrimSpace(lines[0])
	title = strings.Trim(strings.TrimLeft(title, "# "), "*`\"' ")
	if t, ok := strings.CutPrefix(strings.ToLower(title), "title:"); ok {
		title = strings.TrimSpace(title[len(title)-len(t):])
	}
	title = strings.Trim(title, "*`\"' ")
	lines[0] = title
	body := strings.TrimSpace(strings.Join(lines, "\n"))
	return strings.TrimSuffix(body, "```")
}

// shipApplyTicketUpdate shows the generated title, description and labels,
// asks once (auto-yes when confirm_before_post is false), then writes them.
// A label failure only warns: the title/description update stays.
func (r *replState) shipApplyTicketUpdate(project string, ticketIID int, title, description string) {
	issue := models.Issue{IID: ticketIID, Title: title, Description: description}
	if cur, err := r.provider.Issues().GetIssue(project, ticketIID); err == nil {
		issue.Labels, issue.Milestone, issue.IterationID = cur.Labels, cur.Milestone, cur.IterationID
	}
	milestone, iteration := r.planningFor(project, &issue)

	var labels []string
	if available, err := r.provider.Issues().ListProjectLabels(project); err != nil {
		output.PrintWarning(fmt.Sprintf("Could not list labels, skipping labels: %v", err))
	} else {
		s := output.NewLoader(" Suggesting labels...")
		s.Start()
		sug, err := r.suggestLabels(issue, available)
		s.Stop()
		if err != nil {
			output.PrintWarning(fmt.Sprintf("Label suggestion failed, skipping labels: %v", err))
		} else {
			labels = sug.Labels // ponytail: ship never creates labels; ticket-labels can
		}
	}

	fmt.Printf("\n── Ticket #%d update preview\n", ticketIID)
	fmt.Printf("   title:  %s\n", title)
	if len(labels) > 0 {
		fmt.Printf("   labels: %s\n", strings.Join(labels, ", "))
	} else {
		fmt.Println("   labels: (none)")
	}
	if milestone != nil {
		fmt.Printf("   milestone: %s\n", periodLabel(milestone))
	}
	if iteration != nil {
		fmt.Printf("   iteration: %s\n", periodLabel(iteration))
	}
	fmt.Printf("\n%s\n\n", description)
	if !r.promptForYesNoPost(fmt.Sprintf("Update ticket #%d with this preview?", ticketIID)) {
		output.PrintWarning("Ticket update skipped.")
		return
	}

	s := output.NewLoader(fmt.Sprintf(" Updating ticket #%d...", ticketIID))
	s.Start()
	updated, err := r.provider.Issues().UpdateIssue(project, ticketIID, platform.UpdateIssueOptions{
		Title:       &title,
		Description: &description,
	})
	s.Stop()
	if err != nil {
		output.PrintError(fmt.Sprintf("Failed to update ticket: %v", err))
		return
	}
	output.PrintSuccess(fmt.Sprintf("Ticket #%d updated: %s", updated.IID, updated.Title))
	r.recordEffect(audit.CategoryGitLabMutation)

	if len(labels) > 0 {
		if _, err := r.provider.Issues().UpdateIssue(project, ticketIID, platform.UpdateIssueOptions{AddLabels: labels}); err != nil {
			output.PrintWarning(fmt.Sprintf("Ticket updated, but labels failed: %v", err))
		} else {
			output.PrintSuccess(fmt.Sprintf("Labels added: %s", strings.Join(labels, ", ")))
		}
	}
	r.applyPlanning(project, ticketIID, milestone, iteration)
	output.PrintURLOpen(updated.WebURL)
}
