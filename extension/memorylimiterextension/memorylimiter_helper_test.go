// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package memorylimiterextension

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
)

type fakeLimiter struct {
	component.Component
	refuse bool
}

func (f *fakeLimiter) MustRefuse() bool { return f.refuse }

type fakeNonLimiter struct {
	component.Component
}

type fakeHost struct {
	component.Host
	exts map[component.ID]component.Component
}

func (h *fakeHost) GetExtensions() map[component.ID]component.Component { return h.exts }

func TestGetMemoryLimiter(t *testing.T) {
	t.Run("found", func(t *testing.T) {
		host := &fakeHost{exts: map[component.ID]component.Component{
			defaultID: &fakeLimiter{refuse: true},
		}}

		ml, err := GetMemoryLimiter(host)
		require.NoError(t, err)
		assert.True(t, ml.MustRefuse())
	})

	t.Run("not found", func(t *testing.T) {
		_, err := GetMemoryLimiter(&fakeHost{})
		require.Error(t, err)
	})

	t.Run("does not implement MemoryLimiter", func(t *testing.T) {
		_, err := GetMemoryLimiter(&fakeHost{exts: map[component.ID]component.Component{
			defaultID: &fakeNonLimiter{},
		}})
		require.Error(t, err)
	})
}
