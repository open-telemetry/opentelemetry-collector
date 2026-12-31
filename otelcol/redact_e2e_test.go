// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensioncapabilities"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/receiver"
)

// The tests in this file run a Collector whose configuration holds secret
// handles, resolved by a converter that stands in for a distribution's secret
// backend, and check the configuration views reported to extensions for any
// resolved value.

var (
	leakType            = component.MustNewType("leak")
	snapshotCaptureType = component.MustNewType("snapshotcapture")
)

const (
	// leakPort is the value the ENC[port] handle resolves to.
	leakPort = 48213
	// leakEnvOpaqueValue is a sensitive value held in an environment variable.
	leakEnvOpaqueValue = "env-opaque-value"
)

// leakConfigTemplate places secret handles in every shape a component
// configuration offers. {g} is replaced by the configuration generation.
const leakConfigTemplate = `
receivers:
  leak:
    opaque_handle: ENC[opaque_handle_{g}]
    opaque_sec: SEC[opaque_sec_{g}]
    opaque_interp: Bearer ENC[opaque_interp_{g}]
    opaque_literal: opaque-literal-{g}
    opaque_env: ${env:OPAQUE_ENV}
    opaque_env_handle: ${env:OPAQUE_ENV_HANDLE}
    plain_handle: ENC[plain_handle_{g}]
    plain_interp: Bearer ENC[plain_interp_{g}]
    plain_literal: plain-literal
    plain_env_handle: ${env:PLAIN_ENV_HANDLE}
    plain_late: ${env:LATE_ENV}
    plain_vault: ${vault:db/password}
    endpoint: ${env:ENDPOINT}
    port: ENC[port]
    opaque_list:
      - ENC[opaque_list_{g}]
      - opaque-list-literal-{g}
    plain_list:
      - ENC[plain_list_{g}]
      - plain-list-literal
    headers:
      Authorization: ENC[header_{g}]
      X-Literal: header-literal-{g}
    header_pairs:
      - name: X-Pair
        value: SEC[pair_{g}]
    plain_map:
      handle: ENC[plain_map_{g}]
      region: us-east-1
    opaque_map:
      handle: ENC[opaque_map_{g}]
    nested:
      value: ENC[nested_{g}]
      name: nested-name
    optional: ENC[empty]
    disabled:
      enabled: false
      key: ENC[disabled_key_{g}]
      note: disabled-literal-{g}
    included: ${file:fragment}

exporters:
  nop:

extensions:
  snapshotcapture:

service:
  extensions: [snapshotcapture]
  pipelines:
    logs:
      receivers: [leak]
      exporters: [nop]
`

// leakFragmentTemplate is included by the configuration as ${file:fragment}.
const leakFragmentTemplate = `
value: ENC[fragment_{g}]
name: fragment-name
`

// leakEnv returns the environment the configuration of a generation expands.
// LATE_ENV only holds a handle after the first generation.
func leakEnv(generation string) map[string]string {
	late := "late-plain"
	if generation != "g1" {
		late = "ENC[late_env_" + generation + "]"
	}
	return map[string]string{
		"ENDPOINT":          "localhost:4317",
		"OPAQUE_ENV":        leakEnvOpaqueValue,
		"OPAQUE_ENV_HANDLE": "ENC[opaque_env_handle]",
		"PLAIN_ENV_HANDLE":  "ENC[plain_env_handle]",
		"LATE_ENV":          late,
	}
}

// leakPatterns declares the ENC[...] and SEC[...] handles, and the references of
// the vault provider.
func leakPatterns() []string {
	return append(testReferencePatterns(), `\$\{vault:[^}]*\}`)
}

