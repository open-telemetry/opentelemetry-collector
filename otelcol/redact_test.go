// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol

import (
	"path/filepath"
	"regexp"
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
func testReferencePatterns() []*regexp.Regexp {
	return []*regexp.Regexp{
		regexp.MustCompile(`ENC\[[^\]]*\]`),
		regexp.MustCompile(`SEC\[[^\]]*\]`),
	}
}

func mustNewRedactor(t *testing.T, patterns []*regexp.Regexp) redactor {
	t.Helper()
	r, err := newRedactor(patterns)
	require.NoError(t, err)
	return r
}

func TestRedactWithExtraReferencePatterns(t *testing.T) {
	tests := []struct {
		name     string
		patterns []*regexp.Regexp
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
		patterns []*regexp.Regexp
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
			_, err := newRedactor([]*regexp.Regexp{regexp.MustCompile(pattern)})
			require.NoError(t, err)
		})
	}

	for _, tt := range []struct {
		pattern string
		err     string
	}{
		{pattern: `.*`, err: "matches the empty string"},
		{pattern: `(ENC\[[^\]]*\])?`, err: "matches the empty string"},
		{pattern: `^ENC\[[^\]]*\]`, err: "must not be anchored"},
		{pattern: `ENC\[[^\]]*\]$`, err: "must not be anchored"},
		{pattern: `(?m)^ENC\[[^\]]*\]`, err: "must not be anchored"},
		{pattern: `\AENC\[[^\]]*\]`, err: "must not be anchored"},
		{pattern: `ENC\[[^\]]*\]\z`, err: "must not be anchored"},
		{pattern: `ENC\[[^\]]*\]|^SEC\[[^\]]*\]`, err: "must not be anchored"},
	} {
		t.Run("rejects "+tt.pattern, func(t *testing.T) {
			_, err := newRedactor([]*regexp.Regexp{regexp.MustCompile(tt.pattern)})
			require.ErrorContains(t, err, tt.err)
		})
	}

	t.Run("rejects a nil pattern", func(t *testing.T) {
		_, err := newRedactor([]*regexp.Regexp{regexp.MustCompile(`ENC\[[^\]]*\]`), nil})
		require.ErrorContains(t, err, "index 1")
	})

	t.Run("copies the patterns", func(t *testing.T) {
		patterns := testReferencePatterns()
		r, err := newRedactor(patterns)
		require.NoError(t, err)

		patterns[0] = regexp.MustCompile(`XYZ\[[^\]]*\]`)
		assert.True(t, r.isWholeReference("ENC[api_key]"))
	})
}

func TestNewCollectorRejectsInvalidOpaqueReferencePatterns(t *testing.T) {
	_, err := NewCollector(CollectorSettings{
		BuildInfo:               component.NewDefaultBuildInfo(),
		Factories:               nopFactories,
		ConfigProviderSettings:  newDefaultConfigProviderSettings(t, []string{filepath.Join("testdata", "otelcol-nop.yaml")}),
		OpaqueReferencePatterns: []*regexp.Regexp{regexp.MustCompile(`^ENC\[[^\]]*\]$`)},
	})
	require.ErrorContains(t, err, "must not be anchored")
}
