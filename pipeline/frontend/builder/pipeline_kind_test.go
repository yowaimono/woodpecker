// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package builder

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
)

func TestPipelineKindDeclaration(t *testing.T) {
	for _, kind := range []string{"ci", "cd"} {
		t.Run(kind, func(t *testing.T) {
			m := &testMetadata{pipelineEvent: "push", branch: "develop"}
			b := PipelineBuilder{
				GetWorkflowMetadata: m.GetWorkflowMetadata,
				RepoTrusted:         &metadata.TrustedConfiguration{},
				Yamls: []*YamlFile{{Name: "test.yml", Data: []byte("pipeline_kind: " + kind + `
when:
  - event: push
    branch: develop
steps:
  - name: build
    image: alpine
    commands: [echo build]
`)}},
			}
			items, err := b.Build()
			require.NoError(t, err)
			require.Len(t, items, 1)
			assert.Equal(t, kind, items[0].Workflow.Kind)
			assert.NotContains(t, items[0].Labels, "pipeline_kind", "classification must not change agent routing")
			m.branch = "main"
			items, err = b.Build()
			require.NoError(t, err)
			assert.Empty(t, items, "classification must not change trigger conditions")
		})
	}
}
