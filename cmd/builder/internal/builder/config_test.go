// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package builder

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest"
	"golang.org/x/mod/modfile"

	"go.opentelemetry.io/collector/cmd/builder/internal/config"
)

func TestAliases(t *testing.T) {
	// prepare
	cfg := Config{
		Extensions: []Module{
			{
				GoMod: "github.com/org/repo/impl v0.1.2",
			},
			{
				GoMod: "github.com/org/repo2/impl v0.1.2",
			},
			{
				GoMod: "github.com/org/repo3/impl v0.1.2",
			},
		},
		Receivers: []Module{
			{
				GoMod: "github.com/org/repo v0.1.2",
			},
			{
				GoMod: "github.com/org2/repo v0.1.2",
			},
			{
				GoMod: "github.com/org/repo4/impl v0.1.2",
			},
		},
		Exporters: []Module{
			{
				GoMod: "github.com/another/module v0.1.2",
			},
			{
				GoMod: "github.com/org/repo5/impl v0.1.2",
			},
		},
		Processors: []Module{
			{
				GoMod: "github.com/another/module2 v0.1.2",
			},
			{
				GoMod: "github.com/another2/module v0.1.2",
			},
		},
		Connectors: []Module{
			{
				GoMod: "github.com/another/module3 v0.1.2",
			},
			{
				GoMod: "github.com/another2/module4 v0.1.2",
			},
			{
				GoMod: "github.com/another3/module v0.1.2",
			},
		},
		Telemetry: Module{
			GoMod: "github.com/another3/module v0.1.2",
		},
	}

	// test
	err := cfg.ParseModules()
	require.NoError(t, err)

	// verify
	assert.Equal(t, "github.com/org/repo/impl v0.1.2", cfg.Extensions[0].GoMod)
	assert.Equal(t, "github.com/org/repo/impl", cfg.Extensions[0].Import)
	assert.Equal(t, "impl", cfg.Extensions[0].Name)

	assert.Equal(t, "github.com/org/repo2/impl v0.1.2", cfg.Extensions[1].GoMod)
	assert.Equal(t, "github.com/org/repo2/impl", cfg.Extensions[1].Import)
	assert.Equal(t, "impl2", cfg.Extensions[1].Name)

	assert.Equal(t, "github.com/org/repo3/impl v0.1.2", cfg.Extensions[2].GoMod)
	assert.Equal(t, "github.com/org/repo3/impl", cfg.Extensions[2].Import)
	assert.Equal(t, "impl3", cfg.Extensions[2].Name)

	assert.Equal(t, "github.com/org/repo v0.1.2", cfg.Receivers[0].GoMod)
	assert.Equal(t, "github.com/org/repo", cfg.Receivers[0].Import)
	assert.Equal(t, "repo", cfg.Receivers[0].Name)

	assert.Equal(t, "github.com/org2/repo v0.1.2", cfg.Receivers[1].GoMod)
	assert.Equal(t, "github.com/org2/repo", cfg.Receivers[1].Import)
	assert.Equal(t, "repo2", cfg.Receivers[1].Name)

	assert.Equal(t, "github.com/org/repo4/impl v0.1.2", cfg.Receivers[2].GoMod)
	assert.Equal(t, "github.com/org/repo4/impl", cfg.Receivers[2].Import)
	assert.Equal(t, "impl4", cfg.Receivers[2].Name)

	assert.Equal(t, "github.com/another/module v0.1.2", cfg.Exporters[0].GoMod)
	assert.Equal(t, "github.com/another/module", cfg.Exporters[0].Import)
	assert.Equal(t, "module", cfg.Exporters[0].Name)

	assert.Equal(t, "github.com/org/repo5/impl v0.1.2", cfg.Exporters[1].GoMod)
	assert.Equal(t, "github.com/org/repo5/impl", cfg.Exporters[1].Import)
	assert.Equal(t, "impl5", cfg.Exporters[1].Name)

	assert.Equal(t, "github.com/another/module2 v0.1.2", cfg.Processors[0].GoMod)
	assert.Equal(t, "github.com/another/module2", cfg.Processors[0].Import)
	assert.Equal(t, "module2", cfg.Processors[0].Name)

	assert.Equal(t, "github.com/another2/module v0.1.2", cfg.Processors[1].GoMod)
	assert.Equal(t, "github.com/another2/module", cfg.Processors[1].Import)
	assert.Equal(t, "module3", cfg.Processors[1].Name)

	assert.Equal(t, "github.com/another/module3 v0.1.2", cfg.Connectors[0].GoMod)
	assert.Equal(t, "github.com/another/module3", cfg.Connectors[0].Import)
	assert.Equal(t, "module32", cfg.Connectors[0].Name)

	assert.Equal(t, "github.com/another2/module4 v0.1.2", cfg.Connectors[1].GoMod)
	assert.Equal(t, "github.com/another2/module4", cfg.Connectors[1].Import)
	assert.Equal(t, "module4", cfg.Connectors[1].Name)

	assert.Equal(t, "github.com/another3/module v0.1.2", cfg.Connectors[2].GoMod)
	assert.Equal(t, "github.com/another3/module", cfg.Connectors[2].Import)
	assert.Equal(t, "module5", cfg.Connectors[2].Name)

	assert.Equal(t, "github.com/another3/module v0.1.2", cfg.Telemetry.GoMod)
	assert.Equal(t, "github.com/another3/module", cfg.Telemetry.Import)
	assert.Equal(t, "module6", cfg.Telemetry.Name)
}

