// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

//go:build test

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/teamactivity"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

type activityProviderFixture struct {
	mu    sync.Mutex
	Calls int
	Fail  bool
	Next  bool
}

// newActivityIntegrationApp uses the real handlers, admin middleware and migrated
// SQLite database. Only GitHub and identities are synthetic test fixtures.
func newActivityIntegrationApp(t *testing.T) (*gin.Engine, store.Store, *activityProviderFixture) {
	t.Helper()
	s := newTestStore(t)
	users := map[string]*model.User{
		"admin":    {ID: 17, ForgeID: 2, ForgeRemoteID: "17", Login: "demo-admin", Admin: true, AccessToken: "synthetic-token"},
		"reader":   {ID: 18, ForgeID: 2, ForgeRemoteID: "18", Login: "demo-reader", AccessToken: "synthetic-token"},
		"outsider": {ID: 19, ForgeID: 2, ForgeRemoteID: "19", Login: "demo-outsider", AccessToken: "synthetic-token"},
	}
	for _, user := range users {
		user.Hash = user.Login
		require.NoError(t, s.CreateUser(user))
	}
	repos := []*model.Repo{
		{ID: 1, ForgeID: 2, ForgeRemoteID: "101", Owner: "demo-team", Name: "backend", FullName: "demo-team/backend", Branch: "main", IsActive: true},
		{ID: 2, ForgeID: 2, ForgeRemoteID: "102", Owner: "demo-team", Name: "frontend", FullName: "demo-team/frontend", Branch: "main", IsActive: true},
		{ID: 3, ForgeID: 2, ForgeRemoteID: "103", Owner: "demo-team", Name: "archive", FullName: "demo-team/archive", Branch: "main", IsActive: true},
	}
	for _, repo := range repos {
		require.NoError(t, s.CreateRepo(repo))
		require.NoError(t, s.PermUpsert(&model.Perm{UserID: 17, RepoID: repo.ID, Push: true, Pull: true}))
	}
	require.NoError(t, s.PermUpsert(&model.Perm{UserID: 18, RepoID: 1, Push: true, Pull: true}))
	require.NoError(t, s.ForgeCreate(&model.Forge{ID: 2, Type: model.ForgeTypeGithub, URL: "https://github.com"}))
	fixture := &activityProviderFixture{}
	now := time.Now().UTC().Truncate(time.Second)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.mu.Lock()
		fixture.Calls++
		fail, next := fixture.Fail, fixture.Next
		fixture.mu.Unlock()
		if fail {
			http.Error(w, "upstream failure", http.StatusServiceUnavailable)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/pulls") {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]any{map[string]any{
				"number": 42, "title": "Improve team activity", "html_url": "https://example.test/pull/42",
				"merged_at": now.Add(-time.Hour), "created_at": now.Add(-3 * time.Hour), "updated_at": now.Add(-time.Hour),
				"user": map[string]any{"id": 7, "login": "demo-developer"},
			}})
			return
		}
		items := []any{map[string]any{
			"sha": "initial", "author": map[string]any{"id": 7, "login": "demo-developer"},
			"html_url": "https://example.test/commit/initial",
			"commit":   map[string]any{"message": "Add global repository scope", "author": map[string]any{"name": "Developer"}, "committer": map[string]any{"date": now.Add(-time.Hour)}},
		}}
		if next {
			items = append(items, map[string]any{
				"sha": "incremental", "author": map[string]any{"id": 8, "login": "demo-reviewer"},
				"html_url": "https://example.test/commit/incremental",
				"commit":   map[string]any{"message": "Incremental activity update", "author": map[string]any{"name": "Reviewer"}, "committer": map[string]any{"date": now.Add(-time.Minute)}},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	}))
	t.Cleanup(upstream.Close)
	previous := server.Config.Services.Manager
	t.Cleanup(func() { server.Config.Services.Manager = previous })
	manager := manager_mocks.NewMockManager(t)
	provider := forge_mocks.NewMockForge(t)
	manager.On("ForgeFromUser", mock.Anything).Return(provider, nil).Maybe()
	provider.On("Name").Return("github").Maybe()
	provider.On("Config").Return(metadata.Forge{URL: upstream.URL}).Maybe()
	server.Config.Services.Manager = manager
	app := gin.New()
	app.Use(func(c *gin.Context) {
		name := c.GetHeader("X-Team-Test-User")
		if name == "" {
			name = "admin"
		}
		c.Set("user", users[name])
		c.Set("store", s)
	})
	app.GET("/api/user/team-activity", session.MustUser(), GetTeamActivity)
	app.GET("/api/team-activity/repositories", session.MustAdmin(), GetTeamActivityRepositories)
	app.PUT("/api/team-activity/repositories", session.MustAdmin(), PutTeamActivityRepositories)
	return app, s, fixture
}

