// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package confighttp

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/golang/snappy"
	"github.com/klauspost/compress/zstd"
	"github.com/pierrec/lz4/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configcompression"
	"go.opentelemetry.io/collector/config/confignet"
)

func TestHTTPClientCompression(t *testing.T) {
	testBody := []byte("uncompressed_text")
	compressedGzipBody := compressGzip(t, testBody)
	compressedZlibBody := compressZlib(t, testBody)
	compressedDeflateBody := compressZlib(t, testBody)
	compressedSnappyFramedBody := compressSnappyFramed(t, testBody)
	compressedSnappyBody := compressSnappy(t, testBody)
	compressedZstdBody := compressZstd(t, testBody)
	compressedLz4Body := compressLz4(t, testBody)

	const invalidGzipLevel configcompression.Level = 100

	tests := []struct {
		name        string
		encoding    configcompression.Type
		level       configcompression.Level
		reqBody     []byte
		shouldError bool
	}{
		{
			name:        "ValidEmpty",
			encoding:    "",
			reqBody:     testBody,
			shouldError: false,
		},
		{
			name:        "ValidNone",
			encoding:    "none",
			reqBody:     testBody,
			shouldError: false,
		},
		{
			name:        "ValidGzip",
			encoding:    configcompression.TypeGzip,
			level:       gzip.DefaultCompression,
			reqBody:     compressedGzipBody.Bytes(),
			shouldError: false,
		},
		{
			name:        "ValidGzip-DefaultLevel",
			encoding:    configcompression.TypeGzip,
			reqBody:     compressedGzipBody.Bytes(),
			shouldError: false,
		},
		{
			name:        "InvalidGzip",
			encoding:    configcompression.TypeGzip,
			level:       invalidGzipLevel,
			reqBody:     compressedGzipBody.Bytes(),
			shouldError: true,
		},
		{
			name:        "InvalidCompression",
			encoding:    configcompression.Type("invalid"),
			level:       invalidGzipLevel,
			reqBody:     compressedGzipBody.Bytes(),
			shouldError: true,
		},
		{
			name:        "ValidZlib",
			encoding:    configcompression.TypeZlib,
			level:       gzip.DefaultCompression,
			reqBody:     compressedZlibBody.Bytes(),
			shouldError: false,
		},
		{
			name:        "ValidDeflate",
			encoding:    configcompression.TypeDeflate,
			level:       gzip.DefaultCompression,
			reqBody:     compressedDeflateBody.Bytes(),
			shouldError: false,
		},
		{
			name:        "ValidSnappy",
			encoding:    configcompression.TypeSnappy,
			reqBody:     compressedSnappyBody.Bytes(),
			shouldError: false,
		},
		{
			name:        "InvalidSnappy",
			encoding:    configcompression.TypeSnappy,
			level:       gzip.DefaultCompression,
			reqBody:     compressedSnappyBody.Bytes(),
			shouldError: true,
		},
		{
			name:        "ValidSnappyFramed",
			encoding:    configcompression.TypeSnappyFramed,
			reqBody:     compressedSnappyFramedBody.Bytes(),
			shouldError: false,
		},
		{
			name:        "InvalidSnappyFramed",
			encoding:    configcompression.TypeSnappyFramed,
			level:       gzip.DefaultCompression,
			reqBody:     compressedSnappyFramedBody.Bytes(),
			shouldError: true,
		},
		{
			name:        "ValidZstd",
			encoding:    configcompression.TypeZstd,
			level:       99,
			reqBody:     compressedZstdBody.Bytes(),
			shouldError: false,
		},
		{
			name:        "ValidLz4",
			encoding:    configcompression.TypeLz4,
			reqBody:     compressedLz4Body.Bytes(),
			shouldError: false,
		},
		{
			name:        "InvalidLz4",
			encoding:    configcompression.TypeLz4,
			level:       gzip.DefaultCompression,
			reqBody:     compressedLz4Body.Bytes(),
			shouldError: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err, "failed to read request body: %v", err)
				assert.Equal(t, tt.reqBody, body)
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(srv.Close)

			reqBody := bytes.NewBuffer(testBody)

			req, err := http.NewRequest(http.MethodGet, srv.URL, reqBody)
			require.NoError(t, err, "failed to create request to test handler")
			clientSettings := ClientConfig{
				Endpoint:          srv.URL,
				Compression:       tt.encoding,
				CompressionParams: newCompressionParams(tt.level),
			}
			err = clientSettings.Validate()
			if tt.shouldError {
				require.Error(t, err)
				message := fmt.Sprintf("unsupported parameters {Level:%+v} for compression type %q", tt.level, tt.encoding)
				assert.Equal(t, message, err.Error())
				return
			}
			require.NoError(t, err)
			client, err := clientSettings.ToClient(context.Background(), nil, componenttest.NewNopTelemetrySettings())
			require.NoError(t, err)
			res, err := client.Do(req)
			if tt.shouldError {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)

			_, err = io.ReadAll(res.Body)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close(), "failed to close request body: %v", err)
		})
	}
}

