// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol // import "go.opentelemetry.io/collector/otelcol"

import (
	"flag"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// newValidateSubCommand constructs a new validate sub command using the given CollectorSettings.
func newValidateSubCommand(set CollectorSettings, flagSet *flag.FlagSet) *cobra.Command {
	var showWarnings bool
	validateCmd := &cobra.Command{
		Use:   "validate",
		Short: "Validates the config without running the collector",
		Args:  cobra.ExactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := updateSettingsUsingFlags(&set, flagSet); err != nil {
				return err
			}
			col, err := NewCollector(set)
			if err != nil {
				return err
			}
			var logger *zap.Logger
			if showWarnings {
				encoderConfig := zap.NewProductionEncoderConfig()
				encoderConfig.EncodeTime = zapcore.ISO8601TimeEncoder
				logger = zap.New(zapcore.NewCore(
					zapcore.NewConsoleEncoder(encoderConfig),
					zapcore.Lock(zapcore.AddSync(cmd.ErrOrStderr())),
					zap.LevelEnablerFunc(func(level zapcore.Level) bool { return level == zapcore.WarnLevel }),
				), set.LoggingOptions...)
			}
			return col.dryRun(cmd.Context(), logger)
		},
	}
	validateCmd.Flags().BoolVar(&showWarnings, "show-warnings", false, "Show warning-level logs from pipeline component construction on stderr")
	validateCmd.Flags().AddGoFlagSet(flagSet)
	return validateCmd
}
