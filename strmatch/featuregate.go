// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package strmatch // import "go.opentelemetry.io/collector/strmatch"

import "go.opentelemetry.io/collector/featuregate"

var ResourceAttrFilterFeatureGate = featuregate.GlobalRegistry().MustRegister("strmatch.resourceattr.filter", featuregate.StageBeta,
	featuregate.WithRegisterDescription("When enabled, filtering is enabled for resource attributes."),
	featuregate.WithRegisterFromVersion("v0.168.0"),
	featuregate.WithRegisterReferenceURL("https://github.com/open-telemetry/opentelemetry-collector/issues/16732"),
)