func TestHTTPCustomDecompression(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(err.Error()))
			return
		}

		assert.NoError(t, err, "failed to read request body: %v", err)
		assert.Equal(t, "decompressed body", string(body))
		w.WriteHeader(http.StatusOK)
	})
	decoders := map[string]func(io.ReadCloser) (io.ReadCloser, error){
		"custom-encoding": func(io.ReadCloser) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("decompressed body")), nil
		},
	}
	srv := httptest.NewServer(httpContentDecompressor(handler, defaultMaxRequestBodySize, defaultErrorHandler, defaultCompressionAlgorithms(), decoders))

	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodGet, srv.URL, bytes.NewBuffer([]byte("123decompressed body")))
	require.NoError(t, err, "failed to create request to test handler")
	req.Header.Set("Content-Encoding", "custom-encoding")

	client := srv.Client()
	res, err := client.Do(req)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, res.StatusCode, "test handler returned unexpected status code ")
	_, err = io.ReadAll(res.Body)
	require.NoError(t, res.Body.Close(), "failed to close request body: %v", err)
}

func TestHTTPContentDecompressionHandler(t *testing.T) {
	testBody := []byte("uncompressed_text")
	noDecoders := map[string]func(io.ReadCloser) (io.ReadCloser, error){}
	tests := []struct {
		name     string
		encoding string
		reqBody  *bytes.Buffer
		respCode int
		respBody string
	}{
		{
			name:     "NoCompression",
			encoding: "",
			reqBody:  bytes.NewBuffer(testBody),
			respCode: http.StatusOK,
		},
		{
			name:     "ValidDeflate",
			encoding: "deflate",
			reqBody:  compressZlib(t, testBody),
			respCode: http.StatusOK,
		},
		{
			name:     "ValidGzip",
			encoding: "gzip",
			reqBody:  compressGzip(t, testBody),
			respCode: http.StatusOK,
		},
		{
			name:     "ValidZlib",
			encoding: "zlib",
			reqBody:  compressZlib(t, testBody),
			respCode: http.StatusOK,
		},
		{
			name:     "ValidZstd",
			encoding: "zstd",
			reqBody:  compressZstd(t, testBody),
			respCode: http.StatusOK,
		},
		{
			name:     "ValidSnappyFramed",
			encoding: "x-snappy-framed",
			reqBody:  compressSnappyFramed(t, testBody),
			respCode: http.StatusOK,
		},
		{
			name:     "ValidSnappy",
			encoding: "snappy",
			reqBody:  compressSnappy(t, testBody),
			respCode: http.StatusOK,
		},
		{
			// Should work even without the framed snappy feature gate enabled,
			// since during decompression we're peeking the compression header
			// and identifying which snappy encoding was used.
			name:     "ValidSnappyFramedAsSnappy",
			encoding: "snappy",
			reqBody:  compressSnappyFramed(t, testBody),
			respCode: http.StatusOK,
		},
		{
			name:     "ValidLz4",
			encoding: "lz4",
			reqBody:  compressLz4(t, testBody),
			respCode: http.StatusOK,
		},
		{
			name:     "InvalidDeflate",
			encoding: "deflate",
			reqBody:  bytes.NewBuffer(testBody),
			respCode: http.StatusBadRequest,
			respBody: "zlib: invalid header\n",
		},
		{
			name:     "InvalidGzip",
			encoding: "gzip",
			reqBody:  bytes.NewBuffer(testBody),
			respCode: http.StatusBadRequest,
			respBody: "gzip: invalid header\n",
		},
		{
			name:     "InvalidZlib",
			encoding: "zlib",
			reqBody:  bytes.NewBuffer(testBody),
			respCode: http.StatusBadRequest,
			respBody: "zlib: invalid header\n",
		},
		{
			name:     "InvalidZstd",
			encoding: "zstd",
			reqBody:  bytes.NewBuffer(testBody),
			respCode: http.StatusBadRequest,
			respBody: "invalid input: magic number mismatch",
		},
		{
			name:     "InvalidSnappyFramed",
			encoding: "x-snappy-framed",
			reqBody:  bytes.NewBuffer(testBody),
			respCode: http.StatusBadRequest,
			respBody: "snappy: corrupt input",
		},
		{
			name:     "InvalidSnappy",
			encoding: "snappy",
			reqBody:  bytes.NewBuffer(testBody),
			respCode: http.StatusBadRequest,
			respBody: "snappy: corrupt input\n",
		},
		{
			name:     "UnsupportedCompression",
			encoding: "nosuchcompression",
			reqBody:  bytes.NewBuffer(testBody),
			respCode: http.StatusBadRequest,
			respBody: "unsupported Content-Encoding: nosuchcompression\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(httpContentDecompressor(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(err.Error()))
					return
				}

				assert.NoError(t, err, "failed to read request body: %v", err)
				assert.EqualValues(t, testBody, string(body))
				w.WriteHeader(http.StatusOK)
			}), defaultMaxRequestBodySize, defaultErrorHandler, defaultCompressionAlgorithms(), noDecoders))
			t.Cleanup(srv.Close)

			req, err := http.NewRequest(http.MethodGet, srv.URL, tt.reqBody)
			require.NoError(t, err, "failed to create request to test handler")
			req.Header.Set("Content-Encoding", tt.encoding)

			client := srv.Client()
			res, err := client.Do(req)
			require.NoError(t, err)

			assert.Equal(t, tt.respCode, res.StatusCode, "test handler returned unexpected status code ")
			if tt.respBody != "" {
				body, err := io.ReadAll(res.Body)
				require.NoError(t, res.Body.Close(), "failed to close request body: %v", err)
				assert.Equal(t, tt.respBody, string(body))
			}
		})
	}
}

