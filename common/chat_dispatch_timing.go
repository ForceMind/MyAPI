package common

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const chatDispatchTimingKey = "myapi_chat_dispatch_timing"

type ChatDispatchStage uint8

const (
	ChatDispatchIngress ChatDispatchStage = iota
	ChatDispatchAuthentication
	ChatDispatchRequestLog
	ChatDispatchRateLimit
	ChatDispatchRouting
	ChatDispatchRelaySetup
	ChatDispatchValidation
	ChatDispatchRelayInfo
	ChatDispatchTokenMetadata
	ChatDispatchSensitiveCheck
	ChatDispatchTokenEstimate
	ChatDispatchInputLimit
	ChatDispatchPricing
	ChatDispatchPreconsume
	ChatDispatchAttemptPreparation
	ChatDispatchConversion
	ChatDispatchAdmission
	chatDispatchStageCount
)

var chatDispatchStageNames = [chatDispatchStageCount]string{
	ChatDispatchIngress:            "ingress_checks",
	ChatDispatchAuthentication:     "authentication",
	ChatDispatchRequestLog:         "request_log",
	ChatDispatchRateLimit:          "rate_limit",
	ChatDispatchRouting:            "routing",
	ChatDispatchRelaySetup:         "relay_setup",
	ChatDispatchValidation:         "validation",
	ChatDispatchRelayInfo:          "relay_info",
	ChatDispatchTokenMetadata:      "token_metadata",
	ChatDispatchSensitiveCheck:     "sensitive_check",
	ChatDispatchTokenEstimate:      "token_estimate",
	ChatDispatchInputLimit:         "input_limit",
	ChatDispatchPricing:            "pricing",
	ChatDispatchPreconsume:         "preconsume",
	ChatDispatchAttemptPreparation: "attempt_preparation",
	ChatDispatchConversion:         "conversion",
	ChatDispatchAdmission:          "dispatch_admission",
}

// ChatDispatchTiming tracks the main request goroutine up to its first
// generation HTTP call. Later attempts cannot replace the recorded stages.
type ChatDispatchTiming struct {
	starts              [chatDispatchStageCount]time.Time
	lastStage           ChatDispatchStage
	bodyReadStartedAt   time.Time
	bodyReadFinishedAt  time.Time
	bodyReadTime        time.Duration
	bodyStorage         string
	routingFinishedAt   time.Time
	firstHTTPStartedAt  time.Time
	firstHTTPReturnedAt time.Time
	firstHTTPHasHeaders bool
}

func StartChatDispatchTiming(c *gin.Context, ingressAt time.Time) *ChatDispatchTiming {
	timing := &ChatDispatchTiming{}
	timing.starts[ChatDispatchIngress] = ingressAt
	c.Set(chatDispatchTimingKey, timing)
	return timing
}

func chatDispatchTimingFromContext(c *gin.Context) *ChatDispatchTiming {
	if c == nil {
		return nil
	}
	value, _ := c.Get(chatDispatchTimingKey)
	timing, _ := value.(*ChatDispatchTiming)
	return timing
}

func MarkChatDispatchStage(c *gin.Context, stage ChatDispatchStage) {
	if timing := chatDispatchTimingFromContext(c); timing != nil {
		timing.markStage(stage, time.Now())
	}
}

func (t *ChatDispatchTiming) markStage(stage ChatDispatchStage, at time.Time) {
	if !t.firstHTTPStartedAt.IsZero() || stage <= t.lastStage || stage >= chatDispatchStageCount {
		return
	}
	t.starts[stage] = at
	t.lastStage = stage
}

// FinishChatRouting runs on early returns and immediately before the relay.
// Only the first finish belongs to the initial selection.
func FinishChatRouting(c *gin.Context) {
	t := chatDispatchTimingFromContext(c)
	if t != nil && t.routingFinishedAt.IsZero() && !t.starts[ChatDispatchRouting].IsZero() {
		t.routingFinishedAt = time.Now()
	}
}

// DispatchDurations keeps a measured sub-millisecond stage distinct from one
// that never ran. The HTTP duration ends at headers or a transport error.
type DispatchDurations struct {
	ReaderMS           *int64 `json:"body_reader_ms,omitempty"`
	Storage            string `json:"body_storage,omitempty"`
	BodyReadAndStoreMS *int64 `json:"body_read_and_store_ms,omitempty"`
	RoutingMS          *int64 `json:"routing_ms,omitempty"`
	GenerationHTTPMS   *int64 `json:"first_generation_http_ms,omitempty"`
	ReceivedHeaders    *bool  `json:"first_generation_headers_received,omitempty"`
}

// Measure time inside the original reader, including network waits and any
// decompression. The remaining time includes allocation, copying and storage.
type timedBodyReader struct {
	source io.Reader
	timing *ChatDispatchTiming
}

func (r timedBodyReader) Read(p []byte) (int, error) {
	start := time.Now()
	n, err := r.source.Read(p)
	r.timing.bodyReadTime += time.Since(start)
	return n, err
}

func DispatchTimingSnapshot(c *gin.Context) *DispatchDurations {
	return chatDispatchTimingFromContext(c).durations()
}

