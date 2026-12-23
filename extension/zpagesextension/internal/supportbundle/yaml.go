// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle // import "go.opentelemetry.io/collector/extension/zpagesextension/internal/supportbundle"

import (
	"fmt"

	"go.yaml.in/yaml/v4"
)

// yamlFile encodes v as YAML in one file at path. The values that the
// gatherers encode cannot cause an error. This function keeps the error check
// in one location, where a test can make it fail.
func yamlFile(path string, v any) ([]File, error) {
	content, err := yaml.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal %s: %w", path, err)
	}
	return []File{{Path: path, Content: content}}, nil
}
