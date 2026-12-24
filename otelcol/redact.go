// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol // import "go.opentelemetry.io/collector/otelcol"

import (
	"context"
	"fmt"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/confmap"
)

// nameKey and valueKey are the serialized field names of configopaque.Pair.
const (
	nameKey  = "name"
	valueKey = "value"
)

// redactedMask is the masked value emitted by configopaque.String.MarshalText.
var redactedMask = func() string {
	b, _ := configopaque.String("").MarshalText()
	return string(b)
}()

// redactor masks the configuration views reported through
// extensioncapabilities.ConfigSnapshot: redactByMirroring masks the pre-expansion
// view and maskReferencedValues the effective one. The zero value preserves only
// ${...} provider references and masks no more than configopaque values;
// extraReferencePatterns adds the reference syntaxes a distribution declares
// through CollectorSettings.SecretReferencePatterns. Use newRedactor to build one
// from caller-supplied patterns.
type redactor struct {
	extraReferencePatterns []*regexp.Regexp
}

// newRedactor compiles and validates patterns and returns a redactor that uses them.
//
// A pattern describes a reference token alone; how much of a value the token must
// span is decided by the redactor, not by the pattern. A pattern is therefore
// rejected if it is anchored, and if it matches the empty string, since such a
// pattern can span arbitrary literal text.
func newRedactor(patterns []string) (redactor, error) {
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return redactor{}, fmt.Errorf("invalid secret reference pattern %q: %w", pattern, err)
		}
		if re.MatchString("") {
			return redactor{}, fmt.Errorf("invalid secret reference pattern %q: it matches the empty string", pattern)
		}
		// The pattern compiled with these flags above, so it parses again.
		parsed, err := syntax.Parse(pattern, syntax.Perl)
		if err != nil {
			return redactor{}, fmt.Errorf("invalid secret reference pattern %q: %w", pattern, err)
		}
		if hasAnchor(parsed) {
			return redactor{}, fmt.Errorf("invalid secret reference pattern %q: it must not be anchored", pattern)
		}
		compiled = append(compiled, re)
	}
	return redactor{extraReferencePatterns: compiled}, nil
}

// hasAnchor reports whether re contains a beginning or end of line or text
// assertion, such as ^, $, \A or \z. Word boundaries are not anchors.
func hasAnchor(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText:
		return true
	}
	return slices.ContainsFunc(re.Sub, hasAnchor)
}

// redactByMirroring returns a copy of raw conf where every leaf set to redactedMask
// in the redacted view is copied over, unless the corresponding pre-expansion leaf
// is a whole reference rather than a value: exactly a ${...} provider reference that
// does not embed a non-empty env-provider literal default, or a single reference of
// one of the redactor's extra syntaxes (see isWholeReference). A default such as
// ${env:NAME:-literal} is masked because the fallback is configuration text, not a
// provider lookup. A raw subtree with no counterpart in the redacted view, such as a
// section disabled with `enabled: false`, has no type information to mirror and is
// masked by maskUnmirrored.
func (r redactor) redactByMirroring(raw, redacted *confmap.Conf) *confmap.Conf {
	if raw == nil || redacted == nil {
		return raw
	}
	redactedRaw := r.applyMask(raw.ToStringMap(), redacted.ToStringMap())
	return confmap.NewFromStringMap(redactedRaw.(map[string]any))
}

// applyMask recursively applies redaction to `raw` by mirroring it with the redacted structure.
// It mutates raw and returns it.
func (r redactor) applyMask(raw, redacted any) any {
	switch redVal := redacted.(type) {
	case nil:
		// The redacted view has nothing to mirror, e.g. a configoptional section
		// disabled with `enabled: false` or an `omitempty` field that decoded to
		// its zero value. Fail closed.
		return r.maskUnmirrored(raw)
	case map[string]any:
		if rawMap, ok := raw.(map[string]any); ok {
			for k, rawMapVal := range rawMap {
				rawMap[k] = r.applyMask(rawMapVal, redVal[k])
			}
		}
	case []any:
		switch rawVal := raw.(type) {
		case []any:
			for i := range rawVal {
				var redItem any
				if i < len(redVal) {
					redItem = redVal[i]
				}
				rawVal[i] = r.applyMask(rawVal[i], redItem)
			}
		case map[string]any:
			// configopaque.MapList accepts a map as input but marshals as a list
			// of name/value pairs. Match those pairs back to the raw map by name.
			for _, redItem := range redVal {
				redMap, ok := redItem.(map[string]any)
				if !ok || len(redMap) != 2 {
					continue
				}
				name, ok := redMap[nameKey].(string)
				if !ok {
					continue
				}
				redMapVal, ok := redMap[valueKey]
				if !ok {
					continue
				}
				rawMapVal, ok := rawVal[name]
				if ok {
					rawVal[name] = r.applyMask(rawMapVal, redMapVal)
				}
			}
		}
	case string:
		if redVal == redactedMask {
			if rawVal, ok := raw.(string); !ok || !r.preserveUnexpandedReference(rawVal) {
				return redactedMask
			}
		}
	}
	return raw
}