func (t *ChatDispatchTiming) durations() *DispatchDurations {
	if t == nil {
		return nil
	}
	var d DispatchDurations
	if !t.bodyReadFinishedAt.IsZero() {
		d.BodyReadAndStoreMS = GetPointer(t.bodyReadFinishedAt.Sub(t.bodyReadStartedAt).Milliseconds())
		if t.bodyStorage != "" {
			d.ReaderMS = GetPointer(t.bodyReadTime.Milliseconds())
			d.Storage = t.bodyStorage
		}
	}
	if !t.routingFinishedAt.IsZero() {
		d.RoutingMS = GetPointer(t.routingFinishedAt.Sub(t.starts[ChatDispatchRouting]).Milliseconds())
	}
	if !t.firstHTTPReturnedAt.IsZero() {
		d.GenerationHTTPMS = GetPointer(t.firstHTTPReturnedAt.Sub(t.firstHTTPStartedAt).Milliseconds())
		d.ReceivedHeaders = GetPointer(t.firstHTTPHasHeaders)
	}
	if d == (DispatchDurations{}) {
		return nil
	}
	return &d
}

func DispatchAccessLogFields(keys map[string]any) string {
	t, _ := keys[chatDispatchTimingKey].(*ChatDispatchTiming)
	d := t.durations()
	if d == nil {
		return ""
	}
	var fields strings.Builder
	fields.WriteString(" |")
	if d.BodyReadAndStoreMS != nil {
		fmt.Fprintf(&fields, " body_read_and_store_ms=%d", *d.BodyReadAndStoreMS)
		if d.ReaderMS != nil {
			fmt.Fprintf(&fields, " body_reader_ms=%d body_storage=%s", *d.ReaderMS, d.Storage)
		}
	}
	if d.RoutingMS != nil {
		fmt.Fprintf(&fields, " routing_ms=%d", *d.RoutingMS)
	}
	if d.GenerationHTTPMS != nil {
		fmt.Fprintf(&fields, " first_generation_http_ms=%d first_generation_headers_received=%t", *d.GenerationHTTPMS, *d.ReceivedHeaders)
	}
	return fields.String()
}

// StartChatGenerationHTTP marks the first local Client.Do call for generation.
// The timestamp cannot establish when the provider received the request.
func StartChatGenerationHTTP(c *gin.Context) *ChatDispatchTiming {
	timing := chatDispatchTimingFromContext(c)
	if timing == nil || !timing.firstHTTPStartedAt.IsZero() {
		return nil
	}
	timing.firstHTTPStartedAt = time.Now()
	return timing
}

func (t *ChatDispatchTiming) FinishChatGenerationHTTP(receivedHeaders bool) {
	t.firstHTTPReturnedAt = time.Now()
	t.firstHTTPHasHeaders = receivedHeaders
}

// LogFields contains phase names and times only. Reading and storing the body
// can happen inside another stage, so its duration is reported separately.
func (t *ChatDispatchTiming) LogFields(endedAt time.Time) string {
	beforeDispatchEnd := endedAt
	lastPhase := chatDispatchStageNames[t.lastStage]
	if !t.firstHTTPStartedAt.IsZero() {
		beforeDispatchEnd = t.firstHTTPStartedAt
		lastPhase = "upstream_http"
		if t.firstHTTPHasHeaders {
			lastPhase = "upstream_headers"
		}
	}

	var fields strings.Builder
	fmt.Fprintf(&fields, " pre_dispatch_elapsed_ms=%d last_phase=%s request_end_at_unix_ms=%d",
		beforeDispatchEnd.Sub(t.starts[ChatDispatchIngress]).Milliseconds(), lastPhase, endedAt.UnixMilli())
	previous := ChatDispatchIngress
	for stage := ChatDispatchIngress + 1; stage <= t.lastStage; stage++ {
		if t.starts[stage].IsZero() {
			continue
		}
		fmt.Fprintf(&fields, " %s_ms=%d", chatDispatchStageNames[previous], t.starts[stage].Sub(t.starts[previous]).Milliseconds())
		previous = stage
	}
	fmt.Fprintf(&fields, " %s_ms=%d", chatDispatchStageNames[previous], beforeDispatchEnd.Sub(t.starts[previous]).Milliseconds())

	if !t.bodyReadFinishedAt.IsZero() {
		fmt.Fprintf(&fields, " body_read_and_store_ms=%d", t.bodyReadFinishedAt.Sub(t.bodyReadStartedAt).Milliseconds())
	}
	if !t.firstHTTPStartedAt.IsZero() {
		fmt.Fprintf(&fields, " first_generation_http_at_unix_ms=%d", t.firstHTTPStartedAt.UnixMilli())
	}
	if !t.firstHTTPReturnedAt.IsZero() {
		fmt.Fprintf(&fields, " first_generation_http_ms=%d", t.firstHTTPReturnedAt.Sub(t.firstHTTPStartedAt).Milliseconds())
	}
	if t.firstHTTPHasHeaders {
		fmt.Fprintf(&fields, " first_generation_headers_at_unix_ms=%d", t.firstHTTPReturnedAt.UnixMilli())
	}
	return fields.String()
}