func TestHTTPContentDecompressionHandlerCaseInsensitive(t *testing.T) {
	t.Parallel()

	testBody := []byte("uncompressed_text")
	customDecoders := map[string]func(io.ReadCloser) (io.ReadCloser, error){
		"Custom": func(io.ReadCloser) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(testBody)), nil
		},
	}
	srv := httptest.NewServer(httpContentDecompressor(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, testBody, body)
		w.WriteHeader(http.StatusOK)
	}), defaultMaxRequestBodySize, defaultErrorHandler, defaultCompressionAlgorithms(), customDecoders))
	t.Cleanup(srv.Close)

	for _, tt := range []struct {
		encoding string
		body     *bytes.Buffer
		respCode int
	}{
		{encoding: "GZIP", body: compressGzip(t, testBody), respCode: http.StatusOK},
		{encoding: "Gzip", body: compressGzip(t, testBody), respCode: http.StatusOK},
		{encoding: "ZSTD", body: compressZstd(t, testBody), respCode: http.StatusOK},
		{encoding: "Identity", body: bytes.NewBuffer(testBody), respCode: http.StatusOK},
		// Decoders registered with upper case letters in their name keep working.
		{encoding: "Custom", body: bytes.NewBuffer(testBody), respCode: http.StatusOK},
		{encoding: "NoSuchCompression", body: bytes.NewBuffer(testBody), respCode: http.StatusBadRequest},
	} {
		t.Run(tt.encoding, func(t *testing.T) {
			t.Parallel()

			req, err := http.NewRequest(http.MethodPost, srv.URL, tt.body)
			require.NoError(t, err)
			req.Header.Set("Content-Encoding", tt.encoding)

			res, err := srv.Client().Do(req)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())
			assert.Equal(t, tt.respCode, res.StatusCode)
		})
	}
}

func TestHTTPContentDecompressionHandlerNotEnabled(t *testing.T) {
	t.Parallel()

	// "br" is not a supported algorithm and "gzip" is not enabled.
	srv := httptest.NewServer(httpContentDecompressor(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), defaultMaxRequestBodySize, defaultErrorHandler, []string{"", "zstd", "br"}, nil))
	t.Cleanup(srv.Close)

	for _, encoding := range []string{"gzip", "GZIP", "br", "BR"} {
		t.Run(encoding, func(t *testing.T) {
			t.Parallel()

			req, err := http.NewRequest(http.MethodPost, srv.URL, compressGzip(t, []byte("test")))
			require.NoError(t, err)
			req.Header.Set("Content-Encoding", encoding)

			res, err := srv.Client().Do(req)
			require.NoError(t, err)
			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())
			assert.Equal(t, http.StatusBadRequest, res.StatusCode)
			assert.Equal(t, "unsupported Content-Encoding: "+encoding+"\n", string(body))
		})
	}
}

