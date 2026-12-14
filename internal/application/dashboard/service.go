package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/utkarsh261/pho/internal/cache"
	"github.com/utkarsh261/pho/internal/domain"
	githubclient "github.com/utkarsh261/pho/internal/github"
	"github.com/utkarsh261/pho/internal/github/graphql"
	pholog "github.com/utkarsh261/pho/internal/log"
)

const (
	cacheVersion             = 1
	cacheTTL                 = 2 * time.Minute
	cacheKindDashboardPRs    = "dashboard_prs"
	cacheKindDashboardInvolv = "dashboard_involving"
	cacheKindDashboardTab    = "dashboard_search_tab"
	cacheKindPreview         = "preview"
	defaultPreviewHost       = "github.com"
)

type DashboardService interface {
	SelectInitialRepo(repos []domain.Repository, cwd string) (*domain.Repository, error)
	LoadRepo(ctx context.Context, repo domain.Repository, force bool) (domain.DashboardSnapshot, error)
	LoadInvolving(ctx context.Context, repo domain.Repository, viewer string, force bool) (domain.InvolvingSnapshot, error)
	LoadSearchTab(ctx context.Context, repo domain.Repository, tab domain.SearchTab, force bool) (domain.SearchTabSnapshot, error)
	LoadPreview(ctx context.Context, repo string, number int, force bool) (domain.PRPreviewSnapshot, error)
	LoadAllPRsPage(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error)
	LoadOpenPRsPage(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error)
}

type Service struct {
	Cache        *cache.Coordinator
	Client       githubclient.GitHubClient
	Classifier   SummaryTabClassifier
	DefaultHost  string
	Now          func() time.Time
	BackgroundFn func(func())
	Log          *pholog.Logger
	// SearchTabs are the configured custom tabs, so InvalidatePR can drop
	// their cached results too.
	SearchTabs []domain.SearchTab

	refreshing sync.Map // cache key -> struct{}, background refreshes in flight
}

func NewService(cacheCoordinator *cache.Coordinator, client githubclient.GitHubClient) *Service {
	return &Service{
		Cache:       cacheCoordinator,
		Client:      client,
		Classifier:  DefaultSummaryTabClassifier{},
		DefaultHost: defaultPreviewHost,
		Now:         time.Now,
	}
}

func (s *Service) SelectInitialRepo(repos []domain.Repository, cwd string) (*domain.Repository, error) {
	if len(repos) == 0 {
		return nil, fmt.Errorf("no repositories available")
	}

	if cwd != "" {
		want := cleanPath(cwd)
		for i := range repos {
			if cleanPath(repos[i].LocalPath) == want {
				selected := repos[i]
				return &selected, nil
			}
		}
	}

	selected := repos[0]
	return &selected, nil
}

