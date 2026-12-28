// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package zpagesextension

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"mime"
	"net"
	"net/http"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configauth"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/confignet"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/internal/testutil"
)

type zpagesHost struct {
	component.Host
}

func newZPagesHost() *zpagesHost {
	return &zpagesHost{Host: componenttest.NewNopHost()}
}

func (*zpagesHost) RegisterZPages(*http.ServeMux, string) {}

var (
	_ registerableTracerProvider = (*registerableProvider)(nil)
	_ registerableTracerProvider = sdktrace.NewTracerProvider()
)

type registerableProvider struct {
	trace.TracerProvider
}

func (*registerableProvider) RegisterSpanProcessor(sdktrace.SpanProcessor)   {}
func (*registerableProvider) UnregisterSpanProcessor(sdktrace.SpanProcessor) {}

func newZpagesTelemetrySettings() component.TelemetrySettings {
	set := componenttest.NewNopTelemetrySettings()
	set.TracerProvider = &registerableProvider{set.TracerProvider}
	return set
}

func TestZPagesExtensionUsage(t *testing.T) {
	addr := testutil.GetAvailableLocalAddress(t)
	cfg := &Config{
		ServerConfig: confighttp.ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  addr,
				Transport: confignet.TransportTypeTCP,
			},
		},
	}

	zpagesExt := newServer(cfg, newZpagesTelemetrySettings(), component.NewDefaultBuildInfo())
	require.NotNil(t, zpagesExt)

	require.NoError(t, zpagesExt.Start(context.Background(), newZPagesHost()))
	t.Cleanup(func() { require.NoError(t, zpagesExt.Shutdown(context.Background())) })

	// Give a chance for the server goroutine to run.
	runtime.Gosched()

	client := &http.Client{}
	resp, err := client.Get("http://" + addr + "/debug/tracez")
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestZPagesExtensionBadAuthExtension(t *testing.T) {
	cfg := &Config{
		ServerConfig: confighttp.ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  "localhost:0",
				Transport: confignet.TransportTypeTCP,
			},
			Auth: configoptional.Some(confighttp.AuthConfig{
				Config: configauth.Config{
					AuthenticatorID: component.MustNewIDWithName("foo", "bar"),
				},
			}),
		},
	}
	zpagesExt := newServer(cfg, newZpagesTelemetrySettings(), component.NewDefaultBuildInfo())
	require.EqualError(t, zpagesExt.Start(context.Background(), componenttest.NewNopHost()), `failed to resolve authenticator "foo/bar": authenticator not found`)
}

func TestZPagesExtensionPortAlreadyInUse(t *testing.T) {
	endpoint := testutil.GetAvailableLocalAddress(t)
	ln, err := net.Listen("tcp", endpoint)
	require.NoError(t, err)
	defer ln.Close()

	cfg := &Config{
		ServerConfig: confighttp.ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  endpoint,
				Transport: confignet.TransportTypeTCP,
			},
		},
	}
	zpagesExt := newServer(cfg, newZpagesTelemetrySettings(), component.NewDefaultBuildInfo())
	require.NotNil(t, zpagesExt)

	require.Error(t, zpagesExt.Start(context.Background(), componenttest.NewNopHost()))
}

func TestZPagesMultipleStarts(t *testing.T) {
	cfg := &Config{
		ServerConfig: confighttp.ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  testutil.GetAvailableLocalAddress(t),
				Transport: confignet.TransportTypeTCP,
			},
		},
	}

	zpagesExt := newServer(cfg, newZpagesTelemetrySettings(), component.NewDefaultBuildInfo())
	require.NotNil(t, zpagesExt)

	require.NoError(t, zpagesExt.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, zpagesExt.Shutdown(context.Background())) })

	// Try to start it again, it will fail since it is on the same endpoint.
	require.Error(t, zpagesExt.Start(context.Background(), componenttest.NewNopHost()))
}

