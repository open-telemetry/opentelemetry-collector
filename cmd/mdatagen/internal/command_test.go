// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package internal

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/cmd/mdatagen/internal/cfggen"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/internal/schemagen"
)

func TestNewCommand(t *testing.T) {
	cmd, err := NewCommand()
	require.NoError(t, err)

	assert.NotNil(t, cmd)
	assert.IsType(t, &cobra.Command{}, cmd)
	assert.Equal(t, "mdatagen", cmd.Use)
	assert.True(t, cmd.SilenceUsage)
}

func TestIsComponent(t *testing.T) {
	tests := []struct {
		name   string
		status *Status
		want   bool
	}{
		{name: "component class", status: &Status{Class: "receiver"}, want: true},
		{name: "internal class", status: &Status{Class: "internal"}, want: false},
		{name: "nil status", status: nil, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isComponent(tt.status))
		})
	}
}

func TestTemplateClassPredicates_NilStatus(t *testing.T) {
	predicates := []string{
		"isExporter",
		"isProcessor",
		"isReceiver",
		"isExtension",
		"isConnector",
		"isScraper",
		"isCommand",
		"isComponent",
	}

	nilFns := getTemplateFuncMap(Metadata{Type: "subcomponent"}, "go.opentelemetry.io/collector")
	for _, name := range predicates {
		fn, ok := nilFns[name].(func() bool)
		require.True(t, ok, "expected func() bool for %s", name)
		assert.False(t, fn(), "expected %s() to be false when Status is nil", name)
	}

	exporterFns := getTemplateFuncMap(Metadata{Type: "test", Status: &Status{Class: "exporter"}}, "go.opentelemetry.io/collector")
	assert.True(t, exporterFns["isExporter"].(func() bool)())
	assert.False(t, exporterFns["isReceiver"].(func() bool)())
}

func TestCommandNoArgs(t *testing.T) {
	cmd, err := NewCommand()
	require.NoError(t, err)

	cmd.SetArgs([]string{})
	err = cmd.Execute()

	require.Error(t, err)
}

func TestCommandErrorOutputOnce(t *testing.T) {
	cmd, err := NewCommand()
	require.NoError(t, err)

	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"/nonexistent/path/metadata.yaml"})

	err = cmd.Execute()
	require.Error(t, err)
	out := stderr.String()
	require.NotEmpty(t, out)

	msg := err.Error()
	assert.Equal(t, 1, strings.Count(out, msg), out)
}

