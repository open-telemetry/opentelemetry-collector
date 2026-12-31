// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/confmap"
)

func TestMapListPairKeys(t *testing.T) {
	conf := confmap.New()
	require.NoError(t, conf.Marshal(configopaque.Pair{
		Name:  "header",
		Value: "secret",
	}))

	assert.Equal(t, map[string]any{
		nameKey:  "header",
		valueKey: redactedMask,
	}, conf.ToStringMap())
}

func TestRedactWithPreExpansion(t *testing.T) {
	tests := []struct {
		name     string
		pre      map[string]any
		redacted map[string]any
		want     map[string]any
	}{
		{
			name: "redact hardcoded opaque value",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": "secret",
						"other": "hello",
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
						"other": "hello",
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
						"other": "hello",
					},
				},
			},
		},
		{
			name: "redact provider reference that embeds a literal default",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "${env:NAME:-literal}",
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
		},
		{
			name: "preserve provider reference with an empty default",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "${env:NAME:-}",
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "${env:NAME:-}",
					},
				},
			},
		},
		{
			name: "preserve non-env provider reference that contains the default marker",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "${file:c:/dir/name:-backup}",
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "${file:c:/dir/name:-backup}",
					},
				},
			},
		},
		{
			name: "redact and preserve values in a map-style list",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"headers": []any{
							map[string]any{"name": "Authorization", "value": "${env:TOKEN:-literal}"},
							map[string]any{"name": "X-Other", "value": "${env:OTHER}"},
						},
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"headers": []any{
							map[string]any{"name": "Authorization", "value": redactedMask},
							map[string]any{"name": "X-Other", "value": redactedMask},
						},
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"headers": []any{
							map[string]any{"name": "Authorization", "value": redactedMask},
							map[string]any{"name": "X-Other", "value": "${env:OTHER}"},
						},
					},
				},
			},
		},
		{
			name: "preserve provider reference at opaque leaf",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "${env:TOKEN}",
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "${env:TOKEN}",
					},
				},
			},
		},
		{
			name: "redact embedded provider reference at opaque leaf",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "Bearer ${env:TOKEN}",
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
		},
		{
			name: "redact provider reference with hardcoded suffix at opaque leaf",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "${env:TOKEN} hardcoded-secret",
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
		},
		{
			name: "redact nested map and slice",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"nested": map[string]any{
							"secret": "abc",
							"list":   []any{"a", "${env:B}", "c"},
						},
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"nested": map[string]any{
							"secret": redactedMask,
							"list":   []any{redactedMask, redactedMask, redactedMask},
						},
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"nested": map[string]any{
							"secret": redactedMask,
							"list":   []any{redactedMask, "${env:B}", redactedMask},
						},
					},
				},
			},
		},
		{
			name: "redact map transformed to name value list",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"headers": map[string]any{
							"token": "abc",
							"other": "${env:HEADER}",
						},
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"headers": []any{
							map[string]any{nameKey: "token", valueKey: redactedMask},
							map[string]any{nameKey: "other", valueKey: redactedMask},
						},
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"headers": map[string]any{
							"token": redactedMask,
							"other": "${env:HEADER}",
						},
					},
				},
			},
		},
		{
			name: "ignore malformed transformed map list entries",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"headers": map[string]any{
							"non-map":         "unchanged",
							"123":             "unchanged",
							"missing-value":   "unchanged",
							"extra-field":     "unchanged",
							"wrong-value-key": "unchanged",
							"valid":           "secret",
						},
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"headers": []any{
							"non-map",
							map[string]any{nameKey: 123, valueKey: redactedMask},
							map[string]any{nameKey: "missing-value"},
							map[string]any{nameKey: "extra-field", valueKey: redactedMask, "extra": true},
							map[string]any{nameKey: "wrong-value-key", "value-name": redactedMask},
							map[string]any{nameKey: "valid", valueKey: redactedMask},
						},
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"headers": map[string]any{
							"non-map":         "unchanged",
							"123":             "unchanged",
							"missing-value":   "unchanged",
							"extra-field":     "unchanged",
							"wrong-value-key": "unchanged",
							"valid":           redactedMask,
						},
					},
				},
			},
		},
		{
			name: "mask subtree missing from redacted view",
			pre: map[string]any{
				"receivers": map[string]any{
					"foo": map[string]any{
						"endpoint": "localhost:4318",
						"tls": map[string]any{
							"enabled":   false,
							"key_pem":   "secret",
							"ca_file":   "${env:CA_FILE}",
							"max_ver":   nil,
							"ciphers":   []any{"a", 1},
							"reload_in": 10,
						},
					},
				},
			},
			redacted: map[string]any{
				"receivers": map[string]any{
					"foo": map[string]any{
						"endpoint": "localhost:4318",
					},
				},
			},
			want: map[string]any{
				"receivers": map[string]any{
					"foo": map[string]any{
						"endpoint": "localhost:4318",
						"tls": map[string]any{
							"enabled":   false,
							"key_pem":   redactedMask,
							"ca_file":   "${env:CA_FILE}",
							"max_ver":   nil,
							"ciphers":   []any{redactedMask, redactedMask},
							"reload_in": redactedMask,
						},
					},
				},
			},
		},
		{
			name: "mask subtree marshaled as null",
			pre: map[string]any{
				"receivers": map[string]any{
					"foo": map[string]any{
						"grpc": map[string]any{
							"enabled": false,
							"tls": map[string]any{
								"key_pem": "secret",
							},
						},
					},
				},
			},
			redacted: map[string]any{
				"receivers": map[string]any{
					"foo": map[string]any{
						"grpc": nil,
					},
				},
			},
			want: map[string]any{
				"receivers": map[string]any{
					"foo": map[string]any{
						"grpc": map[string]any{
							"enabled": false,
							"tls": map[string]any{
								"key_pem": redactedMask,
							},
						},
					},
				},
			},
		},
		{
			name: "mask omitted leaf with literal env default",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{ // #nosec G101
						"token": "${env:NAME:-literal}",
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"token": redactedMask,
					},
				},
			},
		},
		{
			name: "mask list items missing from redacted view",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"items": []any{"first", "second"},
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"items": []any{"first"},
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"items": []any{"first", redactedMask},
					},
				},
			},
		},
		{
			name: "non-opaque strings untouched",
			pre: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						// Value happens to equal the masked string but is not an
						// opaque field — the redacted view confirms that by
						// carrying the same plain string back.
						"other": redactedMask,
					},
				},
			},
			redacted: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"other": redactedMask,
					},
				},
			},
			want: map[string]any{
				"exporters": map[string]any{
					"foo": map[string]any{
						"other": redactedMask,
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pre := confmap.NewFromStringMap(tt.pre)
			red := confmap.NewFromStringMap(tt.redacted)
			got := redactor{}.redactByMirroring(pre, red)
			require.NotNil(t, got)
			assert.Equal(t, tt.want, got.ToStringMap())
		})
	}
}

