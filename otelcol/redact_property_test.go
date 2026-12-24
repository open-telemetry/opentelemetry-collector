// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"go.opentelemetry.io/collector/confmap"
)

// The tests in this file check the redactor against an independent model on
// randomly generated configurations. Each generated field knows how it is
// authored, how it expands, how a distribution's converter resolves the handles
// in it, and how it marshals into the effective view; from that alone, the
// model derives what each reported view must show under a given set of
// reference patterns.

var modelPatternSets = []struct {
	name     string
	patterns []string
}{
	{name: "none"},
	{name: "ENC", patterns: []string{`ENC\[[^\]]*\]`}},
	{name: "SEC", patterns: []string{`SEC\[[^\]]*\]`}},
	{name: "ENC+SEC", patterns: testReferencePatterns()},
}

// patternModel states which values a set of patterns declares to be references.
type patternModel struct {
	contains []*regexp.Regexp
	whole    []*regexp.Regexp
}

func newPatternModel(patterns []string) patternModel {
	var m patternModel
	for _, pattern := range patterns {
		m.contains = append(m.contains, regexp.MustCompile(pattern))
		m.whole = append(m.whole, regexp.MustCompile(`^(?:`+pattern+`)$`))
	}
	return m
}

// declared reports whether s contains a declared reference anywhere.
func (m patternModel) declared(s string) bool {
	return slices.ContainsFunc(m.contains, func(re *regexp.Regexp) bool { return re.MatchString(s) })
}

// preserved reports whether the pre-expansion view shows s where it would
// otherwise be masked: s is a ${...} reference without an env literal default,
// or a single declared reference holding no ${.
func (m patternModel) preserved(s string) bool {
	if inner, ok := strings.CutPrefix(s, "${"); ok && strings.HasSuffix(inner, "}") && !strings.Contains(inner[:len(inner)-1], "}") {
		scheme, rest, _ := strings.Cut(inner[:len(inner)-1], ":")
		_, def, hasDefault := strings.Cut(rest, ":-")
		return scheme != "env" || !hasDefault || def == ""
	}
	if strings.Contains(s, "${") {
		return false
	}
	_, first := utf8.DecodeRuneInString(s)
	for i, whole := range m.whole {
		if whole.MatchString(s) && !m.contains[i].MatchString(s[first:]) {
			return true
		}
	}
	return false
}

// opaque is what the pre-expansion view shows for s when the effective view
// masks its counterpart.
func (m patternModel) opaque(s string) any {
	if m.preserved(s) {
		return s
	}
	return redactedMask
}

// absent is what the pre-expansion view shows for v when the effective view has
// no counterpart for it.
func (m patternModel) absent(v any) any {
	switch val := v.(type) {
	case nil, bool:
		return v
	case string:
		return m.opaque(val)
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[k] = m.absent(item)
		}
		return out
	}
	return redactedMask
}

// modelValue is a string as authored, after ${...} expansion, and after a
// distribution's converter resolved the handles in it.
type modelValue struct {
	authored, expanded, resolved string
}

// modelField is a generated field: its value in each input view, and what each
// reported view must show for it.
type modelField struct {
	authored, expanded, effective any
	inAuthored, inEffective       bool
	unexpanded                    func(patternModel) any
	masked                        func(patternModel) any
}

type modelGenerator struct {
	rng *rand.Rand
	n   int
	// resolved maps every value a converter resolves a handle to, to the
	// syntax of that handle.
	resolved map[string]string
}

func (g *modelGenerator) next() int {
	g.n++
	return g.n
}

// handle returns a new handle, its syntax, and the value it resolves to.
func (g *modelGenerator) handle() (handle, syntax, resolved string) {
	syntax = "ENC"
	if g.rng.IntN(2) == 1 {
		syntax = "SEC"
	}
	n := g.next()
	resolved = fmt.Sprintf("cnry%dz", n)
	g.resolved[resolved] = syntax
	return fmt.Sprintf("%s[h%d]", syntax, n), syntax, resolved
}