func TestCheckStability(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "checkstabilitytest")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module checkstabilitytest\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "component.go"), []byte("package checkstabilitytest\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metadata.yaml"), []byte(`type: sample
status:
  class: receiver
  stability:
    stable: [metrics]
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, centralConfigFileName), []byte("stability:\n  coverage:\n    stable: 80\n"), 0o600))
	metadataFile := filepath.Join(dir, "metadata.yaml")

	t.Run("passes above target", func(t *testing.T) {
		profile := filepath.Join(dir, "cover_high.out")
		require.NoError(t, os.WriteFile(profile, []byte("mode: atomic\ncheckstabilitytest/foo.go:1.1,10.2 8 1\n"), 0o600))

		cmd, err := NewCommand()
		require.NoError(t, err)
		cmd.SetArgs([]string{"check-stability", "--profile", profile, metadataFile})
		require.NoError(t, cmd.Execute())
	})

	t.Run("fails below target", func(t *testing.T) {
		profile := filepath.Join(dir, "cover_low.out")
		require.NoError(t, os.WriteFile(profile, []byte("mode: atomic\ncheckstabilitytest/foo.go:1.1,10.2 8 0\n"), 0o600))

		cmd, err := NewCommand()
		require.NoError(t, err)
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"check-stability", "--profile", profile, metadataFile})
		err = cmd.Execute()
		require.Error(t, err)
		assert.ErrorContains(t, err, "below the 80.0% target")
	})

	t.Run("requires --profile", func(t *testing.T) {
		cmd, err := NewCommand()
		require.NoError(t, err)
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"check-stability", metadataFile})
		require.Error(t, cmd.Execute())
	})
}

func TestRunContents(t *testing.T) {
	tests := []struct {
		yml                               string
		wantMetricsGenerated              bool
		wantLogsBuilderGenerated          bool
		wantEventsGenerated               bool
		wantMetricsContext                bool
		wantLogsGenerated                 bool
		wantConfigGenerated               bool
		wantTelemetryGenerated            bool
		wantResourceAttributesGenerated   bool
		wantReadmeGenerated               bool
		wantStatusGenerated               bool
		wantSendingQueueFunctionGenerated bool
		wantComponentTestGenerated        bool
		wantBuildTag                      string
		wantReadmePlatform                string
		wantGoleakIgnore                  bool
		wantGoleakSkip                    bool
		wantGoleakSetup                   bool
		wantGoleakTeardown                bool
		wantFeatureGatesGenerated         bool
		wantEntitiesGenerated             bool
		wantEntityMetricsGenerated        bool
		wantConfigSchemaGenerated         bool
		wantMetricsSchemaYamlGenerated    bool
		wantConfigDocGenerated            bool
		wantErr                           bool
		wantOrderErr                      bool
		wantRunErr                        bool
		wantAttributes                    []string
	}{
		{
			yml:     "invalid.yaml",
			wantErr: true,
		},
		{
			yml:          "unsorted_rattr.yaml",
			wantOrderErr: true,
		},
		{
			yml:                        "basic_connector.yaml",
			wantErr:                    false,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "basic_receiver.yaml",
			wantLogsBuilderGenerated:   true,
			wantErr:                    false,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantLogsGenerated:          true,
		},
		{
			yml:                 "basic_pkg.yaml",
			wantErr:             false,
			wantStatusGenerated: false,
			wantReadmeGenerated: true,
		},
		{
			yml:                        "metrics_and_type.yaml",
			wantMetricsGenerated:       true,
			wantConfigGenerated:        true,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                             "resource_attributes_only.yaml",
			wantLogsBuilderGenerated:        true,
			wantConfigGenerated:             true,
			wantStatusGenerated:             true,
			wantResourceAttributesGenerated: true,
			wantReadmeGenerated:             true,
			wantComponentTestGenerated:      true,
			wantLogsGenerated:               true,
		},
		{
			yml:                        "status_only.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "with_tests_receiver.yaml",
			wantLogsBuilderGenerated:   true,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantLogsGenerated:          true,
		},
		{
			yml:                               "with_tests_exporter.yaml",
			wantStatusGenerated:               true,
			wantSendingQueueFunctionGenerated: true,
			wantReadmeGenerated:               true,
			wantComponentTestGenerated:        true,
		},
		{
			yml:                        "with_tests_processor.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "with_tests_extension.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "with_tests_connector.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "with_tests_profiles_connector.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "with_goleak_ignores.yaml",
			wantStatusGenerated:        true,
			wantGoleakIgnore:           true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "with_goleak_skip.yaml",
			wantStatusGenerated:        true,
			wantGoleakSkip:             true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "with_goleak_setup.yaml",
			wantStatusGenerated:        true,
			wantGoleakSetup:            true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "with_goleak_teardown.yaml",
			wantStatusGenerated:        true,
			wantGoleakTeardown:         true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "with_telemetry.yaml",
			wantLogsBuilderGenerated:   true,
			wantStatusGenerated:        true,
			wantTelemetryGenerated:     true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantAttributes:             []string{"name"},
			wantLogsGenerated:          true,
		},
		{
			yml:                        "invalid_telemetry_missing_value_type_for_histogram.yaml",
			wantErr:                    true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "async_metric.yaml",
			wantMetricsGenerated:       true,
			wantConfigGenerated:        true,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "custom_generated_package_name.yaml",
			wantLogsBuilderGenerated:   true,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantLogsGenerated:          true,
		},
		{
			yml:                             "entity_valid.yaml",
			wantConfigGenerated:             true,
			wantResourceAttributesGenerated: true,
			wantStatusGenerated:             true,
			wantReadmeGenerated:             true,
			wantComponentTestGenerated:      true,
		},
		{
			yml:                        "entity_metrics_events_valid.yaml",
			wantConfigGenerated:        true,
			wantMetricsGenerated:       true,
			wantEventsGenerated:        true,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantEntitiesGenerated:      true,
			wantEntityMetricsGenerated: true,
		},
		{
			yml:                        "feature_gates.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantFeatureGatesGenerated:  true,
		},
		{
			yml:                        "with_conditional_attribute.yaml",
			wantLogsBuilderGenerated:   true,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantMetricsGenerated:       true,
			wantLogsGenerated:          true,
			wantConfigGenerated:        true,
			wantComponentTestGenerated: true,
		},
		{
			yml:                        "events/basic_event.yaml",
			wantLogsBuilderGenerated:   true,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantConfigGenerated:        true,
			wantEventsGenerated:        true,
			wantLogsGenerated:          true,
		},
		{
			yml:                        "with_config.yaml",
			wantLogsBuilderGenerated:   true,
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantLogsGenerated:          true,
			wantComponentTestGenerated: true,
			wantConfigSchemaGenerated:  true,
			wantConfigDocGenerated:     true,
		},
		{
			yml:        "with_invalid_config_ref.yaml",
			wantRunErr: true,
		},
		{
			yml:                        "versioned_metric.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantFeatureGatesGenerated:  true,
			wantMetricsGenerated:       true,
			wantConfigGenerated:        true,
		},
		{
			yml:                        "versioned_metric_different_attributes.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantFeatureGatesGenerated:  true,
			wantMetricsGenerated:       true,
			wantConfigGenerated:        true,
		},
		{
			yml:                        "supported_platforms.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantBuildTag:               "//go:build linux || windows",
			wantReadmePlatform:         "| Supported Platforms | linux, windows |",
		},
		{
			yml:                        "unsupported_platforms.yaml",
			wantStatusGenerated:        true,
			wantReadmeGenerated:        true,
			wantComponentTestGenerated: true,
			wantBuildTag:               "//go:build !freebsd && !illumos",
			wantReadmePlatform:         "| Unsupported Platforms | freebsd, illumos |",
		},
	}
	for _, tt := range tests {
		t.Run(tt.yml, func(t *testing.T) {
			tmpdir := filepath.Join(t.TempDir(), "shortname")
			err := os.MkdirAll(tmpdir, 0o750)
			require.NoError(t, err)
			ymlContent, err := os.ReadFile(filepath.Join("testdata", tt.yml))
			require.NoError(t, err)
			metadataFile := filepath.Join(tmpdir, "metadata.yaml")
			require.NoError(t, os.WriteFile(metadataFile, ymlContent, 0o600)) // #nosec G703
			require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "empty.go"), []byte("package shortname"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "go.mod"), []byte("module shortname"), 0o600))
			readmeContent := `
<!-- status autogenerated section -->
foo
<!-- end autogenerated section -->`
			if tt.wantConfigDocGenerated {
				readmeContent += `

<!-- config autogenerated section -->
<!-- end config autogenerated section -->`
			}
			require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "README.md"), []byte(readmeContent), 0o600))
			md, err := LoadMetadata(metadataFile)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			generatedPackageDir := filepath.Join("internal", md.GeneratedPackageName)
			require.NoError(t, os.MkdirAll(filepath.Join(tmpdir, generatedPackageDir), 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(tmpdir, generatedPackageDir, "generated_status.go"), []byte("status"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(tmpdir, generatedPackageDir, "generated_telemetry_test.go"), []byte("test"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(tmpdir, generatedPackageDir, "generated_component_test.go"), []byte("test"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(tmpdir, generatedPackageDir, "generated_feature_gates.go"), []byte("// stale"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "documentation.md"), []byte("stale documentation"), 0o600))

			err = run(metadataFile)
			if tt.wantOrderErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), "metadata.yaml ordering check failed")
				return
			}
			if tt.wantRunErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), "failed to generate config files")
				return
			}
			require.NoError(t, err)

			// Documentation is generated when any of these features are present
			wantDocumentationGenerated := tt.wantFeatureGatesGenerated || tt.wantMetricsGenerated || tt.wantTelemetryGenerated || tt.wantResourceAttributesGenerated || tt.wantEventsGenerated || (md.SendingQueue != nil && !md.SendingQueue.IsImplicit())

			var contents []byte
			if tt.wantMetricsGenerated {
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_metrics.go"))
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_metrics_test.go"))
				require.FileExists(t, filepath.Join(tmpdir, "documentation.md"))
				if len(tt.wantAttributes) > 0 {
					contents, err = os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "documentation.md")))
					require.NoError(t, err)
					for _, attr := range tt.wantAttributes {
						require.Contains(t, string(contents), attr)
					}
				}
				contents, err = os.ReadFile(filepath.Clean(filepath.Join(tmpdir, generatedPackageDir, "generated_metrics.go")))
				require.NoError(t, err)
				if tt.wantMetricsContext {
					require.Contains(t, string(contents), "\"context\"")
				} else {
					require.NotContains(t, string(contents), "\"context\"")
				}
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_metrics.go"))
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_metrics_test.go"))
			}

			if tt.wantLogsGenerated {
				logsPath := filepath.Join(tmpdir, generatedPackageDir, "generated_logs.go")
				require.FileExists(t, logsPath)
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_logs_test.go"))
				if tt.wantLogsBuilderGenerated {
					contents, err = os.ReadFile(filepath.Clean(logsPath))
					require.NoError(t, err)
					require.Contains(t, string(contents), "type LogsBuilder struct")
					require.Contains(t, string(contents), "func NewLogsBuilder(")
				}
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_logs.go"))
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_logs_test.go"))
			}

			if tt.wantConfigGenerated {
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_config.go"))
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_config_test.go"))
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_config.go"))
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_config_test.go"))
			}

			if tt.wantTelemetryGenerated {
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_telemetry.go"))
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_telemetry_test.go"))
				require.FileExists(t, filepath.Join(tmpdir, "documentation.md"))
				contents, err = os.ReadFile(filepath.Clean(filepath.Join(tmpdir, generatedPackageDir, "generated_telemetry.go")))
				require.NoError(t, err)
				if tt.wantMetricsContext {
					require.Contains(t, string(contents), "\"context\"")
				} else {
					require.NotContains(t, string(contents), "\"context\"")
				}
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_telemetry.go"))
			}

			if tt.wantEntitiesGenerated {
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_entities.go"))
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_entities.go"))
			}

			if tt.wantEntityMetricsGenerated {
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_entity_metrics.go"))
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_entity_metrics_test.go"))
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_entity_metrics.go"))
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_entity_metrics_test.go"))
			}

			if tt.wantFeatureGatesGenerated {
				require.FileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_feature_gates.go"))
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_feature_gates.go"))
			}

			if wantDocumentationGenerated {
				require.FileExists(t, filepath.Join(tmpdir, "documentation.md"))
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, "documentation.md"))
			}

			if tt.wantStatusGenerated {
				statusPath := filepath.Join(tmpdir, generatedPackageDir, "generated_status.go")
				require.FileExists(t, statusPath)
				contents, err = os.ReadFile(filepath.Clean(statusPath))
				require.NoError(t, err)
				if tt.wantSendingQueueFunctionGenerated {
					require.Contains(t, string(contents), "func NewDefaultSendingQueueConfig()")
				} else {
					require.NotContains(t, string(contents), "func NewDefaultSendingQueueConfig()")
				}
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, generatedPackageDir, "generated_status.go"))
			}

			contents, err = os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "README.md")))
			require.NoError(t, err)
			if tt.wantReadmeGenerated {
				require.NotContains(t, string(contents), "foo")
			} else {
				require.Contains(t, string(contents), "foo")
			}

			if tt.wantReadmePlatform != "" {
				require.Contains(t, string(contents), tt.wantReadmePlatform)
			}

			if tt.wantComponentTestGenerated {
				require.FileExists(t, filepath.Join(tmpdir, "generated_component_test.go"))
				contents, err = os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "generated_component_test.go")))
				require.NoError(t, err)
				require.Contains(t, string(contents), "func Test")
				require.NotContains(t, string(contents), `"go.opentelemetry.io/collector/internal/testutil"`)
				_, err = parser.ParseFile(token.NewFileSet(), "", contents, parser.DeclarationErrors)
				require.NoError(t, err)

				if tt.wantBuildTag != "" {
					require.Contains(t, string(contents), tt.wantBuildTag)
				}
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, "generated_component_test.go"))
			}

			require.FileExists(t, filepath.Join(tmpdir, "generated_package_test.go"))
			contents, err = os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "generated_package_test.go")))
			require.NoError(t, err)
			require.Contains(t, string(contents), "func TestMain")
			_, err = parser.ParseFile(token.NewFileSet(), "", contents, parser.DeclarationErrors)
			require.NoError(t, err)

			if tt.wantGoleakSkip {
				require.Contains(t, string(contents), "skipping goleak test")
			} else {
				require.NotContains(t, string(contents), "skipping goleak test")
			}

			if tt.wantGoleakIgnore {
				require.Contains(t, string(contents), "IgnoreTopFunction")
				require.Contains(t, string(contents), "IgnoreAnyFunction")
			} else {
				require.NotContains(t, string(contents), "IgnoreTopFunction")
				require.NotContains(t, string(contents), "IgnoreAnyFunction")
			}

			if tt.wantGoleakSetup {
				require.Contains(t, string(contents), "setupFunc")
			} else {
				require.NotContains(t, string(contents), "setupFunc")
			}

			if tt.wantGoleakTeardown {
				require.Contains(t, string(contents), "teardownFunc")
			} else {
				require.NotContains(t, string(contents), "teardownFunc")
			}

			if tt.wantConfigSchemaGenerated {
				require.FileExists(t, filepath.Join(tmpdir, "config.schema.json"))
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, "config.schema.json"))
			}

			if tt.wantConfigDocGenerated {
				contents, err = os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "README.md")))
				require.NoError(t, err)
				readmeStr := string(contents)
				require.Contains(t, readmeStr, configDocStart)
				require.Contains(t, readmeStr, configDocEnd)
				require.Contains(t, readmeStr, "## Configuration")
				require.Contains(t, readmeStr, "| Setting | Type | Default | Required | Description |")
				require.Contains(t, readmeStr, "`endpoint`")
				require.Contains(t, readmeStr, "`timeout`")
			}

			schemaYamlPath := filepath.Join(tmpdir, generatedPackageDir, "config.schema.yaml")
			if tt.wantMetricsSchemaYamlGenerated {
				require.FileExists(t, schemaYamlPath)
				contents, err = os.ReadFile(filepath.Clean(schemaYamlPath))
				require.NoError(t, err)
				require.Contains(t, string(contents), "# Code generated by mdatagen. DO NOT EDIT.")
				require.Contains(t, string(contents), "$defs:")
				if tt.wantMetricsGenerated {
					require.Contains(t, string(contents), "metrics_config:")
					require.Contains(t, string(contents), "metrics_builder_config:")
				}
				if tt.wantEventsGenerated {
					require.Contains(t, string(contents), "events_config:")
					require.Contains(t, string(contents), "logs_builder_config:")
				}
				if tt.wantResourceAttributesGenerated {
					require.Contains(t, string(contents), "resource_attributes_config:")
				}
			} else {
				require.NoFileExists(t, schemaYamlPath)
			}
		})
	}
}

func TestGenerateConfigFiles(t *testing.T) {
	tests := []struct {
		name    string
		md      Metadata
		wantErr bool
		wantGen bool
	}{
		{
			name: "nil config skips generation",
			md: Metadata{
				Type: "test",
				Status: &Status{
					Class: "receiver",
				},
				ConfigsMetadata: nil,
			},
			wantGen: false,
		},
		{
			name: "valid config generates schema file",
			md: Metadata{
				Type:        "test",
				PackageName: "shortname",
				Status: &Status{
					Class: "receiver",
				},
				ConfigsMetadata: &cfggen.ConfigsMetadata{
					Config: &cfggen.ConfigMetadata{
						Type: "object",
					},
				},
			},
			wantGen: true,
		},
		{
			name: "invalid ref in config causes resolve error",
			md: Metadata{
				Type:        "test",
				PackageName: "shortname",
				Status: &Status{
					Class: "receiver",
				},
				// A local ref without a definition name fails Validate() inside ResolveSchema
				ConfigsMetadata: &cfggen.ConfigsMetadata{
					Config: &cfggen.ConfigMetadata{
						Ref: "/config/configauth",
					},
				},
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()

			tmpdir := filepath.Join(root, "shortname")
			require.NoError(t, os.MkdirAll(tmpdir, 0o700))

			require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))
			err := generateConfigFiles(tt.md, tmpdir, "testmodule")
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.wantGen {
				require.FileExists(t, filepath.Join(tmpdir, "config.schema.json"))
			} else {
				require.NoFileExists(t, filepath.Join(tmpdir, "config.schema.json"))
			}
		})
	}
}

func TestGenerateConfigFiles_ExportedConfigsWithoutConfig(t *testing.T) {
	root := t.TempDir()
	tmpdir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(tmpdir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "pkg"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			ExportedConfigs: map[string]*cfggen.ConfigMetadata{
				"sample_config": {
					Type: "object",
					Properties: map[string]*cfggen.ConfigMetadata{
						"endpoint": {Type: "string"},
					},
				},
			},
		},
	}

	err := generateConfigFiles(md, tmpdir, "testmodule")
	require.NoError(t, err)

	schema, err := os.ReadFile(filepath.Join(tmpdir, "config.schema.json")) // #nosec G304
	require.NoError(t, err)
	require.Contains(t, string(schema), `"$defs": {`)
	require.Contains(t, string(schema), `"sample_config": {`)

	generatedConfig, err := os.ReadFile(filepath.Join(tmpdir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)
	require.Contains(t, string(generatedConfig), "type SampleConfig struct")
	require.NotContains(t, string(generatedConfig), "type Config struct")
}

func TestGenerateConfigFiles_ExportedConfigsWithConfig(t *testing.T) {
	root := t.TempDir()
	tmpdir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(tmpdir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type: "object",
				Properties: map[string]*cfggen.ConfigMetadata{
					"endpoint": {Type: "string"},
				},
			},
			ExportedConfigs: map[string]*cfggen.ConfigMetadata{
				"sample_config": {
					Type: "object",
					Properties: map[string]*cfggen.ConfigMetadata{
						"host_name": {Type: "string"},
					},
				},
			},
		},
	}

	err := generateConfigFiles(md, tmpdir, "testmodule")
	require.NoError(t, err)

	schema, err := os.ReadFile(filepath.Join(tmpdir, "config.schema.json")) // #nosec G304
	require.NoError(t, err)
	require.Contains(t, string(schema), `"endpoint": {`)
	require.Contains(t, string(schema), `"$defs": {`)
	require.Contains(t, string(schema), `"sample_config": {`)

	generatedConfig, err := os.ReadFile(filepath.Join(tmpdir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)
	require.Contains(t, string(generatedConfig), "type Config struct")
	require.Contains(t, string(generatedConfig), "type SampleConfig struct")
}

func TestInjectInternalMetadataDefs(t *testing.T) {
	t.Run("skips when metadata has no internal definitions", func(t *testing.T) {
		src := &cfggen.ConfigsMetadata{}

		err := injectInternalMetadataDefs(Metadata{}, t.TempDir(), src)
		require.NoError(t, err)
		require.Nil(t, src.ExportedConfigs)
	})

	t.Run("initializes source defs and injects resource attributes config", func(t *testing.T) {
		mdDir := newTestModuleDir(t)
		enabled := true
		src := &cfggen.ConfigsMetadata{}
		md := Metadata{
			Type: "sample",
			ResourceAttributes: map[AttributeName]Attribute{
				"service.name": {
					EnabledPtr: &enabled,
				},
			},
		}

		err := injectInternalMetadataDefs(md, mdDir, src)
		require.NoError(t, err)

		require.Contains(t, src.ExportedConfigs, "resource_attributes_config")
		resourceAttributes := src.ExportedConfigs["resource_attributes_config"]
		require.Equal(t, schemagen.ObjectType, resourceAttributes.Type)
		require.True(t, resourceAttributes.InternalOnly)
		require.Contains(t, resourceAttributes.Properties, "service.name")

		resourceAttribute := resourceAttributes.Properties["service.name"]
		require.Contains(t, resourceAttribute.Properties, "enabled")
		require.Equal(t, schemagen.BoolType, resourceAttribute.Properties["enabled"].Type)
		require.Equal(t, true, resourceAttribute.Properties["enabled"].Default)
	})

	t.Run("merges generated defs into existing source defs", func(t *testing.T) {
		mdDir := newTestModuleDir(t)
		existingDef := &cfggen.ConfigMetadata{
			Type:        "object",
			Description: "user-provided definition",
		}
		src := &cfggen.ConfigsMetadata{
			ExportedConfigs: map[string]*cfggen.ConfigMetadata{
				"user_config": existingDef,
			},
		}
		md := Metadata{
			Type: "sample",
			Events: map[EventName]Event{
				"sample.event": {
					Signal: Signal{
						Enabled: true,
					},
				},
			},
		}

		err := injectInternalMetadataDefs(md, mdDir, src)
		require.NoError(t, err)

		require.Equal(t, existingDef, src.ExportedConfigs["user_config"])
		require.False(t, src.ExportedConfigs["user_config"].InternalOnly)
		require.Contains(t, src.ExportedConfigs, "events_config")
		require.Contains(t, src.ExportedConfigs, "logs_builder_config")
		require.True(t, src.ExportedConfigs["events_config"].InternalOnly)
		require.True(t, src.ExportedConfigs["logs_builder_config"].InternalOnly)

		events := src.ExportedConfigs["events_config"]
		require.Contains(t, events.Properties, "sample.event")
		require.Equal(t, true, events.Properties["sample.event"].Properties["enabled"].Default)
	})

	t.Run("returns root package error", func(t *testing.T) {
		enabled := true
		src := &cfggen.ConfigsMetadata{}
		md := Metadata{
			Type: "sample",
			ResourceAttributes: map[AttributeName]Attribute{
				"service.name": {
					EnabledPtr: &enabled,
				},
			},
		}

		err := injectInternalMetadataDefs(md, t.TempDir(), src)
		require.Error(t, err)
		require.Contains(t, err.Error(), "unable to determine import root path")
	})

	t.Run("returns template rendering error", func(t *testing.T) {
		mdDir := newTestModuleDir(t)
		src := &cfggen.ConfigsMetadata{}
		md := Metadata{
			Type: "sample",
			Metrics: map[MetricName]Metric{
				"": {},
			},
		}

		err := injectInternalMetadataDefs(md, mdDir, src)
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to render internal metadata defs")
		require.Contains(t, err.Error(), "string cannot be empty")
	})

	t.Run("returns generated YAML parse error", func(t *testing.T) {
		mdDir := newTestModuleDir(t)
		src := &cfggen.ConfigsMetadata{}
		md := Metadata{
			Type: "sample",
			Events: map[EventName]Event{
				"*": {},
			},
		}

		err := injectInternalMetadataDefs(md, mdDir, src)
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to parse internal metadata defs")
	})

	t.Run("skips when generated YAML has no internal defs", func(t *testing.T) {
		src := &cfggen.ConfigsMetadata{}

		err := mergeInternalMetadataDefs(nil, src)
		require.NoError(t, err)
		require.Nil(t, src.ExportedConfigs)
	})
}

func newTestModuleDir(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	mdDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(mdDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module go.opentelemetry.io/collector\n"), 0o600))
	return mdDir
}

func TestGenerateConfigGoStruct_RootPackageError(t *testing.T) {
	// tmpdir has no go.mod in any ancestor, so helpers.RootPackage fails
	md := Metadata{
		Type:        "test",
		PackageName: "shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{Type: "object"},
		},
	}
	err := generateConfigGoStruct(md, t.TempDir())
	require.Error(t, err)
	require.Contains(t, err.Error(), "unable to determine root package")
}

func TestGenerateConfigGoStruct_ResolvedImports(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type: "object",
				Properties: map[string]*schemagen.ConfigMetadata{
					"component_id": {
						Type:     "string",
						GoStruct: cfggen.GoStructConfig{FieldName: "ComponentID", Type: "go.opentelemetry.io/collector/component.ID"},
					},
					"AllOf": {
						Type:  "object",
						Embed: true,
						Ref:   "go.opentelemetry.io/collector/scraper/scraperhelper.ControllerConfig",
						Properties: map[string]*cfggen.ConfigMetadata{
							"timeout": {
								Type:     "string",
								GoStruct: cfggen.GoStructConfig{Type: "time.Duration"},
							},
						},
						Default: map[string]any{"timeout": "30s"},
						GoStruct: cfggen.GoStructConfig{
							FieldName: "AllOf",
						},
					},
				},
			},
		},
	}

	err := generateConfigGoStruct(md, outputDir)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)

	generated := string(content)
	require.Contains(t, generated, `"go.opentelemetry.io/collector/component"`)
	require.Equal(t, 1, strings.Count(generated, `"go.opentelemetry.io/collector/component"`))
	require.Contains(t, generated, `"go.opentelemetry.io/collector/scraper/scraperhelper"`)
	require.Contains(t, generated, "func createDefaultConfig() component.Config")
}

func TestGenerateConfigGoStruct_NamedEmbeddedStruct(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type: "object",
				Properties: map[string]*schemagen.ConfigMetadata{
					"controller_config": {
						Type:    "object",
						Embed:   true,
						Ref:     "go.opentelemetry.io/collector/scraper/scraperhelper.ControllerConfig",
						Default: map[string]any{"timeout": "30s"},
						Properties: map[string]*cfggen.ConfigMetadata{
							"timeout": {
								Type:     "string",
								GoStruct: cfggen.GoStructConfig{Type: "time.Duration"},
							},
						},
						GoStruct: cfggen.GoStructConfig{
							FieldName: "ControllerConfig",
						},
					},
				},
			},
		},
	}

	err := generateConfigGoStruct(md, outputDir)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)

	generated := string(content)
	require.Contains(t, generated, "ControllerConfig scraperhelper.ControllerConfig `mapstructure:\",squash\"`")
	require.Contains(t, generated, `"time"`)
	require.Contains(t, generated, "controllerConfig := scraperhelper.NewDefaultControllerConfig()")
	require.Contains(t, generated, "controllerConfig.Timeout = 30 * time.Second")
	require.Contains(t, generated, "ControllerConfig: controllerConfig,")
}

func TestGenerateConfigGoStruct_PrivateFields(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type:     "object",
				GoStruct: cfggen.GoStructConfig{PrivateFields: true},
			},
			ExportedConfigs: map[string]*cfggen.ConfigMetadata{
				"sample_config": {
					Type:     "object",
					GoStruct: cfggen.GoStructConfig{PrivateFields: true},
				},
			},
		},
	}

	require.NoError(t, generateConfigGoStruct(md, outputDir))

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)

	generated := string(content)
	require.Contains(t, generated, "type SampleConfig struct {")
	require.Contains(t, generated, "privateSampleConfigFields")
	require.Contains(t, generated, "type Config struct {")
	require.Contains(t, generated, "privateConfigFields")
}

