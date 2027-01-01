// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package samplepkg // import "go.opentelemetry.io/collector/cmd/mdatagen/internal/samplepkg"

import "time"

// NewDefaultTimeout is sample custom constructor for default value
func NewDefaultTimeout() time.Duration {
	return 10 * time.Second
}
