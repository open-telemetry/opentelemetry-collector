// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlphttpexporter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	spb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/exporter/otlphttpexporter/internal/metadata"
	"go.opentelemetry.io/collector/internal/statusutil"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
	"go.opentelemetry.io/collector/pdata/pprofile"
	"go.opentelemetry.io/collector/pdata/pprofile/pprofileotlp"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pdata/ptrace/ptraceotlp"
)

const (
	tracesTelemetryType   = "traces"
	metricsTelemetryType  = "metrics"
	logsTelemetryType     = "logs"
	profilesTelemetryType = "profiles"
)

type responseSerializer interface {
	MarshalJSON() ([]byte, error)
	MarshalProto() ([]byte, error)
}

type responseSerializerProvider = func() responseSerializer

func provideTracesResponseSerializer() responseSerializer {
	response := ptraceotlp.NewExportResponse()
	partial := response.PartialSuccess()
	partial.SetErrorMessage("hello")
	partial.SetRejectedSpans(1)
	return response
}

func provideMetricsResponseSerializer() responseSerializer {
	response := pmetricotlp.NewExportResponse()
	partial := response.PartialSuccess()
	partial.SetErrorMessage("hello")
	partial.SetRejectedDataPoints(1)
	return response
}

func provideLogsResponseSerializer() responseSerializer {
	response := plogotlp.NewExportResponse()
	partial := response.PartialSuccess()
	partial.SetErrorMessage("hello")
	partial.SetRejectedLogRecords(1)
	return response
}

func provideProfilesResponseSerializer() responseSerializer {
	response := pprofileotlp.NewExportResponse()
	partial := response.PartialSuccess()
	partial.SetErrorMessage("hello")
	partial.SetRejectedProfiles(1)
	return response
}

func TestErrorResponses(t *testing.T) {
	errMsgPrefix := func(srv *httptest.Server) string {
		return fmt.Sprintf("error exporting items, request to %s responded with HTTP Status Code ", srv.URL)
	}

	tests := []struct {
		name           string
		responseStatus int
		responseBody   *status.Status
		checkErr       func(t *testing.T, err error, srv *httptest.Server)
		headers        map[string]string
	}{
		{
			name:           "400",
			responseStatus: http.StatusBadRequest,
			responseBody:   status.New(codes.InvalidArgument, "Bad field"),
			checkErr: func(t *testing.T, err error, _ *httptest.Server) {
				assert.True(t, consumererror.IsPermanent(err))
			},
		},
		{
			name:           "402",
			responseStatus: http.StatusPaymentRequired,
			responseBody:   status.New(codes.InvalidArgument, "Bad field"),
			checkErr: func(t *testing.T, err error, _ *httptest.Server) {
				assert.True(t, consumererror.IsPermanent(err))
			},
		},
		{
			name:           "404",
			responseStatus: http.StatusNotFound,
			responseBody:   status.New(codes.InvalidArgument, "Bad field"),
			checkErr: func(t *testing.T, err error, _ *httptest.Server) {
				assert.True(t, consumererror.IsPermanent(err))
			},
		},
		{
			name:           "405",
			responseStatus: http.StatusMethodNotAllowed,
			responseBody:   status.New(codes.InvalidArgument, "Bad field"),
			checkErr: func(t *testing.T, err error, _ *httptest.Server) {
				assert.True(t, consumererror.IsPermanent(err))
			},
		},
		{
			name:           "413",
			responseStatus: http.StatusRequestEntityTooLarge,
			responseBody:   status.New(codes.InvalidArgument, "Bad field"),
			checkErr: func(t *testing.T, err error, _ *httptest.Server) {
				assert.True(t, consumererror.IsPermanent(err))
			},
		},
		{
			name:           "414",
			responseStatus: http.StatusRequestURITooLong,
			responseBody:   status.New(codes.InvalidArgument, "Bad field"),
			checkErr: func(t *testing.T, err error, _ *httptest.Server) {
				assert.True(t, consumererror.IsPermanent(err))
			},
		},
		{
			name:           "431",
			responseStatus: http.StatusRequestHeaderFieldsTooLarge,
			responseBody:   status.New(codes.InvalidArgument, "Bad field"),
			checkErr: func(t *testing.T, err error, _ *httptest.Server) {
				assert.True(t, consumererror.IsPermanent(err))
			},
		},
		{
			name:           "429",
			responseStatus: http.StatusTooManyRequests,
			responseBody:   status.New(codes.ResourceExhausted, "Quota exceeded"),
			checkErr: func(t *testing.T, err error, srv *httptest.Server) {
				require.EqualError(t, err, status.New(codes.ResourceExhausted, errMsgPrefix(srv)+"429, Message=Quota exceeded, Details=[]").String())
			},
		},
		{
			name:           "429-Retry-After",
			responseStatus: http.StatusTooManyRequests,
			responseBody:   status.New(codes.InvalidArgument, "Quota exceeded"),
			headers:        map[string]string{"Retry-After": "Mon, 09 Feb 2025 15:04:05 GMT"},
			checkErr: func(t *testing.T, err error, srv *httptest.Server) {
				// Cannot test for the delay part since it depends on now. Check first part (which has a negative duration) and last part:
				require.ErrorContains(t, err, "Throttle (-")
				require.ErrorContains(t, err, "), error: "+status.New(codes.ResourceExhausted, errMsgPrefix(srv)+"429, Message=Quota exceeded, Details=[]").String())
			},
		},
		{
			name:           "429-Retry-After-Malformed",
			responseStatus: http.StatusTooManyRequests,
			responseBody:   status.New(codes.InvalidArgument, "Quota exceeded"),
			headers:        map[string]string{"Retry-After": "Malformed"},
			checkErr: func(t *testing.T, err error, srv *httptest.Server) {
				// Cannot test for the delay part since it depends on now. Check first part (which has a negative duration) and last part:
				require.EqualError(t, err, status.New(codes.ResourceExhausted, errMsgPrefix(srv)+"429, Message=Quota exceeded, Details=[]").String())
			},
		},
		{
			name:           "500",
			responseStatus: http.StatusInternalServerError,
			responseBody:   status.New(codes.InvalidArgument, "Internal server error"),
			checkErr: func(t *testing.T, err error, _ *httptest.Server) {
				assert.True(t, consumererror.IsPermanent(err))
			},
		},
		{
			name:           "502",
			responseStatus: http.StatusBadGateway,
			responseBody:   status.New(codes.InvalidArgument, "Bad gateway"),
			checkErr: func(t *testing.T, err error, srv *httptest.Server) {
				require.EqualError(t, err, status.New(codes.Unavailable, errMsgPrefix(srv)+"502, Message=Bad gateway, Details=[]").String())
			},
		},
		{
			name:           "503",
			responseStatus: http.StatusServiceUnavailable,
			responseBody:   status.New(codes.InvalidArgument, "Server overloaded"),
			checkErr: func(t *testing.T, err error, srv *httptest.Server) {
				require.EqualError(t, err, status.New(codes.Unavailable, errMsgPrefix(srv)+"503, Message=Server overloaded, Details=[]").String())
			},
		},
		{
			name:           "503-Retry-After",
			responseStatus: http.StatusServiceUnavailable,
			responseBody:   status.New(codes.InvalidArgument, "Server overloaded"),
			headers:        map[string]string{"Retry-After": "30"},
			checkErr: func(t *testing.T, err error, srv *httptest.Server) {
				require.EqualError(t, err, exporterhelper.NewThrottleRetry(
					status.New(codes.Unavailable, errMsgPrefix(srv)+"503, Message=Server overloaded, Details=[]").Err(),
					time.Duration(30)*time.Second,
				).Error())
			},
		},
		{
			name:           "504",
			responseStatus: http.StatusGatewayTimeout,
			responseBody:   status.New(codes.InvalidArgument, "Gateway timeout"),
			checkErr: func(t *testing.T, err error, srv *httptest.Server) {
				require.EqualError(t, err, status.New(codes.Unavailable, errMsgPrefix(srv)+"504, Message=Gateway timeout, Details=[]").String())
			},
		},
		{
			name:           "Bad response payload",
			responseStatus: http.StatusServiceUnavailable,
			responseBody:   status.New(codes.InvalidArgument, strings.Repeat("a", defaultMaxResponseBodySize+1)),
			checkErr: func(t *testing.T, err error, srv *httptest.Server) {
				require.EqualError(t, err, status.New(codes.Unavailable, errMsgPrefix(srv)+"503").String())
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			srv := createBackend("/v1/traces", func(writer http.ResponseWriter, _ *http.Request) {
				for k, v := range test.headers {
					writer.Header().Add(k, v)
				}
				writer.WriteHeader(test.responseStatus)
				if test.responseBody != nil {
					msg, err := proto.Marshal(test.responseBody.Proto())
					assert.NoError(t, err)
					_, err = writer.Write(msg)
					assert.NoError(t, err)
				}
			})
			defer srv.Close()

			cfg := &Config{
				Encoding:       EncodingProto,
				TracesEndpoint: srv.URL + "/v1/traces",
				ClientConfig: confighttp.ClientConfig{ResponseBody: configoptional.Some(confighttp.ResponseBody{
					MaxSize: defaultMaxResponseBodySize,
				})},
				// Create without QueueConfig and RetryConfig so that ConsumeTraces
				// returns the errors that we want to check immediately.
			}
			exp, err := createTraces(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg)
			require.NoError(t, err)

			// start the exporter
			err = exp.Start(context.Background(), componenttest.NewNopHost())
			require.NoError(t, err)
			t.Cleanup(func() {
				require.NoError(t, exp.Shutdown(context.Background()))
			})

			// generate traces
			traces := ptrace.NewTraces()
			err = exp.ConsumeTraces(context.Background(), traces)
			require.Error(t, err)
			test.checkErr(t, err, srv)
		})
	}
}

