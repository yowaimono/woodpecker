// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// pipelineKindHints batches the two name-only queries for a page of pipelines.
// Reading persisted steps also fixes historical CD runs without a data migration.
func (s storage) pipelineKindHints(ids []int64) (map[int64]*model.PipelineKindHints, error) {
	hints := make(map[int64]*model.PipelineKindHints, len(ids))
	// Keep IN clauses below SQLite's parameter limit, including ?all requests.
	const batchSize = 200
	for start := 0; start < len(ids); start += batchSize {
		batch := ids[start:min(start+batchSize, len(ids))]
		var workflows []*model.Workflow
		if err := s.engine.Cols("pipeline_id", "pid", "name", "state", "kind").
			In("pipeline_id", batch).Asc("pipeline_id", "pid").Find(&workflows); err != nil {
			return nil, err
		}
		parents := make(map[[2]int64]bool, len(workflows))
		for _, workflow := range workflows {
			if workflow.State == model.StatusSkipped {
				continue
			}
			if hints[workflow.PipelineID] == nil {
				hints[workflow.PipelineID] = &model.PipelineKindHints{}
			}
			if workflow.Kind == "ci" || workflow.Kind == "cd" {
				hints[workflow.PipelineID].Kinds = append(hints[workflow.PipelineID].Kinds, workflow.Kind)
				continue
			}
			parents[[2]int64{workflow.PipelineID, int64(workflow.PID)}] = true
			hints[workflow.PipelineID].Workflows = append(hints[workflow.PipelineID].Workflows, workflow.Name)
		}
		var steps []*model.Step
		if err := s.engine.Cols("pipeline_id", "ppid", "name", "state", "type").
			In("pipeline_id", batch).Asc("pipeline_id", "pid").Find(&steps); err != nil {
			return nil, err
		}
		for _, step := range steps {
			if !parents[[2]int64{step.PipelineID, int64(step.PPID)}] || step.State == model.StatusSkipped ||
				step.Type == model.StepTypeClone || step.Type == model.StepTypeService {
				continue
			}
			hints[step.PipelineID].Steps = append(hints[step.PipelineID].Steps, step.Name)
		}
	}
	return hints, nil
}

func (s storage) addPipelineKindHints(pipelines []*model.Pipeline) error {
	ids := make([]int64, 0, len(pipelines))
	for _, pipeline := range pipelines {
		ids = append(ids, pipeline.ID)
	}
	hints, err := s.pipelineKindHints(ids)
	if err != nil {
		return err
	}
	for _, pipeline := range pipelines {
		pipeline.KindHints = hints[pipeline.ID]
	}
	return nil
}

func (s storage) addFeedKindHints(feed []*model.Feed) error {
	ids := make([]int64, 0, len(feed))
	for _, item := range feed {
		if item.ID != 0 {
			ids = append(ids, item.ID)
		}
	}
	hints, err := s.pipelineKindHints(ids)
	if err != nil {
		return err
	}
	for _, item := range feed {
		item.KindHints = hints[item.ID]
	}
	return nil
}
