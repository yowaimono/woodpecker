// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func TestTeamActivityCachePersistence(t *testing.T) {
	s, closer := newTestStore(t, new(model.TeamActivityCache))
	defer closer()
	_, err := s.TeamActivityCacheGet(17)
	require.ErrorIs(t, err, types.ErrRecordNotExist)
	// A normal activity snapshot is much larger than a settings VARCHAR column.
	payload := `{"events":"` + strings.Repeat("activity", 8192) + `"}`
	require.NoError(t, s.TeamActivityCacheSet(&model.TeamActivityCache{RepoID: 17, Payload: payload}))
	// A new storage instance reads the saved row, with no process-local cache.
	reloaded := storage{engine: s.engine}
	row, err := reloaded.TeamActivityCacheGet(17)
	require.NoError(t, err)
	require.Equal(t, payload, row.Payload)
	require.NoError(t, reloaded.TeamActivityCacheSet(&model.TeamActivityCache{RepoID: 17, Payload: `{"events":[]}`}))
	row, err = s.TeamActivityCacheGet(17)
	require.NoError(t, err)
	require.Equal(t, `{"events":[]}`, row.Payload)
	_, err = s.TeamActivityCacheGet(18)
	require.ErrorIs(t, err, types.ErrRecordNotExist)
}