func TestErrorResponseInvalidResponseBody(t *testing.T) {
	resp := &http.Response{
		StatusCode:    http.StatusBadRequest,
		Body:          io.NopCloser(badReader{}),
		ContentLength: 100,
	}
	assert.Nil(t, readResponseStatus(resp))
}

func TestUserAgent(t *testing.T) {
	set := exportertest.NewNopSettings(metadata.Type)
	set.BuildInfo.Description = "Collector"
	set.BuildInfo.Version = "1.2.3test"

	tests := []struct {
		name       string
		headers    configopaque.MapList
		expectedUA string
	}{
		{
			name:       "default_user_agent",
			expectedUA: "Collector/1.2.3test",
		},
		{
			name:       "custom_user_agent",
			headers:    configopaque.MapList{{Name: "User-Agent", Value: "My Custom Agent"}},
			expectedUA: "My Custom Agent",
		},
		{
			name:       "custom_user_agent_lowercase",
			headers:    configopaque.MapList{{Name: "user-agent", Value: "My Custom Agent"}},
			expectedUA: "My Custom Agent",
		},
	}

	t.Run("traces", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				srv := createBackend("/v1/traces", func(writer http.ResponseWriter, request *http.Request) {
					assert.Contains(t, request.Header.Get("user-agent"), tt.expectedUA)
					writer.WriteHeader(http.StatusOK)
				})
				defer srv.Close()

				cfg := &Config{
					Encoding:       EncodingProto,
					TracesEndpoint: srv.URL + "/v1/traces",
					ClientConfig: confighttp.ClientConfig{
						Headers: tt.headers,
					},
				}
				exp, err := createTraces(context.Background(), set, cfg)
				require.NoError(t, err)

				// start the exporter
				err = exp.Start(context.Background(), componenttest.NewNopHost())
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, exp.Shutdown(context.Background()))
				})

				// generate data
				traces := ptrace.NewTraces()
				err = exp.ConsumeTraces(context.Background(), traces)
				require.NoError(t, err)
			})
		}
	})

	t.Run("metrics", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				srv := createBackend("/v1/metrics", func(writer http.ResponseWriter, request *http.Request) {
					assert.Contains(t, request.Header.Get("user-agent"), tt.expectedUA)
					writer.WriteHeader(http.StatusOK)
				})
				defer srv.Close()

				cfg := &Config{
					Encoding:        EncodingProto,
					MetricsEndpoint: srv.URL + "/v1/metrics",
					ClientConfig: confighttp.ClientConfig{
						Headers: tt.headers,
					},
				}
				exp, err := createMetrics(context.Background(), set, cfg)
				require.NoError(t, err)

				// start the exporter
				err = exp.Start(context.Background(), componenttest.NewNopHost())
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, exp.Shutdown(context.Background()))
				})

				// generate data
				metrics := pmetric.NewMetrics()
				err = exp.ConsumeMetrics(context.Background(), metrics)
				require.NoError(t, err)
			})
		}
	})

	t.Run("logs", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				srv := createBackend("/v1/logs", func(writer http.ResponseWriter, request *http.Request) {
					assert.Contains(t, request.Header.Get("user-agent"), tt.expectedUA)
					writer.WriteHeader(http.StatusOK)
				})
				defer srv.Close()

				cfg := &Config{
					Encoding:     EncodingProto,
					LogsEndpoint: srv.URL + "/v1/logs",
					ClientConfig: confighttp.ClientConfig{
						Headers: tt.headers,
					},
				}
				exp, err := createLogs(context.Background(), set, cfg)
				require.NoError(t, err)

				// start the exporter
				err = exp.Start(context.Background(), componenttest.NewNopHost())
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, exp.Shutdown(context.Background()))
				})

				// generate data
				logs := plog.NewLogs()
				err = exp.ConsumeLogs(context.Background(), logs)
				require.NoError(t, err)

				srv.Close()
			})
		}
	})

	t.Run("profiles", func(t *testing.T) {
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				srv := createBackend("/v1development/profiles", func(writer http.ResponseWriter, request *http.Request) {
					assert.Contains(t, request.Header.Get("user-agent"), test.expectedUA)
					writer.WriteHeader(http.StatusOK)
				})
				defer srv.Close()

				cfg := &Config{
					Encoding: EncodingProto,
					ClientConfig: confighttp.ClientConfig{
						Endpoint: srv.URL,
						Headers:  test.headers,
					},
				}
				exp, err := createProfiles(context.Background(), set, cfg)
				require.NoError(t, err)

				// start the exporter
				err = exp.Start(context.Background(), componenttest.NewNopHost())
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, exp.Shutdown(context.Background()))
				})

				// generate data
				profiles := pprofile.NewProfiles()
				err = exp.ConsumeProfiles(context.Background(), profiles)
				require.NoError(t, err)
			})
		}
	})
}

func TestPartialSuccessInvalidBody(t *testing.T) {
	cfg := createDefaultExporterConfig()
	set := exportertest.NewNopSettings(metadata.Type)
	exp, err := newExporter(cfg, set)
	require.NoError(t, err)
	invalidBodyCases := []struct {
		telemetryType string
		handler       partialSuccessHandler
	}{
		{
			telemetryType: "traces",
			handler:       exp.tracesPartialSuccessHandler,
		},
		{
			telemetryType: "metrics",
			handler:       exp.metricsPartialSuccessHandler,
		},
		{
			telemetryType: "logs",
			handler:       exp.logsPartialSuccessHandler,
		},
		{
			telemetryType: "profiles",
			handler:       exp.profilesPartialSuccessHandler,
		},
	}
	for _, tt := range invalidBodyCases {
		t.Run("Invalid response body_"+tt.telemetryType, func(t *testing.T) {
			err := tt.handler([]byte{1}, "application/x-protobuf")
			assert.ErrorContains(t, err, "error parsing protobuf response:")
		})
	}
}

func TestPartialSuccessUnsupportedContentType(t *testing.T) {
	cfg := createDefaultExporterConfig()
	set := exportertest.NewNopSettings(metadata.Type)
	exp, err := newExporter(cfg, set)
	require.NoError(t, err)
	unsupportedContentTypeCases := []struct {
		contentType string
	}{
		{
			contentType: "text/plain",
		},
		{
			contentType: "application/octet-stream",
		},
	}
	for _, telemetryType := range []string{"logs", "metrics", "traces", "profiles"} {
		for _, tt := range unsupportedContentTypeCases {
			t.Run("Unsupported content type "+tt.contentType+" "+telemetryType, func(t *testing.T) {
				var handler func(b []byte, contentType string) error
				switch telemetryType {
				case "logs":
					handler = exp.logsPartialSuccessHandler
				case "metrics":
					handler = exp.metricsPartialSuccessHandler
				case "traces":
					handler = exp.tracesPartialSuccessHandler
				case "profiles":
					handler = exp.profilesPartialSuccessHandler
				default:
					panic(telemetryType)
				}
				exportResponse := ptraceotlp.NewExportResponse()
				exportResponse.PartialSuccess().SetErrorMessage("foo")
				exportResponse.PartialSuccess().SetRejectedSpans(42)
				b, err := exportResponse.MarshalProto()
				require.NoError(t, err)
				err = handler(b, tt.contentType)
				assert.NoError(t, err)
			})
		}
	}
}

