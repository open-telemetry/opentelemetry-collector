// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol // import "go.opentelemetry.io/collector/otelcol"

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/provider/fileprovider"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/xexporter"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/xreceiver"
	"go.opentelemetry.io/collector/service/telemetry"
)

type printExporterConfig struct {
	Timeout time.Duration `mapstructure:"timeout"`
}

type printReceiverConfig struct {
	Opaque configopaque.String `mapstructure:"opaque"`
	Other  string              `mapstructure:"other,omitempty"`
}

func (c *printExporterConfig) Validate() error {
	if c.Timeout < 0 {
		return errors.New("timeout cannot be negative")
	}
	return nil
}

func TestPrintCommand(t *testing.T) {
	const nonexistentConfig = "file:nope.yaml"

	validConfig := fmt.Sprint("file:", filepath.Join("testdata", "print.yaml"))
	invalidConfig1 := fmt.Sprint("file:", filepath.Join("testdata", "print_invalid.yaml"))
	invalidConfig2 := fmt.Sprint("file:", filepath.Join("testdata", "print_negative.yaml"))
	defaultConfig := fmt.Sprint("file:", filepath.Join("testdata", "print_default.yaml"))

	tests := []struct {
		name            string
		ofmt            string
		path            string
		errString       string
		outString       map[string]string
		validate        bool // add validation (even redacted)
		errOnlyRedacted bool // error applies only in redacted mode
	}{
		{
			name:      "file not found",
			path:      nonexistentConfig,
			errString: "cannot retrieve the configuration: unable to read the file",
		},
		{
			name: "valid yaml",
			path: validConfig,
		},
		{
			name:            "invalid syntax without validate",
			path:            invalidConfig1,
			errString:       "'timeout' time: invalid duration",
			errOnlyRedacted: false,
		},
		{
			name:      "validation fail",
			path:      invalidConfig2,
			validate:  true,
			errString: "timeout cannot be negative",
		},
		{
			name: "field is set yaml",
			path: validConfig,
			outString: map[string]string{
				"redacted":   `timeout: 5s`,
				"unredacted": `timeout: 5s`,
			},
		},
		{
			name: "default field value",
			path: defaultConfig,
			outString: map[string]string{
				"redacted":   `timeout: 1s`,
				"unredacted": `timeout: 1s`,
			},
		},
		{
			name: "field is set json",
			ofmt: "json",
			path: validConfig,
			outString: map[string]string{
				"redacted":   `"timeout": 5000000000`,
				"unredacted": `"timeout": 5000000000`,
			},
		},
		{
			name: "opaque field",
			path: validConfig,
			outString: map[string]string{
				"redacted":   `opaque: '[REDACTED]'`,
				"unredacted": `opaque: OOO`,
			},
		},
		{
			name: "opaque default",
			path: defaultConfig,
			outString: map[string]string{
				"redacted":   `opaque: '[REDACTED]'`,
				"unredacted": `opaque: "1234"`,
			},
		},
	}
	for _, test := range tests {
		testModes := []string{"redacted", "unredacted", "unrecognized"}
		for _, mode := range testModes {
			t.Run(fmt.Sprint(test.name, "_", mode), func(t *testing.T) {
				var stdout bytes.Buffer

				set := confmap.ResolverSettings{}
				set.ProviderFactories = []confmap.ProviderFactory{
					fileprovider.NewFactory(),
				}
				set.DefaultScheme = "file"
				set.URIs = []string{test.path}

				cmd := newConfigPrintSubCommand(CollectorSettings{
					Factories: printTestFactories,
					ConfigProviderSettings: ConfigProviderSettings{
						ResolverSettings: set,
					},
				}, flags(featuregate.GlobalRegistry()))
				cmd.SetOut(&stdout)
				args := []string{
					"--mode", mode,
					"--format", test.ofmt,
				}
				if test.validate {
					args = append(args, "--validate=true")
				} else {
					args = append(args, "--validate=false")
				}
				cmd.SetArgs(args)
				err := cmd.Execute()

				expectErr := test.errString != ""
				expectErrMsg := test.errString

				switch mode {
				case "redacted":
				case "unredacted":
					if test.errOnlyRedacted {
						expectErr = false
						expectErrMsg = ""
					}
				default:
					expectErr = true
					expectErrMsg = "unrecognized"
				}

				if expectErr {
					require.Error(t, err)
					require.ErrorContains(t, err, expectErrMsg)
				} else {
					require.NoError(t, err)
				}
				if test.outString[mode] != "" {
					require.Contains(t, stdout.String(), test.outString[mode])
				}
			})
		}
	}
}

