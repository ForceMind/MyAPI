package common

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestChatDispatchTimingReportsMeasuredStagesAndUnsentExit(t *testing.T) {
	ingress := time.Unix(100, 0)
	timing := &ChatDispatchTiming{}
	timing.starts[ChatDispatchIngress] = ingress
	timing.markStage(ChatDispatchAuthentication, ingress.Add(5*time.Millisecond))
	timing.markStage(ChatDispatchRouting, ingress.Add(12*time.Millisecond))
	timing.bodyReadStartedAt = ingress.Add(13 * time.Millisecond)
	timing.bodyReadFinishedAt = ingress.Add(18 * time.Millisecond)
	timing.markStage(ChatDispatchTokenEstimate, ingress.Add(20*time.Millisecond))

	fields := timing.LogFields(ingress.Add(47 * time.Millisecond))
	require.Equal(t, " pre_dispatch_elapsed_ms=47 last_phase=token_estimate request_end_at_unix_ms=100047 ingress_checks_ms=5 authentication_ms=7 routing_ms=8 token_estimate_ms=27 body_read_and_store_ms=5", fields)
}

func TestChatDispatchTimingDoesNotReplaceFirstGenerationWithLaterAttempts(t *testing.T) {
	ingress := time.Unix(200, 0)
	timing := &ChatDispatchTiming{}
	timing.starts[ChatDispatchIngress] = ingress
	timing.markStage(ChatDispatchConversion, ingress.Add(12*time.Millisecond))
	timing.firstHTTPStartedAt = ingress.Add(20 * time.Millisecond)
	timing.firstHTTPReturnedAt = ingress.Add(28 * time.Millisecond)
	timing.firstHTTPHasHeaders = true
	timing.markStage(ChatDispatchAdmission, ingress.Add(35*time.Millisecond))

	fields := timing.LogFields(ingress.Add(50 * time.Millisecond))
	require.Equal(t, " pre_dispatch_elapsed_ms=20 last_phase=upstream_headers request_end_at_unix_ms=200050 ingress_checks_ms=12 conversion_ms=8 first_generation_http_at_unix_ms=200020 first_generation_http_ms=8 first_generation_headers_at_unix_ms=200028", fields)
}
