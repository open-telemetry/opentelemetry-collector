// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package testutil // import "go.opentelemetry.io/collector/internal/testutil"

import (
	"os"
	"strings"
	"testing"
)

// SkipIfFIPSOnly will mark the passed test as skipped if GODEBUG=fips140=only is detected.
// If GODEBUG=fips140=on, go may call non-compliant algorithms and the test does not need to be skipped.
func SkipIfFIPSOnly(t *testing.T, msg string) {
	// NOTE: This only checks the environment variable; future GODEBUG settings may be
	// configured through embedded comments or go.mod files.
	if IsFIPS140Only(os.Getenv("GODEBUG")) {
		t.Skip("GODEBUG=fips140=only detected, skipping test:", msg)
	}
}

// IsFIPS140Only reports whether godebug contains the exact fips140=only setting.
func IsFIPS140Only(godebug string) bool {
	for _, setting := range strings.Split(godebug, ",") {
		if setting == "fips140=only" {
			return true
		}
	}
	return false
}
