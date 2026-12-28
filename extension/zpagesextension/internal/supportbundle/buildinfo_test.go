// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle

import (
	"context"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildInfoGathererName(t *testing.T) {
	assert.Equal(t, BuildInfoName, BuildInfoGatherer{}.Name())
}

func TestBuildInfoGatherer(t *testing.T) {
	bi := &debug.BuildInfo{GoVersion: "go1.26.0", Path: "example.com/otelcol", Main: debug.Module{Path: "example.com/otelcol", Version: "v1.2.3"}}
	files, err := BuildInfoGatherer{Read: func() (*debug.BuildInfo, bool) { return bi, true }}.Gather(context.Background())
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, "build_info.txt", files[0].Path)
	assert.Equal(t, bi.String(), string(files[0].Content))

	_, err = BuildInfoGatherer{Read: func() (*debug.BuildInfo, bool) { return nil, false }}.Gather(context.Background())
	require.ErrorIs(t, err, ErrUnavailable)

	// Test binaries have build info, so the default reader works.
	files, err = BuildInfoGatherer{}.Gather(context.Background())
	require.NoError(t, err)
	assert.NotEmpty(t, files[0].Content)
}
