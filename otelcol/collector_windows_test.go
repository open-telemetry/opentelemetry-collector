// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package otelcol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"golang.org/x/sys/windows/svc"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
)

func TestNewSvcHandler(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	filePath := filepath.Join("testdata", "otelcol-nop.yaml")
	os.Args = []string{"otelcol", "--config", filePath}

	s := NewSvcHandler(CollectorSettings{BuildInfo: component.NewDefaultBuildInfo(), Factories: nopFactories, ConfigProviderSettings: newDefaultConfigProviderSettings(t, []string{filePath})})

	colDone := make(chan uint32, 1)
	requests := make(chan svc.ChangeRequest)
	changes := make(chan svc.Status)
	go func() {
		ssec, errno := s.Execute([]string{"svc name"}, requests, changes)
		assert.False(t, ssec)
		colDone <- errno
	}()

	assert.Equal(t, svc.StartPending, (<-changes).State)
	assert.Equal(t, svc.Running, (<-changes).State)
	requests <- svc.ChangeRequest{Cmd: svc.Interrogate, CurrentStatus: svc.Status{State: svc.Running}}
	assert.Equal(t, svc.Running, (<-changes).State)
	requests <- svc.ChangeRequest{Cmd: svc.Stop}
	assert.Equal(t, svc.StopPending, (<-changes).State)
	assert.Equal(t, uint32(0), <-colDone)
}

func TestNewSvcHandlerShutdownError(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	filePath := filepath.Join("testdata", "otelcol-nop.yaml")
	os.Args = []string{"otelcol", "--config", filePath}

	shutdownErr := errors.New("shutdown failed")
	provider := confmap.NewProviderFactory(func(ps confmap.ProviderSettings) confmap.Provider {
		return windowsTestShutdownErrorProvider{
			fakeProvider: &fakeProvider{
				scheme: "file",
				ret: func(_ context.Context, _ string, _ confmap.WatcherFunc) (*confmap.Retrieved, error) {
					return confmap.NewRetrieved(newConfFromFile(t, filePath))
				},
				logger: ps.Logger,
			},
			err: shutdownErr,
		}
	})
	set := CollectorSettings{
		BuildInfo: component.NewDefaultBuildInfo(),
		Factories: nopFactories,
		ConfigProviderSettings: ConfigProviderSettings{
			ResolverSettings: confmap.ResolverSettings{
				URIs:              []string{filePath},
				ProviderFactories: []confmap.ProviderFactory{provider, newEnvProvider()},
			},
		},
	}
	s := NewSvcHandler(set)

	requests := make(chan svc.ChangeRequest)
	changes := make(chan svc.Status)
	colDone := make(chan uint32, 1)
	go func() {
		_, errno := s.Execute([]string{"svc name"}, requests, changes)
		colDone <- errno
	}()

	assert.Equal(t, svc.StartPending, (<-changes).State)
	select {
	case status := <-changes:
		assert.Equal(t, svc.Running, status.State)
	case errno := <-colDone:
		t.Fatalf("service exited during startup with code %d", errno)
	}
	requests <- svc.ChangeRequest{Cmd: svc.Shutdown}
	assert.Equal(t, svc.StopPending, (<-changes).State)
	assert.Equal(t, uint32(1064), <-colDone)
}

type windowsTestShutdownErrorProvider struct {
	*fakeProvider
	err error
}

func (p windowsTestShutdownErrorProvider) Shutdown(context.Context) error {
	return p.err
}

