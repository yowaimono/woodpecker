// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/teamactivity"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	teamActivityReposConfigKey = "team-activity-repository-ids"
)

// Fixed stripes keep lock memory bounded. Waiting requests honor cancellation.
var teamActivityRepoLocks = func() [64]chan struct{} {
	var locks [64]chan struct{}
	for i := range locks {
		locks[i] = make(chan struct{}, 1)
	}
	return locks
}()

type teamActivityScope struct {
	Repositories []teamactivity.Repository `json:"repositories"`
	SelectedIDs  []int64                   `json:"selected_repo_ids"`
}

type teamActivityScopeInput struct {
	RepositoryIDs []int64 `json:"repository_ids"`
}

func GetTeamActivityRepositories(c *gin.Context) {
	store := store.FromContext(c)
	repos, err := store.RepoListAll(true, &model.ListOptionsWithAll{All: true})
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	scope := teamActivityScope{Repositories: []teamactivity.Repository{}, SelectedIDs: []int64{}}
	forgeTypes := make(map[int64]model.ForgeType)
	for _, repo := range repos {
		forgeType, ok := forgeTypes[repo.ForgeID]
		if !ok {
			forge, getErr := store.ForgeGet(repo.ForgeID)
			if getErr != nil {
				_ = c.Error(getErr)
				c.AbortWithStatus(http.StatusInternalServerError)
				return
			}
			forgeType = forge.Type
			forgeTypes[repo.ForgeID] = forgeType
		}
		if forgeType != model.ForgeTypeGithub {
			continue
		}
		scope.Repositories = append(scope.Repositories, teamactivity.Repository{ID: repo.ID, FullName: repo.FullName, Branch: repo.Branch})
	}
	selected, err := readTeamActivityRepositoryIDs(store)
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	for _, id := range selected {
		if _, ok := findTeamActivityRepo(scope.Repositories, id); ok {
			scope.SelectedIDs = append(scope.SelectedIDs, id)
		}
	}
	c.JSON(http.StatusOK, scope)
}

func PutTeamActivityRepositories(c *gin.Context) {
	var input teamActivityScopeInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	if input.RepositoryIDs == nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "repository_ids_required"})
		return
	}
	if len(input.RepositoryIDs) > teamactivity.MaxRepositories {
		c.JSON(http.StatusBadRequest, gin.H{"code": "repository_limit", "limit": teamactivity.MaxRepositories})
		return
	}
	store := store.FromContext(c)
	repos, err := store.RepoListAll(true, &model.ListOptionsWithAll{All: true})
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	allowed := make(map[int64]bool)
	forgeTypes := make(map[int64]model.ForgeType)
	for _, repo := range repos {
		forgeType, ok := forgeTypes[repo.ForgeID]
		if !ok {
			forge, getErr := store.ForgeGet(repo.ForgeID)
			if getErr != nil {
				c.AbortWithStatus(http.StatusInternalServerError)
				return
			}
			forgeType = forge.Type
			forgeTypes[repo.ForgeID] = forgeType
		}
		allowed[repo.ID] = forgeType == model.ForgeTypeGithub
	}
	seen := make(map[int64]bool, len(input.RepositoryIDs))
	for _, id := range input.RepositoryIDs {
		if id <= 0 || !allowed[id] || seen[id] {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_repository_scope"})
			return
		}
		seen[id] = true
	}
	slices.Sort(input.RepositoryIDs)
	data, err := json.Marshal(input.RepositoryIDs)
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	if err := store.ServerConfigSet(teamActivityReposConfigKey, string(data)); err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	c.JSON(http.StatusOK, gin.H{"repository_ids": input.RepositoryIDs})
}

