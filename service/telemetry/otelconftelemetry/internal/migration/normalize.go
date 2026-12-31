// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package migration // import "go.opentelemetry.io/collector/service/telemetry/otelconftelemetry/internal/migration"

import (
	"strings"

	xotelconf "go.opentelemetry.io/contrib/otelconf/x"
)

func normalizeEndpoint(endpoint string, insecure *bool) *string {
	if !strings.HasPrefix(endpoint, "https://") && !strings.HasPrefix(endpoint, "http://") {
		if insecure != nil && *insecure {
			endpoint = "http://" + endpoint
		} else {
			endpoint = "https://" + endpoint
		}
	}
	return &endpoint
}

// normalizeEndpointPtr is like normalizeEndpoint but tolerates an unset endpoint.
func normalizeEndpointPtr(endpoint *string, insecure *bool) *string {
	if endpoint == nil {
		return nil
	}
	return normalizeEndpoint(*endpoint, insecure)
}

// grpcInsecure returns the insecure setting of an optional gRPC TLS block.
func grpcInsecure(tls *xotelconf.GrpcTls) *bool {
	if tls == nil {
		return nil
	}
	return tls.Insecure
}
