// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package model

// TeamActivityCache stores sanitized activity, never OAuth credentials.
type TeamActivityCache struct {
	RepoID  int64  `xorm:"pk 'repo_id'"`
	Payload string `xorm:"LONGTEXT 'payload'"`
}

func (TeamActivityCache) TableName() string {
	return "team_activity_cache"
}