// leakConfig is the configuration of the leak receiver.
type leakConfig struct {
	OpaqueHandle    configopaque.String            `mapstructure:"opaque_handle"`
	OpaqueSec       configopaque.String            `mapstructure:"opaque_sec"`
	OpaqueInterp    configopaque.String            `mapstructure:"opaque_interp"`
	OpaqueLiteral   configopaque.String            `mapstructure:"opaque_literal"`
	OpaqueEnv       configopaque.String            `mapstructure:"opaque_env"`
	OpaqueEnvHandle configopaque.String            `mapstructure:"opaque_env_handle"`
	PlainHandle     string                         `mapstructure:"plain_handle"`
	PlainInterp     string                         `mapstructure:"plain_interp"`
	PlainLiteral    string                         `mapstructure:"plain_literal"`
	PlainEnvHandle  string                         `mapstructure:"plain_env_handle"`
	PlainLate       string                         `mapstructure:"plain_late"`
	PlainVault      string                         `mapstructure:"plain_vault"`
	Endpoint        string                         `mapstructure:"endpoint"`
	Port            int                            `mapstructure:"port"`
	OpaqueList      []configopaque.String          `mapstructure:"opaque_list"`
	PlainList       []string                       `mapstructure:"plain_list"`
	Headers         configopaque.MapList           `mapstructure:"headers"`
	HeaderPairs     configopaque.MapList           `mapstructure:"header_pairs"`
	PlainMap        map[string]string              `mapstructure:"plain_map"`
	OpaqueMap       map[string]configopaque.String `mapstructure:"opaque_map"`
	Nested          leakNested                     `mapstructure:"nested"`
	Optional        string                         `mapstructure:"optional,omitempty"`
	Disabled        leakSection                    `mapstructure:"disabled"`
	Included        leakNested                     `mapstructure:"included"`
}

type leakNested struct {
	Value string `mapstructure:"value"`
	Name  string `mapstructure:"name"`
}

// leakSection marshals as null while disabled, as a configoptional section
// disabled with `enabled: false` does.
type leakSection struct {
	Enabled bool                `mapstructure:"enabled"`
	Key     configopaque.String `mapstructure:"key"`
	Note    string              `mapstructure:"note"`
}

func (s leakSection) Marshal(conf *confmap.Conf) error {
	if !s.Enabled {
		return nil
	}
	type fields leakSection
	return conf.Marshal(fields(s))
}

// handleRegexp finds the secret handles that canaryConverter resolves.
var handleRegexp = regexp.MustCompile(`(?:ENC|SEC)\[[^\]]*\]`)

// canaryConverter stands in for a distribution's secret backend. It resolves
// every handle, whole or embedded, to a canary unique to the handle and the
// configuration generation, and records each canary it hands out. A handle in
// overrides is resolved to the given value instead, when it is a whole value.
type canaryConverter struct {
	mu         sync.Mutex
	generation string
	overrides  map[string]any
	canaries   map[string]struct{}
}

func (c *canaryConverter) Convert(_ context.Context, conf *confmap.Conf) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	resolved, changed := c.resolve(conf.ToStringMap())
	if !changed {
		return nil
	}
	// Merge the whole configuration back: a map expanded from a ${...}
	// reference, such as an included file, is a single value to Merge, so
	// patching one of its entries alone would drop the others.
	return conf.Merge(confmap.NewFromStringMap(resolved.(map[string]any)))
}

// resolve returns v with every handle resolved.
func (c *canaryConverter) resolve(v any) (any, bool) {
	switch val := v.(type) {
	case string:
		if override, ok := c.overrides[val]; ok {
			return override, true
		}
		out := handleRegexp.ReplaceAllStringFunc(val, c.canary)
		return out, out != val
	case map[string]any:
		out := make(map[string]any, len(val))
		changed := false
		for k, item := range val {
			var itemChanged bool
			out[k], itemChanged = c.resolve(item)
			changed = changed || itemChanged
		}
		return out, changed
	case []any:
		out := make([]any, len(val))
		changed := false
		for i, item := range val {
			var itemChanged bool
			out[i], itemChanged = c.resolve(item)
			changed = changed || itemChanged
		}
		return out, changed
	}
	return v, false
}

// canary returns the canary for a handle. c.mu must be held.
func (c *canaryConverter) canary(handle string) string {
	sum := sha256.Sum256([]byte(c.generation + "/" + handle))
	canary := "canary-" + hex.EncodeToString(sum[:8])
	c.canaries[canary] = struct{}{}
	return canary
}

// canaryFor returns the canary a handle resolves to in the current generation.
func (c *canaryConverter) canaryFor(handle string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.canary(handle)
}

func (c *canaryConverter) setGeneration(generation string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation = generation
}

// handedOut returns every canary handed out so far.
func (c *canaryConverter) handedOut() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.canaries))
	for canary := range c.canaries {
		out = append(out, canary)
	}
	return out
}

// snapshotCaptureExtension reports every configuration snapshot it is notified of.
type snapshotCaptureExtension struct {
	component.StartFunc
	component.ShutdownFunc
	snapshots chan<- extensioncapabilities.ConfigSnapshot
}