func TestPartialSuccess_logs(t *testing.T) {
	srv := createBackend("/v1/logs", func(writer http.ResponseWriter, _ *http.Request) {
		response := plogotlp.NewExportResponse()
		partial := response.PartialSuccess()
		partial.SetErrorMessage("hello")
		partial.SetRejectedLogRecords(1)
		b, err := response.MarshalProto()
		assert.NoError(t, err)
		writer.Header().Set("Content-Type", "application/x-protobuf")
		_, err = writer.Write(b)
		assert.NoError(t, err)
	})
	defer srv.Close()

	cfg := &Config{
		Encoding:     EncodingProto,
		LogsEndpoint: srv.URL + "/v1/logs",
		ClientConfig: confighttp.ClientConfig{},
	}
	set := exportertest.NewNopSettings(metadata.Type)

	logger, observed := observer.New(zap.DebugLevel)
	set.Logger = zap.New(logger)

	exp, err := createLogs(context.Background(), set, cfg)
	require.NoError(t, err)

	// start the exporter
	err = exp.Start(context.Background(), componenttest.NewNopHost())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, exp.Shutdown(context.Background()))
	})

	// generate data
	logs := plog.NewLogs()
	err = exp.ConsumeLogs(context.Background(), logs)
	require.NoError(t, err)
	require.Len(t, observed.FilterLevelExact(zap.WarnLevel).All(), 1)
	require.Contains(t, observed.FilterLevelExact(zap.WarnLevel).All()[0].Message, "Partial success")
}

func TestPartialResponse_missingHeaderButHasBody(t *testing.T) {
	cfg := createDefaultExporterConfig()
	set := exportertest.NewNopSettings(metadata.Type)
	exp, err := newExporter(cfg, set)
	require.NoError(t, err)

	contentTypes := []struct {
		contentType string
	}{
		{contentType: protobufContentType},
		{contentType: jsonContentType},
	}

	telemetryTypes := []struct {
		telemetryType string
		handler       partialSuccessHandler
		serializer    responseSerializerProvider
	}{
		{
			telemetryType: tracesTelemetryType,
			handler:       exp.tracesPartialSuccessHandler,
			serializer:    provideTracesResponseSerializer,
		},
		{
			telemetryType: metricsTelemetryType,
			handler:       exp.metricsPartialSuccessHandler,
			serializer:    provideMetricsResponseSerializer,
		},
		{
			telemetryType: logsTelemetryType,
			handler:       exp.logsPartialSuccessHandler,
			serializer:    provideLogsResponseSerializer,
		},
		{
			telemetryType: profilesTelemetryType,
			handler:       exp.profilesPartialSuccessHandler,
			serializer:    provideProfilesResponseSerializer,
		},
	}

	for _, ct := range contentTypes {
		for _, tt := range telemetryTypes {
			t.Run(tt.telemetryType+" "+ct.contentType, func(t *testing.T) {
				serializer := tt.serializer()

				var data []byte
				var err error

				switch ct.contentType {
				case jsonContentType:
					data, err = serializer.MarshalJSON()
				case protobufContentType:
					data, err = serializer.MarshalProto()
				default:
					require.Failf(t, "unsupported content type: %s", ct.contentType)
				}
				require.NoError(t, err)

				resp := &http.Response{
					// `-1` indicates a missing Content-Length header in the Go http standard library
					ContentLength: -1,
					Body:          io.NopCloser(bytes.NewReader(data)),
					Header: map[string][]string{
						"Content-Type": {ct.contentType},
					},
				}
				err = handlePartialSuccessResponse(resp, tt.handler)
				assert.NoError(t, err)
			})
		}
	}
}

func TestPartialResponse_missingHeaderAndBody(t *testing.T) {
	cfg := createDefaultExporterConfig()
	set := exportertest.NewNopSettings(metadata.Type)
	exp, err := newExporter(cfg, set)
	require.NoError(t, err)

	contentTypes := []struct {
		contentType string
	}{
		{contentType: protobufContentType},
		{contentType: jsonContentType},
	}

	telemetryTypes := []struct {
		telemetryType string
		handler       partialSuccessHandler
	}{
		{
			telemetryType: tracesTelemetryType,
			handler:       exp.tracesPartialSuccessHandler,
		},
		{
			telemetryType: metricsTelemetryType,
			handler:       exp.metricsPartialSuccessHandler,
		},
		{
			telemetryType: logsTelemetryType,
			handler:       exp.logsPartialSuccessHandler,
		},
		{
			telemetryType: profilesTelemetryType,
			handler:       exp.profilesPartialSuccessHandler,
		},
	}

	for _, ct := range contentTypes {
		for _, tt := range telemetryTypes {
			t.Run(tt.telemetryType+" "+ct.contentType, func(t *testing.T) {
				resp := &http.Response{
					// `-1` indicates a missing Content-Length header in the Go http standard library
					ContentLength: -1,
					Body:          io.NopCloser(bytes.NewReader([]byte{})),
					Header: map[string][]string{
						"Content-Type": {ct.contentType},
					},
				}
				err = handlePartialSuccessResponse(resp, tt.handler)
				assert.NoError(t, err)
			})
		}
	}
}

func TestPartialResponse_nonErrUnexpectedEOFError(t *testing.T) {
	cfg := createDefaultExporterConfig()
	set := exportertest.NewNopSettings(metadata.Type)
	exp, err := newExporter(cfg, set)
	require.NoError(t, err)

	resp := &http.Response{
		// `-1` indicates a missing Content-Length header in the Go http standard library
		ContentLength: -1,
		Body:          io.NopCloser(badReader{}),
	}
	err = handlePartialSuccessResponse(resp, exp.tracesPartialSuccessHandler)
	assert.Error(t, err)
}

func TestPartialSuccess_shortContentLengthHeader(t *testing.T) {
	cfg := createDefaultExporterConfig()
	set := exportertest.NewNopSettings(metadata.Type)
	exp, err := newExporter(cfg, set)
	require.NoError(t, err)

	contentTypes := []struct {
		contentType string
	}{
		{contentType: protobufContentType},
		{contentType: jsonContentType},
	}

	telemetryTypes := []struct {
		telemetryType string
		handler       partialSuccessHandler
		serializer    responseSerializerProvider
	}{
		{
			telemetryType: tracesTelemetryType,
			handler:       exp.tracesPartialSuccessHandler,
			serializer:    provideTracesResponseSerializer,
		},
		{
			telemetryType: metricsTelemetryType,
			handler:       exp.metricsPartialSuccessHandler,
			serializer:    provideMetricsResponseSerializer,
		},
		{
			telemetryType: logsTelemetryType,
			handler:       exp.logsPartialSuccessHandler,
			serializer:    provideLogsResponseSerializer,
		},
		{
			telemetryType: profilesTelemetryType,
			handler:       exp.profilesPartialSuccessHandler,
			serializer:    provideProfilesResponseSerializer,
		},
	}

	for _, ct := range contentTypes {
		for _, tt := range telemetryTypes {
			t.Run(tt.telemetryType+" "+ct.contentType, func(t *testing.T) {
				serializer := tt.serializer()

				var data []byte
				var err error

				switch ct.contentType {
				case jsonContentType:
					data, err = serializer.MarshalJSON()
				case protobufContentType:
					data, err = serializer.MarshalProto()
				default:
					require.Failf(t, "unsupported content type: %s", ct.contentType)
				}
				require.NoError(t, err)

				resp := &http.Response{
					ContentLength: 3,
					Body:          io.NopCloser(bytes.NewReader(data)),
					Header: map[string][]string{
						"Content-Type": {ct.contentType},
					},
				}
				// For short content-length, a real error happens.
				err = handlePartialSuccessResponse(resp, tt.handler)
				assert.Error(t, err)
			})
		}
	}
}

func TestPartialSuccess_longContentLengthHeader(t *testing.T) {
	contentTypes := []struct {
		contentType string
	}{
		{contentType: protobufContentType},
		{contentType: jsonContentType},
	}

	telemetryTypes := []struct {
		telemetryType string
		serializer    responseSerializerProvider
	}{
		{
			telemetryType: tracesTelemetryType,
			serializer:    provideTracesResponseSerializer,
		},
		{
			telemetryType: metricsTelemetryType,
			serializer:    provideMetricsResponseSerializer,
		},
		{
			telemetryType: logsTelemetryType,
			serializer:    provideLogsResponseSerializer,
		},
		{
			telemetryType: profilesTelemetryType,
			serializer:    provideProfilesResponseSerializer,
		},
	}

	for _, ct := range contentTypes {
		for _, tt := range telemetryTypes {
			t.Run(tt.telemetryType+" "+ct.contentType, func(t *testing.T) {
				cfg := createDefaultExporterConfig()
				set := exportertest.NewNopSettings(metadata.Type)
				logger, observed := observer.New(zap.DebugLevel)
				set.Logger = zap.New(logger)
				exp, err := newExporter(cfg, set)
				require.NoError(t, err)

				serializer := tt.serializer()

				var handler partialSuccessHandler

				switch tt.telemetryType {
				case tracesTelemetryType:
					handler = exp.tracesPartialSuccessHandler
				case metricsTelemetryType:
					handler = exp.metricsPartialSuccessHandler
				case logsTelemetryType:
					handler = exp.logsPartialSuccessHandler
				case profilesTelemetryType:
					handler = exp.profilesPartialSuccessHandler
				default:
					require.Failf(t, "unsupported telemetry type: %s", ct.contentType)
				}

				var data []byte

				switch ct.contentType {
				case jsonContentType:
					data, err = serializer.MarshalJSON()
				case protobufContentType:
					data, err = serializer.MarshalProto()
				default:
					require.Failf(t, "unsupported content type: %s", ct.contentType)
				}
				require.NoError(t, err)

				resp := &http.Response{
					ContentLength: 4096,
					Body:          io.NopCloser(bytes.NewReader(data)),
					Header: map[string][]string{
						"Content-Type": {ct.contentType},
					},
				}
				// No real error happens for long content length, so the partial
				// success is handled as success with a warning.
				err = handlePartialSuccessResponse(resp, handler)
				require.NoError(t, err)
				assert.Len(t, observed.FilterLevelExact(zap.WarnLevel).All(), 1)
				assert.Contains(t, observed.FilterLevelExact(zap.WarnLevel).All()[0].Message, "Partial success")
			})
		}
	}
}