func (s *Service) LoadRepo(ctx context.Context, repo domain.Repository, force bool) (domain.DashboardSnapshot, error) {
	defer s.log().Timer("dashboard load repo", pholog.FieldRepo, repo.FullName)()
	if err := s.ensureReady(); err != nil {
		return domain.DashboardSnapshot{}, err
	}
	repo = normalizeRepository(repo)
	key := dashboardCacheKey(repo, "prs")

	var cached domain.DashboardSnapshot
	found := false
	if !force {
		_, _, found, _ = s.Cache.StaleWhileRevalidate(ctx, key, &cached, func(string) {
			s.refresh(key, func() {
				_, _ = s.LoadRepo(context.Background(), repo, true)
			})
		})
		if found {
			return cached, nil
		}
	} else {
		found = false
	}

	prs, total, truncated, cursor, err := s.Client.FetchDashboardPRs(ctx, repo)
	if err != nil {
		if found {
			return cached, fmt.Errorf("refresh dashboard %s: %w", repo.FullName, err)
		}
		return domain.DashboardSnapshot{}, err
	}

	out := domain.DashboardSnapshot{
		Repo:       repo,
		PRs:        prs,
		TotalCount: total,
		Truncated:  truncated,
		EndCursor:  cursor,
		FetchedAt:  s.now().UTC(),
	}

	meta := dashboardMeta(key, repo, cacheKindDashboardPRs, nil, out.FetchedAt)
	if err := s.Cache.Write(ctx, key, out, meta); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) LoadInvolving(ctx context.Context, repo domain.Repository, viewer string, force bool) (domain.InvolvingSnapshot, error) {
	defer s.log().Timer("dashboard load involving", pholog.FieldRepo, repo.FullName)()
	if err := s.ensureReady(); err != nil {
		return domain.InvolvingSnapshot{}, err
	}
	repo = normalizeRepository(repo)
	key := dashboardCacheKey(repo, "involving")

	var cached domain.InvolvingSnapshot
	found := false
	if !force {
		_, _, found, _ = s.Cache.StaleWhileRevalidate(ctx, key, &cached, func(string) {
			s.refresh(key, func() {
				_, _ = s.LoadInvolving(context.Background(), repo, viewer, true)
			})
		})
		if found {
			return cached, nil
		}
	} else {
		found = false
	}

	prs, total, truncated, err := s.Client.FetchInvolvingPRs(ctx, repo, viewer)
	if err != nil {
		if found {
			return cached, fmt.Errorf("refresh involving %s: %w", repo.FullName, err)
		}
		return domain.InvolvingSnapshot{}, err
	}

	out := domain.InvolvingSnapshot{
		Repo:       repo,
		PRs:        prs,
		TotalCount: total,
		Truncated:  truncated,
		FetchedAt:  s.now().UTC(),
	}
	meta := dashboardMeta(key, repo, cacheKindDashboardInvolv, nil, out.FetchedAt)
	if err := s.Cache.Write(ctx, key, out, meta); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) LoadSearchTab(ctx context.Context, repo domain.Repository, tab domain.SearchTab, force bool) (domain.SearchTabSnapshot, error) {
	defer s.log().Timer("dashboard load search tab", pholog.FieldRepo, repo.FullName, "tab", tab.Name)()
	if err := s.ensureReady(); err != nil {
		return domain.SearchTabSnapshot{}, err
	}
	repo = normalizeRepository(repo)
	query := graphql.SearchTabQuery(repo, tab.Query)
	key := searchTabCacheKey(repo, query)

	var cached domain.SearchTabSnapshot
	found := false
	if !force {
		_, _, found, _ = s.Cache.StaleWhileRevalidate(ctx, key, &cached, func(string) {
			s.refresh(key, func() {
				_, _ = s.LoadSearchTab(context.Background(), repo, tab, true)
			})
		})
		if found {
			return cached, nil
		}
	}

	prs, total, truncated, err := s.Client.FetchSearchPRs(ctx, repo, query)
	if err != nil {
		if found {
			return cached, fmt.Errorf("refresh tab %q %s: %w", tab.Name, repo.FullName, err)
		}
		return domain.SearchTabSnapshot{}, err
	}

	out := domain.SearchTabSnapshot{
		Repo:       repo,
		PRs:        prs,
		TotalCount: total,
		Truncated:  truncated,
		FetchedAt:  s.now().UTC(),
	}
	meta := dashboardMeta(key, repo, cacheKindDashboardTab, nil, out.FetchedAt)
	if err := s.Cache.Write(ctx, key, out, meta); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) LoadPreview(ctx context.Context, repo string, number int, force bool) (domain.PRPreviewSnapshot, error) {
	if err := s.ensureReady(); err != nil {
		return domain.PRPreviewSnapshot{}, err
	}
	parsedRepo, err := s.resolvePreviewRepo(repo)
	if err != nil {
		return domain.PRPreviewSnapshot{}, err
	}
	defer s.log().Timer("dashboard load preview", pholog.FieldRepo, parsedRepo.FullName, pholog.FieldPRNumber, number)()
	return s.loadPreview(ctx, parsedRepo, number, force)
}

