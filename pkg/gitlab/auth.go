package gitlab

import (
	"fmt"
	"os"
	"strings"
	"time"

	gogitlab "github.com/xanzy/go-gitlab"

	"gitlab-ai/internal/models"
	"gitlab-ai/pkg/config"
	"gitlab-ai/pkg/utils"
)

// Authenticate creates a new authenticated GitLab client.
// It reads credentials from the ~/.netrc file for the configured GitLab host.
func Authenticate(cfg *config.GitLabConfig) (*gogitlab.Client, error) {
	token := getToken(cfg)
	if token == "" {
		return nil, utils.NewAuthError("no GitLab token found", nil)
	}

	baseURL := cfg.BaseURL
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	apiURL := baseURL + "api/" + cfg.APIVersion

	client, err := gogitlab.NewClient(token, gogitlab.WithBaseURL(apiURL))
	if err != nil {
		return nil, utils.NewAuthError("failed to create GitLab client", err)
	}

	// Verify authentication by fetching current user
	_, _, err = client.Users.CurrentUser()
	if err != nil {
		return nil, utils.NewAuthError("authentication failed — invalid token or unreachable GitLab server", err)
	}

	return client, nil
}

func getToken(cfg *config.GitLabConfig) string {
	token, _ := TokenSource(cfg)
	return token
}

// TokenSource returns the GitLab API token and where it came from, using
// this priority:
//  1. the env var named by gitlab.token_env (default GITLAB_TOKEN)
//  2. GITLAB_TOKEN
//  3. gitlab.token in config.yaml
//  4. ~/.netrc entry for the configured host
func TokenSource(cfg *config.GitLabConfig) (token, source string) {
	if envName := cfg.TokenEnv; envName != "" {
		if token := os.Getenv(envName); token != "" {
			return token, "env " + envName
		}
	}
	if token := os.Getenv("GITLAB_TOKEN"); token != "" {
		return token, "env GITLAB_TOKEN"
	}
	if cfg.Token != "" {
		return cfg.Token, "config"
	}
	entry, err := utils.FindNetrcEntry(cfg.BaseURL)
	if err != nil {
		utils.Debugf("Failed to read .netrc for %s: %v", cfg.BaseURL, err)
		return "", ""
	}
	return entry.Password, "~/.netrc"
}

// GetCurrentUser fetches the current authenticated user info.
func GetCurrentUser(client *gogitlab.Client) (*gogitlab.User, error) {
	user, _, err := client.Users.CurrentUser()
	if err != nil {
		return nil, utils.NewGitLabError("failed to get current user", err)
	}
	return user, nil
}

// FindProject finds a project by its path (e.g. "company/mgmt").
func FindProject(client *gogitlab.Client, projectPath string) (*gogitlab.Project, error) {
	project, _, err := client.Projects.GetProject(projectPath, nil)
	if err != nil {
		return nil, utils.NewProjectNotFoundError(fmt.Sprintf("%s (API error: %v)", projectPath, err))
	}
	if project.Archived {
		return nil, utils.NewProjectNotFoundError(fmt.Sprintf("%s (project is archived)", projectPath))
	}
	return project, nil
}

// ListProjects returns projects accessible by the authenticated user.
func (c *Client) ListProjects() ([]models.ProjectInfo, error) {
	return c.listProjectsOpts(nil, 0)
}

// ListRecentProjects returns the most recently active projects, limited to the
// given count. It fetches only enough pages to fill the limit.
func (c *Client) ListRecentProjects(limit int) ([]models.ProjectInfo, error) {
	if limit <= 0 {
		return c.ListProjects()
	}
	perPage := limit
	if perPage > 100 {
		perPage = 100
	}
	maxPages := (limit + perPage - 1) / perPage
	projects, err := c.listProjectsOpts(nil, maxPages)
	if err != nil {
		return nil, err
	}
	if len(projects) > limit {
		projects = projects[:limit]
	}
	return projects, nil
}

// ListProjectsSince returns only projects with activity after the given time.
// maxPages caps pagination (0 = unlimited).
func (c *Client) ListProjectsSince(since time.Time, maxPages int) ([]models.ProjectInfo, error) {
	return c.listProjectsOpts(&since, maxPages)
}

func (c *Client) listProjectsOpts(since *time.Time, maxPages int) ([]models.ProjectInfo, error) {
	membership := true
	opts := &gogitlab.ListProjectsOptions{
		Membership: &membership,
		Archived:   gogitlab.Ptr(false),
		OrderBy:    gogitlab.Ptr("last_activity_at"),
		Sort:       gogitlab.Ptr("desc"),
		ListOptions: gogitlab.ListOptions{
			PerPage: 50,
			Page:    1,
		},
	}
	if since != nil {
		opts.LastActivityAfter = since
	}

	result := make([]models.ProjectInfo, 0, 100)
	page := 0
	for {
		page++
		projects, resp, err := c.api.Projects.ListProjects(opts)
		if err != nil {
			return nil, utils.NewGitLabError("failed to list projects", err)
		}

		for _, p := range projects {
			info := models.ProjectInfo{
				ID:            p.ID,
				Name:          p.Name,
				Path:          p.PathWithNamespace,
				Description:   p.Description,
				WebURL:        p.WebURL,
				DefaultBranch: p.DefaultBranch,
			}
			if p.LastActivityAt != nil {
				info.LastActivity = *p.LastActivityAt
			}
			result = append(result, info)
		}

		if resp.NextPage == 0 {
			break
		}
		if maxPages > 0 && page >= maxPages {
			break
		}
		opts.Page = resp.NextPage
	}

	return result, nil
}

// ListGroupProjects lists the projects of a group and its subgroups, most
// recent activity first, in GitLab's light "simple" form (much faster than a
// full membership listing). limit > 0 stops after that many projects; a
// non-zero since stops at the first project not active after it.
func (c *Client) ListGroupProjects(group string, since time.Time, limit int) ([]models.ProjectInfo, error) {
	opts := &gogitlab.ListGroupProjectsOptions{
		IncludeSubGroups: gogitlab.Ptr(true),
		Simple:           gogitlab.Ptr(true),
		Archived:         gogitlab.Ptr(false),
		OrderBy:          gogitlab.Ptr("last_activity_at"),
		Sort:             gogitlab.Ptr("desc"),
		ListOptions:      gogitlab.ListOptions{PerPage: 100, Page: 1},
	}
	if limit > 0 && limit < 100 {
		opts.PerPage = limit
	}
	var result []models.ProjectInfo
	for {
		projects, resp, err := c.api.Groups.ListGroupProjects(group, opts)
		if err != nil {
			return nil, utils.NewGitLabError(fmt.Sprintf("failed to list projects of group '%s'", group), err)
		}
		for _, p := range projects {
			if !since.IsZero() && (p.LastActivityAt == nil || !p.LastActivityAt.After(since)) {
				return result, nil // sorted newest first: the rest are older too
			}
			info := models.ProjectInfo{
				ID:            p.ID,
				Name:          p.Name,
				Path:          p.PathWithNamespace,
				Description:   p.Description,
				WebURL:        p.WebURL,
				DefaultBranch: p.DefaultBranch,
			}
			if p.LastActivityAt != nil {
				info.LastActivity = *p.LastActivityAt
			}
			result = append(result, info)
			if limit > 0 && len(result) >= limit {
				return result, nil
			}
		}
		if resp.NextPage == 0 {
			return result, nil
		}
		opts.Page = resp.NextPage
	}
}