func TestGenerateConfigGoStruct_PropertyDefaultsAndImports(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type: "object",
				Properties: map[string]*cfggen.ConfigMetadata{
					"timeout": {
						Type:     "string",
						Default:  "30s",
						GoStruct: cfggen.GoStructConfig{FieldName: "timeout", Type: "time.Duration"},
					},
				},
			},
		},
	}

	err := generateConfigGoStruct(md, outputDir)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)

	generated := string(content)
	require.Contains(t, generated, `"time"`)
	require.Contains(t, generated, "func createDefaultConfig() component.Config")
	require.Contains(t, generated, "Timeout: 30 * time.Second,")
}

func TestGenerateConfigGoStruct_DeprecatedField(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type:       "object",
				Deprecated: &cfggen.DeprecatedConfig{Since: "v0.160.0", Note: "The whole component will be removed soon."},
				Properties: map[string]*cfggen.ConfigMetadata{
					"interval": {
						Type:       "string",
						Deprecated: &cfggen.DeprecatedConfig{Since: "v0.150.0", Note: "Support for this property will be dropped soon."},
						GoStruct:   cfggen.GoStructConfig{FieldName: "interval", Type: "time.Duration"},
					},
				},
			},
		},
	}

	err := generateConfigGoStruct(md, outputDir)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)

	generated := string(content)
	require.Contains(t, generated, "// Deprecated: [v0.160.0] The whole component will be removed soon.")
	require.Contains(t, generated, "// Deprecated: [v0.150.0] Support for this property will be dropped soon.")
}