func TestParseModules(t *testing.T) {
	// prepare
	cfg := Config{
		Extensions: []Module{{
			GoMod: "github.com/org/repo v0.1.2",
		}},
	}

	// test
	err := cfg.ParseModules()
	require.NoError(t, err)

	// verify
	assert.Equal(t, "github.com/org/repo v0.1.2", cfg.Extensions[0].GoMod)
	assert.Equal(t, "github.com/org/repo", cfg.Extensions[0].Import)
	assert.Equal(t, "repo", cfg.Extensions[0].Name)
}

func TestInvalidConverter(t *testing.T) {
	// Create a Config instance with invalid Converters
	config := &Config{
		ConfmapConverters: []Module{
			{
				Path: "./invalid/module/path", // Invalid module path to trigger an error
			},
		},
	}

	// Call the method and expect an error
	err := config.ParseModules()
	require.Error(t, err, "expected an error when parsing invalid modules")
}

func TestAbsoluteReplacePaths(t *testing.T) {
	// prepare
	cfg := Config{
		Distribution: Distribution{
			UseAbsoluteReplacePaths: true,
		},
		Extensions: []Module{{
			GoMod: "some-module",
			Path:  "./templates",
		}},
	}

	// test
	err := cfg.ParseModules()
	require.NoError(t, err)

	// verify
	cwd, err := os.Getwd()
	require.NoError(t, err)
	normalizedCwd := filepath.ToSlash(cwd)
	assert.True(t, strings.HasPrefix(cfg.Extensions[0].Path, normalizedCwd), "expected path %q to have prefix %q", cfg.Extensions[0].Path, normalizedCwd)
}

func TestModuleFromCore(t *testing.T) {
	// prepare
	cfg := Config{
		Extensions: []Module{ // see issue-12
			{
				Import: "go.opentelemetry.io/collector/receiver/otlpreceiver",
				GoMod:  "go.opentelemetry.io/collector v0.0.0",
			},
			{
				Import: "go.opentelemetry.io/collector/receiver/otlpreceiver",
				GoMod:  "go.opentelemetry.io/collector v0.0.0",
			},
		},
	}

	// test
	err := cfg.ParseModules()
	require.NoError(t, err)

	// verify
	assert.True(t, strings.HasPrefix(cfg.Extensions[0].Name, "otlpreceiver"))
}

