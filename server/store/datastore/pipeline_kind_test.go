// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestPipelineKindHintsAcrossLists(t *testing.T) {
	s, closeStore := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step),
		new(model.Repo), new(model.User), new(model.Org), new(model.Perm))
	defer closeStore()
	user := &model.User{Login: "reader"}
	require.NoError(t, s.CreateUser(user))
	repo := &model.Repo{Owner: "team", Name: "frontend", FullName: "team/frontend", ForgeRemoteID: "1", IsActive: true}
	require.NoError(t, s.CreateRepo(repo))
	require.NoError(t, s.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo.ID, Push: true}))
	pipeline := &model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "develop", Status: model.StatusRunning, DeployTo: "test"}
	require.NoError(t, s.CreatePipeline(pipeline))
	require.NoError(t, s.WorkflowsCreate([]*model.Workflow{
		{PipelineID: pipeline.ID, PID: 1, Name: "test", State: model.StatusRunning,
			Environ: map[string]string{"PRIVATE_VALUE": "must-not-leak"},
			Children: []*model.Step{
				{PipelineID: pipeline.ID, PID: 4, PPID: 1, Name: "Activate and verify test frontend", State: model.StatusRunning},
				{PipelineID: pipeline.ID, PID: 5, PPID: 1, Name: "Publish skipped", State: model.StatusSkipped},
				{PipelineID: pipeline.ID, PID: 6, PPID: 1, Name: "Deploy clone", State: model.StatusSuccess, Type: model.StepTypeClone},
			}},
		{PipelineID: pipeline.ID, PID: 2, Name: "deploy-skipped", Kind: "cd", State: model.StatusSkipped},
		{PipelineID: pipeline.ID, PID: 3, Name: "deployment-tests", Kind: "ci", State: model.StatusSuccess,
			Children: []*model.Step{{PipelineID: pipeline.ID, PID: 7, PPID: 3, Name: "Deploy fixture", State: model.StatusSuccess}}},
		// Same PID in another pipeline must not influence classification or leak names.
		{PipelineID: pipeline.ID + 100, PID: 1, Name: "other-private-workflow", Kind: "cd", State: model.StatusSuccess},
	}))
	want := &model.PipelineKindHints{
		Kinds: []string{"ci"}, Workflows: []string{"test"}, Steps: []string{"Activate and verify test frontend"},
	}
	list, err := s.GetPipelineList(repo, nil, nil)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, want, list[0].KindHints)
	assert.Nil(t, list[0].Workflows, "list must not load full workflow trees")
	latest, err := s.GetRepoLatestPipelines([]int64{repo.ID})
	require.NoError(t, err)
	require.Len(t, latest, 1)
	assert.Equal(t, want, latest[0].KindHints)
	for name, read := range map[string]func() ([]*model.Feed, error){
		"queue": s.GetPipelineQueue,
		"feed":  func() ([]*model.Feed, error) { return s.UserFeed(user) },
		"repos": func() ([]*model.Feed, error) { return s.RepoListLatest(user) },
	} {
		t.Run(name, func(t *testing.T) {
			feed, err := read()
			require.NoError(t, err)
			require.Len(t, feed, 1)
			assert.Equal(t, want, feed[0].KindHints)
			assert.Equal(t, "test", feed[0].DeployTo)
			data, err := json.Marshal(feed[0].ToAPIModel())
			require.NoError(t, err)
			assert.NotContains(t, string(data), "must-not-leak")
			assert.NotContains(t, string(data), "other-private-workflow")
		})
	}
}

func TestPipelineKindHintsBatchesLargePages(t *testing.T) {
	s, closeStore := newTestStore(t, new(model.Workflow), new(model.Step))
	defer closeStore()
	ids := make([]int64, 405)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	require.NoError(t, s.WorkflowsCreate([]*model.Workflow{{PipelineID: 405, PID: 1, Name: "deploy", Kind: "cd", State: model.StatusPending}}))
	hints, err := s.pipelineKindHints(ids)
	require.NoError(t, err)
	assert.Equal(t, []string{"cd"}, hints[405].Kinds)
	assert.Len(t, hints, 1)
	assert.NoError(t, s.addPipelineKindHints(nil))
	assert.NoError(t, s.addFeedKindHints([]*model.Feed{{ID: 0}}))
}
