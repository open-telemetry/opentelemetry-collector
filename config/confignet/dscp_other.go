// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix && !windows

package confignet // import "go.opentelemetry.io/collector/config/confignet"

import (
	"fmt"
	"runtime"
	"syscall"
)

// DSCPDialControl returns a net.Dialer Control function that sets the DSCP value
// on the socket before connection. Setting socket options is not supported on
// this platform, so the returned function always fails rather than silently
// leaving traffic unmarked.
func DSCPDialControl(dscp int) func(string, string, syscall.RawConn) error {
	return func(string, string, syscall.RawConn) error {
		return fmt.Errorf("dscp %d is not supported on %s", dscp, runtime.GOOS)
	}
}