func (s *Service) loadPreview(ctx context.Context, parsedRepo domain.Repository, number int, force bool) (domain.PRPreviewSnapshot, error) {
	key := previewCacheKey(parsedRepo, number)

	var cached domain.PRPreviewSnapshot
	found := false
	if !force {
		_, _, found, _ = s.Cache.StaleWhileRevalidate(ctx, key, &cached, func(string) {
			s.refresh(key, func() {
				_, _ = s.loadPreview(context.Background(), parsedRepo, number, true)
			})
		})
		if found {
			return cached, nil
		}
	} else {
		_, _, found, _ = s.Cache.StaleWhileRevalidate(ctx, key, &cached, nil)
	}

	preview, err := s.Client.FetchPreview(ctx, parsedRepo, number)
	if err != nil {
		if found {
			return cached, fmt.Errorf("refresh preview %s#%d: %w", parsedRepo.FullName, number, err)
		}
		return domain.PRPreviewSnapshot{}, err
	}

	out := preview
	out.Repo = parsedRepo.FullName
	out.Number = number

	meta := dashboardMeta(key, parsedRepo, cacheKindPreview, &number, s.now().UTC())
	if err := s.Cache.Write(ctx, key, out, meta); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) LoadAllPRsPage(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error) {
	defer s.log().Timer("dashboard load all prs page", pholog.FieldRepo, repo.FullName)()
	if err := s.ensureReady(); err != nil {
		return nil, false, "", err
	}
	return s.Client.FetchAllPRs(ctx, normalizeRepository(repo), cursor)
}

// LoadOpenPRsPage fetches the open-PR page after cursor. Pages beyond the
// first are not cached; the All tab holds them in memory only.
func (s *Service) LoadOpenPRsPage(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error) {
	defer s.log().Timer("dashboard load open prs page", pholog.FieldRepo, repo.FullName)()
	if err := s.ensureReady(); err != nil {
		return nil, false, "", err
	}
	return s.Client.FetchOpenPRsPage(ctx, normalizeRepository(repo), cursor)
}

// InvalidateRepo clears all cached dashboard and preview data for a repository.
// It deletes by repository, so it also drops every PR's unsent review drafts
// cached for that repo; prefer InvalidatePR after a change to one PR.
func (s *Service) InvalidateRepo(ctx context.Context, repo domain.Repository) error {
	if err := s.ensureReady(); err != nil {
		return err
	}
	repo = normalizeRepository(repo)
	return s.Cache.DeleteByRepo(ctx, repo.Host, repoIdentity(repo))
}

// LoadMergeStatus asks GitHub whether each PR could merge now. It isn't
// cached: it changes without the PR changing, when its base moves.
func (s *Service) LoadMergeStatus(ctx context.Context, repo domain.Repository, numbers []int) (map[int]domain.MergeStatus, error) {
	defer s.log().Timer("dashboard load merge status", pholog.FieldRepo, repo.FullName, "prs", len(numbers))()
	if err := s.ensureReady(); err != nil {
		return nil, err
	}
	return s.Client.FetchMergeStatus(ctx, normalizeRepository(repo), numbers)
}