func (g *modelGenerator) value() modelValue {
	switch g.rng.IntN(10) {
	case 0: // a whole handle
		h, _, r := g.handle()
		return modelValue{h, h, r}
	case 1: // an interpolated handle
		h, _, r := g.handle()
		return modelValue{"Bearer " + h, "Bearer " + h, "Bearer " + r}
	case 2: // two handles
		h1, _, r1 := g.handle()
		h2, _, r2 := g.handle()
		return modelValue{h1 + h2, h1 + h2, r1 + r2}
	case 3: // an environment variable
		n := g.next()
		v := fmt.Sprintf("plain-env-%d", n)
		return modelValue{fmt.Sprintf("${env:PLAIN_%d}", n), v, v}
	case 4: // an environment variable holding a handle
		h, _, r := g.handle()
		return modelValue{fmt.Sprintf("${env:HANDLE_%d}", g.n), h, r}
	case 5: // a literal default
		n := g.next()
		v := fmt.Sprintf("default-%d", n)
		return modelValue{fmt.Sprintf("${env:UNSET_%d:-%s}", n, v), v, v}
	case 6: // a handle as default
		h, _, r := g.handle()
		return modelValue{fmt.Sprintf("${env:UNSET_%d:-%s}", g.n, h), h, r}
	case 7: // an empty default
		return modelValue{fmt.Sprintf("${env:UNSET_%d:-}", g.next()), "", ""}
	case 8: // the mask, written literally
		return modelValue{redactedMask, redactedMask, redactedMask}
	default:
		v := fmt.Sprintf("literal-%d", g.next())
		return modelValue{v, v, v}
	}
}

func (g *modelGenerator) scalar() any {
	switch g.rng.IntN(3) {
	case 0:
		return g.rng.IntN(2) == 0
	case 1:
		return g.rng.IntN(100)
	default:
		return nil
	}
}