func TestPartialSuccessInvalidResponseBody(t *testing.T) {
	cfg := createDefaultExporterConfig()
	set := exportertest.NewNopSettings(metadata.Type)
	exp, err := newExporter(cfg, set)
	require.NoError(t, err)

	resp := &http.Response{
		Body:          io.NopCloser(badReader{}),
		ContentLength: 100,
		Header: map[string][]string{
			"Content-Type": {protobufContentType},
		},
	}
	err = handlePartialSuccessResponse(resp, exp.tracesPartialSuccessHandler)
	assert.Error(t, err)
}

func TestPartialSuccess_traces(t *testing.T) {
	srv := createBackend("/v1/traces", func(writer http.ResponseWriter, _ *http.Request) {
		response := ptraceotlp.NewExportResponse()
		partial := response.PartialSuccess()
		partial.SetErrorMessage("hello")
		partial.SetRejectedSpans(1)
		bytes, err := response.MarshalProto()
		assert.NoError(t, err)
		writer.Header().Set("Content-Type", "application/x-protobuf")
		_, err = writer.Write(bytes)
		assert.NoError(t, err)
	})
	defer srv.Close()

	cfg := &Config{
		Encoding:       EncodingProto,
		TracesEndpoint: srv.URL + "/v1/traces",
		ClientConfig:   confighttp.ClientConfig{},
	}
	set := exportertest.NewNopSettings(metadata.Type)
	logger, observed := observer.New(zap.DebugLevel)
	set.Logger = zap.New(logger)
	exp, err := createTraces(context.Background(), set, cfg)
	require.NoError(t, err)

	// start the exporter
	err = exp.Start(context.Background(), componenttest.NewNopHost())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, exp.Shutdown(context.Background()))
	})

	// generate data
	traces := ptrace.NewTraces()
	err = exp.ConsumeTraces(context.Background(), traces)
	require.NoError(t, err)
	require.Len(t, observed.FilterLevelExact(zap.WarnLevel).All(), 1)
	require.Contains(t, observed.FilterLevelExact(zap.WarnLevel).All()[0].Message, "Partial success")
}

func TestPartialSuccess_metrics(t *testing.T) {
	srv := createBackend("/v1/metrics", func(writer http.ResponseWriter, _ *http.Request) {
		response := pmetricotlp.NewExportResponse()
		partial := response.PartialSuccess()
		partial.SetErrorMessage("hello")
		partial.SetRejectedDataPoints(1)
		bytes, err := response.MarshalProto()
		assert.NoError(t, err)
		writer.Header().Set("Content-Type", "application/x-protobuf")
		_, err = writer.Write(bytes)
		assert.NoError(t, err)
	})
	defer srv.Close()

	cfg := &Config{
		Encoding:        EncodingProto,
		MetricsEndpoint: srv.URL + "/v1/metrics",
		ClientConfig:    confighttp.ClientConfig{},
	}
	set := exportertest.NewNopSettings(metadata.Type)
	logger, observed := observer.New(zap.DebugLevel)
	set.Logger = zap.New(logger)
	exp, err := createMetrics(context.Background(), set, cfg)
	require.NoError(t, err)

	// start the exporter
	err = exp.Start(context.Background(), componenttest.NewNopHost())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, exp.Shutdown(context.Background()))
	})

	// generate data
	metrics := pmetric.NewMetrics()
	err = exp.ConsumeMetrics(context.Background(), metrics)
	require.NoError(t, err)
	require.Len(t, observed.FilterLevelExact(zap.WarnLevel).All(), 1)
	require.Contains(t, observed.FilterLevelExact(zap.WarnLevel).All()[0].Message, "Partial success")
}

func TestPartialSuccess_profiles(t *testing.T) {
	srv := createBackend("/v1development/profiles", func(writer http.ResponseWriter, _ *http.Request) {
		response := pprofileotlp.NewExportResponse()
		partial := response.PartialSuccess()
		partial.SetErrorMessage("hello")
		partial.SetRejectedProfiles(1)
		bytes, err := response.MarshalProto()
		assert.NoError(t, err)
		writer.Header().Set("Content-Type", "application/x-protobuf")
		_, err = writer.Write(bytes)
		assert.NoError(t, err)
	})
	defer srv.Close()

	cfg := &Config{
		Encoding: EncodingProto,
		ClientConfig: confighttp.ClientConfig{
			Endpoint: srv.URL,
		},
	}
	set := exportertest.NewNopSettings(metadata.Type)
	logger, observed := observer.New(zap.DebugLevel)
	set.Logger = zap.New(logger)
	exp, err := createProfiles(context.Background(), set, cfg)
	require.NoError(t, err)

	// start the exporter
	err = exp.Start(context.Background(), componenttest.NewNopHost())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, exp.Shutdown(context.Background()))
	})

	// generate data
	profiles := pprofile.NewProfiles()
	err = exp.ConsumeProfiles(context.Background(), profiles)
	require.NoError(t, err)
	require.Len(t, observed.FilterLevelExact(zap.WarnLevel).All(), 1)
	require.Contains(t, observed.FilterLevelExact(zap.WarnLevel).All()[0].Message, "Partial success")
}

func TestEncoding(t *testing.T) {
	set := exportertest.NewNopSettings(metadata.Type)
	set.BuildInfo.Description = "Collector"
	set.BuildInfo.Version = "1.2.3test"

	tests := []struct {
		name             string
		encoding         EncodingType
		expectedEncoding EncodingType
	}{
		{
			name:             "proto_encoding",
			encoding:         EncodingProto,
			expectedEncoding: "application/x-protobuf",
		},
		{
			name:             "json_encoding",
			encoding:         EncodingJSON,
			expectedEncoding: "application/json",
		},
	}

	t.Run("traces", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				srv := createBackend("/v1/traces", func(writer http.ResponseWriter, request *http.Request) {
					assert.Contains(t, request.Header.Get("content-type"), tt.expectedEncoding)
					writer.WriteHeader(http.StatusOK)
				})
				defer srv.Close()

				cfg := &Config{
					TracesEndpoint: srv.URL + "/v1/traces",
					Encoding:       tt.encoding,
				}
				exp, err := createTraces(context.Background(), set, cfg)
				require.NoError(t, err)

				// start the exporter
				err = exp.Start(context.Background(), componenttest.NewNopHost())
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, exp.Shutdown(context.Background()))
				})

				// generate data
				traces := ptrace.NewTraces()
				err = exp.ConsumeTraces(context.Background(), traces)
				require.NoError(t, err)
			})
		}
	})

	t.Run("metrics", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				srv := createBackend("/v1/metrics", func(writer http.ResponseWriter, request *http.Request) {
					assert.Contains(t, request.Header.Get("content-type"), tt.expectedEncoding)
					writer.WriteHeader(http.StatusOK)
				})
				defer srv.Close()

				cfg := &Config{
					MetricsEndpoint: srv.URL + "/v1/metrics",
					Encoding:        tt.encoding,
				}
				exp, err := createMetrics(context.Background(), set, cfg)
				require.NoError(t, err)

				// start the exporter
				err = exp.Start(context.Background(), componenttest.NewNopHost())
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, exp.Shutdown(context.Background()))
				})

				// generate data
				metrics := pmetric.NewMetrics()
				err = exp.ConsumeMetrics(context.Background(), metrics)
				require.NoError(t, err)
			})
		}
	})

	t.Run("logs", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				srv := createBackend("/v1/logs", func(writer http.ResponseWriter, request *http.Request) {
					assert.Contains(t, request.Header.Get("content-type"), tt.expectedEncoding)
					writer.WriteHeader(http.StatusOK)
				})
				defer srv.Close()

				cfg := &Config{
					LogsEndpoint: srv.URL + "/v1/logs",
					Encoding:     tt.encoding,
				}
				exp, err := createLogs(context.Background(), set, cfg)
				require.NoError(t, err)

				// start the exporter
				err = exp.Start(context.Background(), componenttest.NewNopHost())
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, exp.Shutdown(context.Background()))
				})

				// generate data
				logs := plog.NewLogs()
				err = exp.ConsumeLogs(context.Background(), logs)
				require.NoError(t, err)

				srv.Close()
			})
		}
	})

	t.Run("profiles", func(t *testing.T) {
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				srv := createBackend("/v1development/profiles", func(writer http.ResponseWriter, request *http.Request) {
					assert.Equal(t, []string{pprofileotlp.DevelopmentVersion}, request.Header.Values(pprofileotlp.DevelopmentVersionHeader))
					assert.Contains(t, request.Header.Get("content-type"), test.expectedEncoding)
					writer.WriteHeader(http.StatusOK)
				})
				defer srv.Close()

				version, err := strconv.Atoi(pprofileotlp.DevelopmentVersion)
				require.NoError(t, err)
				configuredVersion := configopaque.String(strconv.Itoa(version + 1))
				otherConfiguredVersion := configopaque.String(strconv.Itoa(version + 2))
				cfg := &Config{
					ClientConfig: confighttp.ClientConfig{
						Endpoint: srv.URL,
						Headers: configopaque.MapList{
							{Name: pprofileotlp.DevelopmentVersionHeader, Value: configuredVersion},
							{Name: "OTLP-Profiles-Development-Version", Value: otherConfiguredVersion},
						},
					},
					Encoding: test.encoding,
				}
				exp, err := createProfiles(context.Background(), set, cfg)
				require.NoError(t, err)
				assert.Equal(t, configuredVersion, cfg.ClientConfig.Headers[0].Value)
				assert.Equal(t, otherConfiguredVersion, cfg.ClientConfig.Headers[1].Value)

				// start the exporter
				err = exp.Start(context.Background(), componenttest.NewNopHost())
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, exp.Shutdown(context.Background()))
				})

				// generate data
				profiles := pprofile.NewProfiles()
				err = exp.ConsumeProfiles(context.Background(), profiles)
				require.NoError(t, err)
			})
		}
	})
}

