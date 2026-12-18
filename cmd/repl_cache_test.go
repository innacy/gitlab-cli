package cmd

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab-ai/internal/models"
	"gitlab-ai/pkg/config"
	"gitlab-ai/pkg/platform"
)

type mockRepoService struct {
	listProjectsCalls       int
	listRecentProjectsCalls int
	lastRecentLimit         int
	projects                []models.ProjectInfo
	listTeamCalls           int
	teamProjects            []models.ProjectInfo
	teamErr                 error
	existing                map[string]string // lower-case path -> canonical
	projectPathCalls        int
}

func (m *mockRepoService) ListProjects() ([]models.ProjectInfo, error) {
	m.listProjectsCalls++
	return m.projects, nil
}

func (m *mockRepoService) ListRecentProjects(limit int) ([]models.ProjectInfo, error) {
	m.listRecentProjectsCalls++
	m.lastRecentLimit = limit
	if limit > 0 && limit < len(m.projects) {
		return m.projects[:limit], nil
	}
	return m.projects, nil
}

func (m *mockRepoService) ListProjectsSince(_ time.Time, _ int) ([]models.ProjectInfo, error) {
	return nil, nil
}

func (m *mockRepoService) ProjectPath(project string) (string, error) {
	m.projectPathCalls++
	if canonical, ok := m.existing[strings.ToLower(project)]; ok {
		return canonical, nil
	}
	return "", errors.New("404 Project Not Found")
}

func (m *mockRepoService) ListTeamProjects(_ string, _ time.Time, limit int) ([]models.ProjectInfo, error) {
	m.listTeamCalls++
	if m.teamErr != nil {
		return nil, m.teamErr
	}
	if limit > 0 && limit < len(m.teamProjects) {
		return m.teamProjects[:limit], nil
	}
	return m.teamProjects, nil
}

func (m *mockRepoService) ListBranches(_ string, _ int) ([]models.BranchInfo, error) {
	return nil, nil
}
func (m *mockRepoService) ListActiveBranches(_ string, _ int) ([]models.BranchInfo, error) {
	return nil, nil
}
func (m *mockRepoService) ListMergedBranches(_ string) ([]models.BranchInfo, error) {
	return nil, nil
}
func (m *mockRepoService) DeleteBranch(_, _ string) error { return nil }
func (m *mockRepoService) GetBranch(_, _ string) (*models.BranchInfo, error) {
	return nil, nil
}
func (m *mockRepoService) ListTags(_ string, _ int) ([]models.TagInfo, error) {
	return nil, nil
}
func (m *mockRepoService) TagExists(_, _ string) (bool, error)    { return false, nil }
func (m *mockRepoService) BranchExists(_, _ string) (bool, error) { return false, nil }
func (m *mockRepoService) GetRefDiff(_, _, _ string) (*models.DiffResult, error) {
	return nil, nil
}
func (m *mockRepoService) GetMRDiff(_ string, _ int) (*models.DiffResult, error) {
	return nil, nil
}
func (m *mockRepoService) GetMRDiffByProjectID(_, _ int) (*models.DiffResult, error) {
	return nil, nil
}
func (m *mockRepoService) GetFileContent(_, _, _ string) (string, error) { return "", nil }
func (m *mockRepoService) CheckProjectRelease(_ string) models.ProjectReleaseInfo {
	return models.ProjectReleaseInfo{}
}

type mockProvider struct {
	repos *mockRepoService
}

func (m *mockProvider) Name() string                  { return "mock" }
func (m *mockProvider) Username() string              { return "test" }
func (m *mockProvider) UserDisplayName() string       { return "Test User" }
func (m *mockProvider) UserID() int                   { return 1 }
func (m *mockProvider) Repos() platform.RepoService   { return m.repos }
func (m *mockProvider) MRs() platform.MRService       { return nil }
func (m *mockProvider) Issues() platform.IssueService { return nil }
func (m *mockProvider) CI() platform.CIService        { return nil }
func (m *mockProvider) Epics() platform.EpicService   { return nil }

func makeTestProjects(n int) []models.ProjectInfo {
	projects := make([]models.ProjectInfo, n)
	for i := range projects {
		projects[i] = models.ProjectInfo{
			ID:           i + 1,
			Name:         fmt.Sprintf("project-%d", i+1),
			Path:         fmt.Sprintf("team/project-%d", i+1),
			LastActivity: time.Now().Add(-time.Duration(i) * time.Hour),
		}
	}
	return projects
}

func newTestReplState(repos *mockRepoService) *replState {
	return &replState{
		cfg:      &config.AppConfig{},
		provider: &mockProvider{repos: repos},
	}
}

func TestFetchProjectCache_UsesLimitedFetch(t *testing.T) {
	repos := &mockRepoService{projects: makeTestProjects(50)}
	r := newTestReplState(repos)
	r.cacheReady = make(chan struct{})

	r.fetchProjectCache(r.cacheReady)

	if repos.listRecentProjectsCalls != 1 {
		t.Errorf("expected ListRecentProjects to be called once, got %d", repos.listRecentProjectsCalls)
	}
	if repos.lastRecentLimit != startupProjectLimit {
		t.Errorf("expected limit=%d, got %d", startupProjectLimit, repos.lastRecentLimit)
	}
	if repos.listProjectsCalls != 0 {
		t.Errorf("expected ListProjects NOT to be called on startup, got %d calls", repos.listProjectsCalls)
	}

	r.cacheMu.RLock()
	count := len(r.projectCache)
	r.cacheMu.RUnlock()

	if count != startupProjectLimit {
		t.Errorf("expected cache to contain %d projects, got %d", startupProjectLimit, count)
	}
}