func (g *modelGenerator) field() modelField {
	switch g.rng.IntN(10) {
	case 0: // a plain string
		v := g.value()
		return modelField{
			authored: v.authored, expanded: v.expanded, effective: v.resolved, inAuthored: true, inEffective: true,
			unexpanded: func(patternModel) any { return v.authored },
			masked: func(m patternModel) any {
				if m.declared(v.authored) || m.declared(v.expanded) {
					return redactedMask
				}
				return v.resolved
			},
		}
	case 1: // a plain value of another type
		s := g.scalar()
		return modelField{
			authored: s, expanded: s, effective: s, inAuthored: true, inEffective: true,
			unexpanded: func(patternModel) any { return s },
			masked:     func(patternModel) any { return s },
		}
	case 2: // a configopaque string
		v := g.value()
		return modelField{
			authored: v.authored, expanded: v.expanded, effective: redactedMask, inAuthored: true, inEffective: true,
			unexpanded: func(m patternModel) any { return m.opaque(v.authored) },
			masked:     func(patternModel) any { return redactedMask },
		}
	case 3: // a value missing from the effective view, such as an omitted zero value
		authored := g.scalar()
		expanded := authored
		if g.rng.IntN(3) > 0 {
			v := g.value()
			authored, expanded = v.authored, v.expanded
		}
		return modelField{
			authored: authored, expanded: expanded, inAuthored: true,
			unexpanded: func(m patternModel) any { return m.absent(authored) },
		}
	case 4: // a number resolved from a handle
		h, syntax, _ := g.handle()
		n := 7_000_000 + g.next()
		g.resolved[strconv.Itoa(n)] = syntax
		return modelField{
			authored: h, expanded: h, effective: n, inAuthored: true, inEffective: true,
			unexpanded: func(patternModel) any { return h },
			masked: func(m patternModel) any {
				if m.declared(h) {
					return redactedMask
				}
				return n
			},
		}
	case 5: // a section disabled with `enabled: false`, marshaled as null
		authored, expanded := map[string]any{"enabled": false}, map[string]any{"enabled": false}
		for range 1 + g.rng.IntN(3) {
			k, v := fmt.Sprintf("leaf%d", g.next()), g.value()
			authored[k], expanded[k] = v.authored, v.expanded
		}
		return modelField{
			authored: authored, expanded: expanded, effective: nil, inAuthored: true, inEffective: true,
			unexpanded: func(m patternModel) any { return m.absent(authored) },
			masked:     func(patternModel) any { return nil },
		}
	case 6: // a configopaque.MapList authored as a map, marshaled as sorted pairs
		authored, expanded := map[string]any{}, map[string]any{}
		var names []string
		for range 1 + g.rng.IntN(3) {
			name, v := fmt.Sprintf("header%d", g.next()), g.value()
			authored[name], expanded[name] = v.authored, v.expanded
			names = append(names, name)
		}
		sort.Strings(names)
		pairs := make([]any, len(names))
		for i, name := range names {
			pairs[i] = map[string]any{nameKey: name, valueKey: redactedMask}
		}
		return modelField{
			authored: authored, expanded: expanded, effective: pairs, inAuthored: true, inEffective: true,
			unexpanded: func(m patternModel) any {
				out := make(map[string]any, len(authored))
				for name, v := range authored {
					out[name] = m.opaque(v.(string))
				}
				return out
			},
			masked: func(patternModel) any { return pairs },
		}
	case 7: // a configopaque.MapList authored as pairs
		var authored, expanded, pairs []any
		var values []string
		for range 1 + g.rng.IntN(3) {
			name, v := fmt.Sprintf("header%d", g.next()), g.value()
			authored = append(authored, map[string]any{nameKey: name, valueKey: v.authored})
			expanded = append(expanded, map[string]any{nameKey: name, valueKey: v.expanded})
			pairs = append(pairs, map[string]any{nameKey: name, valueKey: redactedMask})
			values = append(values, v.authored)
		}
		return modelField{
			authored: authored, expanded: expanded, effective: pairs, inAuthored: true, inEffective: true,
			unexpanded: func(m patternModel) any {
				out := make([]any, len(pairs))
				for i, pair := range pairs {
					out[i] = map[string]any{nameKey: pair.(map[string]any)[nameKey], valueKey: m.opaque(values[i])}
				}
				return out
			},
			masked: func(patternModel) any { return pairs },
		}
	case 8: // a list of configopaque strings
		var authored, expanded, masked []any
		for range 1 + g.rng.IntN(3) {
			v := g.value()
			authored, expanded = append(authored, v.authored), append(expanded, v.expanded)
			masked = append(masked, redactedMask)
		}
		return modelField{
			authored: authored, expanded: expanded, effective: masked, inAuthored: true, inEffective: true,
			unexpanded: func(m patternModel) any {
				out := make([]any, len(authored))
				for i, a := range authored {
					out[i] = m.opaque(a.(string))
				}
				return out
			},
			masked: func(patternModel) any { return masked },
		}
	default: // a plain list, which a converter may have extended
		var values []modelValue
		var authored, expanded, effective []any
		for range 1 + g.rng.IntN(3) {
			v := g.value()
			values = append(values, v)
			authored, expanded = append(authored, v.authored), append(expanded, v.expanded)
			effective = append(effective, v.resolved)
		}
		extended := g.rng.IntN(3) == 0
		if extended {
			effective = append(effective, fmt.Sprintf("added-%d", g.next()))
		}
		return modelField{
			authored: authored, expanded: expanded, effective: effective, inAuthored: true, inEffective: true,
			unexpanded: func(patternModel) any { return authored },
			masked: func(m patternModel) any {
				referenced := func(v modelValue) bool { return m.declared(v.authored) || m.declared(v.expanded) }
				if extended {
					// The items can no longer be matched one to one.
					if slices.ContainsFunc(values, referenced) {
						return redactedMask
					}
					return effective
				}
				out := make([]any, len(values))
				for i, v := range values {
					out[i] = v.resolved
					if referenced(v) {
						out[i] = redactedMask
					}
				}
				return out
			},
		}
	}
}

// modelCase is a generated configuration: sections of named fields.
type modelCase struct {
	sections map[string]map[string]modelField
	resolved map[string]string
}