func TestZPagesMultipleShutdowns(t *testing.T) {
	cfg := &Config{
		ServerConfig: confighttp.ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  testutil.GetAvailableLocalAddress(t),
				Transport: confignet.TransportTypeTCP,
			},
		},
	}

	zpagesExt := newServer(cfg, newZpagesTelemetrySettings(), component.NewDefaultBuildInfo())
	require.NotNil(t, zpagesExt)

	require.NoError(t, zpagesExt.Start(context.Background(), componenttest.NewNopHost()))
	require.NoError(t, zpagesExt.Shutdown(context.Background()))
	require.NoError(t, zpagesExt.Shutdown(context.Background()))
}

func TestZPagesShutdownWithoutStart(t *testing.T) {
	cfg := &Config{
		ServerConfig: confighttp.ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  testutil.GetAvailableLocalAddress(t),
				Transport: confignet.TransportTypeTCP,
			},
		},
	}

	zpagesExt := newServer(cfg, newZpagesTelemetrySettings(), component.NewDefaultBuildInfo())
	require.NotNil(t, zpagesExt)

	require.NoError(t, zpagesExt.Shutdown(context.Background()))
}

func TestZPagesEnableExpvar(t *testing.T) {
	addr := testutil.GetAvailableLocalAddress(t)
	cfg := &Config{
		ServerConfig: confighttp.ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  addr,
				Transport: confignet.TransportTypeTCP,
			},
		},
		Expvar: ExpvarConfig{
			Enabled: true,
		},
	}

	zpagesExt := newServer(cfg, newZpagesTelemetrySettings(), component.NewDefaultBuildInfo())
	require.NotNil(t, zpagesExt)

	require.NoError(t, zpagesExt.Start(context.Background(), newZPagesHost()))
	t.Cleanup(func() { require.NoError(t, zpagesExt.Shutdown(context.Background())) })

	// Give a chance for the server goroutine to run.
	runtime.Gosched()

	client := &http.Client{}
	resp, err := client.Get("http://" + addr + "/debug/expvarz")
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestZPagesSupportBundle(t *testing.T) {
	addr := testutil.GetAvailableLocalAddress(t)
	cfg := &Config{
		ServerConfig: confighttp.ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  addr,
				Transport: confignet.TransportTypeTCP,
			},
		},
		SupportBundle: configoptional.Some(SupportBundleConfig{
			ArchiveName: "my-bundle",
			Gatherers:   defaultGatherers(),
		}),
	}
	set := newZpagesTelemetrySettings()
	set.Resource.Attributes().PutStr("service.instance.id", "instance-1")
	buildInfo := component.BuildInfo{Command: "otelcol", Description: "test collector", Version: "1.2.3"}

	zpagesExt := newServer(cfg, set, buildInfo)
	require.NoError(t, zpagesExt.Start(context.Background(), newZPagesHost()))
	t.Cleanup(func() { require.NoError(t, zpagesExt.Shutdown(context.Background())) })

	resp, err := http.Get("http://" + addr + "/debug/v1/supportbundle")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	require.NoError(t, err)
	assert.Regexp(t, `^my-bundle-\d{8}T\d{6}Z\.zip$`, params["filename"])
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	require.NoError(t, err)
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	assert.ElementsMatch(t, []string{
		"my-bundle/manifest.yaml",
		"my-bundle/pprof/heap.pprof",
		"my-bundle/pprof/goroutine.pprof",
		"my-bundle/feature_gates.yaml",
		"my-bundle/build_info.txt",
	}, names)

	manifest := readZipFile(t, zr, "my-bundle/manifest.yaml")
	assert.Contains(t, manifest, "version: 1.2.3")
	assert.Contains(t, manifest, "service.instance.id: instance-1")
	assert.NotContains(t, manifest, "skipped:")
}

func readZipFile(t *testing.T, zr *zip.Reader, name string) string {
	t.Helper()
	rc, err := zr.Open(name)
	require.NoError(t, err)
	defer rc.Close()
	content, err := io.ReadAll(rc)
	require.NoError(t, err)
	return string(content)
}