func TestMissingModule(t *testing.T) {
	type invalidModuleTest struct {
		cfg Config
		err error
	}
	// prepare
	configurations := []invalidModuleTest{
		{
			cfg: Config{
				Logger: zap.NewNop(),
				ConfmapProviders: []Module{{
					Import: "invalid",
				}},
			},
			err: errMissingGoMod,
		},
		{
			cfg: Config{
				Logger: zap.NewNop(),
				Extensions: []Module{{
					Import: "invalid",
				}},
			},
			err: errMissingGoMod,
		},
		{
			cfg: Config{
				Logger: zap.NewNop(),
				Receivers: []Module{{
					Import: "invalid",
				}},
			},
			err: errMissingGoMod,
		},
		{
			cfg: Config{
				Logger: zap.NewNop(),
				Exporters: []Module{{
					Import: "invalid",
				}},
			},
			err: errMissingGoMod,
		},
		{
			cfg: Config{
				Logger: zap.NewNop(),
				Processors: []Module{{
					Import: "invalid",
				}},
			},
			err: errMissingGoMod,
		},
		{
			cfg: Config{
				Logger: zap.NewNop(),
				Connectors: []Module{{
					Import: "invalid",
				}},
			},
			err: errMissingGoMod,
		},
		{
			cfg: Config{
				Logger: zap.NewNop(),
				ConfmapConverters: []Module{{
					Import: "invalid",
				}},
			},
			err: errMissingGoMod,
		},
		{
			cfg: Config{
				Logger: zap.NewNop(),
				Telemetry: Module{
					Import: "go.opentelemetry.io/collector/service/telemetry/otelconftelemetry",
				},
			},
			err: errMissingGoMod,
		},
	}

	for _, test := range configurations {
		assert.ErrorIs(t, test.cfg.Validate(), test.err)
	}
}

func TestNewDefaultConfig(t *testing.T) {
	cfg, err := NewDefaultConfig()
	require.NoError(t, err)
	assert.Empty(t, cfg.Telemetry.GoMod)
	require.NoError(t, cfg.Validate())
	require.NoError(t, cfg.SetGoPath())
	require.NoError(t, cfg.ParseModules())
	assert.NotEmpty(t, cfg.Telemetry.GoMod)
	assert.False(t, cfg.Distribution.DebugCompilation)
	assert.Empty(t, cfg.Distribution.BuildTags)
	assert.False(t, cfg.LDSet)
	assert.Empty(t, cfg.LDFlags)
	assert.False(t, cfg.GCSet)
	assert.Empty(t, cfg.GCFlags)
}

func TestNewBuiltinConfig(t *testing.T) {
	k := koanf.New(".")

	require.NoError(t, k.Load(config.DefaultProvider(), yaml.Parser()))

	cfg := Config{Logger: zaptest.NewLogger(t)}

	require.NoError(t, k.UnmarshalWithConf("", &cfg, koanf.UnmarshalConf{Tag: "mapstructure"}))
	require.NoError(t, cfg.Validate())
	require.NoError(t, cfg.SetGoPath())
	require.NoError(t, cfg.ParseModules())

	// Unlike the config initialized in NewDefaultConfig(), we expect
	// the builtin default to be practically useful, so there must be
	// a set of modules present.
	assert.NotEmpty(t, cfg.Receivers)
	assert.NotEmpty(t, cfg.Exporters)
	assert.NotEmpty(t, cfg.Extensions)
	assert.NotEmpty(t, cfg.Processors)
}

func TestDefaultComponentVersions(t *testing.T) {
	k := koanf.New(".")
	require.NoError(t, k.Load(config.DefaultProvider(), yaml.Parser()))

	var cfg Config
	unmarshalConf := koanf.UnmarshalConf{Tag: "mapstructure"}
	require.NoError(t, k.UnmarshalWithConf("", &cfg, unmarshalConf))

	versions := koanf.New(".")
	require.NoError(t, versions.Load(file.Provider("../../../../versions.yaml"), yaml.Parser()))

	var moduleSets map[string]struct {
		Version string   `mapstructure:"version"`
		Modules []string `mapstructure:"modules"`
	}
	require.NoError(t, versions.UnmarshalWithConf("module-sets", &moduleSets, unmarshalConf))

	expectedVersions := make(map[string]string)
	for _, set := range moduleSets {
		for _, path := range set.Modules {
			expectedVersions[path] = set.Version
		}
	}

	for _, component := range cfg.allComponents() {
		fields := strings.Fields(component.GoMod)
		require.Lenf(t, fields, 2, "expected module path and version in default.yaml gomod %q", component.GoMod)
		path, version := fields[0], fields[1]
		expected, ok := expectedVersions[path]
		require.Truef(t, ok, "module %s from default.yaml is missing from versions.yaml", path)
		assert.Equalf(t, expected, version, "default.yaml version for %s", path)
	}
}