func TestRedactWithPreExpansion_NilPreExpansion(t *testing.T) {
	got := redactor{}.redactByMirroring(nil, confmap.New())
	assert.Nil(t, got)
}

func TestRedactWithPreExpansion_NilRedacted(t *testing.T) {
	pre := confmap.NewFromStringMap(map[string]any{"a": "b"})
	got := redactor{}.redactByMirroring(pre, nil)
	require.NotNil(t, got)
	assert.Equal(t, map[string]any{"a": "b"}, got.ToStringMap())
}

// testReferencePatterns returns the reference syntaxes of a distribution whose
// secret backend resolves ENC[...] and SEC[...] handles.
func testReferencePatterns() []string {
	return []string{`ENC\[[^\]]*\]`, `SEC\[[^\]]*\]`}
}

func mustNewRedactor(t *testing.T, patterns []string) redactor {
	t.Helper()
	r, err := newRedactor(patterns)
	require.NoError(t, err)
	return r
}

func TestRedactWithExtraReferencePatterns(t *testing.T) {
	tests := []struct {
		name     string
		patterns []string
		value    string
		want     string
	}{
		{
			name:  "handle is masked without patterns",
			value: "ENC[api_key]",
			want:  redactedMask,
		},
		{
			name:     "whole handle is preserved",
			patterns: testReferencePatterns(),
			value:    "ENC[api_key]",
			want:     "ENC[api_key]",
		},
		{
			name:     "second syntax is preserved",
			patterns: testReferencePatterns(),
			value:    "SEC[api_key]",
			want:     "SEC[api_key]",
		},
		{
			// The match is required to span the whole leaf.
			name:     "interpolated handle is masked",
			patterns: testReferencePatterns(),
			value:    "Bearer SEC[token]",
			want:     redactedMask,
		},
		{
			name:     "two handles in one leaf are masked",
			patterns: testReferencePatterns(),
			value:    "ENC[a]ENC[b]",
			want:     redactedMask,
		},
		{
			name:     "literal is masked",
			patterns: testReferencePatterns(),
			value:    "hunter2",
			want:     redactedMask,
		},
		{
			name:     "provider references are preserved alongside extra patterns",
			patterns: testReferencePatterns(),
			value:    "${env:API_KEY}",
			want:     "${env:API_KEY}",
		},
		{
			name:     "env default literal stays masked alongside extra patterns",
			patterns: testReferencePatterns(),
			value:    "${env:API_KEY:-hunter2}",
			want:     redactedMask,
		},
		{
			// Provider rules are checked before the extra patterns.
			name:     "env default holding a handle stays masked",
			patterns: testReferencePatterns(),
			value:    "${env:API_KEY:-ENC[api_key]}",
			want:     redactedMask,
		},
		{
			// Even a pattern that matches the reference cannot override them.
			name:     "env default stays masked under a matching pattern",
			patterns: []string{`\$\{env:[^}]*\}`},
			value:    "${env:API_KEY:-hunter2}",
			want:     redactedMask,
		},
		{
			// Patterns add to the ${...} rules: a reference those rules keep stays
			// visible, whether or not a pattern matches it.
			name:     "provider reference stays visible under a matching pattern",
			patterns: []string{`\$\{env:[^}]*\}`},
			value:    "${env:API_KEY}",
			want:     "${env:API_KEY}",
		},
		{
			name:     "non-env provider reference stays visible under a matching pattern",
			patterns: []string{`\$\{vault:[^}]*\}`},
			value:    "${vault:db/password}",
			want:     "${vault:db/password}",
		},
		{
			// Only the provider rules decide on ${...}, here even though trailing
			// text keeps the value from being a whole provider reference.
			name:     "provider syntax is never preserved by a pattern",
			patterns: []string{`\$\{env:[^}]*\}\s*`},
			value:    "${env:API_KEY:-hunter2} ",
			want:     redactedMask,
		},
		{
			name:     "nested provider references stay masked",
			patterns: []string{`\$\{.+\}`},
			value:    "${env:A:-hunter2${env:B}}",
			want:     redactedMask,
		},
		{
			name:     "a pattern spanning two handles cannot expose the text between them",
			patterns: []string{`ENC\[.*\]`},
			value:    "ENC[user]:hunter2@ENC[host]",
			want:     redactedMask,
		},
		{
			name:     "a pattern spanning any text cannot expose a literal",
			patterns: []string{`.+`},
			value:    "hunter2",
			want:     redactedMask,
		},
		{
			name:     "a single reference of a spanning pattern is preserved",
			patterns: []string{`ENC\[.*\]`},
			value:    "ENC[user]",
			want:     "ENC[user]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pre := confmap.NewFromStringMap(map[string]any{
				"exporters": map[string]any{"foo": map[string]any{"token": tt.value}},
			})
			red := confmap.NewFromStringMap(map[string]any{
				"exporters": map[string]any{"foo": map[string]any{"token": redactedMask}},
			})

			got := mustNewRedactor(t, tt.patterns).redactByMirroring(pre, red)
			require.NotNil(t, got)
			assert.Equal(t, map[string]any{
				"exporters": map[string]any{"foo": map[string]any{"token": tt.want}},
			}, got.ToStringMap())
		})
	}
}