// TestEmptyCompressionAlgorithmsAllowsUncompressed verifies that when CompressionAlgorithms
// is set to an empty array, requests without Content-Encoding header are accepted.
func TestEmptyCompressionAlgorithmsAllowsUncompressed(t *testing.T) {
	testBody := []byte(`{"message": "test data"}`)

	tests := []struct {
		name                  string
		compressionAlgorithms []string
		contentEncoding       string // empty string means no header
		expectedStatus        int
		expectedError         string
		compressionBypassed   bool // If true, don't compress the body (simulates bypass behavior)
	}{
		// Case 1: Empty array should bypass decompression
		{
			name:                  "EmptyArray_NoContentEncoding_Accepted",
			compressionAlgorithms: []string{},
			contentEncoding:       "",
			expectedStatus:        http.StatusOK,
		},
		{
			name:                  "EmptyArray_Gzip_PassedThrough",
			compressionAlgorithms: []string{},
			contentEncoding:       "gzip",
			expectedStatus:        http.StatusOK,
			compressionBypassed:   true, // Empty array bypasses decompression
		},

		{
			name:                  "EmptyArray_RandomEncoding_Accepted",
			compressionAlgorithms: []string{},
			contentEncoding:       "randomstuff",
			expectedStatus:        http.StatusOK,
		},
		// Case 2: Explicit list with only compressed formats should reject uncompressed
		{
			name:                  "OnlyZstd_NoContentEncoding_Rejected",
			compressionAlgorithms: []string{"zstd"},
			contentEncoding:       "",
			expectedStatus:        http.StatusBadRequest,
			expectedError:         "unsupported Content-Encoding",
		},
		{
			name:                  "OnlyZstd_Identity_Rejected",
			compressionAlgorithms: []string{"zstd"},
			contentEncoding:       "identity",
			expectedStatus:        http.StatusBadRequest,
			expectedError:         "unsupported Content-Encoding",
		},
		{
			name:                  "OnlyZstd_Zstd_Accepted",
			compressionAlgorithms: []string{"zstd"},
			contentEncoding:       "zstd",
			expectedStatus:        http.StatusOK,
		},
		{
			name:                  "OnlyZstd_GzipContentEncoding_Rejected",
			compressionAlgorithms: []string{"zstd"},
			contentEncoding:       "gzip",
			expectedStatus:        http.StatusBadRequest,
			expectedError:         "unsupported Content-Encoding",
		},
		// Case 3: Explicit list including empty string should accept uncompressed
		{
			name:                  "WithEmptyString_NoContentEncoding_Accepted",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "",
			expectedStatus:        http.StatusOK,
		},
		{
			name:                  "WithEmptyString_Gzip_Accepted",
			compressionAlgorithms: []string{"", "gzip"},
			contentEncoding:       "gzip",
			expectedStatus:        http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create handler that echoes back the request body
			// If there's an error reading, it returns 500 which the test will catch
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					http.Error(w, "failed to read body", http.StatusInternalServerError)
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(body)
			})

			// Create ServerConfig with the specified CompressionAlgorithms
			serverConfig := &ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "localhost:0",
					Transport: confignet.TransportTypeTCP,
				},
				CompressionAlgorithms: tt.compressionAlgorithms,
			}

			srv, err := serverConfig.ToServer(
				context.Background(),
				nil,
				componenttest.NewNopTelemetrySettings(),
				handler,
			)
			require.NoError(t, err)

			// Create test server
			testSrv := httptest.NewServer(srv.Handler)
			defer testSrv.Close()

			// Compress the body if needed for the test
			requestBody := testBody
			if !tt.compressionBypassed && tt.expectedStatus == http.StatusOK {
				switch tt.contentEncoding {
				case "gzip":
					requestBody = compressGzip(t, testBody).Bytes()
				case "zstd":
					requestBody = compressZstd(t, testBody).Bytes()
				}
			}

			// Create request
			req, err := http.NewRequest(http.MethodPost, testSrv.URL, bytes.NewReader(requestBody))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")

			// Set Content-Encoding header if specified
			if tt.contentEncoding != "" {
				req.Header.Set("Content-Encoding", tt.contentEncoding)
			}

			// Send request
			client := &http.Client{}
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			// Verify response
			assert.Equal(t, tt.expectedStatus, resp.StatusCode, "Unexpected status code")

			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			if tt.expectedError != "" {
				assert.Contains(t, string(body), tt.expectedError, "Expected error message not found")
			} else {
				// For successful requests, body should be echoed back
				assert.Equal(t, testBody, body, "Response body should match request body")
			}
		})
	}
}

