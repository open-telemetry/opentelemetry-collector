// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestYAMLFile(t *testing.T) {
	files, err := yamlFile("a.yaml", map[string]string{"k": "v"})
	require.NoError(t, err)
	assert.Equal(t, []File{{Path: "a.yaml", Content: []byte("k: v\n")}}, files)

	// YAML cannot encode a function.
	_, err = yamlFile("b.yaml", func() {})
	assert.ErrorContains(t, err, "marshal b.yaml")
}