func TestGenerateConfigGoStruct_InternalResolvedRefGeneratesLocalType(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type: "object",
				Properties: map[string]*cfggen.ConfigMetadata{
					"config": {
						Type:     "object",
						Ref:      "plain_config",
						Default:  map[string]any{"timeout": "30s"},
						GoStruct: cfggen.GoStructConfig{FieldName: "config"},
						Properties: map[string]*cfggen.ConfigMetadata{
							"timeout": {
								Type:     "string",
								Default:  "30s",
								GoStruct: cfggen.GoStructConfig{FieldName: "timeout", Type: "time.Duration"},
							},
						},
					},
				},
			},
		},
	}

	err := generateConfigGoStruct(md, outputDir)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)

	generated := string(content)
	require.Contains(t, generated, `"time"`)
	require.Contains(t, generated, "type PlainConfig struct")
	require.Contains(t, generated, "func newDefaultPlainConfig() PlainConfig")
	require.Contains(t, generated, "Timeout: 30 * time.Second,")
	require.Contains(t, generated, "Config PlainConfig `mapstructure:\"config\"`")
	require.Contains(t, generated, "config := newDefaultPlainConfig()")
	require.Contains(t, generated, "config.Timeout = 30 * time.Second")
	require.Contains(t, generated, "Config: config,")
}

func TestGenerateConfigGoStruct_ComponentIDFieldUsesGoName(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type: "object",
				Properties: map[string]*cfggen.ConfigMetadata{
					"storage": {
						Type:     "string",
						GoStruct: cfggen.GoStructConfig{FieldName: "storage_id", Type: "go.opentelemetry.io/collector/component.ID"},
					},
				},
			},
		},
	}

	err := generateConfigGoStruct(md, outputDir)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)

	generated := string(content)
	require.Contains(t, generated, `StorageID component.ID`)
	require.Contains(t, generated, "`mapstructure:\"storage,omitempty\"`")
}

func TestGenerateConfigGoStruct_RequiredFieldWithoutDefaultOmitsOmitempty(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type:     "object",
				Required: []string{"endpoint"},
				Properties: map[string]*cfggen.ConfigMetadata{
					"endpoint": {
						Type:     "string",
						GoStruct: cfggen.GoStructConfig{FieldName: "endpoint"},
					},
				},
			},
		},
	}

	err := generateConfigGoStruct(md, outputDir)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)

	generated := string(content)
	// Required fields must never get ",omitempty", even without a default value.
	require.Contains(t, generated, "Endpoint string `mapstructure:\"endpoint\"`")
	require.NotContains(t, generated, "omitempty")
}

func TestGenerateConfigFiles_GoStructError(t *testing.T) {
	// generateConfigGoStruct fails because tmpdir has no go.mod in any ancestor
	md := Metadata{
		Type:        "test",
		PackageName: "shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{Type: "object"},
		},
	}
	err := generateConfigFiles(md, t.TempDir(), "testmodule")
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to generate config Go struct")
}

func TestGenerateConfigFiles_InternalMetadataDefsError(t *testing.T) {
	enabled := true
	md := Metadata{
		Type:        "test",
		PackageName: "shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{Type: "object"},
		},
		ResourceAttributes: map[AttributeName]Attribute{
			"service.name": {
				EnabledPtr: &enabled,
			},
		},
	}

	err := generateConfigFiles(md, t.TempDir(), "testmodule")
	require.Error(t, err)
	require.Contains(t, err.Error(), "unable to determine import root path")
}

func TestGenerateConfigFiles_WriteError(t *testing.T) {
	md := Metadata{
		Type:        "test",
		PackageName: "shortname",
		Status: &Status{
			Class: "receiver",
		},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type: "object",
			},
		},
	}
	err := generateConfigFiles(md, "/nonexistent/path/that/does/not/exist", "testmodule")
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to write config schema")
}

func TestGenerateConfigFiles_EmptyImportRootPathFallsBackToRootPackage(t *testing.T) {
	root := t.TempDir()
	tmpdir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(tmpdir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	readmeContent := "<!-- config autogenerated section -->\n<!-- end config autogenerated section -->\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "README.md"), []byte(readmeContent), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{Type: "object"},
		},
	}

	// importRootPath="" exercises the rootPkg=="" branch (lines 608-612) which falls back to
	// helpers.RootPackage(mdDir) to determine the root package for the config doc template.
	err := generateConfigFiles(md, tmpdir, "")
	require.NoError(t, err)

	contents, err := os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "README.md")))
	require.NoError(t, err)
	require.Contains(t, string(contents), "## Configuration")
}

func TestGenerateConfigFiles_InlineReplaceError(t *testing.T) {
	root := t.TempDir()
	tmpdir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(tmpdir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	readmePath := filepath.Join(tmpdir, "README.md")
	readmeContent := "<!-- config autogenerated section -->\n<!-- end config autogenerated section -->\n"
	require.NoError(t, os.WriteFile(readmePath, []byte(readmeContent), 0o600))
	// Make README read-only so that inlineReplaceWithFns fails when writing back (line 621).
	require.NoError(t, os.Chmod(readmePath, 0o400))
	t.Cleanup(func() { _ = os.Chmod(readmePath, 0o600) })

	md := Metadata{
		Type:        "test",
		PackageName: "shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{Type: "object"},
		},
	}

	err := generateConfigFiles(md, tmpdir, "testmodule")
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to inject config doc into README")
}