func generateModelCase(seed uint64) modelCase {
	g := &modelGenerator{rng: rand.New(rand.NewPCG(seed, 0x5eed)), resolved: map[string]string{}}
	c := modelCase{sections: map[string]map[string]modelField{}, resolved: g.resolved}
	for s := range 1 + g.rng.IntN(3) {
		anchor := fmt.Sprintf("anchor-%d", s)
		// A plain field keeps every section present in every view.
		fields := map[string]modelField{"anchor": {
			authored: anchor, expanded: anchor, effective: anchor, inAuthored: true, inEffective: true,
			unexpanded: func(patternModel) any { return anchor },
			masked:     func(patternModel) any { return anchor },
		}}
		for range g.rng.IntN(8) {
			fields[fmt.Sprintf("field%d", g.next())] = g.field()
		}
		// A value a converter added, with no authored counterpart.
		if g.rng.IntN(2) == 0 {
			added := fmt.Sprintf("added-%d", g.next())
			fields[fmt.Sprintf("added%d", g.n)] = modelField{
				effective: added, inEffective: true,
				masked: func(patternModel) any { return added },
			}
		}
		c.sections[fmt.Sprintf("section%d", s)] = fields
	}
	return c
}

// inputs returns new authored, expanded and effective views of the case.
func (c modelCase) inputs() (authored, expanded, effective *confmap.Conf) {
	a, x, e := map[string]any{}, map[string]any{}, map[string]any{}
	for name, fields := range c.sections {
		sa, sx, se := map[string]any{}, map[string]any{}, map[string]any{}
		for key, f := range fields {
			if f.inAuthored {
				sa[key], sx[key] = f.authored, f.expanded
			}
			if f.inEffective {
				se[key] = f.effective
			}
		}
		a[name], x[name], e[name] = sa, sx, se
	}
	return confmap.NewFromStringMap(a), confmap.NewFromStringMap(x), confmap.NewFromStringMap(e)
}

// want returns the views the model expects.
func (c modelCase) want(m patternModel) (unexpanded, effective map[string]any) {
	unexpanded, effective = map[string]any{}, map[string]any{}
	for name, fields := range c.sections {
		su, se := map[string]any{}, map[string]any{}
		for key, f := range fields {
			if f.inAuthored {
				su[key] = f.unexpanded(m)
			}
			if f.inEffective {
				se[key] = f.masked(m)
			}
		}
		unexpanded[name], effective[name] = su, se
	}
	return unexpanded, effective
}

func checkRedactorModel(t *testing.T, seed uint64) {
	c := generateModelCase(seed)
	results := map[string][2]map[string]any{}

	for _, set := range modelPatternSets {
		msg := fmt.Sprintf("seed %d, patterns %s", seed, set.name)
		r := mustNewRedactor(t, set.patterns)
		m := newPatternModel(set.patterns)
		authored, expanded, effective := c.inputs()

		unexpanded := r.redactByMirroring(authored, effective)
		masked := r.maskReferencedValues(effective, authored, expanded)

		wantUnexpanded, wantEffective := c.want(m)
		require.Equal(t, wantUnexpanded, unexpanded.ToStringMap(), "pre-expansion view, %s", msg)
		require.Equal(t, wantEffective, masked.ToStringMap(), "effective view, %s", msg)

		// The pre-expansion view discloses no resolved value, and the effective
		// view none resolved from a declared reference.
		unexpandedTexts, effectiveTexts := modelTexts(t, unexpanded), modelTexts(t, masked)
		for value, syntax := range c.resolved {
			contains := func(text string) bool { return strings.Contains(text, value) }
			require.False(t, slices.ContainsFunc(unexpandedTexts, contains), "pre-expansion view discloses %q, %s", value, msg)
			if m.declared(syntax + "[x]") {
				require.False(t, slices.ContainsFunc(effectiveTexts, contains), "effective view discloses %q, %s", value, msg)
			}
		}

		// Each view only copies or masks the values of its input.
		wantAuthored, wantExpanded, wantInput := c.inputs()
		requireCopiedOrMasked(t, unexpanded.ToStringMap(), wantAuthored.ToStringMap(), "", msg)
		requireCopiedOrMasked(t, masked.ToStringMap(), wantInput.ToStringMap(), "", msg)

		// The inputs are left untouched, and redacting again changes nothing.
		require.Equal(t, wantAuthored.ToStringMap(), authored.ToStringMap(), "authored input mutated, %s", msg)
		require.Equal(t, wantExpanded.ToStringMap(), expanded.ToStringMap(), "expanded input mutated, %s", msg)
		require.Equal(t, wantInput.ToStringMap(), effective.ToStringMap(), "effective input mutated, %s", msg)
		require.Equal(t, unexpanded.ToStringMap(), r.redactByMirroring(unexpanded, effective).ToStringMap(), "not idempotent, %s", msg)
		require.Equal(t, masked.ToStringMap(), r.maskReferencedValues(masked, authored, expanded).ToStringMap(), "not idempotent, %s", msg)
		if len(set.patterns) == 0 {
			require.Same(t, effective, masked, "without patterns the effective view must be returned as is, %s", msg)
		}

		// The order of the two calls does not matter.
		authored, expanded, effective = c.inputs()
		maskedFirst := r.maskReferencedValues(effective, authored, expanded)
		require.Equal(t, unexpanded.ToStringMap(), r.redactByMirroring(authored, effective).ToStringMap(), "order matters, %s", msg)
		require.Equal(t, masked.ToStringMap(), maskedFirst.ToStringMap(), "order matters, %s", msg)

		results[set.name] = [2]map[string]any{unexpanded.ToStringMap(), masked.ToStringMap()}
	}

	// Declaring more patterns only ever masks more of the effective view, and
	// only ever shows more of the pre-expansion view.
	for _, pair := range [][2]string{{"none", "ENC"}, {"none", "SEC"}, {"ENC", "ENC+SEC"}, {"SEC", "ENC+SEC"}} {
		msg := fmt.Sprintf("seed %d, patterns %s then %s", seed, pair[0], pair[1])
		fewer, more := results[pair[0]], results[pair[1]]
		requireMoreMasked(t, fewer[1], more[1], "", msg)
		requireMoreMasked(t, more[0], fewer[0], "", msg)
	}
}

