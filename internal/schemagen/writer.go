// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package schemagen // import "go.opentelemetry.io/collector/internal/schemagen"

import (
	"encoding/json"
	"os"
)

const fileName = "config.schema.json"

// WriteJSONSchema writes the given ConfigMetadata as a JSON Schema file
// named "config.schema.json" in the specified directory.
func WriteJSONSchema(dir, id, title string, md *ConfigsMetadata) error {
	jsonSchema := FromMetadata(id, title, md)

	data, err := json.MarshalIndent(jsonSchema, "", "  ")
	if err != nil {
		return err
	}

	// Write the file through an os.Root so that a symlink named config.schema.json
	// already present in dir cannot redirect the write outside of it.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	return root.WriteFile(fileName, data, 0o600)
}