func createBackend(endpoint string, handler func(writer http.ResponseWriter, request *http.Request)) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc(endpoint, handler)

	srv := httptest.NewServer(mux)

	return srv
}

type badReader struct{}

func (b badReader) Read([]byte) (int, error) {
	return 0, errors.New("Bad read")
}

type mockTransport struct {
	roundTripFunc func(req *http.Request) (*http.Response, error)
}

func (t *mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.roundTripFunc(req)
}

func TestSwitchingProtocolsResponseDoesNotBlock(t *testing.T) {
	// A 101 response turns resp.Body into the raw connection, which the client
	// timeout does not cover. The server answers 101 and then holds the
	// connection open without sending anything else.
	release := make(chan struct{})
	srv := createBackend("/v1/logs", func(writer http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(writer).Hijack()
		if !assert.NoError(t, err) {
			return
		}
		defer conn.Close()
		_, err = conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n"))
		assert.NoError(t, err)
		<-release
	})
	defer srv.Close()
	defer close(release)

	cfg := &Config{
		Encoding:     EncodingProto,
		LogsEndpoint: srv.URL + "/v1/logs",
		ClientConfig: confighttp.ClientConfig{Timeout: 100 * time.Millisecond},
		// Create without QueueConfig and RetryConfig so that ConsumeLogs
		// returns the error that we want to check immediately.
	}
	exp, err := createLogs(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg)
	require.NoError(t, err)

	// start the exporter
	err = exp.Start(context.Background(), componenttest.NewNopHost())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, exp.Shutdown(context.Background()))
	})

	done := make(chan error, 1)
	go func() { done <- exp.ConsumeLogs(context.Background(), plog.NewLogs()) }()
	select {
	case err = <-done:
		require.ErrorContains(t, err, "responded with HTTP Status Code 101")
		assert.True(t, consumererror.IsPermanent(err))
	case <-time.After(5 * time.Second):
		t.Fatal("export still blocked long after the client timeout expired")
	}
}

func TestExport_ErrorShowsModifiedURL(t *testing.T) {
	originalURL := "http://localhost:4318/v1/logs"
	modifiedURL := "https://actual-destination.example.com/v1/logs"

	transport := &mockTransport{
		roundTripFunc: func(req *http.Request) (*http.Response, error) {
			parsedModified, err := url.Parse(modifiedURL)
			require.NoError(t, err)
			req.URL = parsedModified

			return nil, errors.New("we need an error logged")
		},
	}

	client := &http.Client{Transport: transport}

	logger, _ := observer.New(zap.DebugLevel)
	exp := &baseExporter{
		client: client,
		logger: zap.New(logger),
		config: &Config{
			Encoding: EncodingProto,
		},
	}

	err := exp.export(context.Background(), originalURL, []byte("test data"), nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "https://actual-destination.example.com", "Error message should contain the modified destination host")
	assert.NotContains(t, err.Error(), "/v1/logs", "Error message should not contain the path")
	assert.NotContains(t, err.Error(), "localhost", "Error message should NOT contain the original placeholder URL")
}

func TestPartialSuccess_responseBodyTooLarge(t *testing.T) {
	srv := createBackend("/v1/metrics", func(writer http.ResponseWriter, _ *http.Request) {
		response := pmetricotlp.NewExportResponse()
		response.PartialSuccess().SetErrorMessage(strings.Repeat("x", 70000))
		response.PartialSuccess().SetRejectedDataPoints(1)
		b, _ := response.MarshalProto()

		writer.Header().Set("Content-Type", "application/x-protobuf")
		writer.Header().Set("Content-Length", strconv.Itoa(len(b)))
		_, err := writer.Write(b)
		assert.NoError(t, err)
	})
	defer srv.Close()

	cfg := &Config{
		Encoding:        EncodingProto,
		MetricsEndpoint: srv.URL + "/v1/metrics",
		ClientConfig: confighttp.ClientConfig{ResponseBody: configoptional.Some(confighttp.ResponseBody{
			MaxSize: defaultMaxResponseBodySize,
		})},
	}
	set := exportertest.NewNopSettings(metadata.Type)

	logger, observed := observer.New(zap.DebugLevel)
	set.Logger = zap.New(logger)

	exp, err := createMetrics(context.Background(), set, cfg)
	require.NoError(t, err)
	err = exp.Start(context.Background(), componenttest.NewNopHost())
	require.NoError(t, err)
	defer func() {
		require.NoError(t, exp.Shutdown(context.Background()))
	}()

	// The server accepted the data (200), so the export must succeed even
	// though the response body is too large to parse for partial-success
	// details.  A warning is logged instead of returning an error.
	err = exp.ConsumeMetrics(context.Background(), pmetric.NewMetrics())
	require.NoError(t, err)

	warnLogs := observed.FilterLevelExact(zap.WarnLevel).All()
	require.Len(t, warnLogs, 1)
	assert.Contains(t, warnLogs[0].Message, "partial-success details")
}

// TestExport_2xxBodyReadError verifies that a body-read failure on a 2xx
// response (e.g. HTTP/2 GOAWAY after headers) is treated as a successful
// export with a warning, not as a permanent error.  It uses a mockTransport
// returning a response whose Body.Read always fails, which exercises the
// readResponseBody error path — the exact path hit in #16389.
func TestExport_2xxBodyReadError(t *testing.T) {
	readErr := errors.New("http2: server sent GOAWAY and closed the connection")
	transport := &mockTransport{
		roundTripFunc: func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				Header:        http.Header{"Content-Type": []string{protobufContentType}},
				ContentLength: 100,
				Body:          io.NopCloser(iotest.ErrReader(readErr)),
			}, nil
		},
	}

	logger, observed := observer.New(zap.DebugLevel)
	exp := &baseExporter{
		client: &http.Client{Transport: transport},
		logger: zap.New(logger),
		config: &Config{Encoding: EncodingProto},
	}

	err := exp.export(context.Background(), "http://localhost:4318/v1/logs", nil, exp.logsPartialSuccessHandler)
	require.NoError(t, err)

	warnLogs := observed.FilterLevelExact(zap.WarnLevel).All()
	require.Len(t, warnLogs, 1)
	assert.Contains(t, warnLogs[0].Message, "partial-success details")
	assert.Contains(t, warnLogs[0].ContextMap()["error"], readErr.Error())
}