// TestCompressionAlgorithmsEdgeCases exercises the three scenarios from
// https://github.com/open-telemetry/opentelemetry-collector/issues/13228#issuecomment-3495221849
//
// Scenario 1: CompressionAlgorithms: []string{""} => only uncompressed accepted
// Scenario 2: CompressionAlgorithms: []string{} => decompression disabled, all pass through
// Scenario 3: CompressionAlgorithms: []string{"", "gzip", "zstd"} => should work but was reported to panic
func TestCompressionAlgorithmsEdgeCases(t *testing.T) {
	testBody := []byte(`{"message": "hello world"}`)
	noDecoders := map[string]func(io.ReadCloser) (io.ReadCloser, error){}

	// echoHandler reads the full body and writes it back.
	// Panics in decompression will surface here.
	echoHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	})

	tests := []struct {
		name                  string
		compressionAlgorithms []string
		contentEncoding       string // header value; "" means don't set the header
		body                  []byte // raw bytes to send
		wantStatus            int
		wantBodyEcho          bool // true means the handler should receive testBody
	}{
		// --- Scenario 1: only "" ---
		{
			name:                  "OnlyEmpty_NoEncoding_Accepted",
			compressionAlgorithms: []string{""},
			contentEncoding:       "",
			body:                  testBody,
			wantStatus:            http.StatusOK,
			wantBodyEcho:          true,
		},
		{
			name:                  "OnlyEmpty_Identity_Accepted",
			compressionAlgorithms: []string{""},
			contentEncoding:       "identity",
			body:                  testBody,
			wantStatus:            http.StatusOK,
			wantBodyEcho:          true,
		},
		{
			name:                  "OnlyEmpty_Gzip_Rejected",
			compressionAlgorithms: []string{""},
			contentEncoding:       "gzip",
			body:                  compressGzip(t, testBody).Bytes(),
			wantStatus:            http.StatusBadRequest,
		},
		{
			name:                  "OnlyEmpty_Zstd_Rejected",
			compressionAlgorithms: []string{""},
			contentEncoding:       "zstd",
			body:                  compressZstd(t, testBody).Bytes(),
			wantStatus:            http.StatusBadRequest,
		},

		// --- Scenario 2: empty slice (decompression disabled) ---
		{
			name:                  "EmptySlice_NoEncoding_PassThrough",
			compressionAlgorithms: []string{},
			contentEncoding:       "",
			body:                  testBody,
			wantStatus:            http.StatusOK,
			wantBodyEcho:          true,
		},
		{
			name:                  "EmptySlice_Gzip_PassThrough",
			compressionAlgorithms: []string{},
			contentEncoding:       "gzip",
			body:                  testBody, // NOT compressed—decompression is disabled
			wantStatus:            http.StatusOK,
			wantBodyEcho:          true,
		},
		{
			name:                  "EmptySlice_Identity_PassThrough",
			compressionAlgorithms: []string{},
			contentEncoding:       "identity",
			body:                  testBody,
			wantStatus:            http.StatusOK,
			wantBodyEcho:          true,
		},

		// --- Scenario 3: ["", "gzip", "zstd"] ---
		{
			name:                  "Mixed_NoEncoding_Accepted",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "",
			body:                  testBody,
			wantStatus:            http.StatusOK,
			wantBodyEcho:          true,
		},
		{
			name:                  "Mixed_Gzip_Accepted",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "gzip",
			body:                  compressGzip(t, testBody).Bytes(),
			wantStatus:            http.StatusOK,
			wantBodyEcho:          true,
		},
		{
			name:                  "Mixed_Zstd_Accepted",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "zstd",
			body:                  compressZstd(t, testBody).Bytes(),
			wantStatus:            http.StatusOK,
			wantBodyEcho:          true,
		},
		{
			name:                  "Mixed_Identity_Accepted",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "identity",
			body:                  testBody,
			wantStatus:            http.StatusOK,
		},
		{
			name:                  "Mixed_Snappy_Rejected",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "snappy",
			body:                  compressSnappy(t, testBody).Bytes(),
			wantStatus:            http.StatusBadRequest,
		},
		// Edge case: gzip header but empty body
		{
			name:                  "Mixed_Gzip_EmptyBody",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "gzip",
			body:                  []byte{},
			wantStatus:            http.StatusBadRequest, // gzip reader should error, not panic
		},
		// Edge case: zstd header but garbage body.
		// BUG: The zstd decoder lazily initializes, so NewReader succeeds
		// but the error surfaces during io.ReadAll in the handler, returning
		// 500 instead of 400. This can cause panics in handlers that don't
		// expect decompression errors. See issue #13228 comment.
		{
			name:                  "Mixed_Zstd_GarbageBody",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "zstd",
			body:                  []byte("this is not zstd data at all"),
			wantStatus:            http.StatusInternalServerError, // BUG: should be http.StatusBadRequest
		},
		// Edge case: gzip header but truncated data
		{
			name:                  "Mixed_Gzip_TruncatedData",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "gzip",
			body:                  compressGzip(t, testBody).Bytes()[:5], // truncated
			wantStatus:            http.StatusBadRequest,
		},
		// Edge case: no content-encoding with empty body
		{
			name:                  "Mixed_NoEncoding_EmptyBody",
			compressionAlgorithms: []string{"", "gzip", "zstd"},
			contentEncoding:       "",
			body:                  []byte{},
			wantStatus:            http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(
				httpContentDecompressor(
					echoHandler,
					defaultMaxRequestBodySize,
					defaultErrorHandler,
					tt.compressionAlgorithms,
					noDecoders,
				),
			)
			t.Cleanup(srv.Close)

			req, err := http.NewRequest(http.MethodPost, srv.URL, bytes.NewReader(tt.body))
			require.NoError(t, err)

			if tt.contentEncoding != "" {
				req.Header.Set("Content-Encoding", tt.contentEncoding)
			}

			resp, err := srv.Client().Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, tt.wantStatus, resp.StatusCode)

			if tt.wantBodyEcho {
				got, err := io.ReadAll(resp.Body)
				require.NoError(t, err)
				assert.Equal(t, testBody, got, "handler should have received the original body")
			}
		})
	}
}

