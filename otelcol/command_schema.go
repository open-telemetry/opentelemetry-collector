// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol // import "go.opentelemetry.io/collector/otelcol"

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

// newSchemaPrintSubCommand constructs a new print-schema command using the given CollectorSettings.
func newSchemaPrintSubCommand(set CollectorSettings) *cobra.Command {
	return &cobra.Command{
		Use:   "print-schema",
		Short: "Prints the Collector's embedded configuration schema (experimental)",
		Long: "Prints the embedded configuration schema for this collector distribution in JSON format.\n\n" +
			"This command is experimental. The schema is generated from the component schemas available at build time " +
			"and may be incomplete: components without a schema accept any configuration, and some invalid " +
			"configurations may not be rejected. Use \"validate\" to check a configuration.",
		Args: cobra.ExactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if len(set.ConfigSchema) == 0 {
				return errors.New("collector does not have an embedded config schema")
			}

			var formatted bytes.Buffer
			if err := json.Indent(&formatted, set.ConfigSchema, "", "  "); err != nil {
				return fmt.Errorf("embedded config schema is not valid JSON: %w", err)
			}

			if _, err := formatted.WriteTo(cmd.OutOrStdout()); err != nil {
				return err
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout())
			return err
		},
	}
}