func TestExport_StatusErrorShowsResolvedURL(t *testing.T) {
	configuredURL := "http://endpoint.invalid/v1/logs"

	// A routing middleware that follows the RoundTripper contract clones the
	// request instead of mutating it, so only the response carries the
	// rewritten URL.
	cloneWithURL := func(rawURL string) func(*http.Request) *http.Request {
		return func(req *http.Request) *http.Request {
			resolved := req.Clone(req.Context())
			var err error
			resolved.URL, err = url.Parse(rawURL)
			require.NoError(t, err)
			return resolved
		}
	}

	// Built at runtime so gosec does not see a credential in a URL literal.
	withUserinfo, err := url.Parse("https://actual-destination.example.com/v1/logs")
	require.NoError(t, err)
	withUserinfo.User = url.UserPassword("user", "secret")

	tests := []struct {
		name         string
		respRequest  func(*http.Request) *http.Request
		wantContains string
		wantAbsent   []string
	}{
		{
			name:         "rewritten URL taken from the response request",
			respRequest:  cloneWithURL("https://actual-destination.example.com/v1/logs"),
			wantContains: "https://actual-destination.example.com",
			wantAbsent:   []string{"/v1/logs", configuredURL},
		},
		{
			name:         "userinfo in the rewritten URL is redacted",
			respRequest:  cloneWithURL(withUserinfo.String()),
			wantContains: "https://actual-destination.example.com",
			wantAbsent:   []string{"user", "secret", "/v1/logs", configuredURL},
		},
		{
			name:         "response without request falls back to the configured URL",
			respRequest:  func(*http.Request) *http.Request { return nil },
			wantContains: "http://endpoint.invalid",
		},
		{
			name:         "response request without URL falls back to the configured URL",
			respRequest:  func(*http.Request) *http.Request { return &http.Request{} },
			wantContains: "http://endpoint.invalid",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &mockTransport{
				roundTripFunc: func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusNotFound,
						Header:     make(http.Header),
						Body:       http.NoBody,
						Request:    tt.respRequest(req),
					}, nil
				},
			}

			logger, _ := observer.New(zap.DebugLevel)
			exp := &baseExporter{
				client: &http.Client{Transport: transport},
				logger: zap.New(logger),
				config: &Config{
					Encoding: EncodingProto,
				},
			}

			err := exp.export(context.Background(), configuredURL, []byte("test data"), nil)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantContains)
			for _, absent := range tt.wantAbsent {
				assert.NotContains(t, err.Error(), absent)
			}
		})
	}
}

func TestExport_RedactsURL(t *testing.T) {
	withSecrets := &url.URL{Scheme: "https", Host: "ingest.example.com:4318", Path: "/path-secret/v1/logs", RawQuery: "api_key=query-secret", Fragment: "frag-secret", User: url.UserPassword("alice", "pw-secret")}
	tests := []struct {
		name   string
		url    string
		want   string
		status bool
	}{
		{"transport", withSecrets.String(), "https://ingest.example.com:4318", false},
		{"status", withSecrets.String(), "https://ingest.example.com:4318", true},
		{"ipv6", "http://[::1]:4318/v1/traces", "http://[::1]:4318", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, observed := observer.New(zap.DebugLevel)
			exp := &baseExporter{
				client: &http.Client{Transport: &mockTransport{roundTripFunc: func(*http.Request) (*http.Response, error) {
					if tt.status {
						return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
					}
					return nil, errors.New("boom")
				}}},
				logger: zap.New(core), config: &Config{Encoding: EncodingProto},
			}
			err := exp.export(context.Background(), tt.url, []byte("x"), nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			require.Equal(t, 1, observed.Len())
			assert.Equal(t, tt.want, observed.All()[0].ContextMap()["url"])
			for _, secret := range []string{"alice", "pw-secret", "query-secret", "path-secret", "frag-secret", "/v1/"} {
				assert.NotContains(t, err.Error(), secret)
			}
		})
	}
}

func TestRedactURL(t *testing.T) {
	assert.Equal(t, "[REDACTED]", redactURL(nil))
	assert.Equal(t, "[REDACTED]", redactURL(&url.URL{Path: "/v1/logs"}))
	assert.Equal(t, "[REDACTED]", redactURL(&url.URL{Scheme: "localhost", Opaque: "4318/v1/traces"}))
}

type testSecretError struct {
	msg string
}

func (e *testSecretError) Error() string { return e.msg }

type testTimeoutError struct {
	msg string
}

func (e *testTimeoutError) Error() string { return e.msg }
func (e *testTimeoutError) Timeout() bool { return true }