// TestDecompressionPanicRecovery verifies that a decoder that panics during
// Read does not crash the server. The panic should be recovered and surfaced
// as a normal error to the handler.
func TestDecompressionPanicRecovery(t *testing.T) {
	testBody := []byte("some data")

	// Register a custom decoder that panics on Read.
	panickingDecoders := map[string]func(io.ReadCloser) (io.ReadCloser, error){
		"panic-codec": func(_ io.ReadCloser) (io.ReadCloser, error) {
			return &panickingReadCloser{panicOnRead: true}, nil
		},
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	srv := httptest.NewServer(
		httpContentDecompressor(
			handler,
			defaultMaxRequestBodySize,
			defaultErrorHandler,
			[]string{"panic-codec"},
			panickingDecoders,
		),
	)
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodPost, srv.URL, bytes.NewReader(testBody))
	require.NoError(t, err)
	req.Header.Set("Content-Encoding", "panic-codec")

	resp, err := srv.Client().Do(req)
	require.NoError(t, err, "server should not crash from a panicking decoder")
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "decompression panic")
}

func TestHTTPContentCompressionRequestWithNilBody(t *testing.T) {
	compressedGzipBody := compressGzip(t, []byte{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err, "failed to read request body: %v", err)
		assert.Equal(t, compressedGzipBody.Bytes(), body)
	}))
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL, http.NoBody)
	require.NoError(t, err, "failed to create request to test handler")

	client := srv.Client()
	compressionParams := newCompressionParams(gzip.DefaultCompression)
	client.Transport, err = newCompressRoundTripper(http.DefaultTransport, configcompression.TypeGzip, compressionParams)
	require.NoError(t, err)
	res, err := client.Do(req)
	require.NoError(t, err)

	_, err = io.ReadAll(res.Body)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close(), "failed to close request body: %v", err)
}

func TestHTTPContentCompressionCopyError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodGet, srv.URL, iotest.ErrReader(errors.New("read failed")))
	require.NoError(t, err)

	client := srv.Client()
	compressionParams := newCompressionParams(gzip.DefaultCompression)
	client.Transport, err = newCompressRoundTripper(http.DefaultTransport, configcompression.TypeGzip, compressionParams)
	require.NoError(t, err)
	_, err = client.Do(req)
	require.Error(t, err)
}

type closeFailBody struct {
	*bytes.Buffer
}

func (*closeFailBody) Close() error {
	return errors.New("close failed")
}

func TestHTTPContentCompressionRequestBodyCloseError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodGet, srv.URL, &closeFailBody{Buffer: bytes.NewBuffer([]byte("blank"))})
	require.NoError(t, err)

	client := srv.Client()
	compressionParams := newCompressionParams(gzip.DefaultCompression)
	client.Transport, err = newCompressRoundTripper(http.DefaultTransport, configcompression.TypeGzip, compressionParams)
	require.NoError(t, err)
	_, err = client.Do(req)
	require.Error(t, err)
}

func TestOverrideCompressionList(t *testing.T) {
	// prepare
	configuredDecoders := []string{"none", "zlib"}

	srv := httptest.NewServer(httpContentDecompressor(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), defaultMaxRequestBodySize, defaultErrorHandler, configuredDecoders, nil))
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodGet, srv.URL, compressSnappyFramed(t, []byte("123decompressed body")))
	require.NoError(t, err, "failed to create request to test handler")
	req.Header.Set("Content-Encoding", "snappy")

	client := srv.Client()

	// test
	res, err := client.Do(req)
	require.NoError(t, err)

	// verify
	assert.Equal(t, http.StatusBadRequest, res.StatusCode, "test handler returned unexpected status code ")
	_, err = io.ReadAll(res.Body)
	require.NoError(t, res.Body.Close(), "failed to close request body: %v", err)
}

func TestDecompressorAvoidDecompressionBomb(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		encoding string
		compress func(tb testing.TB, payload []byte) *bytes.Buffer
	}{
		// None encoding is ignored since it does not
		// enforce the max body size if content encoding header is not set
		{
			name:     "gzip",
			encoding: "gzip",
			compress: compressGzip,
		},
		{
			name:     "zstd",
			encoding: "zstd",
			compress: compressZstd,
		},
		{
			name:     "zlib",
			encoding: "zlib",
			compress: compressZlib,
		},
		{
			name:     "x-snappy-framed",
			encoding: "x-snappy-framed",
			compress: compressSnappyFramed,
		},
		{
			name:     "snappy",
			encoding: "snappy",
			compress: compressSnappy,
		},
		{
			name:     "lz4",
			encoding: "lz4",
			compress: compressLz4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := httpContentDecompressor(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					n, err := io.Copy(io.Discard, r.Body)
					assert.Equal(t, int64(1024), n, "Must have only read the limited value of bytes")
					assert.EqualError(t, err, "http: request body too large")
					w.WriteHeader(http.StatusBadRequest)
				}),
				1024,
				defaultErrorHandler,
				defaultCompressionAlgorithms(),
				availableDecoders,
			)

			payload := tc.compress(t, make([]byte, 2*1024)) // 2KB uncompressed payload
			assert.NotEmpty(t, payload.Bytes(), "Must have data available")

			req := httptest.NewRequest(http.MethodPost, "/", payload)
			req.Header.Set("Content-Encoding", tc.encoding)

			resp := httptest.NewRecorder()

			h.ServeHTTP(resp, req)

			assert.Equal(t, http.StatusBadRequest, resp.Code, "Must match the expected code")
			assert.Empty(t, resp.Body.String(), "Must match the returned string")
		})
	}
}