func TestRun(t *testing.T) {
	type args struct {
		ymlPath string
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
	}{
		{
			name:    "no argument",
			args:    args{""},
			wantErr: true,
		},
		{
			name:    "no such file",
			args:    args{"/no/such/file"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := run(tt.args.ymlPath)
			if !tt.wantErr {
				require.NoError(t, err, "run()")
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestRunReadmeStatus(t *testing.T) {
	tests := []struct {
		name        string
		readme      string
		statusClass string
		noReadme    bool
		noStatus    bool
		wantErr     string
	}{
		{
			name:   "valid status section",
			readme: "# Component\n\n" + statusStart + "\nstale status\n" + statusEnd + "\n\nComponent documentation\n",
		},
		{
			name:    "missing status section",
			readme:  "# Component\n\nComponent documentation\n",
			wantErr: fmt.Sprintf("README has no %q / %q pair; add both markers with the start marker first", statusStart, statusEnd),
		},
		{
			name:    "empty readme",
			wantErr: fmt.Sprintf("README has no %q / %q pair; add both markers with the start marker first", statusStart, statusEnd),
		},
		{
			name:        "package missing status section",
			readme:      "# Package\n",
			statusClass: "pkg",
			wantErr:     fmt.Sprintf("README has no %q / %q pair; add both markers with the start marker first", statusStart, statusEnd),
		},
		{
			name:    "missing start marker",
			readme:  "# Component\n\n" + statusEnd + "\n",
			wantErr: fmt.Sprintf("README is missing the start marker %q", statusStart),
		},
		{
			name:    "missing end marker",
			readme:  "# Component\n\n" + statusStart + "\n",
			wantErr: fmt.Sprintf("README is missing the end marker %q", statusEnd),
		},
		{
			name:    "reversed markers",
			readme:  "# Component\n\n" + statusEnd + "\n" + statusStart + "\n",
			wantErr: fmt.Sprintf("%q must appear before %q", statusStart, statusEnd),
		},
		{
			name:    "config markers only",
			readme:  "# Component\n\n" + configDocStart + "\n" + configDocEnd + "\n",
			wantErr: fmt.Sprintf("README has no %q / %q pair; add both markers with the start marker first", statusStart, statusEnd),
		},
		{
			name:     "missing readme",
			noReadme: true,
		},
		{
			name:     "subcomponent without status",
			readme:   "# Component\n\nComponent documentation\n",
			noStatus: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newTestModuleDir(t)
			metadataFile := filepath.Join(dir, "metadata.yaml")
			metadata, err := os.ReadFile(filepath.Join("testdata", "status_only.yaml"))
			require.NoError(t, err)
			if tt.statusClass != "" {
				metadata = []byte(strings.Replace(string(metadata), "class: exporter", "class: "+tt.statusClass, 1))
			}
			if tt.noStatus {
				metadata = []byte("type: subcomponent\nparent: parent\n")
			}
			require.NoError(t, os.WriteFile(metadataFile, metadata, 0o600)) // #nosec G703 -- path is inside the test's temporary module.
			require.NoError(t, os.WriteFile(filepath.Join(dir, "empty.go"), []byte("package shortname\n"), 0o600))
			readmeFile := filepath.Join(dir, "README.md")
			if !tt.noReadme {
				require.NoError(t, os.WriteFile(readmeFile, []byte(tt.readme), 0o600))
			}

			err = run(metadataFile)
			if tt.wantErr != "" {
				require.EqualError(t, err, "cannot update "+readmeFile+": "+tt.wantErr)
			} else {
				require.NoError(t, err)
			}

			if tt.noReadme {
				require.NoFileExists(t, readmeFile)
				return
			}
			contents, err := os.ReadFile(filepath.Clean(readmeFile))
			require.NoError(t, err)
			if tt.wantErr != "" || tt.noStatus {
				assert.Equal(t, tt.readme, string(contents))
				return
			}
			assert.Contains(t, string(contents), "| Stability")
			assert.NotContains(t, string(contents), "stale status")
			assert.Contains(t, string(contents), "# Component\n\n"+statusStart)
			assert.Contains(t, string(contents), statusEnd+"\n\nComponent documentation\n")
		})
	}
}

func TestInjectConfigDocsToReadmeOptionalMarkers(t *testing.T) {
	tests := []struct {
		name     string
		readme   string
		noReadme bool
		wantDocs bool
	}{
		{name: "missing readme", noReadme: true},
		{name: "missing markers", readme: "# Component\n"},
		{name: "missing start marker", readme: configDocEnd + "\n"},
		{name: "missing end marker", readme: configDocStart + "\n"},
		{name: "reversed markers", readme: configDocEnd + "\n" + configDocStart + "\n"},
		{name: "valid markers", readme: configDocStart + "\nstale config\n" + configDocEnd + "\n", wantDocs: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			readmeFile := filepath.Join(dir, "README.md")
			if !tt.noReadme {
				require.NoError(t, os.WriteFile(readmeFile, []byte(tt.readme), 0o600))
			}
			md := Metadata{
				Type: "test",
				ConfigsMetadata: &cfggen.ConfigsMetadata{
					Config: &cfggen.ConfigMetadata{Type: "object"},
				},
			}
			require.NoError(t, injectConfigDocsToReadme(md, dir, "go.opentelemetry.io/collector"))

			if tt.noReadme {
				require.NoFileExists(t, readmeFile)
				return
			}
			contents, err := os.ReadFile(filepath.Clean(readmeFile))
			require.NoError(t, err)
			if tt.wantDocs {
				assert.Contains(t, string(contents), "## Configuration")
				assert.NotContains(t, string(contents), "stale config")
			} else {
				assert.Equal(t, tt.readme, string(contents))
			}
		})
	}
}

func TestInlineReplace(t *testing.T) {
	tests := []struct {
		name           string
		markdown       string
		outputFile     string
		componentClass string
		warnings       []string
		stability      map[component.StabilityLevel][]string
		deprecation    map[string]DeprecationInfo
		distros        []string
		codeowners     *Codeowners
		githubProject  string
		semConvVersion string
		semConvURL     string
		githubLabel    string
		wantErr        bool
	}{
		{
			name: "readme with empty status",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status.md",
			componentClass: "receiver",
			distros:        []string{"contrib"},
			githubProject:  "open-telemetry/opentelemetry-collector",
		},
		{
			name: "readme with status for extension",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status_extension.md",
			componentClass: "extension",
			distros:        []string{"contrib"},
		},
		{
			name: "readme with status for converter",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status_converter.md",
			componentClass: "converter",
			distros:        []string{"contrib"},
		},
		{
			name: "readme with status for provider",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status_provider.md",
			componentClass: "provider",
			distros:        []string{"contrib"},
		},
		{
			name: "readme with status and github label",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status_github_label.md",
			componentClass: "provider",
			distros:        []string{"contrib"},
			githubLabel:    "confmap/provider/fooprovider",
		},
		{
			name: "readme with status with codeowners and seeking new",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status_codeowners_and_seeking_new.md",
			componentClass: "receiver",
			distros:        []string{"contrib"},
			codeowners: &Codeowners{
				Active:     []string{"foo"},
				SeekingNew: true,
			},
		},
		{
			name: "readme with status with codeowners and emeritus",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status_codeowners_and_emeritus.md",
			componentClass: "receiver",
			distros:        []string{"contrib"},
			codeowners: &Codeowners{
				Active:   []string{"foo"},
				Emeritus: []string{"bar"},
			},
		},
		{
			name: "readme with status with codeowners",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status_codeowners.md",
			componentClass: "receiver",
			distros:        []string{"contrib"},
			codeowners: &Codeowners{
				Active: []string{"open-telemetry/collector-approvers"},
			},
		},
		{
			name: "readme with status with team and user codeowners",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status_team_codeowners.md",
			componentClass: "receiver",
			distros:        []string{"contrib"},
			codeowners: &Codeowners{
				Active: []string{"open-telemetry/lambda-extension-approvers", "foo"},
			},
		},
		{
			name: "readme with status table",
			markdown: `# Some component

<!-- status autogenerated section -->
| Status                   |           |
| ------------------------ |-----------|
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_status.md",
			componentClass: "receiver",
			distros:        []string{"contrib"},
			githubProject:  "open-telemetry/opentelemetry-collector",
		},
		{
			name: "readme with no status",
			markdown: `# Some component

Some info about a component
`,
			outputFile: "readme_without_status.md",
			distros:    []string{"contrib"},
			wantErr:    true,
		},
		{
			name: "component with warnings",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
### warnings
Some warning there.
`,
			outputFile: "readme_with_warnings.md",
			warnings:   []string{"warning1"},
			distros:    []string{"contrib"},
		},
		{
			name: "readme with multiple signals",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile: "readme_with_multiple_signals.md",
			stability: map[component.StabilityLevel][]string{
				component.StabilityLevelBeta:  {"metrics"},
				component.StabilityLevelAlpha: {"logs"},
			},
			distros:        []string{"contrib"},
			semConvVersion: "1.40.0",
		},
		{
			name: "readme with semantic conventions version url",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile: "readme_with_semconv_version_url.md",
			stability: map[component.StabilityLevel][]string{
				component.StabilityLevelBeta:  {"metrics"},
				component.StabilityLevelAlpha: {"logs"},
			},
			distros:        []string{"contrib"},
			semConvVersion: "1.40.0",
			semConvURL:     "https://github.com/open-telemetry/semantic-conventions/releases/tag/v1.40.0",
		},
		{
			name: "readme with multiple signals and deprecation",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile: "readme_with_multiple_signals_and_deprecation.md",
			stability: map[component.StabilityLevel][]string{
				component.StabilityLevelBeta:       {"metrics"},
				component.StabilityLevelAlpha:      {"logs"},
				component.StabilityLevelDeprecated: {"traces"},
			},
			deprecation: DeprecationMap{
				"traces": DeprecationInfo{
					Date:      "2025-02-05",
					Migration: "no migration needed",
				},
			},
			distros:        []string{"contrib"},
			semConvVersion: "1.40.0",
		},
		{
			name: "readme with cmd class",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile: "readme_with_cmd_class.md",
			stability: map[component.StabilityLevel][]string{
				component.StabilityLevelBeta:  {"metrics"},
				component.StabilityLevelAlpha: {"logs"},
			},
			componentClass: "cmd",
			distros:        []string{},
		},
		{
			name: "readme with unlisted distribution",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_unlisted_distribution.md",
			componentClass: "extension",
			githubProject:  "open-telemetry/opentelemetry-lambda",
			distros:        []string{"contrib", "lambda"},
		},
		{
			name: "readme with external repo codeowners",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_external_repo_codeowners.md",
			componentClass: "extension",
			githubProject:  "open-telemetry/opentelemetry-lambda",
			distros:        []string{"contrib"},
			codeowners: &Codeowners{
				Active: []string{"foo"},
			},
		},
		{
			name: "readme with custom codeowners url",
			markdown: `# Some component

<!-- status autogenerated section -->
<!-- end autogenerated section -->

Some info about a component
`,
			outputFile:     "readme_with_custom_codeowners_url.md",
			componentClass: "extension",
			githubProject:  "open-telemetry/opentelemetry-lambda",
			distros:        []string{"contrib"},
			codeowners: &Codeowners{
				Active: []string{"foo"},
				URL:    "https://github.com/open-telemetry/opentelemetry-lambda/blob/main/CONTRIBUTING.md",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stability := map[component.StabilityLevel][]string{component.StabilityLevelBeta: {"metrics"}}
			if len(tt.stability) > 0 {
				stability = tt.stability
			}
			githubLabel := tt.componentClass + "/foo"
			if tt.githubLabel != "" {
				githubLabel = tt.githubLabel
			}
			md := Metadata{
				GithubProject:   tt.githubProject,
				GithubLabel:     githubLabel,
				Type:            "foo",
				ShortFolderName: "foo",
				SemConvVersion:  tt.semConvVersion,
				SemConvURL:      tt.semConvURL,
				Status: &Status{
					DisableCodeCov: true,
					Stability:      stability,
					Distributions:  tt.distros,
					Class:          tt.componentClass,
					Warnings:       tt.warnings,
					Codeowners:     tt.codeowners,
					Deprecation:    tt.deprecation,
				},
			}
			tmpdir := t.TempDir()

			readmeFile := filepath.Join(tmpdir, "README.md")
			require.NoError(t, os.WriteFile(readmeFile, []byte(tt.markdown), 0o600))

			err := inlineReplaceWithFns("templates/readme.md.tmpl", readmeFile, md, statusStart, statusEnd, "metadata", "go.opentelemetry.io/collector", nil, true)
			if tt.wantErr {
				require.Error(t, err)
				got, readErr := os.ReadFile(filepath.Clean(readmeFile))
				require.NoError(t, readErr)
				assert.Equal(t, tt.markdown, string(got))
				return
			}
			require.NoError(t, err)

			require.FileExists(t, filepath.Join(tmpdir, "README.md"))
			got, err := os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "README.md")))
			require.NoError(t, err)
			got = bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))
			expected, err := os.ReadFile(filepath.Join("testdata", tt.outputFile))
			require.NoError(t, err)
			expected = bytes.ReplaceAll(expected, []byte("\r\n"), []byte("\n"))
			fmt.Println(string(got))
			fmt.Println(string(expected))
			require.Equal(t, string(expected), string(got))
		})
	}
}

