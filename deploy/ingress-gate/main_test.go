package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIngressForwardsVerifiedOriginAndPayloadOnce(t *testing.T) {
	type observed struct {
		host, path, query, proto, ip, requestID, body string
	}
	received := make(chan observed, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if !assert.NoError(t, err) {
			return
		}
		received <- observed{r.Host, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("X-Forwarded-Proto"),
			r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Request-Id"), string(body)}
		w.WriteHeader(http.StatusCreated)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	g := &gate{status: gateStatus{Accepting: true}}
	server := httptest.NewServer(g.forward(target))
	defer server.Close()
	r, err := http.NewRequest(http.MethodPost, server.URL+"/v1/test%2Fid?name=a%2Fb&repeat=1&repeat=2", strings.NewReader("original body"))
	require.NoError(t, err)
	r.Host = "direct.example.test"
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-For", "192.0.2.13")
	r.Header.Set("X-Request-Id", "synthetic-request")
	response, err := server.Client().Do(r)
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, http.StatusCreated, response.StatusCode)
	assert.Equal(t, observed{"direct.example.test", "/v1/test%2Fid", "name=a%2Fb&repeat=1&repeat=2",
		"https", "192.0.2.13", "synthetic-request", "original body"}, <-received)
}

func TestIngressLostUpstreamReplyIsUncertainWithoutReplay(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, err := io.Copy(io.Discard, r.Body)
		if !assert.NoError(t, err) {
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if assert.NoError(t, err) {
			conn.Close()
		}
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	g := &gate{status: gateStatus{Accepting: true}}
	server := httptest.NewServer(g.forward(target))
	defer server.Close()
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions", strings.NewReader("synthetic write"))
	require.NoError(t, err)
	req.Header.Set("Idempotency-Key", "synthetic-key")
	response, err := server.Client().Do(req)
	require.NoError(t, err)
	defer response.Body.Close()
	assert.Equal(t, http.StatusBadGateway, response.StatusCode)
	assert.EqualValues(t, 1, calls.Load())
	g.mu.Lock()
	defer g.mu.Unlock()
	assert.Zero(t, g.status.Active)
	assert.EqualValues(t, 1, g.status.Uncertain)
}