// printTestFactories returns the factories of the "r" receiver and the "e"
// exporter that the print tests configure.
func printTestFactories() (Factories, error) {
	testR := component.MustNewType("r")
	testE := component.MustNewType("e")
	return Factories{
		Receivers: map[component.Type]receiver.Factory{
			testR: xreceiver.NewFactory(
				testR,
				func() component.Config {
					return printReceiverConfig{
						Opaque: "1234",
						Other:  "",
					}
				},
				xreceiver.WithLogs(func(context.Context, receiver.Settings, component.Config, consumer.Logs) (receiver.Logs, error) {
					return nil, nil
				}, component.StabilityLevelStable),
			),
		},
		Exporters: map[component.Type]exporter.Factory{
			testE: xexporter.NewFactory(
				testE,
				func() component.Config {
					return printExporterConfig{
						Timeout: time.Second,
					}
				},
				xexporter.WithLogs(func(context.Context, exporter.Settings, component.Config) (exporter.Logs, error) {
					return nil, nil
				}, component.StabilityLevelStable),
			),
		},
		Telemetry: telemetry.NewFactory(func() component.Config {
			return fakeTelemetryConfig{}
		}),
	}, nil
}

// The redacted output masks what a declared secret reference resolves to, as the
// effective view reported to extensions does.
func TestPrintCommandMasksSecretReferences(t *testing.T) {
	const config = `
receivers:
  r:
    opaque: ENC[opaque]
    other: ENC[other]
exporters:
  e:
service:
  pipelines:
    logs:
      receivers: [r]
      exporters: [e]
`
	resolve := confmap.NewConverterFactory(func(confmap.ConverterSettings) confmap.Converter {
		return converterFunc(func(_ context.Context, conf *confmap.Conf) error {
			return conf.Merge(confmap.NewFromStringMap(map[string]any{
				"receivers": map[string]any{"r": map[string]any{
					"opaque": "resolved-opaque",
					"other":  "resolved-other",
				}},
			}))
		})
	})
	printConfig := func(mode string, patterns []string) (string, error) {
		var stdout bytes.Buffer
		cmd := newConfigPrintSubCommand(CollectorSettings{
			Factories: printTestFactories,
			ConfigProviderSettings: ConfigProviderSettings{ResolverSettings: confmap.ResolverSettings{
				URIs: []string{"file:config"},
				ProviderFactories: []confmap.ProviderFactory{
					newFakeProvider("file", func(context.Context, string, confmap.WatcherFunc) (*confmap.Retrieved, error) {
						return confmap.NewRetrievedFromYAML([]byte(config))
					}),
				},
				ConverterFactories: []confmap.ConverterFactory{resolve},
				DefaultScheme:      "file",
			}},
			SecretReferencePatterns: patterns,
		}, flags(featuregate.GlobalRegistry()))
		cmd.SetOut(&stdout)
		cmd.SetArgs([]string{"--mode", mode})
		err := cmd.Execute()
		return stdout.String(), err
	}

	t.Run("redacted", func(t *testing.T) {
		out, err := printConfig("redacted", testReferencePatterns())
		require.NoError(t, err)
		require.Contains(t, out, `other: '[REDACTED]'`)
		require.NotContains(t, out, "resolved-")
	})

	t.Run("redacted without patterns", func(t *testing.T) {
		out, err := printConfig("redacted", nil)
		require.NoError(t, err)
		require.Contains(t, out, "other: resolved-other")
		require.NotContains(t, out, "resolved-opaque")
	})

	t.Run("unredacted", func(t *testing.T) {
		out, err := printConfig("unredacted", testReferencePatterns())
		require.NoError(t, err)
		require.Contains(t, out, "other: resolved-other")
		require.Contains(t, out, "opaque: resolved-opaque")
	})

	t.Run("invalid pattern", func(t *testing.T) {
		_, err := printConfig("redacted", []string{`^ENC\[[^\]]*\]`})
		require.ErrorContains(t, err, "must not be anchored")
	})
}
