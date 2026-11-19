// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// gatherOne runs g, checks that it returns one file at path and decodes the
// file into out.
func gatherOne(t *testing.T, g Gatherer, path string, out any) {
	t.Helper()
	files, err := g.Gather(context.Background())
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, path, files[0].Path)
	require.NoError(t, yaml.Unmarshal(files[0].Content, out))
}