// modelTexts returns every key and value of conf, and its YAML serialization.
func modelTexts(t *testing.T, conf *confmap.Conf) []string {
	m := conf.ToStringMap()
	out, err := yaml.Marshal(m)
	require.NoError(t, err)
	return append(collectTexts(m, nil), string(out))
}

// requireCopiedOrMasked fails unless got has the shape of in, with every value
// either copied from in or masked.
func requireCopiedOrMasked(t *testing.T, got, in any, path, msg string) {
	if got == redactedMask {
		return
	}
	switch g := got.(type) {
	case map[string]any:
		i, ok := in.(map[string]any)
		require.True(t, ok, "%s is a map that is not in the input, %s", path, msg)
		require.Len(t, g, len(i), "%s: keys differ from the input, %s", path, msg)
		for k, v := range g {
			requireCopiedOrMasked(t, v, i[k], path+"::"+k, msg)
		}
	case []any:
		i, ok := in.([]any)
		require.True(t, ok, "%s is a list that is not in the input, %s", path, msg)
		require.Len(t, g, len(i), "%s: length differs from the input, %s", path, msg)
		for idx := range g {
			requireCopiedOrMasked(t, g[idx], i[idx], fmt.Sprintf("%s[%d]", path, idx), msg)
		}
	default:
		require.Equal(t, in, got, "%s is neither copied nor masked, %s", path, msg)
	}
}

// requireMoreMasked fails unless every value masked in fewer is masked in more.
func requireMoreMasked(t *testing.T, fewer, more any, path, msg string) {
	if more == redactedMask {
		return
	}
	switch f := fewer.(type) {
	case map[string]any:
		mm, ok := more.(map[string]any)
		require.True(t, ok, "%s changed shape, %s", path, msg)
		for k, v := range f {
			requireMoreMasked(t, v, mm[k], path+"::"+k, msg)
		}
	case []any:
		ml, ok := more.([]any)
		require.True(t, ok, "%s changed shape, %s", path, msg)
		require.Len(t, ml, len(f), "%s changed length, %s", path, msg)
		for i := range f {
			requireMoreMasked(t, f[i], ml[i], fmt.Sprintf("%s[%d]", path, i), msg)
		}
	default:
		require.NotEqual(t, redactedMask, fewer, "%s is masked with fewer patterns only, %s", path, msg)
	}
}

func TestRedactorModel(t *testing.T) {
	for seed := range uint64(500) {
		checkRedactorModel(t, seed)
	}
}

func FuzzRedactorModel(f *testing.F) {
	for seed := range uint64(8) {
		f.Add(seed)
	}
	f.Fuzz(checkRedactorModel)
}