func (e *snapshotCaptureExtension) NotifyConfigSnapshot(_ context.Context, snapshot extensioncapabilities.ConfigSnapshot) error {
	select {
	case e.snapshots <- snapshot:
	default:
	}
	return nil
}

// leakHarness runs a Collector on the leak configuration.
type leakHarness struct {
	t         *testing.T
	converter *canaryConverter
	received  chan *leakConfig
	snapshots chan extensioncapabilities.ConfigSnapshot
	settings  CollectorSettings

	mu          sync.Mutex
	files       map[string]string
	env         map[string]string
	watcher     confmap.WatcherFunc
	generations []string
}

func newLeakHarness(t *testing.T, patterns []string) *leakHarness {
	h := &leakHarness{
		t: t,
		converter: &canaryConverter{
			overrides: map[string]any{"ENC[port]": leakPort, "ENC[empty]": ""},
			canaries:  map[string]struct{}{},
		},
		received:  make(chan *leakConfig, 8),
		snapshots: make(chan extensioncapabilities.ConfigSnapshot, 8),
	}
	h.setGeneration("g1")
	h.settings = CollectorSettings{
		BuildInfo: component.NewDefaultBuildInfo(),
		Factories: h.factories,
		ConfigProviderSettings: ConfigProviderSettings{ResolverSettings: confmap.ResolverSettings{
			URIs: []string{"file:config"},
			ProviderFactories: []confmap.ProviderFactory{
				newFakeProvider("file", h.retrieveFile),
				newFakeProvider("env", h.retrieveEnv),
				newFakeProvider("vault", h.retrieveVault),
			},
			ConverterFactories: []confmap.ConverterFactory{
				confmap.NewConverterFactory(func(confmap.ConverterSettings) confmap.Converter { return h.converter }),
			},
		}},
		SecretReferencePatterns: patterns,
	}
	return h
}

func (h *leakHarness) factories() (Factories, error) {
	factories, err := nopFactories()
	if err != nil {
		return Factories{}, err
	}
	factories.Receivers[leakType] = receiver.NewFactory(leakType,
		func() component.Config { return &leakConfig{} },
		receiver.WithLogs(func(_ context.Context, _ receiver.Settings, cfg component.Config, _ consumer.Logs) (receiver.Logs, error) {
			select {
			case h.received <- cfg.(*leakConfig):
			default:
			}
			return &nopComponent{}, nil
		}, component.StabilityLevelDevelopment))
	factories.Extensions[snapshotCaptureType] = extension.NewFactory(snapshotCaptureType,
		func() component.Config { return &struct{}{} },
		func(context.Context, extension.Settings, component.Config) (extension.Extension, error) {
			return &snapshotCaptureExtension{snapshots: h.snapshots}, nil
		}, component.StabilityLevelDevelopment)
	return factories, nil
}

// setGeneration rewrites the configuration and the environment with the handles
// of a new generation, which the converter resolves to new canaries.
func (h *leakHarness) setGeneration(generation string) {
	replacer := strings.NewReplacer("{g}", generation)
	h.mu.Lock()
	h.files = map[string]string{
		"config":   replacer.Replace(leakConfigTemplate),
		"fragment": replacer.Replace(leakFragmentTemplate),
	}
	h.env = leakEnv(generation)
	h.generations = append(h.generations, generation)
	h.mu.Unlock()
	h.converter.setGeneration(generation)
}

func (h *leakHarness) retrieveFile(_ context.Context, uri string, watcher confmap.WatcherFunc) (*confmap.Retrieved, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	name := strings.TrimPrefix(uri, "file:")
	if name == "config" {
		h.watcher = watcher
	}
	content, ok := h.files[name]
	if !ok {
		return nil, fmt.Errorf("unknown file %q", name)
	}
	return confmap.NewRetrievedFromYAML([]byte(content))
}

func (h *leakHarness) retrieveEnv(_ context.Context, uri string, _ confmap.WatcherFunc) (*confmap.Retrieved, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	value, ok := h.env[strings.TrimPrefix(uri, "env:")]
	if !ok {
		return nil, fmt.Errorf("unknown environment variable in %q", uri)
	}
	return confmap.NewRetrieved(value)
}

