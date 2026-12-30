// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package confignet

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDSCPDialControl(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		conn, _ := ln.Accept()
		if conn != nil {
			conn.Close()
		}
		close(done)
	}()

	d := net.Dialer{Control: DSCPDialControl(46)}
	conn, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
	require.NoError(t, err)
	assert.NotNil(t, conn)
	conn.Close()
	<-done
}

// syscallConnErr is a connection whose socket cannot be accessed.
type syscallConnErr struct{ net.Conn }

func (syscallConnErr) SyscallConn() (syscall.RawConn, error) {
	return nil, errors.New("no socket")
}

func TestApplyDSCPSyscallConnError(t *testing.T) {
	err := ApplyDSCP(syscallConnErr{}, 46)
	require.ErrorContains(t, err, "failed to access socket to set DSCP")
	require.ErrorContains(t, err, "no socket")
}