func TestSkipGoValidation(t *testing.T) {
	cfg := Config{
		Distribution: Distribution{
			Go: "invalid/go/binary/path",
		},
		SkipCompilation: true,
		SkipGetModules:  true,
	}
	assert.NoError(t, cfg.Validate())
	assert.NoError(t, cfg.SetGoPath())
}

func TestSkipGoInitialization(t *testing.T) {
	cfg := Config{
		SkipCompilation: true,
		SkipGetModules:  true,
	}
	assert.NoError(t, cfg.Validate())
	assert.NoError(t, cfg.SetGoPath())
	assert.Empty(t, cfg.Distribution.Go)
}

func TestBuildTagConfig(t *testing.T) {
	cfg := Config{
		Distribution: Distribution{
			BuildTags: "customTag",
		},
		SkipCompilation: true,
		SkipGetModules:  true,
	}
	require.NoError(t, cfg.Validate())
	assert.Equal(t, "customTag", cfg.Distribution.BuildTags)
}

// wantOmitTags returns the expected comma-joined omit_detector_<name> tags for every
// knownResourceDetectors entry not present in keep, preserving knownResourceDetectors order.
func wantOmitTags(keep ...string) string {
	keepSet := make(map[string]struct{}, len(keep))
	for _, k := range keep {
		keepSet[k] = struct{}{}
	}
	var tags []string
	for _, name := range knownResourceDetectors {
		if _, ok := keepSet[name]; !ok {
			tags = append(tags, omitDetectorBuildTag+name)
		}
	}
	return strings.Join(tags, ",")
}

func TestDistributionBuildTags(t *testing.T) {
	tests := []struct {
		name string
		dist Distribution
		want string
	}{
		{
			name: "no build tags or detectors",
			dist: Distribution{},
			want: "",
		},
		{
			name: "build tags only, no detectors configured leaves all detectors in",
			dist: Distribution{BuildTags: "customTag"},
			want: "customTag",
		},
		{
			name: "detectors configured omits every other known detector",
			dist: Distribution{
				Resource: Resource{
					Detection: ResourceDetection{
						Detectors: []ResourceDetector{
							{"system": nil},
							{"env": nil},
						},
					},
				},
			},
			want: wantOmitTags("system", "env"),
		},
		{
			name: "build tags and detectors combined",
			dist: Distribution{
				BuildTags: "customTag",
				Resource: Resource{
					Detection: ResourceDetection{
						Detectors: []ResourceDetector{
							{"gcp": nil},
						},
					},
				},
			},
			want: "customTag," + wantOmitTags("gcp"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.dist.buildTags())
		})
	}
}

func TestValidateResourceDetectors(t *testing.T) {
	tests := []struct {
		name      string
		detectors []ResourceDetector
		wantErr   error
	}{
		{
			name:      "no detectors configured",
			detectors: nil,
			wantErr:   nil,
		},
		{
			name:      "known detectors",
			detectors: []ResourceDetector{{"env": nil}, {"gcp": nil}},
			wantErr:   nil,
		},
		{
			name:      "unknown detector",
			detectors: []ResourceDetector{{"not_a_real_detector": nil}},
			wantErr:   errUnknownResourceDetector,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{
				Logger: zap.NewNop(),
				Distribution: Distribution{
					Resource: Resource{Detection: ResourceDetection{Detectors: tt.detectors}},
				},
			}
			if tt.wantErr == nil {
				assert.NoError(t, cfg.Validate())
			} else {
				assert.ErrorIs(t, cfg.Validate(), tt.wantErr)
			}
		})
	}
}