// retrieveVault stands in for a provider that resolves secrets itself: every
// ${vault:...} reference resolves to the generation's vault value.
func (h *leakHarness) retrieveVault(context.Context, string, confmap.WatcherFunc) (*confmap.Retrieved, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return confmap.NewRetrieved(leakVaultValue(h.generations[len(h.generations)-1]))
}

func leakVaultValue(generation string) string {
	return "vault-value-" + generation
}

// start runs the Collector until the test ends.
func (h *leakHarness) start() {
	h.t.Helper()
	col, err := NewCollector(h.settings)
	require.NoError(h.t, err)
	wg := startCollector(context.Background(), h.t, col)
	h.t.Cleanup(func() {
		col.Shutdown()
		wg.Wait()
	})
}

// reload notifies the Collector that its configuration changed.
func (h *leakHarness) reload() {
	h.t.Helper()
	h.mu.Lock()
	watcher := h.watcher
	h.mu.Unlock()
	require.NotNil(h.t, watcher)
	watcher(&confmap.ChangeEvent{})
}

func (h *leakHarness) nextSnapshot() extensioncapabilities.ConfigSnapshot {
	h.t.Helper()
	select {
	case snapshot := <-h.snapshots:
		return snapshot
	case <-time.After(10 * time.Second):
		require.FailNow(h.t, "no configuration snapshot was reported")
		return nil
	}
}

func (h *leakHarness) nextReceived() *leakConfig {
	h.t.Helper()
	select {
	case cfg := <-h.received:
		return cfg
	case <-time.After(10 * time.Second):
		require.FailNow(h.t, "the leak receiver was not created")
		return nil
	}
}

// sensitive returns every value that no reported view may disclose: each canary
// handed out so far, what the ENC[port] handle resolves to, the sensitive value
// held in the environment, what the vault provider resolves, and the literals
// authored in opaque fields or in a disabled section.
func (h *leakHarness) sensitive() []string {
	values := append(h.converter.handedOut(), strconv.Itoa(leakPort), leakEnvOpaqueValue)
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, g := range h.generations {
		values = append(values, leakVaultValue(g),
			"opaque-literal-"+g, "opaque-list-literal-"+g, "header-literal-"+g, "disabled-literal-"+g)
	}
	return values
}

// disclosed returns the values that appear anywhere in conf: in a key, in a
// value, or in its YAML or JSON serialization.
func disclosed(t *testing.T, conf *confmap.Conf, values []string) []string {
	t.Helper()
	m := conf.ToStringMap()
	texts := collectTexts(m, nil)
	yamlOut, err := yaml.Marshal(m)
	require.NoError(t, err)
	jsonOut, err := json.Marshal(m)
	require.NoError(t, err)
	texts = append(texts, string(yamlOut), string(jsonOut))

	var found []string
	for _, value := range values {
		if slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(text, value) }) {
			found = append(found, value)
		}
	}
	return found
}

// collectTexts appends every key and every non-null value in v, as text.
func collectTexts(v any, texts []string) []string {
	switch val := v.(type) {
	case map[string]any:
		for k, item := range val {
			texts = collectTexts(item, append(texts, k))
		}
	case []any:
		for _, item := range val {
			texts = collectTexts(item, texts)
		}
	case nil:
	default:
		texts = append(texts, fmt.Sprint(val))
	}
	return texts
}

func assertNothingDisclosed(t *testing.T, snapshot extensioncapabilities.ConfigSnapshot, values []string) {
	t.Helper()
	assert.Empty(t, disclosed(t, snapshot.Unexpanded(), values), "the pre-expansion view discloses sensitive values")
	assert.Empty(t, disclosed(t, snapshot.Effective(), values), "the effective view discloses sensitive values")
}