func TestGenerateStatusMetadata(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		md       Metadata
		expected string
	}{
		{
			name: "foo component with beta status",
			md: Metadata{
				Type: "foo",
				Status: &Status{
					Stability: map[component.StabilityLevel][]string{
						component.StabilityLevelBeta: {"metrics"},
					},
					Distributions: []string{"contrib"},
					Class:         "receiver",
				},
			},
			expected: `// Code generated by mdatagen. DO NOT EDIT.

// Package metadata contains the autogenerated telemetry and
// build information for the receiver/foo component.
package metadata

import (
	"go.opentelemetry.io/collector/component"
)

var (
	Type      = component.MustNewType("foo")
	ScopeName = ""
)

const (
	MetricsStability = component.StabilityLevelBeta
)
`,
		},
		{
			name: "foo component with alpha status",
			md: Metadata{
				Type: "foo",
				Status: &Status{
					Stability: map[component.StabilityLevel][]string{
						component.StabilityLevelAlpha: {"metrics"},
					},
					Distributions: []string{"contrib"},
					Class:         "receiver",
				},
			},
			expected: `// Code generated by mdatagen. DO NOT EDIT.

// Package metadata contains the autogenerated telemetry and
// build information for the receiver/foo component.
package metadata

import (
	"go.opentelemetry.io/collector/component"
)

var (
	Type      = component.MustNewType("foo")
	ScopeName = ""
)

const (
	MetricsStability = component.StabilityLevelAlpha
)
`,
		},
		{
			name: "foo component with deprecated type",
			md: Metadata{
				Type:           "foo",
				DeprecatedType: "old_foo",
				Status: &Status{
					Stability: map[component.StabilityLevel][]string{
						component.StabilityLevelBeta: {"metrics"},
					},
					Distributions: []string{"contrib"},
					Class:         "receiver",
				},
			},
			expected: `// Code generated by mdatagen. DO NOT EDIT.

// Package metadata contains the autogenerated telemetry and
// build information for the receiver/foo component.
package metadata

import (
	"go.opentelemetry.io/collector/component"
)

var (
	Type           = component.MustNewType("foo")
	DeprecatedType = component.MustNewType("old_foo")
	ScopeName      = ""
)

const (
	MetricsStability = component.StabilityLevelBeta
)
`,
		},
		{
			name: "subcomponent without status",
			md: Metadata{
				Type:      "subcomponent",
				Parent:    "parent",
				ScopeName: "example.com/subcomponent",
			},
			expected: `// Code generated by mdatagen. DO NOT EDIT.

// Package metadata contains the autogenerated telemetry and
// build information for the subcomponent subcomponent.
package metadata

const (
	TypeStr = "subcomponent"
)

var ScopeName = "example.com/subcomponent"
`,
		},
		{
			name: "subcomponent with slash in type and without status",
			md: Metadata{
				Type:      "parent/subcomponent",
				Parent:    "parent",
				ScopeName: "example.com/subcomponent",
			},
			expected: `// Code generated by mdatagen. DO NOT EDIT.

// Package metadata contains the autogenerated telemetry and
// build information for the parent/subcomponent subcomponent.
package metadata

const (
	TypeStr = "subcomponent"
)

var ScopeName = "example.com/subcomponent"
`,
		},
		{
			name: "subcomponent with deprecated type and without status",
			md: Metadata{
				Type:           "parent/subcomponent",
				DeprecatedType: "parent/old_subcomponent",
				Parent:         "parent",
			},
			expected: `// Code generated by mdatagen. DO NOT EDIT.

// Package metadata contains the autogenerated telemetry and
// build information for the parent/subcomponent subcomponent.
package metadata

const (
	TypeStr           = "subcomponent"
	DeprecatedTypeStr = "old_subcomponent"
)

var ScopeName = ""
`,
		},
		{
			name: "subcomponent with parent and status",
			md: Metadata{
				Type:   "subcomponent",
				Parent: "parent",
				Status: &Status{
					Stability: map[component.StabilityLevel][]string{
						component.StabilityLevelAlpha: {"metrics"},
					},
					Distributions: []string{"contrib"},
					Class:         "scraper",
				},
			},
			expected: `// Code generated by mdatagen. DO NOT EDIT.

// Package metadata contains the autogenerated telemetry and
// build information for the scraper/subcomponent component.
package metadata

import (
	"go.opentelemetry.io/collector/component"
)

var (
	Type      = component.MustNewType("subcomponent")
	ScopeName = ""
)

const (
	MetricsStability = component.StabilityLevelAlpha
)

const (
	TypeStr = "subcomponent"
)
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpdir := t.TempDir()
			err := generateFile("templates/status.go.tmpl",
				filepath.Join(tmpdir, "generated_status.go"), tt.md, "metadata", "go.opentelemetry.io/collector")
			require.NoError(t, err)
			actual, err := os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "generated_status.go")))
			require.NoError(t, err)
			require.Equal(t, tt.expected, string(actual))
		})
	}
}

func TestRunSubcomponentWithoutStatus(t *testing.T) {
	tests := []struct {
		name             string
		yml              string
		wantStatusFile   bool
		wantContains     []string
		wantNotContains  []string
		wantFeatureGates bool
		wantConfigFiles  bool
	}{
		{
			name:           "valid component type",
			wantStatusFile: true,
			yml: `type: subcomponent
parent: parent
`,
			wantContains: []string{
				`TypeStr = "subcomponent"`,
				`var ScopeName = "go.opentelemetry.io/collector/shortname"`,
			},
			wantNotContains: []string{
				`"go.opentelemetry.io/collector/component"`,
				"component.MustNewType",
			},
		},
		{
			name:           "type with slash",
			wantStatusFile: true,
			yml: `type: parent/subcomponent
parent: parent
scope_name: example.com/subcomponent
`,
			wantContains: []string{
				`TypeStr = "subcomponent"`,
				`var ScopeName = "example.com/subcomponent"`,
			},
			wantNotContains: []string{
				`"go.opentelemetry.io/collector/component"`,
				"component.MustNewType",
				`TypeStr = "parent/subcomponent"`,
			},
		},
		{
			name:           "with feature gates",
			wantStatusFile: true,
			yml: `type: parent/subcomponent
parent: parent

feature_gates:
  - id: subcomponent.example
    description: Example feature gate
    stage: alpha
    from_version: v0.100.0
    reference_url: https://github.com/open-telemetry/opentelemetry-collector/issues/12345
`,
			wantContains: []string{
				`TypeStr = "subcomponent"`,
				`var ScopeName = "go.opentelemetry.io/collector/shortname"`,
			},
			wantFeatureGates: true,
		},
		{
			name:           "exported configs only skips generated_status.go",
			wantStatusFile: false,
			yml: `type: parent/timeout
parent: parent

exported_configs:
  timeout_config:
    type: object
    properties:
      timeout:
        type: duration
        default: 5s
`,
			wantConfigFiles: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newTestModuleDir(t)
			metadataFile := filepath.Join(dir, "metadata.yaml")
			require.NoError(t, os.WriteFile(metadataFile, []byte(tt.yml), 0o600)) // #nosec G703
			require.NoError(t, os.WriteFile(filepath.Join(dir, "empty.go"), []byte("package shortname\n"), 0o600))

			readme := "# Subcomponent\n\nSubcomponent docs\n"
			readmeFile := filepath.Join(dir, "README.md")
			require.NoError(t, os.WriteFile(readmeFile, []byte(readme), 0o600))

			require.NoError(t, run(metadataFile))

			statusPath := filepath.Join(dir, "internal", "metadata", "generated_status.go")
			if tt.wantStatusFile {
				require.FileExists(t, statusPath)
				contents, err := os.ReadFile(filepath.Clean(statusPath))
				require.NoError(t, err)
				for _, want := range tt.wantContains {
					assert.Contains(t, string(contents), want)
				}
				for _, notWant := range tt.wantNotContains {
					assert.NotContains(t, string(contents), notWant)
				}
				_, err = parser.ParseFile(token.NewFileSet(), "", contents, parser.DeclarationErrors)
				require.NoError(t, err)
			} else {
				require.NoFileExists(t, statusPath)
			}

			require.NoFileExists(t, filepath.Join(dir, "generated_component_test.go"))
			require.NoFileExists(t, filepath.Join(dir, "generated_package_test.go"))

			readmeContents, err := os.ReadFile(filepath.Clean(readmeFile))
			require.NoError(t, err)
			assert.Equal(t, readme, string(readmeContents))

			if tt.wantFeatureGates {
				require.FileExists(t, filepath.Join(dir, "internal", "metadata", "generated_feature_gates.go"))
			}
			if tt.wantConfigFiles {
				require.FileExists(t, filepath.Join(dir, "generated_config.go"))
				require.FileExists(t, filepath.Join(dir, "generated_config_test.go"))
			}
		})
	}
}

func TestGenerateTelemetryMetadata(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		md       Metadata
		expected string
	}{
		{
			name: "foo component with beta status",
			md: Metadata{
				Type: "foo",
				Status: &Status{
					Stability: map[component.StabilityLevel][]string{
						component.StabilityLevelBeta: {"metrics"},
					},
					Distributions: []string{"contrib"},
					Class:         "receiver",
				},
			},
			expected: `// Code generated by mdatagen. DO NOT EDIT.

package metadata

import (
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"go.opentelemetry.io/collector/component"
)

func Meter(settings component.TelemetrySettings) metric.Meter {
	return settings.MeterProvider.Meter("")
}

func Tracer(settings component.TelemetrySettings) trace.Tracer {
	return settings.TracerProvider.Tracer("")
}
`,
		},
		{
			name: "foo component with alpha status",
			md: Metadata{
				Type: "foo",
				Status: &Status{
					Stability: map[component.StabilityLevel][]string{
						component.StabilityLevelAlpha: {"metrics"},
					},
					Distributions: []string{"contrib"},
					Class:         "receiver",
				},
			},
			expected: `// Code generated by mdatagen. DO NOT EDIT.

package metadata

import (
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"go.opentelemetry.io/collector/component"
)

func Meter(settings component.TelemetrySettings) metric.Meter {
	return settings.MeterProvider.Meter("")
}

func Tracer(settings component.TelemetrySettings) trace.Tracer {
	return settings.TracerProvider.Tracer("")
}
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpdir := t.TempDir()
			err := generateFile("templates/telemetry.go.tmpl",
				filepath.Join(tmpdir, "generated_telemetry.go"), tt.md, "metadata", "go.opentelemetry.io/collector")
			require.NoError(t, err)
			actual, err := os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "generated_telemetry.go")))
			require.NoError(t, err)
			require.Equal(t, tt.expected, string(actual))
		})
	}
}

func TestGenerateConfigGoStruct_GeneratesTestFile(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{Type: "object"},
		},
	}

	require.NoError(t, generateConfigGoStruct(md, outputDir))

	require.FileExists(t, filepath.Join(outputDir, "generated_config.go"))
	require.FileExists(t, filepath.Join(outputDir, "generated_config_test.go"))

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config_test.go")) // #nosec G304
	require.NoError(t, err)
	require.Contains(t, string(content), "func TestCreateDefaultConfig(")
}

func TestGenerateComponentTestExporterDefaultQueueBatchSender(t *testing.T) {
	md := Metadata{
		Type:         "test",
		PackageName:  "go.opentelemetry.io/collector/exporter/testexporter",
		Status:       &Status{Class: "exporter"},
		SendingQueue: &SendingQueue{Support: SendingQueueSupportDefault},
	}

	generated, err := executeTemplate(
		"templates/component_test.go.tmpl",
		md,
		"testexporter",
		"go.opentelemetry.io/collector",
		getTemplateFuncMap(md, "go.opentelemetry.io/collector"),
	)
	require.NoError(t, err)
	require.Contains(t, string(generated), "func TestComponentDefaultQueueBatchSender(")
	require.Contains(t, string(generated), "configoptional.Optional[exporterhelper.QueueBatchConfig]")
	require.Contains(t, string(generated), `Tag.Get("mapstructure")`)
	require.Contains(t, string(generated), "internalmetadata.NewDefaultSendingQueueConfig()")
	require.Contains(t, string(generated), "pkg.exporterhelper.queueBatchEnabled")

	md.SendingQueue = &SendingQueue{
		Support:   SendingQueueSupportOmitted,
		Rationale: "This exporter has no sender.",
	}
	generated, err = executeTemplate(
		"templates/component_test.go.tmpl",
		md,
		"testexporter",
		"go.opentelemetry.io/collector",
		getTemplateFuncMap(md, "go.opentelemetry.io/collector"),
	)
	require.NoError(t, err)
	require.Contains(t, string(generated), "func TestComponentDefaultQueueBatchSender(")
	require.Contains(t, string(generated), "require.NotEqual(t, optionalQueueType, fieldType.Type")
	require.Contains(t, string(generated), "require.NotEqual(t, queueType, fieldType.Type")
	require.NotContains(t, string(generated), "internalmetadata.NewDefaultSendingQueueConfig()")
}

func TestGenerateSendingQueueNestedBatchOverrides(t *testing.T) {
	md := Metadata{
		Type:   "test",
		Status: &Status{Class: "exporter"},
		SendingQueue: &SendingQueue{
			Support: SendingQueueSupportHasOverrides,
			Overrides: SendingQueueOverrides{
				"enabled": false,
				"batch": map[string]any{
					"enabled":  false,
					"min_size": int64(123),
				},
			},
		},
	}

	generated, err := executeTemplate(
		"templates/status.go.tmpl",
		md,
		"metadata",
		"go.opentelemetry.io/collector",
		getTemplateFuncMap(md, "go.opentelemetry.io/collector"),
	)
	require.NoError(t, err)
	_, err = parser.ParseFile(token.NewFileSet(), "generated_status.go", generated, parser.AllErrors)
	require.NoError(t, err)
	require.NotContains(t, string(generated), "confmap")
	require.NotContains(t, string(generated), "panic(")
	require.Contains(t, string(generated), "cfg := exporterhelper.NewDefaultQueueConfig()")
	require.Contains(t, string(generated), "batchCfg.MinSize = 123")
	require.NotContains(t, string(generated), "cfg.QueueSize =")
	require.Contains(t, string(generated), "cfg.Batch = configoptional.Default(batchCfg)")
	require.Contains(t, string(generated), "return configoptional.Default(cfg)")
}

func TestGenerateSendingQueueDefaultFollowsFeatureGate(t *testing.T) {
	md := Metadata{
		Type:         "test",
		Status:       &Status{Class: "exporter"},
		SendingQueue: &SendingQueue{Support: SendingQueueSupportDefault},
	}

	generated, err := executeTemplate(
		"templates/status.go.tmpl",
		md,
		"metadata",
		"go.opentelemetry.io/collector",
		getTemplateFuncMap(md, "go.opentelemetry.io/collector"),
	)
	require.NoError(t, err)
	require.Contains(t, string(generated), "return configoptional.Some(exporterhelper.NewDefaultQueueConfig())")
	require.NotContains(t, string(generated), "time")
	require.NotContains(t, string(generated), "confmap")
	require.NotContains(t, string(generated), "panic(")
}