func TestValidateDistName(t *testing.T) {
	for _, name := range []string{"otelcol-custom", "otelcol.exe", ""} {
		t.Run("valid "+name, func(t *testing.T) {
			cfg := Config{Logger: zap.NewNop(), Distribution: Distribution{Name: name}}
			assert.NoError(t, cfg.Validate())
		})
	}
	for _, name := range []string{".", "..", "../otelcol", "bin/otelcol", "/tmp/otelcol", `..\otelcol`, `C:\otelcol.exe`} {
		t.Run("invalid "+name, func(t *testing.T) {
			cfg := Config{Logger: zap.NewNop(), Distribution: Distribution{Name: name}}
			assert.ErrorIs(t, cfg.Validate(), errInvalidDistName)
		})
	}
}

func TestResourceDetectorsUnmarshal(t *testing.T) {
	cfgFile := filepath.Join(t.TempDir(), "builder-config.yaml")
	require.NoError(t, os.WriteFile(cfgFile, []byte(`
dist:
  name: test
  resource:
    detection:
      detectors:
        - env:
        - system:
`), 0o600))

	k := koanf.New(".")
	require.NoError(t, k.Load(file.Provider(cfgFile), yaml.Parser()))

	cfg := Config{Logger: zap.NewNop()}
	require.NoError(t, k.UnmarshalWithConf("", &cfg, koanf.UnmarshalConf{Tag: "mapstructure"}))

	require.Len(t, cfg.Distribution.Resource.Detection.Detectors, 2)
	require.NoError(t, cfg.Validate())
	assert.Equal(t, wantOmitTags("env", "system"), cfg.Distribution.buildTags())
}

func TestDebugOptionSetConfig(t *testing.T) {
	cfg := Config{
		Distribution: Distribution{
			DebugCompilation: true,
		},
		SkipCompilation: true,
		SkipGetModules:  true,
	}
	require.NoError(t, cfg.Validate())
	assert.True(t, cfg.Distribution.DebugCompilation)
}

func TestAddsDefaultProviders(t *testing.T) {
	cfg, err := NewDefaultConfig()
	require.NoError(t, err)
	require.NoError(t, cfg.ParseModules())
	assert.Len(t, cfg.ConfmapProviders, 5)
}

func TestSkipsNilFieldValidation(t *testing.T) {
	cfg, err := NewDefaultConfig()
	require.NoError(t, err)
	cfg.ConfmapProviders = nil
	cfg.ConfmapConverters = nil
	assert.NoError(t, cfg.Validate())
}

func TestParseModulesDefaultRelativePath(t *testing.T) {
	cfg := Config{
		Distribution: Distribution{
			OutputPath: "./output",
		},
		Extensions: []Module{{
			GoMod: "some-module",
			Path:  "./templates",
		}},
	}

	err := cfg.ParseModules()
	require.NoError(t, err)

	assert.Equal(t, "../templates", cfg.Extensions[0].Path)
}

func TestParseModulesRelativePathBelowOutputPath(t *testing.T) {
	cfg := Config{
		Distribution: Distribution{
			OutputPath: ".",
		},
		Extensions: []Module{{
			GoMod: "some-module",
			Path:  "templates",
		}},
		Receivers: []Module{{
			GoMod: "some-other-module",
			Path:  ".",
		}},
	}

	err := cfg.ParseModules()
	require.NoError(t, err)

	// A replacement that does not start with "./" or "../" is a module path in go.mod.
	assert.Equal(t, "./templates", cfg.Extensions[0].Path)
	assert.Equal(t, ".", cfg.Receivers[0].Path)
}

func TestParseModulesPathStatError(t *testing.T) {
	for _, tt := range []struct {
		name string
		path string
	}{
		{
			name: "below a file",
			path: "./config.go/module",
		},
		{
			name: "name too long",
			path: "./example.com v1.0.0" + strings.Repeat(" ", 8192),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{
				Extensions: []Module{{
					GoMod: "some-module",
					Path:  tt.path,
				}},
			}

			require.Error(t, cfg.ParseModules())
		})
	}
}