// maskUnmirrored masks a raw subtree that has no counterpart in the redacted view.
// Since it is unknown which of its leaves are opaque, every leaf that can hold a
// literal is masked; nulls, booleans and references that preserveUnexpandedReference
// accepts are kept. It mutates raw and returns it.
func (r redactor) maskUnmirrored(raw any) any {
	switch rawVal := raw.(type) {
	case nil, bool:
		return raw
	case map[string]any:
		for k, v := range rawVal {
			rawVal[k] = r.maskUnmirrored(v)
		}
		return rawVal
	case []any:
		for i, v := range rawVal {
			rawVal[i] = r.maskUnmirrored(v)
		}
		return rawVal
	case string:
		if r.preserveUnexpandedReference(rawVal) {
			return raw
		}
	}
	return redactedMask
}

// providerReferenceRegexp matches a leaf that is only a ${...} provider reference.
// Nested braces, such as ${env:A:-${env:B}}, do not match and stay masked.
var providerReferenceRegexp = regexp.MustCompile(`^\$\{[^}]*\}$`)

// preserveUnexpandedProviderReference reports whether an unexpanded opaque leaf
// should stay visible. A whole ${...} reference is preserved unless its scheme is
// env and the opaque value uses the env provider's ":-" default suffix with a
// non-empty literal. An empty default (${env:NAME:-}) embeds no literal and is
// preserved. Other schemes, including a file path that happens to contain ":-",
// are left unchanged. The scheme cannot contain ":", so the first colon is the split.
func preserveUnexpandedProviderReference(raw string) bool {
	if !providerReferenceRegexp.MatchString(raw) {
		return false
	}
	uri := raw[2 : len(raw)-1]
	scheme, opaque, ok := strings.Cut(uri, ":")
	if !ok || scheme != "env" {
		return true
	}
	_, def, hasDefault := strings.Cut(opaque, ":-")
	return !hasDefault || def == ""
}

// preserveUnexpandedReference reports whether an unexpanded leaf that would
// otherwise be masked should stay visible, because it is a reference to a value
// rather than the value itself: a ${...} provider reference that
// preserveUnexpandedProviderReference accepts, or a single reference of one of the
// redactor's extra syntaxes. Only the provider rules decide on ${...}: they are
// checked first, so no pattern can make an env-provider literal default such as
// ${env:NAME:-ENC[x]} visible, and a value that holds ${ without being a whole
// provider reference, such as ${env:A:-${env:B}}, is never preserved by a pattern.
func (r redactor) preserveUnexpandedReference(raw string) bool {
	if providerReferenceRegexp.MatchString(raw) {
		return preserveUnexpandedProviderReference(raw)
	}
	if strings.Contains(raw, "${") {
		return false
	}
	return r.isWholeReference(raw)
}

// isWholeReference reports whether raw is a single reference of one of the extra
// syntaxes: a match of the pattern spans raw entirely, and no other match starts
// inside it. The span is checked here rather than left to the pattern, so a
// pattern cannot make an interpolated value such as "Bearer ENC[x]" visible, and a
// pattern that can span several references, such as `ENC\[.*\]`, cannot make the
// text between them visible.
func (r redactor) isWholeReference(raw string) bool {
	_, first := utf8.DecodeRuneInString(raw)
	for _, re := range r.extraReferencePatterns {
		loc := re.FindStringIndex(raw)
		if len(loc) == 2 && loc[0] == 0 && loc[1] == len(raw) && !re.MatchString(raw[first:]) {
			return true
		}
	}
	return false
}

// maskReferencedValues returns a copy of effective where every value is masked whose
// counterpart in one of sources contains a match of an extra reference pattern
// anywhere. Such a value was resolved from a reference to a secret, so it is a
// secret whatever the type of its field. sources are views of the same
// configuration taken before the references were resolved, such as the
// pre-expansion view; a nil source is ignored. effective itself is returned when
// the redactor has no extra patterns.
//
// Values are matched by position, so a value cannot be traced to its reference
// when something between the source and the effective view added, moved or
// reordered it, when the reference is a map key, or when the reference was nested
// in the value of another, such as ${vault:...} held in an environment variable or
// in an included file: confmap expands such references before any source is taken.
func (r redactor) maskReferencedValues(effective *confmap.Conf, sources ...*confmap.Conf) *confmap.Conf {
	if len(r.extraReferencePatterns) == 0 || effective == nil {
		return effective
	}
	masked := effective.ToStringMap()
	for _, src := range sources {
		if src == nil {
			continue
		}
		srcMap := src.ToStringMap()
		for k, v := range masked {
			if srcVal, ok := srcMap[k]; ok {
				masked[k] = r.maskByReference(v, srcVal)
			}
		}
	}
	return confmap.NewFromStringMap(masked)
}