func TestSnappyBlockRejectsOversizedDecodedLen(t *testing.T) {
	t.Parallel()

	const maxBody = 1024

	// Build a small compressed payload that decodes to more than maxBody.
	// 8 KiB of zeros compresses to a handful of bytes with snappy block format.
	payload := snappy.Encode(nil, make([]byte, 8*1024))
	require.Less(t, len(payload), maxBody, "compressed payload must be smaller than limit to prove amplification")

	downstreamCalled := false
	h := httpContentDecompressor(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			downstreamCalled = true
		}),
		maxBody,
		defaultErrorHandler,
		defaultCompressionAlgorithms(),
		nil, // let the decompressor install the size-aware snappy handler
	)

	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
	req.Header.Set("Content-Encoding", "snappy")

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)

	assert.Equal(t, http.StatusBadRequest, resp.Code)
	assert.Contains(t, resp.Body.String(), "decoded size exceeds max request body size")
	assert.False(t, downstreamCalled, "downstream handler must not run when request is rejected")
}

func TestSnappyBlockRejectsOversizedDecodedLenBeforeCompressedBodyLimit(t *testing.T) {
	t.Parallel()

	const maxBody = 1024

	payload := make([]byte, binary.MaxVarintLen64+maxBody+1)
	n := binary.PutUvarint(payload, maxBody+1)
	payload = payload[:n+maxBody+1]
	require.Greater(t, len(payload), maxBody)

	downstreamCalled := false
	h := maxRequestBodySizeInterceptor(
		httpContentDecompressor(
			http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				downstreamCalled = true
			}),
			maxBody,
			defaultErrorHandler,
			defaultCompressionAlgorithms(),
			nil,
		),
		maxBody,
	)

	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
	req.Header.Set("Content-Encoding", "snappy")

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)

	assert.Equal(t, http.StatusBadRequest, resp.Code)
	assert.Contains(t, resp.Body.String(), "decoded size exceeds max request body size")
	assert.False(t, downstreamCalled, "downstream handler must not run when request is rejected")
}

func TestSnappyBlockClosesOriginalBody(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		maxBody   int64
		payload   []byte
		wantError string
	}{
		{
			name:    "valid",
			maxBody: 1024,
			payload: snappy.Encode(nil, []byte("request body")),
		},
		{
			name:      "oversized",
			maxBody:   1024,
			payload:   snappy.Encode(nil, make([]byte, 8*1024)),
			wantError: "snappy: decoded size exceeds max request body size",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			body := &closeTrackingReadCloser{Reader: bytes.NewReader(tc.payload)}
			newBody, err := newSnappyHandler(tc.maxBody)(body)

			assert.True(t, body.closed)
			if tc.wantError != "" {
				require.EqualError(t, err, tc.wantError)
				assert.Nil(t, newBody)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, newBody)
			require.NoError(t, newBody.Close())
		})
	}
}

func TestPooledZstdReadCloserReadAfterClose(t *testing.T) {
	h := httpContentDecompressor(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			buf := make([]byte, 1024)
			_, err := r.Body.Read(buf)
			assert.NoError(t, err)
			err = r.Body.Close()
			assert.NoError(t, err)
			_, err = r.Body.Read(buf)
			assert.ErrorIs(t, err, zstd.ErrDecoderClosed)
			w.WriteHeader(http.StatusBadRequest)
		}),
		defaultMaxRequestBodySize,
		defaultErrorHandler,
		defaultCompressionAlgorithms(),
		availableDecoders,
	)

	payload := compressZstd(t, make([]byte, 2*1024)) // 2KB uncompressed payload
	assert.NotEmpty(t, payload.Bytes(), "Must have data available")

	req := httptest.NewRequest(http.MethodPost, "/", payload)
	req.Header.Set("Content-Encoding", "zstd")

	resp := httptest.NewRecorder()

	h.ServeHTTP(resp, req)

	assert.Equal(t, http.StatusBadRequest, resp.Code, "Must match the expected code")
	assert.Empty(t, resp.Body.String(), "Must match the returned string")
}

