// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package strmatch // import "go.opentelemetry.io/collector/strmatch"

import (
	"errors"
	"fmt"
	"regexp"
)

// Config configures the matching behavior of a Matcher.
type Config struct {
	Strict string `mapstructure:"strict"`
	Regex  string `mapstructure:"regexp"`
	// prevent unkeyed literal initialization
	_ struct{}
}

// Validate checks that exactly one of Strict or Regex is set and that Regex compiles
func (c Config) Validate() error {
	if c.Strict == "" && c.Regex == "" {
		return errors.New("must specify either strict or regexp")
	}
	if c.Strict != "" && c.Regex != "" {
		return errors.New("strict and regexp cannot be used together")
	}

	if c.Regex != "" {
		_, err := regexp.Compile(c.Regex)
		if err != nil {
			return err
		}
	}

	return nil
}

type combinedMatcher struct {
	stricts map[any]struct{}
	regexes []*regexp.Regexp
}

// New creates a Matcher out of a set of Config configuration objects.
//
// Each Config must be validated with Config.Validate before it is passed to New. New
// compiles the regexp of every Config and panics if one of them does not compile, since
// Validate is what reports that error to the user.
func New(configs []Config) Matcher {
	cf := &combinedMatcher{
		stricts: make(map[any]struct{}),
	}
	for _, config := range configs {
		if config.Strict != "" {
			cf.stricts[config.Strict] = struct{}{}
		}

		if config.Regex != "" {
			re, err := regexp.Compile(config.Regex)
			if err != nil {
				// Config.Validate reports this error to the user, so getting here means the
				// caller skipped it. Panic with the pattern and the reason, which the bare
				// regexp panic does not say.
				panic(fmt.Sprintf("strmatch: invalid regexp %q, call Config.Validate before New: %v", config.Regex, err))
			}
			cf.regexes = append(cf.regexes, re)
		}
	}
	return cf
}

func (cf *combinedMatcher) Matches(toMatch any) bool {
	_, ok := cf.stricts[toMatch]
	if ok {
		return ok
	}
	if str, ok := toMatch.(string); ok {
		for _, re := range cf.regexes {
			if re.MatchString(str) {
				return true
			}
		}
	}
	return false
}
