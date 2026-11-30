// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package promtest // import "go.opentelemetry.io/collector/service/internal/promtest"

import (
	"net"
	"strconv"
	"testing"

	config "go.opentelemetry.io/contrib/otelconf/x"

	"go.opentelemetry.io/collector/internal/testutil"
)

func GetAvailableLocalIPv6AddressPrometheus(tb testing.TB) *config.ExperimentalPrometheusMetricExporter {
	return addrToPrometheus(testutil.GetAvailableLocalIPv6Address(tb))
}

func GetAvailableLocalAddressPrometheus(tb testing.TB) *config.ExperimentalPrometheusMetricExporter {
	return addrToPrometheus(testutil.GetAvailableLocalAddress(tb))
}

func addrToPrometheus(address string) *config.ExperimentalPrometheusMetricExporter {
	host, port, err := net.SplitHostPort(address)
	if host == "::1" {
		host = "[::1]"
	}
	if err != nil {
		return nil
	}
	portInt, err := strconv.Atoi(port)
	if err != nil {
		return nil
	}
	return &config.ExperimentalPrometheusMetricExporter{
		Host:                &host,
		Port:                &portInt,
		WithoutScopeInfo:    new(true),
		TranslationStrategy: new(config.ExperimentalPrometheusTranslationStrategyUnderscoreEscapingWithoutSuffixes),
	}
}