func TestEnsureFullCache_FetchesAllAfterLimitedStartup(t *testing.T) {
	repos := &mockRepoService{projects: makeTestProjects(50)}
	r := newTestReplState(repos)
	r.cacheReady = make(chan struct{})

	r.fetchProjectCache(r.cacheReady)

	r.cacheMu.RLock()
	countBefore := len(r.projectCache)
	r.cacheMu.RUnlock()
	if countBefore != startupProjectLimit {
		t.Fatalf("precondition failed: cache should have %d, got %d", startupProjectLimit, countBefore)
	}

	projects := r.ensureFullCache()

	if repos.listProjectsCalls != 1 {
		t.Errorf("expected ListProjects to be called once for full cache, got %d", repos.listProjectsCalls)
	}
	if len(projects) != 50 {
		t.Errorf("expected 50 projects from ensureFullCache, got %d", len(projects))
	}
}

func TestRefreshCacheWithLimit_ZeroFetchesAll(t *testing.T) {
	repos := &mockRepoService{projects: makeTestProjects(50)}
	r := newTestReplState(repos)

	r.refreshCacheWithLimit(0)

	if repos.listProjectsCalls != 1 {
		t.Errorf("expected ListProjects called once with limit=0, got %d", repos.listProjectsCalls)
	}
	if repos.listRecentProjectsCalls != 0 {
		t.Errorf("expected ListRecentProjects NOT called with limit=0, got %d", repos.listRecentProjectsCalls)
	}

	r.cacheMu.RLock()
	count := len(r.projectCache)
	r.cacheMu.RUnlock()
	if count != 50 {
		t.Errorf("expected 50 projects in cache, got %d", count)
	}
}

func TestWaitForCache_ReturnsLimitedProjectsQuickly(t *testing.T) {
	repos := &mockRepoService{projects: makeTestProjects(50)}
	r := newTestReplState(repos)
	r.cacheReady = make(chan struct{})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.fetchProjectCache(r.cacheReady)
	}()

	projects := r.waitForCache()
	wg.Wait()

	if len(projects) != startupProjectLimit {
		t.Errorf("expected %d projects from waitForCache after startup, got %d", startupProjectLimit, len(projects))
	}
}

func TestMatchProjectPrefersShortestPathAmongSameName(t *testing.T) {
	cache := []models.ProjectInfo{
		{Name: "ai-editor", Path: "cnips/pocs/ai-editor"},
		{Name: "ai-editor", Path: "cnips/ai-editor"},
		{Name: "other", Path: "cnips/other"},
	}
	path, others, fuzzy := matchProject(cache, "ai-editor")
	if path != "cnips/ai-editor" || len(others) != 1 || others[0] != "cnips/pocs/ai-editor" || !fuzzy {
		t.Fatalf("got %q %v %v", path, others, fuzzy)
	}
	if path, _, fuzzy := matchProject(cache, "cnips/pocs/ai-editor"); path != "cnips/pocs/ai-editor" || fuzzy {
		t.Fatalf("exact path: got %q %v", path, fuzzy)
	}
	if path, _, _ := matchProject(cache, "nope"); path != "" {
		t.Fatalf("no match: got %q", path)
	}
}

func TestRefreshCache_TeamUsesGroupListing(t *testing.T) {
	repos := &mockRepoService{projects: makeTestProjects(30), teamProjects: makeTestProjects(4)}
	r := newTestReplState(repos)
	r.activeTeam = "team"
	r.refreshCacheWithLimit(0)
	if repos.listTeamCalls != 1 || repos.listProjectsCalls != 0 {
		t.Fatalf("team listing calls=%d, membership calls=%d; want 1 and 0", repos.listTeamCalls, repos.listProjectsCalls)
	}
	if got := len(r.projectCache); got != 4 {
		t.Errorf("cache has %d projects, want 4", got)
	}
}

func TestRefreshCache_TeamErrorFallsBackToMembership(t *testing.T) {
	repos := &mockRepoService{projects: makeTestProjects(30), teamErr: errors.New("404 Group Not Found")}
	r := newTestReplState(repos)
	r.activeTeam = "team"
	r.refreshCacheWithLimit(0)
	if repos.listProjectsCalls != 1 {
		t.Fatalf("expected fallback to membership listing, calls=%d", repos.listProjectsCalls)
	}
	if got := len(r.projectCache); got != 30 {
		t.Errorf("cache has %d projects, want 30", got)
	}
}

func TestResolveProject(t *testing.T) {
	repos := &mockRepoService{
		projects: makeTestProjects(3), // team/project-1..3
		existing: map[string]string{"cnips/issues": "cnips/issues"},
	}
	r := newTestReplState(repos)
	r.lastRefreshTime = time.Now() // cache counts as loaded; ensureFullCache won't refetch below the limit check

	// 1. exact full path that exists: one lookup, no full project list
	if got := r.resolveProject("cnips/issues"); got != "cnips/issues" {
		t.Errorf("existing full path: got %q", got)
	}
	if repos.listProjectsCalls != 0 {
		t.Errorf("existing full path must not load the full list, calls=%d", repos.listProjectsCalls)
	}

	// 2. full path that does not exist: falls back to fuzzy search by name
	if got := r.resolveProject("old-group/project-2"); got != "team/project-2" {
		t.Errorf("missing full path should fuzzy-resolve to team/project-2, got %q", got)
	}

	// 3. bare name: no single-project lookup, fuzzy search as before
	before := repos.projectPathCalls
	if got := r.resolveProject("project-3"); got != "team/project-3" {
		t.Errorf("bare name: got %q", got)
	}
	if repos.projectPathCalls != before {
		t.Error("bare name must not trigger a full-path lookup")
	}
}