func TestExport_RedactsWrappedTransportAndParseErrors(t *testing.T) {
	// Built with fmt.Sprintf so gosec does not flag a credential in a URL literal.
	targetURL := fmt.Sprintf("https://%s:%s@ingest.example.com:4318/path%%20secret/v1/logs?api_key=query%%20secret#frag-secret", "alice-secret", "pw-secret")
	secrets := []string{
		"alice-secret", "pw-secret",
		"path%20secret", "path secret", "path-secret",
		"query%20secret", "query secret",
		"frag-secret", "/v1/logs",
		"redir-user", "redir-pw", "redir-secret", "redir-tok",
		"oauth-user", "oauth-secret", "/oauth/token", "tok-secret",
	}

	newExp := func(fn func(*http.Request) (*http.Response, error)) *baseExporter {
		return &baseExporter{
			client: &http.Client{Transport: &mockTransport{roundTripFunc: fn}},
			logger: zap.NewNop(),
			config: &Config{Encoding: EncodingProto},
		}
	}

	assertNoSecrets := func(t *testing.T, err error) {
		t.Helper()
		for _, s := range secrets {
			assert.NotContains(t, err.Error(), s)
		}
	}

	t.Run("custom RoundTripper error with full URL", func(t *testing.T) {
		exp := newExp(func(req *http.Request) (*http.Response, error) {
			return nil, &testSecretError{msg: "dial failed for " + req.URL.String()}
		})
		err := exp.export(context.Background(), targetURL, []byte("x"), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "https://ingest.example.com:4318")
		assertNoSecrets(t, err)
		var se *testSecretError
		assert.NotErrorAs(t, err, &se)
	})

	t.Run("custom RoundTripper error with path or query only", func(t *testing.T) {
		cases := []struct {
			name string
			msg  func(*url.URL) string
		}{
			{"raw path", func(u *url.URL) string { return "rejected " + u.EscapedPath() }},
			{"decoded path", func(u *url.URL) string { return "rejected " + u.Path }},
			{"raw query", func(u *url.URL) string { return "bad query " + u.RawQuery }},
			{"decoded query", func(*url.URL) string { return "bad query api_key=query secret" }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				exp := newExp(func(req *http.Request) (*http.Response, error) {
					return nil, &testSecretError{msg: tc.msg(req.URL)}
				})
				err := exp.export(context.Background(), targetURL, []byte("x"), nil)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "https://ingest.example.com:4318")
				assert.Contains(t, err.Error(), "[REDACTED]")
				assertNoSecrets(t, err)
				var se *testSecretError
				assert.NotErrorAs(t, err, &se)
			})
		}
	})

	t.Run("decoded URL leaks in cause", func(t *testing.T) {
		cases := []struct {
			name   string
			url    string
			errMsg string
			secret string
		}{
			{
				name:   "space in path",
				url:    "https://ingest.example.com:4318/path%20b1secret/v1/logs",
				errMsg: "dial failed for https://ingest.example.com:4318/path b1secret/v1/logs",
				secret: "b1secret",
			},
			{
				name:   "quote in path",
				url:    "https://ingest.example.com:4318/path%22b1secret/v1/logs",
				errMsg: `dial failed for https://ingest.example.com:4318/path"b1secret/v1/logs`,
				secret: "b1secret",
			},
			{
				name:   "space in query value",
				url:    "https://ingest.example.com:4318/v1/logs?api_key=ab%20b1secret",
				errMsg: "dial failed for https://ingest.example.com:4318/v1/logs?api_key=ab b1secret",
				secret: "b1secret",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				exp := newExp(func(*http.Request) (*http.Response, error) {
					return nil, &testSecretError{msg: tc.errMsg}
				})
				err := exp.export(context.Background(), tc.url, []byte("x"), nil)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "https://ingest.example.com:4318")
				assert.Contains(t, err.Error(), "[REDACTED]")
				assert.NotContains(t, err.Error(), tc.secret)
				assert.NotContains(t, err.Error(), "/v1/logs")
				var se *testSecretError
				assert.NotErrorAs(t, err, &se)
			})
		}
	})

	t.Run("OAuth2 token endpoint error", func(t *testing.T) {
		tokenEndpoint := (&url.URL{Scheme: "HTTPS", Host: "auth.example.com", Path: "/token", RawQuery: "scope=demo'MARK"}).String()
		tokenClient := &http.Client{Transport: &mockTransport{roundTripFunc: func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		}}}
		exp := newExp(func(*http.Request) (*http.Response, error) {
			_, err := tokenClient.Get(tokenEndpoint)
			return nil, fmt.Errorf("failed to get security token from token endpoint %q: %w", tokenEndpoint, err)
		})
		err := exp.export(context.Background(), targetURL, []byte("x"), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "https://auth.example.com")
		assert.Contains(t, err.Error(), "connection refused")
		assert.NotContains(t, err.Error(), "MARK")
		assertNoSecrets(t, err)
	})

	t.Run("bad redirect Location", func(t *testing.T) {
		badLoc := fmt.Sprintf("https://%s:%s@redirect.example.com/redir-secret?tok=redir-tok\x00", "redir-user", "redir-pw")
		exp := newExp(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{badLoc}},
				Body:       http.NoBody,
			}, nil
		})
		err := exp.export(context.Background(), targetURL, []byte("x"), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "https://redirect.example.com")
		assert.Contains(t, err.Error(), "failed to parse Location header")
		assertNoSecrets(t, err)
	})

	t.Run("too many redirects", func(t *testing.T) {
		redirLoc := fmt.Sprintf("https://%s:%s@redirect.example.com/redir-secret?tok=redir-tok", "alice-secret", "pw-secret")
		exp := newExp(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{redirLoc}},
				Body:       http.NoBody,
			}, nil
		})
		err := exp.export(context.Background(), targetURL, []byte("x"), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "https://ingest.example.com:4318")
		assert.Contains(t, err.Error(), "stopped after 10 redirects")
		assertNoSecrets(t, err)
	})

	t.Run("password split by bad port in parse error", func(t *testing.T) {
		badURL := fmt.Sprintf("https://%s:%s/rest@ingest.example.com/v1/logs", "alice-secret", "pw-secret")
		exp := newExp(func(*http.Request) (*http.Response, error) {
			t.Fatal("transport should not be called")
			return nil, nil
		})
		err := exp.export(context.Background(), badURL, []byte("x"), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "[REDACTED]")
		assert.Contains(t, err.Error(), "invalid port")
		assert.NotContains(t, err.Error(), "ingest.example.com")
		assertNoSecrets(t, err)
		assert.True(t, consumererror.IsPermanent(err))
		var ue *url.Error
		require.ErrorAs(t, err, &ue)
		assert.NoError(t, errors.Unwrap(ue.Err))
	})

	t.Run("secret-free cause left untouched", func(t *testing.T) {
		rawCause := &testSecretError{msg: "dial tcp: connection refused"}
		exp := newExp(func(*http.Request) (*http.Response, error) {
			return nil, rawCause
		})
		err := exp.export(context.Background(), targetURL, []byte("x"), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "https://ingest.example.com:4318")
		assert.Contains(t, err.Error(), "dial tcp: connection refused")
		assertNoSecrets(t, err)
		var se *testSecretError
		require.ErrorAs(t, err, &se)
		assert.Same(t, rawCause, se)
	})

	t.Run("Canceled and DeadlineExceeded through c and d", func(t *testing.T) {
		sentinels := []struct {
			name    string
			err     error
			timeout bool
		}{
			{"Canceled", context.Canceled, false},
			{"DeadlineExceeded", context.DeadlineExceeded, true},
		}
		for _, s := range sentinels {
			for _, wrapURL := range []bool{false, true} {
				mode := "c"
				if wrapURL {
					mode = "d"
				}
				t.Run(s.name+"/"+mode, func(t *testing.T) {
					exp := newExp(func(req *http.Request) (*http.Response, error) {
						if wrapURL {
							return nil, fmt.Errorf("request to %s failed: %w", req.URL.String(), s.err)
						}
						return nil, s.err
					})
					err := exp.export(context.Background(), targetURL, []byte("x"), nil)
					require.Error(t, err)
					assertNoSecrets(t, err)
					require.ErrorIs(t, err, s.err)
					var ue *url.Error
					require.ErrorAs(t, err, &ue)
					// url.Error.Timeout type-asserts Err directly, so %w-wrapped DeadlineExceeded is false on main.
					assert.Equal(t, s.timeout && !wrapURL, ue.Timeout())
				})
			}
		}
	})

	t.Run("permanent stays permanent through d", func(t *testing.T) {
		exp := newExp(func(req *http.Request) (*http.Response, error) {
			return nil, consumererror.NewPermanent(&testSecretError{msg: "rejected " + req.URL.String()})
		})
		err := exp.export(context.Background(), targetURL, []byte("x"), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "https://ingest.example.com:4318")
		assertNoSecrets(t, err)
		assert.True(t, consumererror.IsPermanent(err))
		var se *testSecretError
		assert.NotErrorAs(t, err, &se)
	})

	t.Run("timeout cause preserves Timeout through d", func(t *testing.T) {
		exp := newExp(func(req *http.Request) (*http.Response, error) {
			return nil, &testTimeoutError{msg: "timed out calling " + req.URL.String()}
		})
		err := exp.export(context.Background(), targetURL, []byte("x"), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "https://ingest.example.com:4318")
		assertNoSecrets(t, err)
		var ue *url.Error
		require.ErrorAs(t, err, &ue)
		assert.True(t, ue.Timeout())
		var te *testTimeoutError
		assert.NotErrorAs(t, err, &te)
	})
}

func TestFormatStatusDetails(t *testing.T) {
	errorInfo, err := anypb.New(&errdetails.ErrorInfo{Reason: "my reason", Metadata: map[string]string{"k": "v"}})
	require.NoError(t, err)
	retryInfo, err := anypb.New(&errdetails.RetryInfo{})
	require.NoError(t, err)

	t.Run("same as %v for ordinary details", func(t *testing.T) {
		details := []*anypb.Any{errorInfo, retryInfo}
		assert.Equal(t, fmt.Sprintf("%v", details), formatStatusDetails(details))
		assert.Equal(t, "[]", formatStatusDetails(nil))
	})

	t.Run("nested Any is cut at the depth limit", func(t *testing.T) {
		detail := errorInfo
		for range 100 {
			value, err := proto.Marshal(detail)
			require.NoError(t, err)
			detail = &anypb.Any{TypeUrl: "type.googleapis.com/google.rpc.Status", Value: value}
		}
		formatted := formatStatusDetails([]*anypb.Any{detail})
		assert.LessOrEqual(t, strings.Count(formatted, "[type.googleapis.com/google.rpc.Status]"), statusutil.MaxDetailDepth)
		assert.NotContains(t, formatted, `reason:"my reason"`)
	})

	t.Run("unknown fields omitted", func(t *testing.T) {
		detail := &anypb.Any{}
		var unknown []byte
		for range 100 {
			unknown = protowire.AppendTag(unknown, 5, protowire.StartGroupType)
		}
		for range 100 {
			unknown = protowire.AppendTag(unknown, 5, protowire.EndGroupType)
		}
		detail.ProtoReflect().SetUnknown(unknown)
		assert.Equal(t, "[]", formatStatusDetails([]*anypb.Any{detail}))
	})
}

func BenchmarkFormatStatusDetails(b *testing.B) {
	retryInfo, err := anypb.New(&errdetails.RetryInfo{RetryDelay: nil})
	require.NoError(b, err)
	errorInfo, err := anypb.New(&errdetails.ErrorInfo{Reason: "my reason", Domain: "example.com", Metadata: map[string]string{"k": "v"}})
	require.NoError(b, err)
	nested := func(levels int) *anypb.Any {
		n := &spb.Status{Code: int32(codes.InvalidArgument), Message: "innermost"}
		for range levels {
			a, err := anypb.New(n)
			require.NoError(b, err)
			n = &spb.Status{Code: int32(codes.InvalidArgument), Details: []*anypb.Any{a}}
		}
		a, err := anypb.New(n)
		require.NoError(b, err)
		return a
	}
	cases := []struct {
		name    string
		details []*anypb.Any
	}{
		{"ordinary", []*anypb.Any{errorInfo, retryInfo}},
		{"nested_3", []*anypb.Any{nested(3), retryInfo}},
		// The deepest nesting that fits in the 64 KiB the exporter reads from a response.
		{"nested_max", []*anypb.Any{nested(2600), retryInfo}},
	}
	for _, tt := range cases {
		b.Run("old_%v/"+tt.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = fmt.Sprintf("%v", tt.details)
			}
		})
		b.Run("new/"+tt.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = formatStatusDetails(tt.details)
			}
		})
	}
}