// wantLeakUnexpanded is the pre-expansion view of the leak receiver for a
// configuration generation.
func wantLeakUnexpanded(g string) map[string]any {
	m := redactedMask
	handle := func(syntax, name string) string { return syntax + "[" + name + "_" + g + "]" }
	return map[string]any{
		"opaque_handle":     handle("ENC", "opaque_handle"),
		"opaque_sec":        handle("SEC", "opaque_sec"),
		"opaque_interp":     m,
		"opaque_literal":    m,
		"opaque_env":        "${env:OPAQUE_ENV}",
		"opaque_env_handle": "${env:OPAQUE_ENV_HANDLE}",
		"plain_handle":      handle("ENC", "plain_handle"),
		"plain_interp":      "Bearer " + handle("ENC", "plain_interp"),
		"plain_literal":     "plain-literal",
		"plain_env_handle":  "${env:PLAIN_ENV_HANDLE}",
		"plain_late":        "${env:LATE_ENV}",
		"plain_vault":       "${vault:db/password}",
		"endpoint":          "${env:ENDPOINT}",
		"port":              "ENC[port]",
		"opaque_list":       []any{handle("ENC", "opaque_list"), m},
		"plain_list":        []any{handle("ENC", "plain_list"), "plain-list-literal"},
		"headers":           map[string]any{"Authorization": handle("ENC", "header"), "X-Literal": m},
		"header_pairs":      []any{map[string]any{"name": "X-Pair", "value": handle("SEC", "pair")}},
		"plain_map":         map[string]any{"handle": handle("ENC", "plain_map"), "region": "us-east-1"},
		"opaque_map":        map[string]any{"handle": handle("ENC", "opaque_map")},
		"nested":            map[string]any{"value": handle("ENC", "nested"), "name": "nested-name"},
		"optional":          "ENC[empty]",
		"disabled":          map[string]any{"enabled": false, "key": handle("ENC", "disabled_key"), "note": m},
		"included":          "${file:fragment}",
	}
}

// wantLeakEffective is the effective view of the leak receiver for a
// configuration generation, when the patterns are leakPatterns.
func wantLeakEffective(g string) map[string]any {
	m := redactedMask
	late := any("late-plain")
	if g != "g1" {
		late = m
	}
	return map[string]any{
		"opaque_handle":     m,
		"opaque_sec":        m,
		"opaque_interp":     m,
		"opaque_literal":    m,
		"opaque_env":        m,
		"opaque_env_handle": m,
		"plain_handle":      m,
		"plain_interp":      m,
		"plain_literal":     "plain-literal",
		"plain_env_handle":  m,
		"plain_late":        late,
		"plain_vault":       m,
		"endpoint":          "localhost:4317",
		"port":              m,
		"opaque_list":       []any{m, m},
		"plain_list":        []any{m, "plain-list-literal"},
		"headers": []any{
			map[string]any{"name": "Authorization", "value": m},
			map[string]any{"name": "X-Literal", "value": m},
		},
		"header_pairs": []any{map[string]any{"name": "X-Pair", "value": m}},
		"plain_map":    map[string]any{"handle": m, "region": "us-east-1"},
		"opaque_map":   map[string]any{"handle": m},
		"nested":       map[string]any{"value": m, "name": "nested-name"},
		"disabled":     nil,
		"included":     map[string]any{"value": m, "name": "fragment-name"},
	}
}

// setPartialReload sets the service.partialReload feature gate until the test ends.
func setPartialReload(t *testing.T, enabled bool) {
	t.Helper()
	const id = "service.partialReload"
	var previous bool
	featuregate.GlobalRegistry().VisitAll(func(g *featuregate.Gate) {
		if g.ID() == id {
			previous = g.IsEnabled()
		}
	})
	require.NoError(t, featuregate.GlobalRegistry().Set(id, enabled))
	t.Cleanup(func() { require.NoError(t, featuregate.GlobalRegistry().Set(id, previous)) })
}