func TestNewSvcHandlerUnexpectedCollectorTermination(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	filePath := filepath.Join("testdata", "otelcol-nop.yaml")
	os.Args = []string{"otelcol", "--config", filePath}

	s := NewSvcHandler(CollectorSettings{BuildInfo: component.NewDefaultBuildInfo(), Factories: nopFactories, ConfigProviderSettings: newDefaultConfigProviderSettings(t, []string{filePath})}).(*windowsService)

	requests := make(chan svc.ChangeRequest)
	changes := make(chan svc.Status)
	colDone := make(chan uint32, 1)
	go func() {
		_, errno := s.Execute([]string{"svc name"}, requests, changes)
		colDone <- errno
	}()

	assert.Equal(t, svc.StartPending, (<-changes).State)
	assert.Equal(t, svc.Running, (<-changes).State)

	s.col.Shutdown()

	assert.Equal(t, uint32(1064), <-colDone)
}

func TestNewSvcHandlerUnexpectedCollectorTerminationWithError(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()

	filePath := filepath.Join(t.TempDir(), "otelcol.yaml")
	config, err := os.ReadFile(filepath.Join("testdata", "otelcol-nop.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filePath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	os.Args = []string{"otelcol", "--config", filePath}

	s := NewSvcHandler(CollectorSettings{BuildInfo: component.NewDefaultBuildInfo(), Factories: nopFactories, ConfigProviderSettings: newDefaultConfigProviderSettings(t, []string{filePath})}).(*windowsService)

	requests := make(chan svc.ChangeRequest)
	changes := make(chan svc.Status)
	colDone := make(chan uint32, 1)
	go func() {
		_, errno := s.Execute([]string{"svc name"}, requests, changes)
		colDone <- errno
	}()

	assert.Equal(t, svc.StartPending, (<-changes).State)
	assert.Equal(t, svc.Running, (<-changes).State)

	config, err = os.ReadFile(filepath.Join("testdata", "otelcol-invalid.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filePath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	s.col.signalsChannel <- SIGHUP

	assert.Equal(t, uint32(1064), <-colDone)
}

func TestNewSvcHandlerUnexpectedCollectorTermination(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	filePath := filepath.Join("testdata", "otelcol-nop.yaml")
	os.Args = []string{"otelcol", "--config", filePath}

	s := NewSvcHandler(CollectorSettings{BuildInfo: component.NewDefaultBuildInfo(), Factories: nopFactories, ConfigProviderSettings: newDefaultConfigProviderSettings(t, []string{filePath})}).(*windowsService)

	requests := make(chan svc.ChangeRequest)
	changes := make(chan svc.Status)
	colDone := make(chan uint32, 1)
	go func() {
		_, errno := s.Execute([]string{"svc name"}, requests, changes)
		colDone <- errno
	}()

	assert.Equal(t, svc.StartPending, (<-changes).State)
	assert.Equal(t, svc.Running, (<-changes).State)

	s.col.Shutdown()

	assert.Equal(t, svc.Stopped, (<-changes).State)
	assert.Equal(t, uint32(0), <-colDone)
}

func TestNewSvcHandlerUnexpectedCollectorTerminationWithError(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()

	filePath := filepath.Join(t.TempDir(), "otelcol.yaml")
	config, err := os.ReadFile(filepath.Join("testdata", "otelcol-nop.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filePath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	os.Args = []string{"otelcol", "--config", filePath}

	s := NewSvcHandler(CollectorSettings{BuildInfo: component.NewDefaultBuildInfo(), Factories: nopFactories, ConfigProviderSettings: newDefaultConfigProviderSettings(t, []string{filePath})}).(*windowsService)

	requests := make(chan svc.ChangeRequest)
	changes := make(chan svc.Status)
	colDone := make(chan uint32, 1)
	go func() {
		_, errno := s.Execute([]string{"svc name"}, requests, changes)
		colDone <- errno
	}()

	assert.Equal(t, svc.StartPending, (<-changes).State)
	assert.Equal(t, svc.Running, (<-changes).State)

	config, err = os.ReadFile(filepath.Join("testdata", "otelcol-invalid.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filePath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	s.col.signalsChannel <- SIGHUP

	assert.Equal(t, svc.Stopped, (<-changes).State)
	assert.Equal(t, uint32(1064), <-colDone)
}
