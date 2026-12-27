// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package xreceiver

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/consumer/xconsumer"
	"go.opentelemetry.io/collector/internal/componentalias"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/internal"
)

var testID = component.MustNewID("test")

func TestNewFactoryWithProfiles(t *testing.T) {
	testType := component.MustNewType("test")
	defaultCfg := struct{}{}
	factory := NewFactory(
		testType,
		func() component.Config { return &defaultCfg },
		WithProfiles(createProfiles, component.StabilityLevelAlpha),
	)
	assert.Equal(t, testType, factory.Type())
	assert.EqualValues(t, &defaultCfg, factory.CreateDefaultConfig())

	assert.Equal(t, component.StabilityLevelAlpha, factory.ProfilesStability())
	_, err := factory.CreateProfiles(context.Background(), receiver.Settings{ID: testID}, &defaultCfg, nil)
	require.NoError(t, err)
	wrongID := component.MustNewID("wrong")
	wrongIDErrStr := internal.ErrIDMismatch(wrongID, testType).Error()
	_, err = factory.CreateProfiles(context.Background(), receiver.Settings{ID: wrongID}, &defaultCfg, nil)
	assert.EqualError(t, err, wrongIDErrStr)
}

var nopInstance = &nopReceiver{
	Consumer: consumertest.NewNop(),
}

// nopReceiver stores consumed traces and metrics for testing purposes.
type nopReceiver struct {
	component.StartFunc
	component.ShutdownFunc
	consumertest.Consumer
}

func createProfiles(context.Context, receiver.Settings, component.Config, xconsumer.Profiles) (Profiles, error) {
	return nopInstance, nil
}

func TestValidateWithExtensions(t *testing.T) {
	testType := component.MustNewType("test")
	cfg := &struct{}{}
	extID := component.MustNewID("ext")
	extCfg := &struct{}{}
	resolve := func(id component.ID) (component.Config, bool) {
		return extCfg, id == extID
	}
	errInvalid := errors.New("invalid")

	f := NewFactory(testType, func() component.Config { return cfg },
		WithValidateWithExtensions(func(got component.Config, resolve func(component.ID) (component.Config, bool)) error {
			assert.Same(t, cfg, got)
			ext, ok := resolve(extID)
			assert.True(t, ok)
			assert.Same(t, extCfg, ext)
			return errInvalid
		}))
	validator, ok := f.(ExtensionsValidator)
	require.True(t, ok)
	require.ErrorIs(t, validator.ValidateWithExtensions(cfg, resolve), errInvalid)

	// A wrapper that embeds Factory hides the validator.
	var wrapped Factory = struct{ Factory }{f}
	_, ok = wrapped.(ExtensionsValidator)
	require.False(t, ok)

	require.NoError(t, NewFactory(testType, func() component.Config { return cfg }).(ExtensionsValidator).ValidateWithExtensions(cfg, resolve))
}

// profilesWrapperFactory mirrors external wrappers that embed only
// receiver.Factory and add the profiles methods.
type profilesWrapperFactory struct {
	receiver.Factory
}

func (profilesWrapperFactory) CreateProfiles(context.Context, receiver.Settings, component.Config, xconsumer.Profiles) (Profiles, error) {
	return nopInstance, nil
}

func (profilesWrapperFactory) ProfilesStability() component.StabilityLevel {
	return component.StabilityLevelAlpha
}

func TestFactoryWithoutExtensionsValidator(t *testing.T) {
	var f Factory = profilesWrapperFactory{Factory: receiver.NewFactory(component.MustNewType("test"), func() component.Config { return &struct{}{} })}
	_, ok := f.(ExtensionsValidator)
	require.False(t, ok)
}

func TestNewFactoryWithDeprecatedAlias(t *testing.T) {
	testType := component.MustNewType("newname")
	aliasType := component.MustNewType("oldname")
	defaultCfg := struct{}{}

	f := NewFactory(
		testType,
		func() component.Config { return &defaultCfg },
		WithProfiles(createProfiles, component.StabilityLevelAlpha),
		WithDeprecatedTypeAlias(aliasType),
	)

	assert.Equal(t, testType, f.Type())
	assert.Equal(t, aliasType, f.(*factory).Factory.(componentalias.TypeAliasHolder).DeprecatedAlias())
	assert.EqualValues(t, &defaultCfg, f.CreateDefaultConfig())

	_, err := f.CreateProfiles(context.Background(), receiver.Settings{ID: component.MustNewID("newname")}, &defaultCfg, consumertest.NewNop())
	require.NoError(t, err)
	_, err = f.CreateProfiles(context.Background(), receiver.Settings{ID: component.MustNewID("oldname")}, &defaultCfg, consumertest.NewNop())
	require.NoError(t, err)
	_, err = f.CreateProfiles(context.Background(), receiver.Settings{ID: component.MustNewID("wrongname")}, &defaultCfg, consumertest.NewNop())
	require.Error(t, err)
}
