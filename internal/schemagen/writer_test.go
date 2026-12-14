// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package schemagen

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWriteJSONSchema(t *testing.T) {
	dir := t.TempDir()
	md := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"endpoint": {Type: "string"},
		},
	}}

	err := WriteJSONSchema(dir, "test", "test", md)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(dir, fileName)) // #nosec G304
	require.NoError(t, err)
	require.Contains(t, string(content), `"$schema"`)
	require.Contains(t, string(content), `"endpoint"`)
}

func TestWriteJSONSchema_OmitsInternalFields(t *testing.T) {
	dir := t.TempDir()
	md := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"endpoint": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "string"},
			},
		},
	}}

	err := WriteJSONSchema(dir, "test", "test", md)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(dir, fileName)) // #nosec G304
	require.NoError(t, err)
	require.NotContains(t, string(content), "go_struct")
}

func TestWriteJSONSchema_InvalidDir(t *testing.T) {
	md := &ConfigsMetadata{Config: &ConfigMetadata{Type: "object"}}
	err := WriteJSONSchema("/nonexistent/path/that/does/not/exist", "test", "test", md)
	require.Error(t, err)
}

func TestWriteJSONSchema_SymlinkOutsideDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires extra privileges on windows")
	}
	dir := t.TempDir()
	md := &ConfigsMetadata{Config: &ConfigMetadata{Type: "object"}}
	// A symlink already present in the directory must not redirect the schema outside of it.
	target := filepath.Join(t.TempDir(), "target")
	require.NoError(t, os.Symlink(target, filepath.Join(dir, fileName)))

	err := WriteJSONSchema(dir, "test", "test", md)
	require.Error(t, err)

	_, err = os.Stat(target)
	require.ErrorIs(t, err, os.ErrNotExist, "schema should not be written outside the directory")
}
