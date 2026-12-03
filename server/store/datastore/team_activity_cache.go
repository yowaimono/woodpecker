// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package datastore

import "go.woodpecker-ci.org/woodpecker/v3/server/model"

func (s storage) TeamActivityCacheGet(repoID int64) (*model.TeamActivityCache, error) {
	cache := &model.TeamActivityCache{}
	return cache, wrapGet(s.engine.ID(repoID).Get(cache))
}

func (s storage) TeamActivityCacheSet(cache *model.TeamActivityCache) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return err
		}
		exists, err := sess.ID(cache.RepoID).Exist(new(model.TeamActivityCache))
		if err != nil {
			return err
		}
		if exists {
			if _, err := sess.ID(cache.RepoID).Cols("payload").Update(cache); err != nil {
				return err
			}
		} else if _, err := sess.Insert(cache); err != nil {
			return err
		}
		return sess.Commit()
	})
}