func TestRetryableStatuses(t *testing.T) {
	t.Run("default_530_permanent_no_retry", func(t *testing.T) {
		var reqCount atomic.Int64
		srv := createBackend("/v1/traces", func(w http.ResponseWriter, _ *http.Request) {
			reqCount.Add(1)
			w.WriteHeader(530)
		})
		defer srv.Close()

		factory := NewFactory()
		cfg := factory.CreateDefaultConfig().(*Config)
		cfg.TracesEndpoint = srv.URL + "/v1/traces"
		cfg.QueueConfig = configoptional.None[exporterhelper.QueueBatchConfig]()
		cfg.RetryConfig.Enabled = true
		cfg.RetryConfig.InitialInterval = 10 * time.Millisecond
		cfg.RetryConfig.MaxElapsedTime = 1 * time.Second

		exp, err := createTraces(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg)
		require.NoError(t, err)
		require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))
		defer func() {
			require.NoError(t, exp.Shutdown(context.Background()))
		}()

		err = exp.ConsumeTraces(context.Background(), ptrace.NewTraces())
		require.Error(t, err)
		assert.True(t, consumererror.IsPermanent(err))
		assert.Equal(t, int64(1), reqCount.Load())
	})

	t.Run("add_530_retries_and_succeeds", func(t *testing.T) {
		var reqCount atomic.Int64
		srv := createBackend("/v1/traces", func(w http.ResponseWriter, _ *http.Request) {
			if reqCount.Add(1) == 1 {
				w.WriteHeader(530)
				return
			}
			w.WriteHeader(http.StatusOK)
		})
		defer srv.Close()

		factory := NewFactory()
		cfg := factory.CreateDefaultConfig().(*Config)
		cfg.TracesEndpoint = srv.URL + "/v1/traces"
		cfg.QueueConfig = configoptional.None[exporterhelper.QueueBatchConfig]()
		cfg.RetryConfig.Enabled = true
		cfg.RetryConfig.InitialInterval = 10 * time.Millisecond
		cfg.RetryConfig.MaxElapsedTime = 1 * time.Second
		cfg.RetryConfig.RetryableStatuses = append(newDefaultRetryConfig().RetryableStatuses, 530)

		exp, err := createTraces(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg)
		require.NoError(t, err)
		require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))
		defer func() {
			require.NoError(t, exp.Shutdown(context.Background()))
		}()

		err = exp.ConsumeTraces(context.Background(), ptrace.NewTraces())
		require.NoError(t, err)
		assert.Equal(t, int64(2), reqCount.Load())
	})

	t.Run("add_530_retry_disabled_returns_non_permanent_error_with_unknown_code", func(t *testing.T) {
		var reqCount atomic.Int64
		srv := createBackend("/v1/traces", func(w http.ResponseWriter, _ *http.Request) {
			reqCount.Add(1)
			w.WriteHeader(530)
		})
		defer srv.Close()

		factory := NewFactory()
		cfg := factory.CreateDefaultConfig().(*Config)
		cfg.TracesEndpoint = srv.URL + "/v1/traces"
		cfg.QueueConfig = configoptional.None[exporterhelper.QueueBatchConfig]()
		cfg.RetryConfig.Enabled = false
		cfg.RetryConfig.RetryableStatuses = append(newDefaultRetryConfig().RetryableStatuses, 530)

		exp, err := createTraces(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg)
		require.NoError(t, err)
		require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))
		defer func() {
			require.NoError(t, exp.Shutdown(context.Background()))
		}()

		err = exp.ConsumeTraces(context.Background(), ptrace.NewTraces())
		require.Error(t, err)
		assert.False(t, consumererror.IsPermanent(err))
		assert.Equal(t, codes.Unknown, status.Code(err))
		assert.Equal(t, int64(1), reqCount.Load())
	})

	t.Run("remove_429_returns_permanent_error_for_429", func(t *testing.T) {
		var reqCount atomic.Int64
		srv := createBackend("/v1/traces", func(w http.ResponseWriter, _ *http.Request) {
			reqCount.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
		})
		defer srv.Close()

		factory := NewFactory()
		cfg := factory.CreateDefaultConfig().(*Config)
		cfg.TracesEndpoint = srv.URL + "/v1/traces"
		cfg.QueueConfig = configoptional.None[exporterhelper.QueueBatchConfig]()
		cfg.RetryConfig.Enabled = true
		cfg.RetryConfig.InitialInterval = 10 * time.Millisecond
		cfg.RetryConfig.MaxElapsedTime = 1 * time.Second
		cfg.RetryConfig.RetryableStatuses = []int{
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
			http.StatusGatewayTimeout,
		}

		exp, err := createTraces(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg)
		require.NoError(t, err)
		require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))
		defer func() {
			require.NoError(t, exp.Shutdown(context.Background()))
		}()

		err = exp.ConsumeTraces(context.Background(), ptrace.NewTraces())
		require.Error(t, err)
		assert.True(t, consumererror.IsPermanent(err))
		assert.Equal(t, int64(1), reqCount.Load())
	})

	t.Run("remove_429_still_retries_503", func(t *testing.T) {
		var reqCount atomic.Int64
		srv := createBackend("/v1/traces", func(w http.ResponseWriter, _ *http.Request) {
			if reqCount.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusOK)
		})
		defer srv.Close()

		factory := NewFactory()
		cfg := factory.CreateDefaultConfig().(*Config)
		cfg.TracesEndpoint = srv.URL + "/v1/traces"
		cfg.QueueConfig = configoptional.None[exporterhelper.QueueBatchConfig]()
		cfg.RetryConfig.Enabled = true
		cfg.RetryConfig.InitialInterval = 10 * time.Millisecond
		cfg.RetryConfig.MaxElapsedTime = 1 * time.Second
		cfg.RetryConfig.RetryableStatuses = []int{
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
			http.StatusGatewayTimeout,
		}

		exp, err := createTraces(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg)
		require.NoError(t, err)
		require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))
		defer func() {
			require.NoError(t, exp.Shutdown(context.Background()))
		}()

		err = exp.ConsumeTraces(context.Background(), ptrace.NewTraces())
		require.NoError(t, err)
		assert.Equal(t, int64(2), reqCount.Load())
	})

	t.Run("empty_slice_503_returns_permanent_error_no_retry", func(t *testing.T) {
		var reqCount atomic.Int64
		srv := createBackend("/v1/traces", func(w http.ResponseWriter, _ *http.Request) {
			reqCount.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		})
		defer srv.Close()

		factory := NewFactory()
		cfg := factory.CreateDefaultConfig().(*Config)
		cfg.TracesEndpoint = srv.URL + "/v1/traces"
		cfg.QueueConfig = configoptional.None[exporterhelper.QueueBatchConfig]()
		cfg.RetryConfig.Enabled = true
		cfg.RetryConfig.InitialInterval = 10 * time.Millisecond
		cfg.RetryConfig.MaxElapsedTime = 1 * time.Second
		cfg.RetryConfig.RetryableStatuses = []int{}

		exp, err := createTraces(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg)
		require.NoError(t, err)
		require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))
		defer func() {
			require.NoError(t, exp.Shutdown(context.Background()))
		}()

		err = exp.ConsumeTraces(context.Background(), ptrace.NewTraces())
		require.Error(t, err)
		assert.True(t, consumererror.IsPermanent(err))
		assert.Equal(t, int64(1), reqCount.Load())
	})

	t.Run("nil_slice_fallback_to_defaults", func(t *testing.T) {
		// Test 503 is non-permanent
		srv503 := createBackend("/v1/traces", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		})
		defer srv503.Close()

		cfg503 := &Config{
			Encoding:       EncodingProto,
			TracesEndpoint: srv503.URL + "/v1/traces",
			ClientConfig: confighttp.ClientConfig{ResponseBody: configoptional.Some(confighttp.ResponseBody{
				MaxSize: defaultMaxResponseBodySize,
			})},
			RetryConfig: RetryConfig{
				BackOffConfig:     configretry.BackOffConfig{Enabled: false},
				RetryableStatuses: nil,
			},
		}
		exp503, err := createTraces(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg503)
		require.NoError(t, err)
		require.NoError(t, exp503.Start(context.Background(), componenttest.NewNopHost()))
		defer func() {
			require.NoError(t, exp503.Shutdown(context.Background()))
		}()

		err = exp503.ConsumeTraces(context.Background(), ptrace.NewTraces())
		require.Error(t, err)
		assert.False(t, consumererror.IsPermanent(err), "503 should be non-permanent by default")

		// Test 530 is permanent
		srv530 := createBackend("/v1/traces", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(530)
		})
		defer srv530.Close()

		cfg530 := &Config{
			Encoding:       EncodingProto,
			TracesEndpoint: srv530.URL + "/v1/traces",
			ClientConfig: confighttp.ClientConfig{ResponseBody: configoptional.Some(confighttp.ResponseBody{
				MaxSize: defaultMaxResponseBodySize,
			})},
			RetryConfig: RetryConfig{
				BackOffConfig:     configretry.BackOffConfig{Enabled: false},
				RetryableStatuses: nil,
			},
		}
		exp530, err := createTraces(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg530)
		require.NoError(t, err)
		require.NoError(t, exp530.Start(context.Background(), componenttest.NewNopHost()))
		defer func() {
			require.NoError(t, exp530.Shutdown(context.Background()))
		}()

		err = exp530.ConsumeTraces(context.Background(), ptrace.NewTraces())
		require.Error(t, err)
		assert.True(t, consumererror.IsPermanent(err), "530 should be permanent by default")
	})
}
