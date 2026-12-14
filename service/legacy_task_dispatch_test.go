package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type legacyTaskTestRoundTripper func(*http.Request) (*http.Response, error)

func (f legacyTaskTestRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestLegacyTaskDispatchEvidenceDistinguishesPreSendFailuresFromUntracedTransport(t *testing.T) {
	dialErr := errors.New("dial stopped before making a connection")
	transport := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, dialErr
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	policy := defaultHTTPTransportPolicy()
	policy.Shards = 2
	shardedTransport := newShardedRoundTripper(policy, transport.Clone)
	t.Cleanup(shardedTransport.CloseIdleConnections)

	untracedTransport := legacyTaskTestRoundTripper(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if string(body) != "task request" {
			return nil, errors.New("test transport did not read task request")
		}
		return nil, io.ErrUnexpectedEOF
	})

	for _, tc := range []struct {
		name          string
		transport     http.RoundTripper
		invalidHeader bool
		errorText     string
		mayHaveSent   bool
	}{
		{"dial failure", transport, false, dialErr.Error(), false},
		{"invalid header", transport, true, "invalid header field value", false},
		{"sharded invalid header", shardedTransport, true, "invalid header field value", false},
		{"untraced dispatch", untracedTransport, false, io.ErrUnexpectedEOF.Error(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, mayHaveSent := WithLegacyTaskDispatchEvidence(context.Background())
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://test.invalid/tasks", strings.NewReader("task request"))
			require.NoError(t, err)
			if tc.invalidHeader {
				req.Header.Set("X-Test", "invalid\nvalue")
			}
			client := &http.Client{Transport: tc.transport}
			TrackLegacyTaskDispatch(client, req)

			response, err := client.Do(req)

			require.ErrorContains(t, err, tc.errorText)
			require.Nil(t, response)
			assert.Equal(t, tc.mayHaveSent, mayHaveSent())
		})
	}
}
