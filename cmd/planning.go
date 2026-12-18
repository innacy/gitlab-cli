package cmd

import (
	"fmt"
	"time"

	"gitlab-ai/internal/models"
	"gitlab-ai/pkg/output"
	"gitlab-ai/pkg/platform"
)

// pickCurrent returns the period whose date window contains day, preferring
// the shortest window (a sprint milestone over a yearly one). Periods without
// both dates never match. nil when none fits.
func pickCurrent(periods []models.DatedPeriod, day time.Time) *models.DatedPeriod {
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	var best *models.DatedPeriod
	for i := range periods {
		p := &periods[i]
		if p.Start.IsZero() || p.Due.IsZero() || day.Before(p.Start) || day.After(p.Due) {
			continue
		}
		if best == nil || p.Due.Sub(p.Start) < best.Due.Sub(best.Start) {
			best = p
		}
	}
	return best
}

func periodLabel(p *models.DatedPeriod) string {
	span := fmt.Sprintf("%s – %s", p.Start.Format("Jan 2"), p.Due.Format("Jan 2, 2006"))
	if p.Title == "" {
		return span
	}
	return fmt.Sprintf("%s (%s)", p.Title, span)
}

// planningFor works out the current milestone and iteration for an issue,
// only for fields that are still empty. Missing matches warn and return nil.
func (r *replState) planningFor(project string, issue *models.Issue) (milestone, iteration *models.DatedPeriod) {
	today := time.Now()
	if issue.Milestone == "" {
		if ms, err := r.provider.Issues().ListActiveMilestones(project); err != nil {
			output.PrintWarning(fmt.Sprintf("Could not list milestones: %v", err))
		} else if milestone = pickCurrent(ms, today); milestone == nil {
			output.PrintWarning("No active milestone covers today — milestone not set.")
		}
	}
	if issue.IterationID == 0 {
		if its, err := r.provider.Issues().ListOpenIterations(project); err != nil {
			output.PrintWarning(fmt.Sprintf("Could not list iterations: %v", err))
		} else if iteration = pickCurrent(its, today); iteration == nil {
			output.PrintWarning("No iteration covers today — iteration not set.")
		}
	}
	return milestone, iteration
}

// applyPlanning sets the given milestone/iteration (nil = leave alone).
// Failures only warn: planning never undoes the ticket change it follows.
func (r *replState) applyPlanning(project string, issueIID int, milestone, iteration *models.DatedPeriod) {
	if milestone != nil {
		if _, err := r.provider.Issues().UpdateIssue(project, issueIID, platform.UpdateIssueOptions{MilestoneID: &milestone.ID}); err != nil {
			output.PrintWarning(fmt.Sprintf("Milestone not set: %v", err))
		} else {
			output.PrintSuccess("Milestone: " + periodLabel(milestone))
		}
	}
	if iteration != nil {
		if err := r.provider.Issues().SetIssueIteration(project, issueIID, iteration.ID); err != nil {
			output.PrintWarning(fmt.Sprintf("Iteration not set: %v", err))
		} else {
			output.PrintSuccess("Iteration: " + periodLabel(iteration))
		}
	}
}

// ensurePlanning fills an issue's empty milestone and iteration from today's date.
func (r *replState) ensurePlanning(project string, issue *models.Issue) {
	if issue == nil {
		return
	}
	ms, it := r.planningFor(project, issue)
	r.applyPlanning(project, issue.IID, ms, it)
}