func TestZstdRejectsOversizedWindow(t *testing.T) {
	// A 10-byte frame whose header declares a 512MiB window: the decoder
	// allocates the window as soon as it parses the header, before it produces
	// any output.
	payload := []byte{
		0x28, 0xb5, 0x2f, 0xfd, // frame magic
		0x00,             // frame header descriptor: no content size, no checksum
		19 << 3,          // window descriptor: 2^29 = 512MiB
		0x09, 0x00, 0x00, // last block, raw, 1 byte
		0x41, // block payload
	}
	var header zstd.Header
	require.NoError(t, header.Decode(payload))
	require.Equal(t, uint64(512*1024*1024), header.WindowSize)

	var readErr error
	h := httpContentDecompressor(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, readErr = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusBadRequest)
		}),
		defaultMaxRequestBodySize,
		defaultErrorHandler,
		defaultCompressionAlgorithms(),
		nil,
	)

	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
	req.Header.Set(headerContentEncoding, "zstd")

	resp := httptest.NewRecorder()
	allocated := allocatedBytes(func() { h.ServeHTTP(resp, req) })

	require.ErrorIs(t, readErr, zstd.ErrWindowSizeExceeded)
	assert.Less(t, allocated, uint64(4*1024*1024), "decoder must not allocate the window the frame declares")
}

func TestZstdDecodesFrameFromDefaultEncoder(t *testing.T) {
	// A default-configured encoder that does not buffer the whole payload
	// declares its 8MiB window instead of the content size, so the window bound
	// must stay above the configured max request body size for this frame to
	// keep decoding.
	body := bytes.Repeat([]byte("collector payload "), 64*1024)
	var buf bytes.Buffer
	zw, err := zstd.NewWriter(&buf)
	require.NoError(t, err)
	_, err = zw.Write(body)
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	var header zstd.Header
	require.NoError(t, header.Decode(buf.Bytes()))
	require.Greater(t, header.WindowSize, uint64(2*1024*1024), "frame must declare a window above the request body limit")

	h := httpContentDecompressor(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, readErr := io.ReadAll(r.Body)
			assert.NoError(t, readErr)
			assert.Equal(t, body, got)
			w.WriteHeader(http.StatusOK)
		}),
		2*1024*1024,
		defaultErrorHandler,
		defaultCompressionAlgorithms(),
		nil,
	)

	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(buf.Bytes()))
	req.Header.Set(headerContentEncoding, "zstd")

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)

	assert.Equal(t, http.StatusOK, resp.Code)
}

func TestZstdWindowBound(t *testing.T) {
	for _, tc := range []struct {
		name    string
		maxBody int64
		want    uint64
	}{
		{name: "unset", maxBody: 0, want: zstdDefaultEncoderWindow},
		{name: "below default encoder window", maxBody: 1 << 20, want: zstdDefaultEncoderWindow},
		{name: "above default encoder window", maxBody: 20 << 20, want: 20 << 20},
		{name: "clamped to the library ceiling", maxBody: 1 << 30, want: zstd.MaxWindowSize},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, zstdWindowBound(tc.maxBody))
		})
	}
}

// allocatedBytes reports the bytes allocated while fn runs.
func allocatedBytes(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

type closeTrackingReadCloser struct {
	io.Reader
	closed bool
}

func (ctrc *closeTrackingReadCloser) Close() error {
	ctrc.closed = true
	return nil
}

func compressGzip(tb testing.TB, body []byte) *bytes.Buffer {
	var buf bytes.Buffer
	gw, _ := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
	_, err := gw.Write(body)
	require.NoError(tb, err)
	require.NoError(tb, gw.Close())
	return &buf
}

func compressZlib(tb testing.TB, body []byte) *bytes.Buffer {
	var buf bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&buf, zlib.DefaultCompression)
	_, err := zw.Write(body)
	require.NoError(tb, err)
	require.NoError(tb, zw.Close())
	return &buf
}

func compressSnappyFramed(tb testing.TB, body []byte) *bytes.Buffer {
	var buf bytes.Buffer
	sw := snappy.NewBufferedWriter(&buf)
	_, err := sw.Write(body)
	require.NoError(tb, err)
	require.NoError(tb, sw.Close())
	return &buf
}

func compressSnappy(tb testing.TB, body []byte) *bytes.Buffer {
	var buf bytes.Buffer
	compressed := snappy.Encode(nil, body)
	_, err := buf.Write(compressed)
	require.NoError(tb, err)
	return &buf
}

func compressZstd(tb testing.TB, body []byte) *bytes.Buffer {
	var buf bytes.Buffer
	compression := zstd.SpeedFastest
	encoderLevel := zstd.WithEncoderLevel(compression)
	zw, _ := zstd.NewWriter(&buf, encoderLevel)
	_, err := zw.Write(body)
	require.NoError(tb, err)
	require.NoError(tb, zw.Close())
	return &buf
}

func compressLz4(tb testing.TB, body []byte) *bytes.Buffer {
	var buf bytes.Buffer
	lz := lz4.NewWriter(&buf)
	_, err := lz.Write(body)
	require.NoError(tb, err)
	require.NoError(tb, lz.Close())
	return &buf
}