func requestActivityApp(app *gin.Engine, method, path, body, user string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Team-Test-User", user)
	app.ServeHTTP(recorder, req)
	return recorder
}

func TestTeamActivitySettingsAndIncrementalPersistenceIntegration(t *testing.T) {
	app, s, fixture := newActivityIntegrationApp(t)
	response := requestActivityApp(app, http.MethodPut, "/api/team-activity/repositories", `{"repository_ids":[1,2]}`, "admin")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	response = requestActivityApp(app, http.MethodGet, "/api/user/team-activity?days=30", "", "admin")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var initial teamactivity.Report
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &initial))
	require.Len(t, initial.Events, 4)
	require.NotNil(t, initial.SyncedAt)
	row, err := s.TeamActivityCacheGet(1)
	require.NoError(t, err)
	require.NotContains(t, row.Payload, "synthetic-token")
	require.NotContains(t, response.Body.String(), "archive")
	fixture.mu.Lock()
	calls := fixture.Calls
	fixture.mu.Unlock()
	// A separate request/context reuses persisted 90-day activity for any view.
	response = requestActivityApp(app, http.MethodGet, "/api/user/team-activity?days=7", "", "admin")
	require.Equal(t, http.StatusOK, response.Code)
	fixture.mu.Lock()
	require.Equal(t, calls, fixture.Calls)
	fixture.Next = true
	fixture.mu.Unlock()
	response = requestActivityApp(app, http.MethodGet, "/api/user/team-activity?days=30&refresh=true", "", "admin")
	var updated teamactivity.Report
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &updated))
	require.Len(t, updated.Events, 6, "old records are deduplicated; new records are added")
	response = requestActivityApp(app, http.MethodGet, "/api/user/team-activity", "", "reader")
	var restricted teamactivity.Report
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &restricted))
	require.Len(t, restricted.Repositories, 1)
	require.Len(t, restricted.Events, 3)
	for _, event := range restricted.Events {
		require.EqualValues(t, 1, event.RepoID)
	}
	response = requestActivityApp(app, http.MethodGet, "/api/user/team-activity", "", "outsider")
	require.NotContains(t, response.Body.String(), "demo-team")
	response = requestActivityApp(app, http.MethodGet, "/api/user/team-activity?repo_id=2", "", "reader")
	require.Equal(t, http.StatusNotFound, response.Code)
	response = requestActivityApp(app, http.MethodPut, "/api/team-activity/repositories", `{"repository_ids":[3]}`, "reader")
	require.Equal(t, http.StatusForbidden, response.Code)
	response = requestActivityApp(app, http.MethodGet, "/api/team-activity/repositories", "", "reader")
	require.Equal(t, http.StatusForbidden, response.Code)
	fixture.mu.Lock()
	fixture.Fail = true
	fixture.mu.Unlock()
	response = requestActivityApp(app, http.MethodGet, "/api/user/team-activity?refresh=true", "", "admin")
	var failed teamactivity.Report
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &failed))
	require.True(t, failed.Partial)
	require.Len(t, failed.Events, 6, "a failed sync must preserve the last snapshot")
	require.Equal(t, updated.SyncedAt, failed.SyncedAt)
	// Changing the tracked branch must not reuse records from the old source.
	repo, err := s.GetRepo(1)
	require.NoError(t, err)
	repo.Branch = "develop"
	require.NoError(t, s.UpdateRepo(repo))
	response = requestActivityApp(app, http.MethodGet, "/api/user/team-activity?repo_id=1&refresh=true", "", "admin")
	var changedBranch teamactivity.Report
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &changedBranch))
	require.Empty(t, changedBranch.Events)
	require.True(t, changedBranch.Partial)
	response = requestActivityApp(app, http.MethodPut, "/api/team-activity/repositories", `{"repository_ids":[]}`, "admin")
	require.Equal(t, http.StatusOK, response.Code)
	response = requestActivityApp(app, http.MethodGet, "/api/user/team-activity", "", "admin")
	require.Contains(t, response.Body.String(), `"events":[]`)
}
