// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package schemagen

import (
	"fmt"
	"os"
	"runtime"
	"testing"
)

func TestMain(m *testing.M) {
	// The test binary intermittently crashes on Windows CI with
	// "fatal error: exception dispatched below goroutine stack bottom".
	// The tests are skipped there until the cause is understood.
	// https://github.com/open-telemetry/opentelemetry-collector/issues/16690
	if runtime.GOOS == "windows" {
		fmt.Println("skipping schemagen tests on windows: intermittent runtime crash")
		os.Exit(0)
	}
	os.Exit(m.Run())
}