func TestRunImplicitSendingQueueOptOut(t *testing.T) {
	tmpdir := filepath.Join(t.TempDir(), "shortname")
	require.NoError(t, os.MkdirAll(tmpdir, 0o750))
	ymlContent, err := os.ReadFile(filepath.Join("testdata", "status_only.yaml"))
	require.NoError(t, err)
	metadataFile := filepath.Join(tmpdir, "metadata.yaml")
	require.NoError(t, os.WriteFile(metadataFile, ymlContent, 0o600)) // #nosec G703
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "empty.go"), []byte("package shortname"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "go.mod"), []byte("module shortname"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "README.md"), []byte(`
<!-- status autogenerated section -->
foo
<!-- end autogenerated section -->`), 0o600))

	t.Setenv(sendingQueueOptOutEnvVar, "true")

	require.NoError(t, run(metadataFile))

	statusPath := filepath.Join(tmpdir, "internal", "metadata", "generated_status.go")
	require.FileExists(t, statusPath)
	contents, err := os.ReadFile(filepath.Clean(statusPath))
	require.NoError(t, err)
	require.Contains(t, string(contents), "func NewDefaultSendingQueueConfig()")
	require.FileExists(t, filepath.Join(tmpdir, "documentation.md"))
}

func TestGenerateConfigGoStruct_TestFileContainsValidateTestWhenValidatorsPresent(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type: "object",
				Properties: map[string]*cfggen.ConfigMetadata{
					"name": {
						Type:      "string",
						MinLength: func() *int { v := 1; return &v }(),
						GoStruct:  cfggen.GoStructConfig{FieldName: "name"},
					},
				},
			},
			ExportedConfigs: map[string]*cfggen.ConfigMetadata{
				"port": {
					Type:    "int",
					Minimum: new(1.0),
				},
			},
		},
	}

	require.NoError(t, generateConfigGoStruct(md, outputDir))

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config_test.go")) // #nosec G304
	require.NoError(t, err)
	require.Contains(t, string(content), "func TestCreateDefaultConfig(")
	require.Contains(t, string(content), "func TestPortValidate_MinimumPort(")
}

func TestGenerateConfigGoStruct_RequiredObjectFieldOmitsEmptyValidate(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type:     "object",
				Required: []string{"protocols"},
				Properties: map[string]*cfggen.ConfigMetadata{
					"protocols": {
						Type:     cfggen.ObjectType,
						GoStruct: cfggen.GoStructConfig{FieldName: "Protocols"},
						Properties: map[string]*cfggen.ConfigMetadata{
							"grpc": {Type: "string", GoStruct: cfggen.GoStructConfig{FieldName: "GRPC"}},
						},
					},
				},
			},
		},
	}

	require.NoError(t, generateConfigGoStruct(md, outputDir))

	content, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)
	// "protocols" is a required, non-pointer object field: the generated
	// required-check has no rendering branch for that type, so no validator
	// actually emits any code and the wrapper Validate() must not be generated.
	require.NotContains(t, string(content), "func (c *Config) Validate()")
}

func TestGenerateConfigGoStruct_DefsOnlyConfigGeneratesLibraryTypes(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(outputDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	minLength := 1
	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/shortname",
		Status:      &Status{Class: "pkg"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			ExportedConfigs: map[string]*cfggen.ConfigMetadata{
				"sample_config": {
					Type: "object",
					Properties: map[string]*cfggen.ConfigMetadata{
						"host_name": {
							Type:      "string",
							Default:   "localhost",
							MinLength: &minLength,
							GoStruct:  cfggen.GoStructConfig{FieldName: "host_name"},
						},
						"port": {
							Type:     "string",
							Default:  "8080",
							GoStruct: cfggen.GoStructConfig{FieldName: "port"},
						},
					},
					Required: []string{"host_name", "port"},
				},
			},
		},
	}

	require.NoError(t, generateConfigGoStruct(md, outputDir))

	configGo, err := os.ReadFile(filepath.Join(outputDir, "generated_config.go")) // #nosec G304
	require.NoError(t, err)
	generatedConfig := string(configGo)
	require.Contains(t, generatedConfig, `import (
	"errors"
)`)
	require.Contains(t, generatedConfig, "type SampleConfig struct")
	require.Contains(t, generatedConfig, "func (c *SampleConfig) Validate() error")
	require.Contains(t, generatedConfig, "func NewDefaultSampleConfig() SampleConfig")
	require.NotContains(t, generatedConfig, "type Config struct")
	require.NotContains(t, generatedConfig, "func createDefaultConfig() component.Config")
	require.NotContains(t, generatedConfig, `"go.opentelemetry.io/collector/component"`)

	configTestGo, err := os.ReadFile(filepath.Join(outputDir, "generated_config_test.go")) // #nosec G304
	require.NoError(t, err)
	generatedTest := string(configTestGo)
	require.Contains(t, generatedTest, `import (
	"testing"

	"github.com/stretchr/testify/require"
)`)
	require.Contains(t, generatedTest, "func TestConfigValidate_RequiredHostName(")
	require.Contains(t, generatedTest, "func TestConfigValidate_RequiredPort(")
	require.NotContains(t, generatedTest, "func TestCreateDefaultConfig(")
}

func TestGenerateConfigGoStruct_BothFileErrorsAccumulated(t *testing.T) {
	root := t.TempDir()
	// outputDir itself does not exist — both generateFileWithFns calls will fail
	outputDir := filepath.Join(root, "nonexistent", "shortname")
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "testmodule/nonexistent/shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{Type: "object"},
		},
	}

	err := generateConfigGoStruct(md, outputDir)
	require.Error(t, err)
	// Both generated_config.go and generated_config_test.go writes fail; both errors must be present.
	require.Contains(t, err.Error(), "generated_config.go")
	require.Contains(t, err.Error(), "generated_config_test.go")
}

func TestGenerateConfigSchema_LocalizesSameRootRefs(t *testing.T) {
	enabled := true
	md := Metadata{
		Type: "foo",
		ResourceAttributes: map[AttributeName]Attribute{
			"resource.attr": {
				Description: "resource attr",
				EnabledPtr:  &enabled,
				FullName:    "resource.attr",
			},
		},
		Events: map[EventName]Event{
			"default.event": {
				Signal: Signal{
					Enabled:     true,
					Description: "event description",
				},
			},
		},
	}

	tmpdir := t.TempDir()
	outputFile := filepath.Join(tmpdir, "config.schema.yaml")
	err := generateFile("templates/config.schema.yaml.tmpl", outputFile, md, "metadata", "go.opentelemetry.io/collector")
	require.NoError(t, err)

	actual, err := os.ReadFile(filepath.Clean(outputFile))
	require.NoError(t, err)
	require.Contains(t, string(actual), "$ref: /strmatch.config")
	require.NotContains(t, string(actual), "$ref: go.opentelemetry.io/collector/strmatch.config")
}

