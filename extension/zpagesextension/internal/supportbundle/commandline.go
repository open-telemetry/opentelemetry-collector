// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle // import "go.opentelemetry.io/collector/extension/zpagesextension/internal/supportbundle"

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// CommandLineName is the name of the command_line gatherer.
const CommandLineName = "command_line"

// redacted is the same mask that configopaque.String uses.
const redacted = "[REDACTED]"

// redactedFlags can hold secrets: a --set value can be a secret, and a
// --config source can be the config itself or a URL with credentials.
var redactedFlags = []string{"set", "config"}

// CommandLineGatherer collects the process arguments.
type CommandLineGatherer struct {
	Args []string
	// Redact replaces the values of the flags in redactedFlags.
	Redact bool
}

func (CommandLineGatherer) Name() string { return CommandLineName }

type commandLineFile struct {
	Args []string `yaml:"args"`
}

func (g CommandLineGatherer) Gather(context.Context) ([]File, error) {
	args := g.Args
	if g.Redact {
		args = redactArgs(args)
	}
	content, err := yaml.Marshal(commandLineFile{Args: args})
	if err != nil {
		return nil, fmt.Errorf("marshal command line: %w", err)
	}
	return []File{{Path: "command_line.yaml", Content: content}}, nil
}

// redactArgs replaces the values of the flags in redactedFlags. The collector
// does not give the parsed flags to extensions, so it reads the raw arguments.
// It accepts the same flag forms as the Go flag package: one or two dashes,
// and the value after "=" or in the next argument.
func redactArgs(args []string) []string {
	out := slices.Clone(args)
	// The first argument is the program name.
	for i := 1; i < len(out); i++ {
		if out[i] == "--" {
			// The flag package stops at "--", so later arguments are not flags.
			break
		}
		name, ok := flagName(out[i])
		if !ok || !slices.Contains(redactedFlags, name) {
			continue
		}
		if flag, _, ok := strings.Cut(out[i], "="); ok {
			out[i] = flag + "=" + redacted
			continue
		}
		if i+1 < len(out) {
			i++
			out[i] = redacted
		}
	}
	return out
}

// flagName returns the name of the flag in arg, without dashes and without a
// value after "=".
func flagName(arg string) (string, bool) {
	trimmed, ok := strings.CutPrefix(arg, "-")
	if !ok {
		return "", false
	}
	trimmed = strings.TrimPrefix(trimmed, "-")
	name, _, _ := strings.Cut(trimmed, "=")
	return name, true
}