// maskByReference masks the parts of eff whose counterpart in src contains a
// reference, matching maps by key and lists by index. Where the two cannot be
// matched value for value, eff is masked whole if src contains a reference
// anywhere. It mutates eff and returns it.
func (r redactor) maskByReference(eff, src any) any {
	if eff == nil {
		// A null, such as a disabled section, discloses nothing.
		return nil
	}
	switch srcVal := src.(type) {
	case string:
		if r.containsReference(srcVal) {
			return redactedMask
		}
		return eff
	case map[string]any:
		switch effVal := eff.(type) {
		case map[string]any:
			for k, v := range effVal {
				if srcItem, ok := srcVal[k]; ok {
					effVal[k] = r.maskByReference(v, srcItem)
				}
			}
			return effVal
		case []any:
			return r.maskPairsByReference(effVal, srcVal)
		}
	case []any:
		if effVal, ok := eff.([]any); ok && len(effVal) == len(srcVal) {
			for i := range effVal {
				effVal[i] = r.maskByReference(effVal[i], srcVal[i])
			}
			return effVal
		}
	default:
		// Booleans, numbers and nulls cannot hold a reference.
		return eff
	}
	if r.hasReference(src) {
		return redactedMask
	}
	return eff
}

// maskPairsByReference masks a list of name/value pairs against the map it was
// decoded from: configopaque.MapList, for one, accepts a map as input but marshals
// as such a list. Pairs are matched to the map by name. If the map contains a
// reference, a pair that cannot be matched, or that is not a name/value pair, is
// masked whole, since it may hold the value of a renamed entry. It mutates eff and
// returns it.
func (r redactor) maskPairsByReference(eff []any, src map[string]any) []any {
	srcHasReference := r.hasReference(src)
	for i, item := range eff {
		pair, ok := item.(map[string]any)
		if ok && len(pair) == 2 {
			name, nameOK := pair[nameKey].(string)
			value, valueOK := pair[valueKey]
			if srcItem, found := src[name]; nameOK && valueOK && found {
				pair[valueKey] = r.maskByReference(value, srcItem)
				continue
			}
		}
		if srcHasReference {
			eff[i] = redactedMask
		}
	}
	return eff
}

// containsReference reports whether one of the extra reference patterns matches
// anywhere in s.
func (r redactor) containsReference(s string) bool {
	return slices.ContainsFunc(r.extraReferencePatterns, func(re *regexp.Regexp) bool {
		return re.MatchString(s)
	})
}

// hasReference reports whether a value anywhere in v contains a reference. Map
// keys are not inspected.
func (r redactor) hasReference(v any) bool {
	switch val := v.(type) {
	case string:
		return r.containsReference(val)
	case map[string]any:
		for _, item := range val {
			if r.hasReference(item) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(val, r.hasReference)
	}
	return false
}

// expandedConfCapture is a confmap.Converter that records the configuration it is
// given. Installed ahead of every other converter, it captures the configuration
// after ${...} references are expanded but before any converter resolves a
// distribution's own references, so that a value expanded from a ${...}
// reference, such as an environment variable holding a secret handle, or a file
// fragment containing one, can be traced back to that handle.
type expandedConfCapture struct {
	mu   sync.Mutex
	conf *confmap.Conf
}

func (c *expandedConfCapture) Convert(_ context.Context, conf *confmap.Conf) error {
	captured := confmap.NewFromStringMap(conf.ToStringMap())
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conf = captured
	return nil
}

// last returns the configuration most recently captured, or nil if there is none,
// including when c is nil.
func (c *expandedConfCapture) last() *confmap.Conf {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conf
}

// factory returns a confmap.ConverterFactory that always creates c.
func (c *expandedConfCapture) factory() confmap.ConverterFactory {
	return confmap.NewConverterFactory(func(confmap.ConverterSettings) confmap.Converter { return c })
}

// withSecretReferences returns a redactor for patterns and, when there are any,
// a copy of set that resolves through an expandedConfCapture installed ahead of
// the other converters, along with that capture. Without patterns, set is
// returned unchanged and the capture is nil.
func withSecretReferences(patterns []string, set ConfigProviderSettings) (redactor, *expandedConfCapture, ConfigProviderSettings, error) {
	red, err := newRedactor(patterns)
	if err != nil || len(patterns) == 0 {
		return red, nil, set, err
	}
	// Converters run in order after ${...} expansion, so a capture installed
	// first sees the references a distribution's converters later resolve.
	capture := &expandedConfCapture{}
	set.ResolverSettings.ConverterFactories = append(
		[]confmap.ConverterFactory{capture.factory()},
		set.ResolverSettings.ConverterFactories...,
	)
	return red, capture, set, nil
}