func TestParseModulesAbsoluteReplacePathsFlag(t *testing.T) {
	cfg := Config{
		Distribution: Distribution{
			OutputPath:              "./output",
			UseAbsoluteReplacePaths: true,
		},
		Extensions: []Module{{
			GoMod: "some-module",
			Path:  "./templates",
		}},
	}

	err := cfg.ParseModules()
	require.NoError(t, err)

	cwd, err := os.Getwd()
	require.NoError(t, err)
	expectedPath := filepath.ToSlash(filepath.Join(cwd, "templates"))
	assert.Equal(t, expectedPath, cfg.Extensions[0].Path)
}

func TestParseModulesRelativeReplacePath(t *testing.T) {
	parentDir := t.TempDir()
	outputDir := filepath.Join(parentDir, "out")
	subDir := filepath.Join(outputDir, "receiver", "telemetryapireceiver")
	hiddenSubDir := filepath.Join(outputDir, ".local", "myreceiver")
	siblingDir := filepath.Join(parentDir, "sibling")

	for _, dir := range []string{outputDir, subDir, hiddenSubDir, siblingDir} {
		require.NoError(t, os.MkdirAll(dir, 0o750))
	}

	tests := []struct {
		name        string
		useAbsolute bool
		modPath     string
		wantPath    string
	}{
		{
			name:     "subdirectory inside output_path",
			modPath:  subDir,
			wantPath: "./receiver/telemetryapireceiver",
		},
		{
			name:     "hidden subdirectory inside output_path",
			modPath:  hiddenSubDir,
			wantPath: "./.local/myreceiver",
		},
		{
			name:     "same directory as output_path",
			modPath:  outputDir,
			wantPath: ".",
		},
		{
			name:     "parent directory of output_path",
			modPath:  parentDir,
			wantPath: "..",
		},
		{
			name:     "sibling directory outside output_path",
			modPath:  siblingDir,
			wantPath: "../sibling",
		},
		{
			name:        "absolute replace path enabled",
			useAbsolute: true,
			modPath:     subDir,
			wantPath:    filepath.ToSlash(subDir),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{
				Distribution: Distribution{
					OutputPath:              outputDir,
					UseAbsoluteReplacePaths: tt.useAbsolute,
				},
				Receivers: []Module{{
					GoMod: "github.com/example/collector/receiver/test v0.98.0",
					Path:  tt.modPath,
				}},
			}

			require.NoError(t, cfg.ParseModules())
			assert.Equal(t, tt.wantPath, cfg.Receivers[0].Path)
		})
	}
}

func TestGenerateGoModLocalSubdirectoryReplace(t *testing.T) {
	cfg := newTestConfig(t)
	outputDir := t.TempDir()
	localModDir := filepath.Join(outputDir, "receiver", "telemetryapireceiver")
	require.NoError(t, os.MkdirAll(localModDir, 0o750))

	cfg.Distribution.OutputPath = outputDir
	cfg.Receivers = []Module{{
		GoMod: "github.com/example/collector/receiver/telemetryapireceiver v0.98.0",
		Path:  localModDir,
	}}

	require.NoError(t, cfg.Validate())
	require.NoError(t, cfg.ParseModules())
	require.NoError(t, Generate(cfg))

	goModPath := filepath.Join(outputDir, "go.mod")
	content, err := os.ReadFile(filepath.Clean(goModPath))
	require.NoError(t, err)

	mf, err := modfile.Parse(goModPath, content, nil)
	require.NoError(t, err)

	var found bool
	for _, r := range mf.Replace {
		if r.Old.Path == "github.com/example/collector/receiver/telemetryapireceiver" {
			found = true
			assert.Equal(t, "./receiver/telemetryapireceiver", r.New.Path)
			assert.True(t, modfile.IsDirectoryPath(r.New.Path))
		}
	}
	assert.True(t, found, "expected replace directive for local receiver module")
}

func TestIsEmpty(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value any
		want  bool
	}{
		{"nil", nil, true},
		{"empty map", map[string]any{}, true},
		{"non-empty map", map[string]any{"k": "v"}, false},
		{"nil slice", []string(nil), true},
		{"empty slice", []string{}, true},
		{"non-empty slice", []string{"a"}, false},
		{"empty string", "", true},
		{"non-empty string", "x", false},
		{"false", false, true},
		{"true", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isEmpty(tt.value))
		})
	}
}

