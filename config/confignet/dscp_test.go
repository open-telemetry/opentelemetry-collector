// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package confignet

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDialerConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		dscp    int
		wantErr string
	}{
		{name: "zero_value", dscp: 0},
		{name: "min_valid", dscp: 1},
		{name: "max_valid", dscp: 63},
		{name: "ef_class", dscp: 46},
		{name: "af41_class", dscp: 34},
		{name: "negative", dscp: -1, wantErr: "DSCP value must be greater than or equal to 0"},
		{name: "too_large", dscp: 64, wantErr: "DSCP value must be less than or equal to 63"},
		{name: "way_too_large", dscp: 255, wantErr: "DSCP value must be less than or equal to 63"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dc := &DialerConfig{DSCP: tt.dscp}
			err := dc.Validate()
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestDialerConfigDialer_NoDSCP(t *testing.T) {
	dc := &DialerConfig{}
	d := dc.Dialer()
	assert.Nil(t, d.Control, "Control should be nil when DSCP is 0")
}

func TestDialerConfigDialer_WithDSCP(t *testing.T) {
	dc := &DialerConfig{DSCP: 46}
	d := dc.Dialer()
	assert.NotNil(t, d.Control, "Control should be set when DSCP > 0")
}

func TestAddrConfigValidate_DSCP(t *testing.T) {
	// The DSCP range is validated by DialerConfig.Validate (called by confmap for
	// nested configs); AddrConfig.Validate only checks transport compatibility.
	for _, tt := range []TransportType{TransportTypeTCP, TransportTypeTCP6, TransportTypeUDP4, TransportTypeIP} {
		na := &AddrConfig{Endpoint: "localhost:0", Transport: tt, DialerConfig: DialerConfig{DSCP: 46}}
		require.NoError(t, na.Validate(), tt)
	}
	for _, tt := range []TransportType{TransportTypeUnix, TransportTypeUnixgram, TransportTypeUnixPacket, TransportTypeNpipe} {
		na := &AddrConfig{Endpoint: `\\.\pipe\test`, Transport: tt, DialerConfig: DialerConfig{DSCP: 46}}
		require.ErrorContains(t, na.Validate(), "dscp is not supported for transport type", tt)

		na.DialerConfig.DSCP = 0
		assert.NoError(t, na.Validate(), tt)
	}
}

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

	nac := &AddrConfig{
		Endpoint:  ln.Addr().String(),
		Transport: TransportTypeTCP,
		DialerConfig: DialerConfig{
			DSCP: 46,
		},
	}
	conn, err := nac.Dial(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, conn)
	conn.Close()
	<-done
}

func TestTCPAddrConfig_DSCP(t *testing.T) {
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

	nac := &TCPAddrConfig{
		Endpoint: ln.Addr().String(),
		DialerConfig: DialerConfig{
			DSCP: 34,
		},
	}
	conn, err := nac.Dial(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, conn)
	conn.Close()
	<-done
}
