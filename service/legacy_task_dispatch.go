package service

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
)

type legacyTaskDispatchEvidenceKey struct{}

// WithLegacyTaskDispatchEvidence tracks whether the legacy submission reached
// a transport that may have written the POST before returning an error.
func WithLegacyTaskDispatchEvidence(ctx context.Context) (context.Context, func() bool) {
	var mayHaveSent atomic.Bool
	return context.WithValue(ctx, legacyTaskDispatchEvidenceKey{}, &mayHaveSent), mayHaveSent.Load
}

// TrackLegacyTaskDispatch instruments the per-request HTTP client copy only
// for a legacy task submission.
func TrackLegacyTaskDispatch(client *http.Client, request *http.Request) {
	mayHaveSent, ok := request.Context().Value(legacyTaskDispatchEvidenceKey{}).(*atomic.Bool)
	if !ok {
		return
	}
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client.Transport = legacyTaskDispatchTransport{transport: transport, mayHaveSent: mayHaveSent}
}

type legacyTaskDispatchTransport struct {
	transport   http.RoundTripper
	mayHaveSent *atomic.Bool
}

func (t legacyTaskDispatchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}

	switch t.transport.(type) {
	case *http.Transport, *shardedRoundTripper:
		// Once a connection is handed to the request, a transport error may
		// have followed a partial write. Validation or dialing can fail earlier.
		trace := &httptrace.ClientTrace{
			GotConn:              func(httptrace.GotConnInfo) { t.mayHaveSent.Store(true) },
			WroteHeaders:         func() { t.mayHaveSent.Store(true) },
			WroteRequest:         func(httptrace.WroteRequestInfo) { t.mayHaveSent.Store(true) },
			GotFirstResponseByte: func() { t.mayHaveSent.Store(true) },
		}
		return t.transport.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	default:
		// An arbitrary transport can write without emitting trace events.
		t.mayHaveSent.Store(true)
		return t.transport.RoundTrip(req)
	}
}
