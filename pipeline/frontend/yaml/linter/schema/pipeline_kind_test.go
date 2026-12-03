// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package schema_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/linter/schema"
)

func TestPipelineKindSchema(t *testing.T) {
	for _, kind := range []string{"ci", "cd", "unknown", "CI", "42"} {
		t.Run(kind, func(t *testing.T) {
			_, err := schema.LintString("pipeline_kind: " + kind + "\nsteps:\n  build:\n    image: alpine\n    commands: [echo build]\n")
			if kind == "ci" || kind == "cd" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}