// A non-opaque field is never masked, so an extra pattern changes nothing for it.
func TestExtraReferencePatternsDoNotAffectNonOpaqueFields(t *testing.T) {
	pre := confmap.NewFromStringMap(map[string]any{"endpoint": "Bearer ENC[token]"})
	red := confmap.NewFromStringMap(map[string]any{"endpoint": "Bearer ENC[token]"})

	got := mustNewRedactor(t, testReferencePatterns()).redactByMirroring(pre, red)

	require.NotNil(t, got)
	assert.Equal(t, map[string]any{"endpoint": "Bearer ENC[token]"}, got.ToStringMap())
}

// A section with no counterpart in the redacted view, such as one disabled with
// `enabled: false`, carries no type information, so every literal in it is masked.
// References stay visible, including whole-leaf matches of the extra patterns.
func TestRedactUnmirroredWithExtraReferencePatterns(t *testing.T) {
	section := func() map[string]any {
		return map[string]any{
			"enabled": false,
			"key":     "ENC[tls_key]",
			"cert":    "SEC[tls_cert]",
			"pem":     "-----BEGIN PRIVATE KEY-----",
			"ca":      "${env:CA_FILE}",
			"interp":  "Bearer ENC[tls_key]",
			"default": "${env:TLS_KEY:-ENC[tls_key]}",
			"max":     nil,
			"ciphers": []any{"ENC[cipher]", "TLS_AES_128_GCM_SHA256", 1},
			"reload":  10,
		}
	}
	maskedSection := func(handle func(string) string) map[string]any {
		return map[string]any{
			"enabled": false,
			"key":     handle("ENC[tls_key]"),
			"cert":    handle("SEC[tls_cert]"),
			"pem":     redactedMask,
			"ca":      "${env:CA_FILE}",
			"interp":  redactedMask,
			"default": redactedMask,
			"max":     nil,
			"ciphers": []any{handle("ENC[cipher]"), redactedMask, redactedMask},
			"reload":  redactedMask,
		}
	}
	kept := func(s string) string { return s }
	masked := func(string) string { return redactedMask }
	receiver := func(tls any) map[string]any {
		foo := map[string]any{"endpoint": "localhost:4317"}
		if tls != nil {
			foo["tls"] = tls
		}
		return map[string]any{"receivers": map[string]any{"foo": foo}}
	}

	tests := []struct {
		name     string
		patterns []string
		pre      map[string]any
		redacted map[string]any
		want     map[string]any
	}{
		{
			name:     "section missing from the redacted view",
			patterns: testReferencePatterns(),
			pre:      receiver(section()),
			redacted: receiver(nil),
			want:     receiver(maskedSection(kept)),
		},
		{
			name:     "section marshaled as null",
			patterns: testReferencePatterns(),
			pre:      receiver(section()),
			redacted: map[string]any{"receivers": map[string]any{"foo": map[string]any{"endpoint": "localhost:4317", "tls": nil}}},
			want:     receiver(maskedSection(kept)),
		},
		{
			name:     "section missing from the redacted view without patterns",
			pre:      receiver(section()),
			redacted: receiver(nil),
			want:     receiver(maskedSection(masked)),
		},
		{
			name:     "omitted leaves",
			patterns: testReferencePatterns(),
			pre: map[string]any{"exporters": map[string]any{"foo": map[string]any{ // #nosec G101
				"endpoint": "localhost:4317",
				"token":    "ENC[token]",
				"password": "hunter2",
			}}},
			redacted: map[string]any{"exporters": map[string]any{"foo": map[string]any{
				"endpoint": "localhost:4317",
			}}},
			want: map[string]any{"exporters": map[string]any{"foo": map[string]any{ // #nosec G101
				"endpoint": "localhost:4317",
				"token":    "ENC[token]",
				"password": redactedMask,
			}}},
		},
		{
			name:     "list items past the redacted list",
			patterns: testReferencePatterns(),
			pre: map[string]any{"exporters": map[string]any{"foo": map[string]any{
				"tokens": []any{"ENC[a]", "SEC[b]", "hunter2"},
			}}},
			redacted: map[string]any{"exporters": map[string]any{"foo": map[string]any{
				"tokens": []any{redactedMask},
			}}},
			want: map[string]any{"exporters": map[string]any{"foo": map[string]any{
				"tokens": []any{"ENC[a]", "SEC[b]", redactedMask},
			}}},
		},
		{
			// Keys are never masked or preserved, whatever they look like.
			name:     "handle used as a key",
			patterns: testReferencePatterns(),
			pre: map[string]any{"exporters": map[string]any{"foo": map[string]any{
				"endpoint": "localhost:4317",
				"headers":  map[string]any{"ENC[name]": "hunter2"},
			}}},
			redacted: map[string]any{"exporters": map[string]any{"foo": map[string]any{
				"endpoint": "localhost:4317",
			}}},
			want: map[string]any{"exporters": map[string]any{"foo": map[string]any{
				"endpoint": "localhost:4317",
				"headers":  map[string]any{"ENC[name]": redactedMask},
			}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pre := confmap.NewFromStringMap(tt.pre)
			red := confmap.NewFromStringMap(tt.redacted)

			got := mustNewRedactor(t, tt.patterns).redactByMirroring(pre, red)
			require.NotNil(t, got)
			assert.Equal(t, tt.want, got.ToStringMap())
		})
	}
}

func TestNewRedactor(t *testing.T) {
	t.Run("accepts no patterns", func(t *testing.T) {
		r, err := newRedactor(nil)
		require.NoError(t, err)
		assert.Empty(t, r.extraReferencePatterns)
	})

	for _, pattern := range []string{
		`ENC\[[^\]]*\]`,
		`SEC\[[^\]]*\]`,
		`\bENC\b`,
		`\$\{vault:[^}]*\}`,
	} {
		t.Run("accepts "+pattern, func(t *testing.T) {
			_, err := newRedactor([]string{pattern})
			require.NoError(t, err)
		})
	}

	for _, tt := range []struct {
		pattern string
		err     string
	}{
		{pattern: `ENC[`, err: "missing closing ]"},
		{pattern: ``, err: "matches the empty string"},
		{pattern: `.*`, err: "matches the empty string"},
		{pattern: `(ENC\[[^\]]*\])?`, err: "matches the empty string"},
		{pattern: `^ENC\[[^\]]*\]`, err: "must not be anchored"},
		{pattern: `ENC\[[^\]]*\]$`, err: "must not be anchored"},
		{pattern: `(?m)^ENC\[[^\]]*\]`, err: "must not be anchored"},
		{pattern: `\AENC\[[^\]]*\]`, err: "must not be anchored"},
		{pattern: `ENC\[[^\]]*\]\z`, err: "must not be anchored"},
		{pattern: `(?m)ENC\[[^\]]*\]$`, err: "must not be anchored"},
		{pattern: `ENC\[[^\]]*\]|^SEC\[[^\]]*\]`, err: "must not be anchored"},
	} {
		t.Run("rejects "+tt.pattern, func(t *testing.T) {
			_, err := newRedactor([]string{`ENC\[[^\]]*\]`, tt.pattern})
			require.ErrorContains(t, err, tt.err)
		})
	}
}

func TestNewCollectorRejectsInvalidSecretReferencePatterns(t *testing.T) {
	_, err := NewCollector(CollectorSettings{
		BuildInfo:               component.NewDefaultBuildInfo(),
		Factories:               nopFactories,
		ConfigProviderSettings:  newDefaultConfigProviderSettings(t, []string{filepath.Join("testdata", "otelcol-nop.yaml")}),
		SecretReferencePatterns: []string{`^ENC\[[^\]]*\]$`},
	})
	require.ErrorContains(t, err, "must not be anchored")
}

func TestMaskReferencedValues(t *testing.T) {
	m := redactedMask
	tests := []struct {
		name string
		// otherPatterns replaces the ENC and SEC test patterns when set.
		otherPatterns []string
		effective     map[string]any
		sources       []map[string]any
		want          map[string]any
	}{
		{
			name:      "whole handle",
			effective: map[string]any{"field": "resolved-a"},
			sources:   []map[string]any{{"field": "ENC[a]"}},
			want:      map[string]any{"field": m},
		},
		{
			name:      "second syntax",
			effective: map[string]any{"field": "resolved-b"},
			sources:   []map[string]any{{"field": "SEC[b]"}},
			want:      map[string]any{"field": m},
		},
		{
			name:      "interpolated handle",
			effective: map[string]any{"field": "Bearer resolved-a"},
			sources:   []map[string]any{{"field": "Bearer ENC[a]"}},
			want:      map[string]any{"field": m},
		},
		{
			name:      "env default holding a handle",
			effective: map[string]any{"field": "resolved-a"},
			sources:   []map[string]any{{"field": "${env:FIELD:-ENC[a]}"}},
			want:      map[string]any{"field": m},
		},
		{
			name:      "provider reference and literal are not masked",
			effective: map[string]any{"endpoint": "localhost:4317", "name": "collector"},
			sources:   []map[string]any{{"endpoint": "${env:ENDPOINT}", "name": "collector"}},
			want:      map[string]any{"endpoint": "localhost:4317", "name": "collector"},
		},
		{
			name:      "masked value stays masked",
			effective: map[string]any{"field": m},
			sources:   []map[string]any{{"field": "ENC[a]"}},
			want:      map[string]any{"field": m},
		},
		{
			name: "handle resolved to other types",
			effective: map[string]any{
				"port":     8080,
				"nested":   map[string]any{"field": "value"},
				"items":    []any{"value"},
				"disabled": nil,
			},
			sources: []map[string]any{{
				"port":     "ENC[port]",
				"nested":   "ENC[nested]",
				"items":    "ENC[items]",
				"disabled": "ENC[disabled]",
			}},
			want: map[string]any{"port": m, "nested": m, "items": m, "disabled": nil},
		},
		{
			// Values without a counterpart in a source cannot be traced to a reference.
			name:      "defaults and added values are not masked",
			effective: map[string]any{"field": "resolved-a", "timeout": "5s", "added": "resolved-added"},
			sources:   []map[string]any{{"field": "ENC[a]"}},
			want:      map[string]any{"field": m, "timeout": "5s", "added": "resolved-added"},
		},
		{
			name:      "values only in a source are ignored",
			effective: map[string]any{"field": "resolved-a"},
			sources:   []map[string]any{{"field": "ENC[a]", "section": map[string]any{"field": "ENC[b]"}}},
			want:      map[string]any{"field": m},
		},
		{
			name: "lists of equal length",
			effective: map[string]any{"items": []any{
				"resolved-a", "plain", "Bearer resolved-b",
				map[string]any{"field": "resolved-c", "name": "x"},
			}},
			sources: []map[string]any{{"items": []any{
				"ENC[a]", "plain", "Bearer ENC[b]",
				map[string]any{"field": "ENC[c]", "name": "x"},
			}}},
			want: map[string]any{"items": []any{m, "plain", m, map[string]any{"field": m, "name": "x"}}},
		},
		{
			// Something changed the list, so its items cannot be matched one to one.
			name:      "lists of different lengths with a reference",
			effective: map[string]any{"items": []any{"added", "resolved-a"}},
			sources:   []map[string]any{{"items": []any{"ENC[a]"}}},
			want:      map[string]any{"items": m},
		},
		{
			name:      "lists of different lengths without a reference",
			effective: map[string]any{"items": []any{"a", "b"}},
			sources:   []map[string]any{{"items": []any{"a"}}},
			want:      map[string]any{"items": []any{"a", "b"}},
		},
		{
			name: "name/value pairs matched by name",
			effective: map[string]any{"headers": []any{
				map[string]any{"name": "Authorization", "value": "resolved-a"},
				map[string]any{"name": "X-Plain", "value": "plain"},
			}},
			sources: []map[string]any{{"headers": map[string]any{"Authorization": "ENC[a]", "X-Plain": "plain"}}},
			want: map[string]any{"headers": []any{
				map[string]any{"name": "Authorization", "value": m},
				map[string]any{"name": "X-Plain", "value": "plain"},
			}},
		},
		{
			name: "unmatched and malformed pairs with a reference in the map",
			effective: map[string]any{"headers": []any{
				map[string]any{"name": "authorization", "value": "resolved-a"},
				map[string]any{"name": "X-Plain"},
				"loose",
			}},
			sources: []map[string]any{{"headers": map[string]any{"Authorization": "ENC[a]", "X-Plain": "plain"}}},
			want:    map[string]any{"headers": []any{m, m, m}},
		},
		{
			name:      "unmatched pair without a reference in the map",
			effective: map[string]any{"headers": []any{map[string]any{"name": "X-Other", "value": "other"}}},
			sources:   []map[string]any{{"headers": map[string]any{"X-Plain": "plain"}}},
			want:      map[string]any{"headers": []any{map[string]any{"name": "X-Other", "value": "other"}}},
		},
		{
			// A pair with more than a name and a value is not matched by name, so
			// none of its entries can disclose the value.
			name: "pair with extra entries and a reference in the map",
			effective: map[string]any{"headers": []any{
				map[string]any{"name": "Authorization", "value": "resolved-a", "copy": "resolved-a"},
			}},
			sources: []map[string]any{{"headers": map[string]any{"Authorization": "ENC[a]"}}},
			want:    map[string]any{"headers": []any{m}},
		},
		{
			name:      "mismatched shapes with a reference",
			effective: map[string]any{"nested": "resolved-a", "items": map[string]any{"field": "resolved-b"}},
			sources:   []map[string]any{{"nested": map[string]any{"field": "ENC[a]"}, "items": []any{"ENC[b]"}}},
			want:      map[string]any{"nested": m, "items": m},
		},
		{
			name:      "mismatched shapes without a reference",
			effective: map[string]any{"nested": "value"},
			sources:   []map[string]any{{"nested": map[string]any{"field": "plain"}}},
			want:      map[string]any{"nested": "value"},
		},
		{
			// Keys are never inspected.
			name:      "handle only in a key",
			effective: map[string]any{"headers": map[string]any{"ENC[name]": "plain"}},
			sources:   []map[string]any{{"headers": map[string]any{"ENC[name]": "plain"}}},
			want:      map[string]any{"headers": map[string]any{"ENC[name]": "plain"}},
		},
		{
			name:          "provider scheme pattern",
			otherPatterns: []string{`\$\{vault:[^}]*\}`},
			effective:     map[string]any{"field": "resolved-a", "endpoint": "localhost:4317"},
			sources:       []map[string]any{{"field": "${vault:db/field}", "endpoint": "${env:ENDPOINT}"}},
			want:          map[string]any{"field": m, "endpoint": "localhost:4317"},
		},
		{
			// A handle held in an environment variable only shows after expansion.
			name:      "union of sources",
			effective: map[string]any{"field": "resolved-a", "endpoint": "localhost:4317"},
			sources: []map[string]any{
				{"field": "${env:HANDLE}", "endpoint": "${env:ENDPOINT}"},
				{"field": "ENC[a]", "endpoint": "localhost:4317"},
			},
			want: map[string]any{"field": m, "endpoint": "localhost:4317"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			patterns := tt.otherPatterns
			if patterns == nil {
				patterns = testReferencePatterns()
			}
			sources := make([]*confmap.Conf, 0, len(tt.sources))
			for _, src := range tt.sources {
				sources = append(sources, confmap.NewFromStringMap(src))
			}

			got := mustNewRedactor(t, patterns).maskReferencedValues(confmap.NewFromStringMap(tt.effective), sources...)
			require.NotNil(t, got)
			assert.Equal(t, tt.want, got.ToStringMap())
		})
	}
}

func TestMaskReferencedValuesWithoutPatterns(t *testing.T) {
	effective := confmap.NewFromStringMap(map[string]any{"field": "resolved-a"})
	source := confmap.NewFromStringMap(map[string]any{"field": "ENC[a]"})
	assert.Same(t, effective, redactor{}.maskReferencedValues(effective, source))
}

func TestMaskReferencedValuesNilInputs(t *testing.T) {
	r := mustNewRedactor(t, testReferencePatterns())
	assert.Nil(t, r.maskReferencedValues(nil, confmap.New()))

	effective := confmap.NewFromStringMap(map[string]any{"field": "resolved-a"})
	source := confmap.NewFromStringMap(map[string]any{"field": "ENC[a]"})
	assert.Equal(t, map[string]any{"field": redactedMask}, r.maskReferencedValues(effective, nil, source).ToStringMap())
	assert.Equal(t, map[string]any{"field": "resolved-a"}, r.maskReferencedValues(effective, nil).ToStringMap())
}

func TestMaskReferencedValuesDoesNotMutateInputs(t *testing.T) {
	r := mustNewRedactor(t, testReferencePatterns())
	effectiveMap := map[string]any{"field": "resolved-a", "items": []any{"resolved-b"}}
	sourceMap := map[string]any{"field": "ENC[a]", "items": []any{"ENC[b]"}}
	effective := confmap.NewFromStringMap(effectiveMap)
	source := confmap.NewFromStringMap(sourceMap)

	got := r.maskReferencedValues(effective, source)
	assert.Equal(t, map[string]any{"field": redactedMask, "items": []any{redactedMask}}, got.ToStringMap())
	assert.Equal(t, effectiveMap, effective.ToStringMap())
	assert.Equal(t, sourceMap, source.ToStringMap())
	assert.Equal(t, got.ToStringMap(), r.maskReferencedValues(got, source).ToStringMap(), "masking must be idempotent")
}

// maskPairsByReference relies on how opaque values marshal into the effective view.
func TestEffectiveShapesOfOpaqueTypes(t *testing.T) {
	type config struct {
		Value   configopaque.String            `mapstructure:"value"`
		Values  []configopaque.String          `mapstructure:"values"`
		Headers configopaque.MapList           `mapstructure:"headers"`
		Entries map[string]configopaque.String `mapstructure:"entries"`
	}
	conf := confmap.New()
	require.NoError(t, conf.Marshal(config{
		Value:   "a",
		Values:  []configopaque.String{"b"},
		Headers: configopaque.MapList{{Name: "Authorization", Value: "c"}},
		Entries: map[string]configopaque.String{"entry": "d"},
	}))
	assert.Equal(t, map[string]any{
		"value":   redactedMask,
		"values":  []any{redactedMask},
		"headers": []any{map[string]any{nameKey: "Authorization", valueKey: redactedMask}},
		"entries": map[string]any{"entry": redactedMask},
	}, conf.ToStringMap())
}

type converterFunc func(context.Context, *confmap.Conf) error

func (f converterFunc) Convert(ctx context.Context, conf *confmap.Conf) error {
	return f(ctx, conf)
}

func TestExpandedConfCapture(t *testing.T) {
	var none *expandedConfCapture
	assert.Nil(t, none.last())

	capture := &expandedConfCapture{}
	assert.Nil(t, capture.last())

	conf := confmap.NewFromStringMap(map[string]any{"field": "ENC[a]"})
	require.NoError(t, capture.factory().Create(confmap.ConverterSettings{}).Convert(t.Context(), conf))
	require.NoError(t, conf.Merge(confmap.NewFromStringMap(map[string]any{"field": "resolved-a"})))
	assert.Equal(t, map[string]any{"field": "ENC[a]"}, capture.last().ToStringMap(), "the capture must be a copy")
}

func TestNewCollectorCapturesExpandedConf(t *testing.T) {
	resolve := confmap.NewConverterFactory(func(confmap.ConverterSettings) confmap.Converter {
		return converterFunc(func(_ context.Context, conf *confmap.Conf) error {
			return conf.Merge(confmap.NewFromStringMap(map[string]any{"field": "resolved-a"}))
		})
	})
	set := CollectorSettings{
		BuildInfo: component.NewDefaultBuildInfo(),
		Factories: nopFactories,
		ConfigProviderSettings: ConfigProviderSettings{ResolverSettings: confmap.ResolverSettings{
			URIs: []string{"file:config"},
			ProviderFactories: []confmap.ProviderFactory{
				newFakeProvider("file", func(context.Context, string, confmap.WatcherFunc) (*confmap.Retrieved, error) {
					return confmap.NewRetrievedFromYAML([]byte("field: ${env:HANDLE}\n"))
				}),
				newFakeProvider("env", func(context.Context, string, confmap.WatcherFunc) (*confmap.Retrieved, error) {
					return confmap.NewRetrieved("ENC[a]")
				}),
			},
			ConverterFactories: []confmap.ConverterFactory{resolve},
		}},
	}

	t.Run("without patterns", func(t *testing.T) {
		col, err := NewCollector(set)
		require.NoError(t, err)
		assert.Nil(t, col.expandedConf)
	})

	t.Run("with patterns", func(t *testing.T) {
		withPatterns := set
		withPatterns.SecretReferencePatterns = testReferencePatterns()
		col, err := NewCollector(withPatterns)
		require.NoError(t, err)
		require.NotNil(t, col.expandedConf)
		assert.Len(t, withPatterns.ConfigProviderSettings.ResolverSettings.ConverterFactories, 1)

		// The capture runs after ${env:HANDLE} is expanded and before the
		// converter that resolves the handle.
		conf, err := col.configProvider.mapResolver.Resolve(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "resolved-a", conf.Get("field"))
		assert.Equal(t, map[string]any{"field": "ENC[a]"}, col.expandedConf.last().ToStringMap())
	})
}