func TestConfigSnapshotKeepsReferencesAndMasksResolvedValues(t *testing.T) {
	h := newLeakHarness(t, leakPatterns())
	h.start()

	snapshot := h.nextSnapshot()
	assert.Equal(t, wantLeakUnexpanded("g1"), snapshot.Unexpanded().Get("receivers::leak"))
	assert.Equal(t, wantLeakEffective("g1"), snapshot.Effective().Get("receivers::leak"))
	assertNothingDisclosed(t, snapshot, h.sensitive())

	// The receiver itself is given every resolved value. That includes the values
	// of handles that only appear once ${...} references are expanded, held in an
	// environment variable or an included file, which the effective view masks
	// through the configuration captured ahead of the distribution's converters,
	// and the vault value, which it masks through the authored ${vault:...}.
	cfg := h.nextReceived()
	canary := h.converter.canaryFor
	assert.Equal(t, configopaque.String(canary("ENC[opaque_handle_g1]")), cfg.OpaqueHandle)
	assert.Equal(t, configopaque.String("Bearer "+canary("ENC[opaque_interp_g1]")), cfg.OpaqueInterp)
	assert.Equal(t, configopaque.String(leakEnvOpaqueValue), cfg.OpaqueEnv)
	assert.Equal(t, configopaque.String(canary("ENC[opaque_env_handle]")), cfg.OpaqueEnvHandle)
	assert.Equal(t, canary("ENC[plain_handle_g1]"), cfg.PlainHandle)
	assert.Equal(t, "Bearer "+canary("ENC[plain_interp_g1]"), cfg.PlainInterp)
	assert.Equal(t, canary("ENC[plain_env_handle]"), cfg.PlainEnvHandle)
	assert.Equal(t, "late-plain", cfg.PlainLate)
	assert.Equal(t, leakVaultValue("g1"), cfg.PlainVault)
	assert.Equal(t, leakPort, cfg.Port)
	assert.Equal(t, []string{canary("ENC[plain_list_g1]"), "plain-list-literal"}, cfg.PlainList)
	assert.Equal(t, canary("ENC[nested_g1]"), cfg.Nested.Value)
	assert.Equal(t, canary("ENC[fragment_g1]"), cfg.Included.Value)
	assert.Empty(t, cfg.Optional)
	assert.Equal(t, configopaque.String(canary("ENC[disabled_key_g1]")), cfg.Disabled.Key)
}

func TestConfigSnapshotStaysMaskedAcrossReloads(t *testing.T) {
	// A partial reload would keep the snapshot of the previous configuration.
	setPartialReload(t, false)
	h := newLeakHarness(t, leakPatterns())
	h.start()
	first := h.nextSnapshot()
	h.nextReceived()

	// Rotate every handle, have an environment variable that held a plain value
	// hold a handle instead, and reload.
	h.setGeneration("g2")
	h.reload()
	second := h.nextSnapshot()
	cfg := h.nextReceived()
	require.Equal(t, configopaque.String(h.converter.canaryFor("ENC[opaque_handle_g2]")), cfg.OpaqueHandle)
	require.Equal(t, h.converter.canaryFor("ENC[late_env_g2]"), cfg.PlainLate)

	assert.Equal(t, wantLeakUnexpanded("g2"), second.Unexpanded().Get("receivers::leak"))
	assert.Equal(t, wantLeakEffective("g2"), second.Effective().Get("receivers::leak"))
	sensitive := h.sensitive()
	assertNothingDisclosed(t, first, sensitive)
	assertNothingDisclosed(t, second, sensitive)
}

func TestConfigSnapshotWithoutReferencePatterns(t *testing.T) {
	h := newLeakHarness(t, nil)
	h.start()
	snapshot := h.nextSnapshot()

	// The effective view is the configuration as marshaled, as before
	// SecretReferencePatterns existed.
	provider, err := NewConfigProvider(h.settings.ConfigProviderSettings)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	factories, err := h.factories()
	require.NoError(t, err)
	cfg, err := provider.Get(t.Context(), factories)
	require.NoError(t, err)
	marshaled := confmap.New()
	require.NoError(t, marshaled.Marshal(cfg))
	assert.Equal(t, marshaled.ToStringMap(), snapshot.Effective().ToStringMap())

	// The pre-expansion view never holds a resolved value, but without patterns
	// a handle in an opaque field is masked like any literal.
	assert.Empty(t, disclosed(t, snapshot.Unexpanded(), h.sensitive()))
	assert.Equal(t, redactedMask, snapshot.Unexpanded().Get("receivers::leak::opaque_handle"))
	assert.Equal(t, "ENC[plain_handle_g1]", snapshot.Unexpanded().Get("receivers::leak::plain_handle"))

	// Values resolved into fields that are not configopaque stay visible in the
	// effective view. This also shows that the check above can find them.
	canary := h.converter.canaryFor
	assert.Subset(t, disclosed(t, snapshot.Effective(), h.sensitive()), []string{
		canary("ENC[plain_handle_g1]"),
		canary("ENC[plain_interp_g1]"),
		canary("ENC[plain_env_handle]"),
		canary("ENC[plain_list_g1]"),
		canary("ENC[plain_map_g1]"),
		canary("ENC[nested_g1]"),
		canary("ENC[fragment_g1]"),
		leakVaultValue("g1"),
		strconv.Itoa(leakPort),
	})
}