// InvalidatePR drops the cached dashboard lists for a repository and the
// cached preview of one PR, so the next load shows the PR as it is now. It
// leaves other cache entries, such as review drafts, alone.
func (s *Service) InvalidatePR(ctx context.Context, repo domain.Repository, number int) error {
	if err := s.ensureReady(); err != nil {
		return err
	}
	repo = normalizeRepository(repo)
	var errs []error
	keys := []string{
		dashboardCacheKey(repo, "prs"),
		dashboardCacheKey(repo, "involving"),
		previewCacheKey(repo, number),
	}
	for _, tab := range s.SearchTabs {
		keys = append(keys, searchTabCacheKey(repo, graphql.SearchTabQuery(repo, tab.Query)))
	}
	for _, key := range keys {
		if err := s.Cache.Delete(ctx, key); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) resolvePreviewRepo(raw string) (domain.Repository, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return domain.Repository{}, fmt.Errorf("preview repo is empty")
	}

	host := s.DefaultHost
	fullName := value
	if parts := strings.Split(value, "/"); len(parts) == 3 && looksLikeHost(parts[0]) {
		host = parts[0]
		fullName = parts[1] + "/" + parts[2]
	}

	owner, name, ok := strings.Cut(fullName, "/")
	if !ok || owner == "" || name == "" {
		return domain.Repository{Host: host, FullName: fullName}, nil
	}

	return domain.Repository{
		Host:     host,
		Owner:    owner,
		Name:     name,
		FullName: fullName,
	}, nil
}

func (s *Service) ensureReady() error {
	if s.Cache == nil {
		return fmt.Errorf("dashboard cache is nil")
	}
	if s.Client == nil {
		return fmt.Errorf("dashboard client is nil")
	}
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.DefaultHost == "" {
		s.DefaultHost = defaultPreviewHost
	}
	return nil
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *pholog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return pholog.NewNop()
}

func (s *Service) spawn(fn func()) {
	if s.BackgroundFn != nil {
		s.BackgroundFn(fn)
		return
	}
	go fn()
}

// refresh runs fn in the background unless a refresh of key is already
// running, so flicking between tabs doesn't stack identical requests.
func (s *Service) refresh(key string, fn func()) {
	if _, busy := s.refreshing.LoadOrStore(key, struct{}{}); busy {
		return
	}
	s.spawn(func() {
		defer s.refreshing.Delete(key)
		fn()
	})
}

// searchTabCacheKey hashes the full query, so editing a tab's query never
// serves the old query's results.
func searchTabCacheKey(repo domain.Repository, query string) string {
	sum := sha256.Sum256([]byte(query))
	return dashboardCacheKey(repo, "tab:"+hex.EncodeToString(sum[:6]))
}

func dashboardCacheKey(repo domain.Repository, kind string) string {
	return fmt.Sprintf("dashboard:v1:host=%s:repo=%s:kind=%s", repo.Host, repoIdentity(repo), kind)
}

func previewCacheKey(repo domain.Repository, number int) string {
	return fmt.Sprintf("preview:v1:host=%s:repo=%s:pr=%d", repo.Host, repoIdentity(repo), number)
}

func dashboardMeta(key string, repo domain.Repository, kind string, number *int, fetchedAt time.Time) domain.CacheMeta {
	meta := domain.CacheMeta{
		Key:       key,
		Kind:      kind,
		Version:   cacheVersion,
		Host:      repo.Host,
		Repo:      repoIdentity(repo),
		FetchedAt: fetchedAt,
		ExpiresAt: fetchedAt.Add(cacheTTL),
	}
	if number != nil {
		meta.PRNumber = number
	}
	return meta
}

func repoIdentity(repo domain.Repository) string {
	if repo.FullName != "" {
		return repo.FullName
	}
	if repo.Owner != "" && repo.Name != "" {
		return repo.Owner + "/" + repo.Name
	}
	return repo.Name
}

func normalizeRepository(repo domain.Repository) domain.Repository {
	if repo.FullName == "" {
		repo.FullName = repoIdentity(repo)
	}
	if repo.FullName != "" && (repo.Owner == "" || repo.Name == "") {
		if owner, name, ok := strings.Cut(repo.FullName, "/"); ok {
			if repo.Owner == "" {
				repo.Owner = owner
			}
			if repo.Name == "" {
				repo.Name = name
			}
		}
	}
	return repo
}

func cleanPath(path string) string {
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(path)
}

func looksLikeHost(v string) bool {
	return strings.Contains(v, ".") || strings.Contains(v, ":") || v == "localhost"
}
