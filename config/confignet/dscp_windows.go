// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package confignet // import "go.opentelemetry.io/collector/config/confignet"

import (
	"fmt"
	"syscall"
)

const (
	ipprotoIP      = 0
	ipprotoIPv6    = 41
	ipTOS          = 3  // IP_TOS
	ipv6TrafficCls = 39 // IPV6_TCLASS
)

// DSCPDialControl returns a net.Dialer Control function that sets the DSCP value
// on the socket before connection. The DSCP value occupies the upper 6 bits of
// the IP ToS byte (IPv4) or Traffic Class byte (IPv6).
func DSCPDialControl(dscp int) func(string, string, syscall.RawConn) error {
	tosValue := dscp << 2 // DSCP occupies upper 6 bits; lower 2 bits are ECN
	return func(_, _ string, c syscall.RawConn) error {
		var v4Err, v6Err error
		err := c.Control(func(fd uintptr) {
			// Try both IPv4 and IPv6, since the address family is not known here.
			// Note that Windows may ignore IP_TOS depending on its version and
			// group policy (QoS policies are the supported mechanism there).
			v4Err = syscall.SetsockoptInt(syscall.Handle(fd), ipprotoIP, ipTOS, tosValue)
			v6Err = syscall.SetsockoptInt(syscall.Handle(fd), ipprotoIPv6, ipv6TrafficCls, tosValue)
		})
		if err != nil {
			return err
		}
		// One option is expected to fail on a single-family socket, so only
		// report an error when neither option could be applied.
		if v4Err != nil && v6Err != nil {
			return fmt.Errorf("failed to set DSCP on socket: ip_tos: %w; ipv6_tclass: %w", v4Err, v6Err)
		}
		return nil
	}
}
