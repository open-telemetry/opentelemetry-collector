// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol // import "go.opentelemetry.io/collector/otelcol"

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"github.com/spf13/cobra"

	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/otelcol/internal/metadata"
)

// newSchemaPrintSubCommand constructs a new print-schema command using the given CollectorSettings.
func newSchemaPrintSubCommand(set CollectorSettings) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "print-schema",
		Short: "Prints the Collector's embedded configuration schema (experimental)",
		Long: "Prints the embedded configuration schema for this collector distribution in JSON format.\n\n" +
			"This command is experimental. The schema is generated from the component schemas available at build time " +
			"and may be incomplete: components without a schema accept any configuration, and some invalid " +
			"configurations may not be rejected. Use \"validate\" to check a configuration.\n\n" +
			"The command is behind the " + metadata.PkgOtelcolPrintSchemaFeatureGate.ID() + " feature gate.",
		Args: cobra.ExactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !metadata.PkgOtelcolPrintSchemaFeatureGate.IsEnabled() {
				return fmt.Errorf("print-schema is experimental: enable it with --feature-gates=%s", metadata.PkgOtelcolPrintSchemaFeatureGate.ID())
			}
			if len(set.ConfigSchema) == 0 {
				return errors.New("collector does not have an embedded config schema")
			}

			var formatted bytes.Buffer
			if err := json.Indent(&formatted, set.ConfigSchema, "", "  "); err != nil {
				return fmt.Errorf("embedded config schema is not valid JSON: %w", err)
			}

			formatted.WriteByte('\n')
			_, err := formatted.WriteTo(cmd.OutOrStdout())
			return err
		},
	}

	// Accept --feature-gates so the command can be enabled without a config.
	flagSet := new(flag.FlagSet)
	featuregate.GlobalRegistry().RegisterFlags(flagSet)
	cmd.Flags().AddGoFlagSet(flagSet)
	return cmd
}