func GetTeamActivity(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	user := session.User(c)
	if user == nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	days := 30
	if value := c.Query("days"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || (parsed != 7 && parsed != 30 && parsed != 90) {
			c.String(http.StatusBadRequest, "days must be 7, 30 or 90")
			return
		}
		days = parsed
	}
	repoID := int64(0)
	if value := c.Query("repo_id"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil || parsed <= 0 {
			c.String(http.StatusBadRequest, "invalid repo_id")
			return
		}
		repoID = parsed
	}
	force := c.Query("refresh") == "true"
	if value := c.Query("refresh"); value != "" && value != "true" && value != "false" {
		c.String(http.StatusBadRequest, "refresh must be true or false")
		return
	}
	store := store.FromContext(c)
	configured, err := readTeamActivityRepositoryIDs(store)
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	if repoID != 0 && !containsTeamActivityRepo(configured, repoID) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	configuredSet := make(map[int64]bool, len(configured))
	for _, id := range configured {
		configuredSet[id] = true
	}
	authorized, err := store.RepoList(user, true, true, nil)
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	selectedRepos := make([]teamactivity.Repository, 0, len(configured))
	for _, repo := range authorized {
		if repo.ForgeID == user.ForgeID && configuredSet[repo.ID] && (repoID == 0 || repoID == repo.ID) {
			selectedRepos = append(selectedRepos, teamactivity.Repository{ID: repo.ID, Owner: repo.Owner, Name: repo.Name, FullName: repo.FullName, Branch: repo.Branch})
		}
	}
	selected, err := teamactivity.SelectRepositories(selectedRepos, repoID)
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if len(selected) == 0 {
		until := time.Now().UTC()
		c.JSON(http.StatusOK, teamactivity.Report{Source: "github", Since: until.Add(-time.Duration(days) * 24 * time.Hour), Until: until, GeneratedAt: until, Repositories: []teamactivity.Repository{}, Events: []teamactivity.Event{}})
		return
	}
	provider, err := server.Config.Services.Manager.ForgeFromUser(user)
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	if provider.Name() != "github" {
		c.JSON(http.StatusNotImplemented, gin.H{"code": "unsupported_forge"})
		return
	}
	endpoint := "https://api.github.com"
	if host := strings.TrimRight(provider.Config().URL, "/"); host != "https://github.com" {
		endpoint = host + "/api/v3"
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	forge.Refresh(ctx, provider, store, user)
	until := time.Now().UTC()
	since := until.Add(-time.Duration(days) * 24 * time.Hour)
	retentionStart := until.Add(-teamactivity.ActivityRetention)
	collector := teamactivity.Collector{BaseURL: endpoint, Token: user.AccessToken}
	report := teamactivity.Report{Source: "github", Since: since, Until: until, GeneratedAt: until, Repositories: []teamactivity.Repository{}, Events: []teamactivity.Event{}}
	caches := make([]teamactivity.RepositoryCache, len(selected))
	var workers sync.WaitGroup
	slots := make(chan struct{}, 3)
	for i := range selected {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				selected[index].Status = "partial"
				selected[index].Issues = []string{"collection_cancelled"}
				return
			}
			defer func() { <-slots }()
			repo := selected[index]
			lock := teamActivityRepoLocks[uint64(repo.ID)%uint64(len(teamActivityRepoLocks))]
			select {
			case lock <- struct{}{}:
			case <-ctx.Done():
				selected[index].Status = "partial"
				selected[index].Issues = []string{"collection_cancelled"}
				return
			}
			defer func() { <-lock }()
			cache, cacheErr := readTeamActivityCache(store, repo.ID)
			if cacheErr != nil {
				selected[index].Status = "partial"
				selected[index].Issues = []string{"cache_read_failed"}
				return
			}
			source := fmt.Sprintf("%s|%d|%s|%s", endpoint, user.ForgeID, repo.FullName, repo.Branch)
			if cache.Source != source {
				cache = teamactivity.RepositoryCache{Source: source}
			}
			previousAttempt := cache.LastAttempt
			repoCtx, repoCancel := context.WithTimeout(ctx, 12*time.Second)
			defer repoCancel()
			cache, selected[index] = collector.CollectIncremental(repoCtx, repo, cache, retentionStart, until, force)
			if !cache.LastAttempt.Equal(previousAttempt) {
				if err := writeTeamActivityCache(store, repo.ID, cache); err != nil {
					selected[index].Status = "partial"
					selected[index].Issues = append(selected[index].Issues, "cache_write_failed")
				}
			}
			caches[index] = cache
		}(i)
	}
	workers.Wait()
	allSynced := len(selected) > 0
	for i, repo := range selected {
		report.Repositories = append(report.Repositories, repo)
		if repo.Status != "complete" {
			report.Partial = true
		}
		if repo.SyncedAt == nil {
			allSynced = false
		} else if report.SyncedAt == nil || repo.SyncedAt.Before(*report.SyncedAt) {
			stamp := *repo.SyncedAt
			report.SyncedAt = &stamp
		}
		report.Events = append(report.Events, teamactivity.EventsInWindow(caches[i].Events, since, until)...)
	}
	if !allSynced {
		report.SyncedAt = nil
	}
	sort.Slice(report.Events, func(i, j int) bool { return report.Events[i].OccurredAt.After(report.Events[j].OccurredAt) })
	c.JSON(http.StatusOK, report)
}

func readTeamActivityRepositoryIDs(store store.Store) ([]int64, error) {
	value, err := store.ServerConfigGet(teamActivityReposConfigKey)
	if errors.Is(err, types.ErrRecordNotExist) {
		return []int64{}, nil
	}
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	if err := json.Unmarshal([]byte(value), &ids); err != nil {
		return nil, fmt.Errorf("invalid team activity repository configuration: %w", err)
	}
	return ids, nil
}

func readTeamActivityCache(store store.Store, repoID int64) (teamactivity.RepositoryCache, error) {
	row, err := store.TeamActivityCacheGet(repoID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return teamactivity.RepositoryCache{}, nil
	}
	if err != nil {
		return teamactivity.RepositoryCache{}, err
	}
	cache := teamactivity.RepositoryCache{}
	if err := json.Unmarshal([]byte(row.Payload), &cache); err != nil {
		return teamactivity.RepositoryCache{}, err
	}
	return cache, nil
}

func writeTeamActivityCache(store store.Store, repoID int64, cache teamactivity.RepositoryCache) error {
	value, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	return store.TeamActivityCacheSet(&model.TeamActivityCache{RepoID: repoID, Payload: string(value)})
}

func findTeamActivityRepo(repos []teamactivity.Repository, id int64) (teamactivity.Repository, bool) {
	for _, repo := range repos {
		if repo.ID == id {
			return repo, true
		}
	}
	return teamactivity.Repository{}, false
}

func containsTeamActivityRepo(ids []int64, id int64) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}