func TestZPagesSupportBundleDisabled(t *testing.T) {
	addr := testutil.GetAvailableLocalAddress(t)
	cfg := createDefaultConfig().(*Config)
	cfg.ServerConfig.NetAddr.Endpoint = addr

	zpagesExt := newServer(cfg, newZpagesTelemetrySettings(), component.NewDefaultBuildInfo())
	require.NoError(t, zpagesExt.Start(context.Background(), newZPagesHost()))
	t.Cleanup(func() { require.NoError(t, zpagesExt.Shutdown(context.Background())) })

	resp, err := http.Get("http://" + addr + "/debug/v1/supportbundle")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestArchiveName(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		command    string
		want       string
	}{
		{name: "configured", configured: "my-bundle", command: "otelcontribcol", want: "my-bundle"},
		{name: "from command", command: "otelcontribcol", want: "otelcontribcol-support-bundle"},
		{name: "no command", want: "otel-support-bundle"},
		{name: "unsafe command", command: "../bad", want: "otel-support-bundle"},
		{name: "command with space", command: "otel col", want: "otel-support-bundle"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, archiveName(tt.configured, tt.command))
		})
	}
}

type countingRegisterableProvider struct {
	trace.TracerProvider
	registered   int
	unregistered int
}

func (p *countingRegisterableProvider) RegisterSpanProcessor(sdktrace.SpanProcessor) {
	p.registered++
}

func (p *countingRegisterableProvider) UnregisterSpanProcessor(sdktrace.SpanProcessor) {
	p.unregistered++
}

type wrappedTracerProvider struct {
	trace.TracerProvider
	inner trace.TracerProvider
}

func (w *wrappedTracerProvider) Unwrap() trace.TracerProvider {
	return w.inner
}

func TestZPagesWrappedTracerProviderLifecycle(t *testing.T) {
	for _, layers := range []int{1, 2} {
		t.Run(string(rune('0'+layers))+"_layer", func(t *testing.T) {
			spy := &countingRegisterableProvider{
				TracerProvider: componenttest.NewNopTelemetrySettings().TracerProvider,
			}
			var tp trace.TracerProvider = spy
			for range layers {
				tp = &wrappedTracerProvider{
					TracerProvider: spy.TracerProvider,
					inner:          tp,
				}
			}

			set := componenttest.NewNopTelemetrySettings()
			set.TracerProvider = tp
			cfg := &Config{
				ServerConfig: confighttp.ServerConfig{
					NetAddr: confignet.AddrConfig{
						Endpoint:  testutil.GetAvailableLocalAddress(t),
						Transport: confignet.TransportTypeTCP,
					},
				},
			}

			zpagesExt := newServer(cfg, set, component.NewDefaultBuildInfo())
			require.NotNil(t, zpagesExt)

			require.NoError(t, zpagesExt.Start(context.Background(), newZPagesHost()))
			assert.Equal(t, 1, spy.registered)
			assert.Equal(t, 0, spy.unregistered)

			require.NoError(t, zpagesExt.Shutdown(context.Background()))
			assert.Equal(t, 1, spy.registered)
			assert.Equal(t, 1, spy.unregistered)
		})
	}
}

func TestZPagesNilUnwrapTracerProvider(t *testing.T) {
	nop := componenttest.NewNopTelemetrySettings()
	set := nop
	set.TracerProvider = &wrappedTracerProvider{
		TracerProvider: nop.TracerProvider,
		inner:          nil,
	}
	cfg := &Config{
		ServerConfig: confighttp.ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  testutil.GetAvailableLocalAddress(t),
				Transport: confignet.TransportTypeTCP,
			},
		},
	}

	zpagesExt := newServer(cfg, set, component.NewDefaultBuildInfo())
	require.NotNil(t, zpagesExt)
	require.NoError(t, zpagesExt.Start(context.Background(), newZPagesHost()))
	require.NoError(t, zpagesExt.Shutdown(context.Background()))
}