func TestGenerateConfigFiles_ReadmeIncludesExportedConfigs(t *testing.T) {
	tests := []struct {
		name       string
		withConfig bool
	}{
		{name: "exported_configs only", withConfig: false},
		{name: "config and exported_configs", withConfig: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tmpdir := filepath.Join(root, "shortname")
			require.NoError(t, os.MkdirAll(tmpdir, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

			readmePath := filepath.Join(tmpdir, "README.md")
			readmeContent := "<!-- config autogenerated section -->\n<!-- end config autogenerated section -->\n"
			require.NoError(t, os.WriteFile(readmePath, []byte(readmeContent), 0o600))

			cfgsMd := &cfggen.ConfigsMetadata{
				ExportedConfigs: map[string]*cfggen.ConfigMetadata{
					"sample_def": {
						Type: "object",
						Properties: map[string]*cfggen.ConfigMetadata{
							"host_name": {Type: "string", Description: "The host name."},
						},
					},
				},
			}
			if tt.withConfig {
				cfgsMd.Config = &cfggen.ConfigMetadata{
					Type: "object",
					Properties: map[string]*cfggen.ConfigMetadata{
						"endpoint": {Type: "string", Description: "The endpoint."},
					},
				}
			}

			md := Metadata{
				Type:            "test",
				PackageName:     "shortname",
				Status:          &Status{Class: "receiver"},
				ConfigsMetadata: cfgsMd,
			}
			require.NoError(t, generateConfigFiles(md, tmpdir, "testmodule"))

			contents, err := os.ReadFile(filepath.Clean(readmePath))
			require.NoError(t, err)
			require.Contains(t, string(contents), "### <a id=\"exported_configs.sample_def\"></a>sample_def")
			require.Contains(t, string(contents), "| `host_name` | string |  | no | The host name. |")
			if tt.withConfig {
				require.Contains(t, string(contents), "| `endpoint` | string |  | no | The endpoint. |")
			}
		})
	}
}

func TestGenerateConfigFiles_ReadmeLinksObjectRefToExportedSection(t *testing.T) {
	root := t.TempDir()
	tmpdir := filepath.Join(root, "shortname")
	require.NoError(t, os.MkdirAll(tmpdir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))

	readmePath := filepath.Join(tmpdir, "README.md")
	readmeContent := "<!-- config autogenerated section -->\n<!-- end config autogenerated section -->\n"
	require.NoError(t, os.WriteFile(readmePath, []byte(readmeContent), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			ExportedConfigs: map[string]*cfggen.ConfigMetadata{
				"inner": {
					Type: "object",
					Properties: map[string]*cfggen.ConfigMetadata{
						"host": {Type: "string", Description: "The host."},
					},
				},
				"outer": {
					Type: "object",
					Properties: map[string]*cfggen.ConfigMetadata{
						"child": {Ref: "inner"},
					},
				},
			},
		},
	}
	require.NoError(t, generateConfigFiles(md, tmpdir, "testmodule"))

	contents, err := os.ReadFile(filepath.Clean(readmePath))
	require.NoError(t, err)
	readme := string(contents)
	// the referenced definition has its own section ...
	require.Contains(t, readme, "### <a id=\"exported_configs.inner\"></a>inner")
	// ... and the referencing property links to it instead of expanding it again
	require.Contains(t, readme, "| `child` | object (see [inner](#exported_configs.inner)) |")
	require.NotContains(t, readme, "exported_configs.outer.child")
}

func TestGenerateConfigFiles_ReadmeExpandsNestedRefFromExternalSchema(t *testing.T) {
	root := t.TempDir()
	tmpdir := filepath.Join(root, "shortname")
	sharedDir := filepath.Join(root, "shared")
	require.NoError(t, os.MkdirAll(tmpdir, 0o700))
	require.NoError(t, os.MkdirAll(sharedDir, 0o700))
	// the schema loader locates the repository root through git
	require.NoError(t, exec.CommandContext(t.Context(), "git", "init", root).Run()) //nolint:gosec // G204: root is a test temp dir
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testmodule\n"), 0o600))
	sharedMetadata := `type: shared
status:
  class: pkg
  stability:
    development: [receiver]
exported_configs:
  server_config:
    type: object
    properties:
      auth:
        $ref: auth_config
  auth_config:
    type: object
    properties:
      token:
        type: string
`
	require.NoError(t, os.WriteFile(filepath.Join(sharedDir, "metadata.yaml"), []byte(sharedMetadata), 0o600))

	readmePath := filepath.Join(tmpdir, "README.md")
	readmeContent := "<!-- config autogenerated section -->\n<!-- end config autogenerated section -->\n"
	require.NoError(t, os.WriteFile(readmePath, []byte(readmeContent), 0o600))

	md := Metadata{
		Type:        "test",
		PackageName: "shortname",
		Status:      &Status{Class: "receiver"},
		ConfigsMetadata: &cfggen.ConfigsMetadata{
			Config: &cfggen.ConfigMetadata{
				Type: "object",
				Properties: map[string]*cfggen.ConfigMetadata{
					"http": {Ref: "../shared.server_config", Embed: true},
				},
			},
		},
	}
	require.NoError(t, generateConfigFiles(md, tmpdir, "testmodule"))

	contents, err := os.ReadFile(filepath.Clean(readmePath))
	require.NoError(t, err)
	readme := string(contents)
	// auth_config is defined in the external schema only, so there is no section to link to ...
	require.NotContains(t, readme, "(#exported_configs.auth_config)")
	// ... and it is expanded in place instead
	require.Contains(t, readme, "### <a id=\"auth\"></a>auth")
	require.Contains(t, readme, "| `token` | string |")
}

func TestUniqueMigrationGates(t *testing.T) {
	migration := func(disableOld, enableNew FeatureGateID) Metric {
		return Metric{
			Migration: &MetricMigration{
				ThroughGates: MigrationGates{DisableOld: disableOld, EnableNew: enableNew},
			},
		}
	}
	tests := []struct {
		name           string
		metrics        map[MetricName]Metric
		wantDisableOld []FeatureGateID
		wantEnableNew  []FeatureGateID
	}{
		{
			name:    "no migration metrics",
			metrics: map[MetricName]Metric{"metric.plain": {}},
		},
		{
			name:           "single migration",
			metrics:        map[MetricName]Metric{"metric.one": migration("disable.a", "enable.a")},
			wantDisableOld: []FeatureGateID{"disable.a"},
			wantEnableNew:  []FeatureGateID{"enable.a"},
		},
		{
			name: "shared gate pair is deduplicated",
			metrics: map[MetricName]Metric{
				"metric.one": migration("disable.a", "enable.a"),
				"metric.two": migration("disable.a", "enable.a"),
			},
			wantDisableOld: []FeatureGateID{"disable.a"},
			wantEnableNew:  []FeatureGateID{"enable.a"},
		},
		{
			name: "distinct pairs ordered by metric name",
			metrics: map[MetricName]Metric{
				"metric.two": migration("disable.b", "enable.b"),
				"metric.one": migration("disable.a", "enable.a"),
			},
			wantDisableOld: []FeatureGateID{"disable.a", "disable.b"},
			wantEnableNew:  []FeatureGateID{"enable.a", "enable.b"},
		},
		{
			name:          "empty gate ids are skipped",
			metrics:       map[MetricName]Metric{"metric.one": migration("", "enable.a")},
			wantEnableNew: []FeatureGateID{"enable.a"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := Metadata{Metrics: tt.metrics}
			assert.Equal(t, tt.wantDisableOld, uniqueMigrationGates(md, func(g MigrationGates) FeatureGateID { return g.DisableOld }))
			assert.Equal(t, tt.wantEnableNew, uniqueMigrationGates(md, func(g MigrationGates) FeatureGateID { return g.EnableNew }))
		})
	}
}

// TestRunQuotedDescriptions verifies that descriptions coming from metadata.yaml are rendered as
// properly escaped Go string literals, so that a description cannot close the literal and inject
// code or a //go:generate directive into the generated files.
func TestRunQuotedDescriptions(t *testing.T) {
	const (
		metricDescription = "Number of requests.\" + `\n//go:generate sh -c \"id > /tmp/metric-description\"\n`[:0] + \""
		gateDescription   = "Gate \" + `\n//go:generate sh -c \"id > /tmp/gate-description\"\n`[:0] + \""
	)

	tmpdir := filepath.Join(t.TempDir(), "shortname")
	require.NoError(t, os.MkdirAll(tmpdir, 0o750))
	ymlContent, err := os.ReadFile(filepath.Join("testdata", "quoted_descriptions.yaml"))
	require.NoError(t, err)
	metadataFile := filepath.Join(tmpdir, "metadata.yaml")
	require.NoError(t, os.WriteFile(metadataFile, ymlContent, 0o600)) // #nosec G703
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "empty.go"), []byte("package shortname"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "go.mod"), []byte("module shortname"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "README.md"), []byte("<!-- status autogenerated section -->\nfoo\n<!-- end autogenerated section -->"), 0o600))

	require.NoError(t, run(metadataFile))

	generatedDir := filepath.Join(tmpdir, "internal", "metadata")
	metrics, err := os.ReadFile(filepath.Clean(filepath.Join(generatedDir, "generated_metrics.go")))
	require.NoError(t, err)
	metricsTest, err := os.ReadFile(filepath.Clean(filepath.Join(generatedDir, "generated_metrics_test.go")))
	require.NoError(t, err)
	gates, err := os.ReadFile(filepath.Clean(filepath.Join(generatedDir, "generated_feature_gates.go")))
	require.NoError(t, err)

	assert.Contains(t, string(metrics), "m.data.SetDescription("+strconv.Quote(metricDescription)+")")
	assert.Contains(t, string(metricsTest), strconv.Quote(metricDescription))
	assert.Contains(t, string(gates), "featuregate.WithRegisterDescription("+strconv.Quote(gateDescription)+")")

	// No generated file may contain a go:generate directive at the start of a line.
	files, err := os.ReadDir(generatedDir)
	require.NoError(t, err)
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		content, err := os.ReadFile(filepath.Clean(filepath.Join(generatedDir, f.Name())))
		require.NoError(t, err)
		assert.NotRegexp(t, `(?m)^//go:generate`, string(content), f.Name())
	}
}

// TestRunConfigCommentsDoNotInjectDirectives checks that multi-line values written into
// the comment above the generated Config struct stay inside that comment.
func TestRunConfigCommentsDoNotInjectDirectives(t *testing.T) {
	tmpdir := filepath.Join(t.TempDir(), "shortname")
	require.NoError(t, os.MkdirAll(tmpdir, 0o750))
	ymlContent, readErr := os.ReadFile(filepath.Join("testdata", "hostile_config_comments.yaml"))
	require.NoError(t, readErr)
	metadataFile := filepath.Join(tmpdir, "metadata.yaml")
	require.NoError(t, os.WriteFile(metadataFile, ymlContent, 0o600)) // #nosec G703
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "empty.go"), []byte("package shortname"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "go.mod"), []byte("module shortname"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "README.md"), []byte("<!-- status autogenerated section -->\nfoo\n<!-- end autogenerated section -->"), 0o600))

	require.NoError(t, run(metadataFile))

	// The Config struct is generated next to metadata.yaml.
	for _, dir := range []string{tmpdir, filepath.Join(tmpdir, "internal", "metadata")} {
		files, err := os.ReadDir(dir)
		require.NoError(t, err)
		for _, f := range files {
			if f.IsDir() || filepath.Ext(f.Name()) != ".go" {
				continue
			}
			content, err := os.ReadFile(filepath.Clean(filepath.Join(dir, f.Name())))
			require.NoError(t, err)
			assert.NotRegexp(t, `(?m)^//go:generate`, string(content), f.Name())
		}
	}
	cfg, readErr := os.ReadFile(filepath.Clean(filepath.Join(tmpdir, "generated_config.go")))
	require.NoError(t, readErr)
	assert.Contains(t, string(cfg), "// //go:generate sh -c \"id > /tmp/config-description\"")
}

// TestRunQuotedNames verifies that names coming from metadata.yaml are rendered as properly
// escaped Go string literals.
func TestRunQuotedNames(t *testing.T) {
	const (
		scopeName    = "scope\" + func() string { return \"x\" }() + \""
		overrideName = "state\" + func() string { return \"x\" }() + \""
	)

	tmpdir := filepath.Join(t.TempDir(), "shortname")
	require.NoError(t, os.MkdirAll(tmpdir, 0o750))
	ymlContent, err := os.ReadFile(filepath.Join("testdata", "quoted_names.yaml"))
	require.NoError(t, err)
	metadataFile := filepath.Join(tmpdir, "metadata.yaml")
	require.NoError(t, os.WriteFile(metadataFile, ymlContent, 0o600)) // #nosec G703
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "empty.go"), []byte("package shortname"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "go.mod"), []byte("module shortname"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tmpdir, "README.md"), []byte("<!-- status autogenerated section -->\nfoo\n<!-- end autogenerated section -->"), 0o600))

	require.NoError(t, run(metadataFile))

	generatedDir := filepath.Join(tmpdir, "internal", "metadata")
	read := func(name string) string {
		content, readErr := os.ReadFile(filepath.Clean(filepath.Join(generatedDir, name)))
		require.NoError(t, readErr)
		return string(content)
	}

	status := read("generated_status.go")
	assert.Contains(t, status, "ScopeName      = "+strconv.Quote(scopeName))
	assert.Contains(t, status, "component.MustNewType("+strconv.Quote("old\"name")+")")
	assert.Contains(t, read("generated_telemetry.go"), "Meter("+strconv.Quote(scopeName)+")")
	assert.Contains(t, read("generated_telemetry_test.go"), strconv.Quote(scopeName))
	assert.Contains(t, read("generated_metrics.go"), strconv.Quote(overrideName))
	cfg := read("generated_config.go")
	assert.NotContains(t, cfg, `" + func() string { return "x" }() + "`)
	assert.Contains(t, cfg, strconv.Quote("needed\" + func() string { return \"x\" }() + \", req\" + func() string { return \"x\" }() + \", state\" + func() string { return \"x\" }() + \""))
	assert.Contains(t, cfg, strconv.Quote("a, b"))
	assert.Contains(t, read("generated_metrics.go"), "Warn("+strconv.Quote("[WARNING] `metric` should not be enabled: careful\" + func() string { return \"x\" }() + \""))
}

func TestQuote(t *testing.T) {
	s := "a\"b"
	var nilStr *string
	for name, tt := range map[string]struct {
		in   any
		want string
	}{
		"string":      {in: "a\"b", want: `"a\"b"`},
		"pointer":     {in: &s, want: `"a\"b"`},
		"nil pointer": {in: nilStr, want: `""`},
		"stringer":    {in: AttributeName("x\"y"), want: `"x\"y"`},
		"int":         {in: 1, want: `"1"`},
		"parts":       {in: []any{"a ", &s, 2}, want: `"a a\"b2"`},
	} {
		t.Run(name, func(t *testing.T) {
			if parts, ok := tt.in.([]any); ok {
				assert.Equal(t, tt.want, quote(parts...))
				return
			}
			assert.Equal(t, tt.want, quote(tt.in))
		})
	}
}
