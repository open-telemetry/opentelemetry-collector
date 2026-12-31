// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package confignet

import (
	"crypto/tls"
	"errors"
	"net"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dialLoopback(t *testing.T) net.Conn {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, aerr := ln.Accept()
		if aerr == nil {
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func tosOf(t *testing.T, c net.Conn) int {
	raw, err := c.(syscall.Conn).SyscallConn()
	require.NoError(t, err)
	var v int
	require.NoError(t, raw.Control(func(fd uintptr) {
		v, _ = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TOS)
	}))
	return v
}

func TestDSCPDialControlMarksSocket(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, aerr := ln.Accept()
		if aerr == nil {
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	for _, dscp := range []int{34, 46} {
		d := net.Dialer{Control: DSCPDialControl(dscp)}
		c, derr := d.Dial("tcp", ln.Addr().String())
		require.NoError(t, derr)
		assert.Equal(t, dscp<<2, tosOf(t, c))
		_ = c.Close()
	}
}

func TestApplyDSCP(t *testing.T) {
	t.Run("tcp_conn", func(t *testing.T) {
		c := dialLoopback(t)
		require.NoError(t, ApplyDSCP(c, 46))
		assert.Equal(t, 46<<2, tosOf(t, c))
	})
	t.Run("zero_is_noop", func(t *testing.T) {
		c := dialLoopback(t)
		require.NoError(t, ApplyDSCP(c, 0))
		assert.Equal(t, 0, tosOf(t, c))
	})
	t.Run("wrapped_with_netconn", func(t *testing.T) {
		raw := dialLoopback(t)
		wrapped := tls.Client(raw, &tls.Config{InsecureSkipVerify: true})
		require.NoError(t, ApplyDSCP(wrapped, 34))
		assert.Equal(t, 34<<2, tosOf(t, raw))
	})
	t.Run("opaque_conn_errors", func(t *testing.T) {
		opaque := struct{ net.Conn }{dialLoopback(t)}
		assert.ErrorContains(t, ApplyDSCP(opaque, 46), "does not expose its socket")
	})
}

func TestDSCPDialControlReportsUnsupportedSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", sock)
	require.NoError(t, err)
	defer l.Close()

	d := net.Dialer{Control: DSCPDialControl(46)}
	_, err = d.Dial("unix", sock)
	require.ErrorContains(t, err, "failed to set DSCP on socket")
}

func TestDSCPDialControlTCPFamiliesSucceed(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Logf("skipping %s: %v", addr, err)
			continue
		}
		d := net.Dialer{Control: DSCPDialControl(46)}
		c, err := d.Dial("tcp", l.Addr().String())
		require.NoError(t, err, addr)
		raw, err := c.(syscall.Conn).SyscallConn()
		require.NoError(t, err)
		require.NoError(t, DSCPDialControl(46)("", "", raw))
		c.Close()
		l.Close()
	}
}

// controlErrRawConn is a syscall.RawConn whose Control always fails.
type controlErrRawConn struct{ syscall.RawConn }

func (controlErrRawConn) Control(func(uintptr)) error {
	return errors.New("control failed")
}

func TestDSCPDialControlReportsControlError(t *testing.T) {
	require.EqualError(t, DSCPDialControl(46)("tcp", "127.0.0.1:1", controlErrRawConn{}), "control failed")
}
