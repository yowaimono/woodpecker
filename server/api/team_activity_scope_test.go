// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

func TestTeamActivityAdminScopeOnlyListsActiveGitHubRepositories(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := store_mocks.NewMockStore(t)
	store.On("RepoListAll", true, mock.Anything).Return([]*model.Repo{
		{ID: 2, ForgeID: 1, Owner: "team", Name: "frontend", FullName: "team/frontend", Branch: "main"},
		{ID: 3, ForgeID: 2, Owner: "team", Name: "backend", FullName: "team/backend", Branch: "develop"},
	}, nil)
	store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1, Type: model.ForgeTypeGithub}, nil)
	store.On("ForgeGet", int64(2)).Return(&model.Forge{ID: 2, Type: model.ForgeTypeGitlab}, nil)
	store.On("ServerConfigGet", teamActivityReposConfigKey).Return(`[2]`, nil)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/team-activity/repositories", nil)
	c.Set("store", store)
	GetTeamActivityRepositories(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"repositories":[{"id":2,"full_name":"team/frontend","default_branch":"main","status":"","issues":null}],"selected_repo_ids":[2]}`, rec.Body.String())
}

func TestTeamActivityAdminScopeValidatesSelectionAndPersistsIt(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		status     int
		wantStored string
	}{
		{name: "valid", body: `{"repository_ids":[2]}`, status: http.StatusOK, wantStored: `[2]`},
		{name: "unknown", body: `{"repository_ids":[999]}`, status: http.StatusBadRequest},
		{name: "duplicate", body: `{"repository_ids":[2,2]}`, status: http.StatusBadRequest},
		{name: "non-github", body: `{"repository_ids":[3]}`, status: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			store := store_mocks.NewMockStore(t)
			store.On("RepoListAll", true, mock.Anything).Return([]*model.Repo{{ID: 2, ForgeID: 1}, {ID: 3, ForgeID: 2}}, nil)
			store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1, Type: model.ForgeTypeGithub}, nil)
			store.On("ForgeGet", int64(2)).Return(&model.Forge{ID: 2, Type: model.ForgeTypeGitlab}, nil)
			if test.wantStored != "" {
				store.On("ServerConfigSet", teamActivityReposConfigKey, test.wantStored).Return(nil)
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/api/team-activity/repositories", bytes.NewBufferString(test.body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("store", store)
			PutTeamActivityRepositories(c)
			require.Equal(t, test.status, rec.Code)
		})
	}
}

func TestTeamActivityAdminScopeRejectsTooManyRepositories(t *testing.T) {
	ids := make([]int64, teamActivityMaxRepositoriesForTest+1)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	body, err := json.Marshal(teamActivityScopeInput{RepositoryIDs: ids})
	require.NoError(t, err)
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/team-activity/repositories", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	PutTeamActivityRepositories(c)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

const teamActivityMaxRepositoriesForTest = 8
