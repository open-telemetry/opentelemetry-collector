// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlpreceiver

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	spb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pprofile/pprofileotlp"
	"go.opentelemetry.io/collector/pdata/testdata"
	"go.opentelemetry.io/collector/receiver/otlpreceiver/internal/metadata"
	"go.opentelemetry.io/collector/receiver/otlpreceiver/internal/profiles"
	"go.opentelemetry.io/collector/receiver/receiverhelper"
	"go.opentelemetry.io/collector/receiver/receiverhelper/xreceiverhelper"
	"go.opentelemetry.io/collector/receiver/receivertest"
)

func TestHTTPProfilesRejectsOutOfRangeDictionaryIndices(t *testing.T) {
	t.Parallel()
	for _, contentType := range []string{pbContentType, jsonContentType} {
		t.Run(contentType, func(t *testing.T) {
			t.Parallel()
			sink := new(consumertest.ProfilesSink)
			set := receivertest.NewNopSettings(metadata.Type)
			obs, err := xreceiverhelper.NewObsReport(receiverhelper.ObsReportSettings{
				ReceiverID: set.ID, Transport: "http", ReceiverCreateSettings: set,
			})
			require.NoError(t, err)
			receiver := profiles.New(sink, obs)

			// The sample refers to a stack that the dictionary does not hold.
			data := testdata.GenerateProfiles(1)
			sample := data.ResourceProfiles().At(0).ScopeProfiles().At(0).Profiles().At(0).Samples().At(0)
			sample.SetStackIndex(int32(data.Dictionary().StackTable().Len()))

			request := pprofileotlp.NewExportRequestFromProfiles(data)
			var body []byte
			if contentType == pbContentType {
				body, err = request.MarshalProto()
			} else {
				body, err = request.MarshalJSON()
			}
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, defaultProfilesURLPath, bytes.NewReader(body))
			req.Header.Set("Content-Type", contentType)
			resp := httptest.NewRecorder()
			handleProfiles(resp, req, receiver)

			assert.Equal(t, http.StatusBadRequest, resp.Code)
			assert.Empty(t, sink.AllProfiles())
			st := &spb.Status{}
			if contentType == pbContentType {
				require.NoError(t, proto.Unmarshal(resp.Body.Bytes(), st))
			} else {
				require.NoError(t, protojson.Unmarshal(resp.Body.Bytes(), st))
			}
			assert.Equal(t, int32(codes.InvalidArgument), st.Code)
			assert.Contains(t, st.Message, "stack index")
			assert.Contains(t, st.Message, "out of bounds")
		})
	}
}