func TestEncodeValue(t *testing.T) {
	type inner struct {
		Name string `mapstructure:"name"`
	}

	t.Run("struct", func(t *testing.T) {
		result := encodeValue(reflect.ValueOf(inner{Name: "foo"}))
		assert.Equal(t, map[string]any{"name": "foo"}, result)
	})

	t.Run("nil pointer", func(t *testing.T) {
		result := encodeValue(reflect.ValueOf((*inner)(nil)))
		assert.Nil(t, result)
	})

	t.Run("pointer to struct", func(t *testing.T) {
		result := encodeValue(reflect.ValueOf(&inner{Name: "foo"}))
		assert.Equal(t, map[string]any{"name": "foo"}, result)
	})

	t.Run("nil slice", func(t *testing.T) {
		result := encodeValue(reflect.ValueOf([]inner(nil)))
		assert.Nil(t, result)
	})

	t.Run("empty non-nil slice", func(t *testing.T) {
		result := encodeValue(reflect.ValueOf([]inner{}))
		assert.Equal(t, []any{}, result)
	})

	t.Run("slice of structs", func(t *testing.T) {
		result := encodeValue(reflect.ValueOf([]inner{{Name: "foo"}, {Name: "bar"}}))
		assert.Equal(t, []any{
			map[string]any{"name": "foo"},
			map[string]any{"name": "bar"},
		}, result)
	})

	t.Run("string", func(t *testing.T) {
		assert.Equal(t, "hello", encodeValue(reflect.ValueOf("hello")))
	})

	t.Run("bool", func(t *testing.T) {
		assert.Equal(t, true, encodeValue(reflect.ValueOf(true)))
	})
}

func TestStructToMap(t *testing.T) {
	type nested struct {
		Value string `mapstructure:"value,omitempty"`
	}
	type testStruct struct {
		NoTag   string
		Skip    string   `mapstructure:"-"`
		Present string   `mapstructure:"present"`
		Zero    string   `mapstructure:"zero"`
		Omit    string   `mapstructure:"omit,omitempty"`
		Nested  nested   `mapstructure:"nested,omitempty"`
		List    []string `mapstructure:"list,omitempty"`
	}

	t.Run("unexported fields are skipped", func(t *testing.T) {
		type withUnexported struct {
			exported   string `mapstructure:"exported"`
			unexported string `mapstructure:"unexported"`
		}
		m := structToMap(withUnexported{exported: "x", unexported: "y"})
		assert.NotContains(t, m, "exported")
		assert.NotContains(t, m, "unexported")
	})

	t.Run("field with no tag is skipped", func(t *testing.T) {
		m := structToMap(testStruct{NoTag: "x"})
		assert.NotContains(t, m, "NoTag")
	})

	t.Run("field with dash tag is skipped", func(t *testing.T) {
		m := structToMap(testStruct{Skip: "x"})
		assert.NotContains(t, m, "-")
		assert.NotContains(t, m, "Skip")
	})

	t.Run("regular field is included", func(t *testing.T) {
		m := structToMap(testStruct{Present: "hello"})
		assert.Equal(t, "hello", m["present"])
	})

	t.Run("field without omitempty is included when zero", func(t *testing.T) {
		m := structToMap(testStruct{})
		assert.Contains(t, m, "zero")
		assert.Empty(t, m["zero"])
	})

	t.Run("omitempty zero value is omitted", func(t *testing.T) {
		m := structToMap(testStruct{})
		assert.NotContains(t, m, "omit")
	})

	t.Run("omitempty non-zero value is included", func(t *testing.T) {
		m := structToMap(testStruct{Omit: "x"})
		assert.Equal(t, "x", m["omit"])
	})

	t.Run("omitempty empty nested struct is omitted", func(t *testing.T) {
		m := structToMap(testStruct{})
		assert.NotContains(t, m, "nested")
	})

	t.Run("omitempty non-empty nested struct is included", func(t *testing.T) {
		m := structToMap(testStruct{Nested: nested{Value: "x"}})
		require.Contains(t, m, "nested")
		assert.Equal(t, "x", m["nested"].(map[string]any)["value"])
	})

	t.Run("omitempty empty slice is omitted", func(t *testing.T) {
		m := structToMap(testStruct{})
		assert.NotContains(t, m, "list")
	})

	t.Run("omitempty non-empty slice is included", func(t *testing.T) {
		m := structToMap(testStruct{List: []string{"a", "b"}})
		assert.Equal(t, []any{"a", "b"}, m["list"])
	})
}

func TestMarshalYAML(t *testing.T) {
	cfg := Config{
		Distribution: Distribution{
			Name:        "myCollector",
			Description: "Custom OpenTelemetry Collector",
			OutputPath:  "./build/collector",
		},
		Exporters: []Module{
			{GoMod: "go.opentelemetry.io/collector/exporter/otlpexporter " + DefaultBetaOtelColVersion},
		},
		Receivers: []Module{
			{GoMod: "go.opentelemetry.io/collector/receiver/otlpreceiver " + DefaultBetaOtelColVersion},
		},
	}

	out, err := cfg.MarshalYAML()
	require.NoError(t, err)

	m, ok := out.(map[string]any)
	require.True(t, ok)

	dist, ok := m["dist"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "myCollector", dist["name"])
	assert.Equal(t, "Custom OpenTelemetry Collector", dist["description"])
	assert.Equal(t, "./build/collector", dist["output_path"])

	assert.Contains(t, m, "exporters")
	assert.Contains(t, m, "receivers")

	assert.NotContains(t, m, "Logger")
	assert.NotContains(t, m, "extensions")
	assert.NotContains(t, m, "processors")
	assert.NotContains(t, m, "connectors")
	assert.NotContains(t, m, "providers")
	assert.NotContains(t, m, "converters")
	assert.NotContains(t, m, "replaces")
	assert.NotContains(t, m, "excludes")
	assert.NotContains(t, m, "conf_resolver")
	assert.NotContains(t, m, "telemetry")
}

func TestValidateRejectsInjection(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(*Config)
		err    error
	}{
		{"module name", func(c *Config) {
			c.Receivers = []Module{{GoMod: "example.com/r v1.0.0", Name: "r\nfunc init() {}\nvar x"}}
		}, errInvalidName},
		{"module import", func(c *Config) { c.Receivers = []Module{{GoMod: "example.com/r v1.0.0", Import: `example.com/r"`}} }, errInvalidImport},
		{"gomod path", func(c *Config) { c.Exporters = []Module{{GoMod: `example.com/r" v1.0.0`}} }, errInvalidGoMod},
		{"gomod extra directive", func(c *Config) { c.Exporters = []Module{{GoMod: "example.com/r v1.0.0\ngodebug tlssha1=1"}} }, errInvalidGoMod},
		{"gomod version quote", func(c *Config) { c.Exporters = []Module{{GoMod: `example.com/r v1.0.0"`}} }, errInvalidGoMod},
		{"module path newline", func(c *Config) {
			c.Exporters = []Module{{GoMod: "example.com/r v1.0.0", Path: "/a\ngodebug tlssha1=1"}}
		}, errMultiLineValue},
		{"telemetry name", func(c *Config) { c.Telemetry = Module{GoMod: "example.com/t v1.0.0", Name: "t\nvar x"} }, errInvalidName},
		{"dist name newline", func(c *Config) { c.Distribution.Name = "otelcol\n//go:debug tlssha1=1" }, errInvalidDistName},
		{"dist module newline", func(c *Config) { c.Distribution.Module = "example.com/dist\ngodebug tlssha1=1" }, errInvalidDistModule},
		{"replaces newline", func(c *Config) { c.Replaces = []string{"a => b\ngodebug tlssha1=1"} }, errMultiLineValue},
		{"excludes newline", func(c *Config) { c.Excludes = []string{"a v1.0.0\ngodebug tlssha1=1"} }, errMultiLineValue},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newTestConfig(t)
			tt.mutate(cfg)
			require.ErrorIs(t, cfg.Validate(), tt.err)
		})
	}
}
