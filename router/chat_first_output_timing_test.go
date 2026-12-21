package router

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/middleware"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/relay/helper"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/ForceMind/MyAPI/service"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGatewayResponseMetadata(t *testing.T) {
	for _, current := range []bool{false, true} {
		headers := http.Header{}
		headers.Set("X-Oneapi-Request-Id", "legacy-upstream")
		headers.Set("X-New-Api-Version", "legacy-version")
		headers.Set("X-New-Api-Other-Ratios", "legacy-ratios")
		headers.Set("X-NewAPI-Trace", "old")
		headers.Set("X-Test-Provider", "kept")
		want := "legacy-upstream"
		if current {
			headers.Set("X-MyAPI-Request-Id", "current-upstream")
			headers.Set("X-MyAPI-Version", "upstream-version")
			want = "current-upstream"
		}
		require.Equal(t, want, common.GatewayRequestID(headers))
		engine := gin.New()
		engine.Use(middleware.RequestId(), middleware.Version())
		engine.GET("/", func(c *gin.Context) {
			service.IOCopyBytesGracefully(c, &http.Response{Header: headers, StatusCode: http.StatusOK}, []byte("{}"))
			require.Equal(t, want, c.GetString(common.UpstreamRequestIdKey))
		})
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		got := rec.Result().Header
		require.Equal(t, common.Version, got.Get("X-MyAPI-Version"))
		require.NotEmpty(t, got.Get("X-MyAPI-Request-Id"))
		require.NotEqual(t, want, got.Get("X-MyAPI-Request-Id"))
		require.Equal(t, "kept", got.Get("X-Test-Provider"))
		for name := range got {
			require.NotRegexp(t, "(?i)^x-(new|one)-?api-", name)
		}
	}
}

func captureChatTimingLogs(t *testing.T) func(event string) []string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "timing")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, file.Close()) })
	common.LogWriterMu.Lock()
	previous := gin.DefaultWriter
	gin.DefaultWriter = file
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultWriter = previous
		common.LogWriterMu.Unlock()
	})
	return func(event string) []string {
		data, err := os.ReadFile(file.Name())
		require.NoError(t, err)
		var result []string
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, " | "+event+" ") {
				result = append(result, strings.TrimSpace(line))
			}
		}
		return result
	}
}

func TestResponsesChatFirstOutputTimingMatchesClientRequestID(t *testing.T) {
	readTimings := captureChatTimingLogs(t)
	fixture := newCodexSessionHeadersFixture(t, "gpt-5-codex", false, false, "", func(f *codexSessionHeadersFixture) {
		f.responseSSE = responsesChatTerminalPrefix +
			"data: " + `{"type":"response.output_text.delta","delta":"second-visible-chunk"}` + "\n\n" +
			responsesChatTerminalSuccess
	})
	engine := gin.New()
	engine.Use(middleware.RequestId())
	SetRelayRouter(engine)
	server := httptest.NewServer(engine)
	t.Cleanup(func() {
		server.Close()
		// Relay accounting publishes metrics asynchronously. Drain it before
		// the shared router fixture restores its Redis and database globals.
		require.Eventually(t, func() bool { return gopool.WorkerCount() == 0 }, 5*time.Second, time.Millisecond)
	})
	gatewayURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	proxy := httputil.NewSingleHostReverseProxy(gatewayURL)
	type entryEvidence struct {
		requestID string
		enteredAt time.Time
	}
	entryRequests := make(chan entryEvidence, 2)
	entry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enteredAt := time.Now()
		proxy.ServeHTTP(w, r)
		entryRequests <- entryEvidence{requestID: w.Header().Get(common.RequestIdKey), enteredAt: enteredAt}
	}))
	t.Cleanup(entry.Close)

	var baseline string
	var baselineCharge int64
	var before model.Token
	require.NoError(t, model.DB.Where("key = ?", fixture.tokenKey).First(&before).Error)
	for _, enabled := range []bool{false, true} {
		t.Setenv("MYAPI_CHAT_FIRST_OUTPUT_TIMING_ENABLED", strconv.FormatBool(enabled))
		started := time.Now().UnixMilli()
		req, err := http.NewRequest(http.MethodPost, entry.URL+"/v1/chat/completions?private=synthetic-query-marker", strings.NewReader(
			`{"model":"gpt-5-codex","messages":[{"role":"user","content":"synthetic-private-prompt"}],"stream":true,"stream_options":{"include_usage":true}}`,
		))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer sk-"+fixture.tokenKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(common.RequestIdKey, "client-supplied-id")
		resp, err := entry.Client().Do(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		id := resp.Header.Get(common.RequestIdKey)
		require.NotEmpty(t, id)
		require.NotEqual(t, "client-supplied-id", id)

		var wire bytes.Buffer
		scanner := bufio.NewScanner(io.TeeReader(resp.Body, &wire))
		var clientTextAt time.Time
		var clientResponseID string
		for scanner.Scan() {
			data, ok := strings.CutPrefix(scanner.Text(), "data: ")
			if !ok || data == "[DONE]" || !clientTextAt.IsZero() {
				continue
			}
			var frame dto.ChatCompletionsStreamResponse
			require.NoError(t, common.UnmarshalJsonStr(data, &frame))
			for _, choice := range frame.Choices {
				if choice.Delta.GetContentString() != "" {
					clientTextAt = time.Now()
					clientResponseID = frame.Id
					break
				}
			}
		}
		require.NoError(t, scanner.Err())
		require.NoError(t, resp.Body.Close())
		atEntry := <-entryRequests
		require.Equal(t, id, atEntry.requestID)
		require.False(t, clientTextAt.IsZero())
		require.Equal(t, "chatcmpl-"+id, clientResponseID)
		require.Contains(t, wire.String(), "synthetic-stream-prefix")
		require.Contains(t, wire.String(), "second-visible-chunk")
		// Only the generated response ID and creation time vary across requests.
		body := strings.ReplaceAll(wire.String(), clientResponseID, "chatcmpl-normalized")
		body = regexp.MustCompile(`"created":\d+`).ReplaceAllString(body, `"created":0`)

		var after model.Token
		require.NoError(t, model.DB.First(&after, before.Id).Error)
		charge := before.RemainQuota - after.RemainQuota
		require.Positive(t, charge)
		require.Equal(t, charge, after.UsedQuota-before.UsedQuota)
		before = after

		timings := readTimings("chat_first_output_timing")
		dispatchTimings := readTimings("chat_pre_dispatch_timing")
		if !enabled {
			baseline = body
			baselineCharge = charge
			require.Empty(t, timings)
			require.Empty(t, dispatchTimings)
			continue
		}
		require.Equal(t, baseline, body)
		require.Equal(t, baselineCharge, charge)
		require.Len(t, timings, 1)
		fields := regexp.MustCompile(`\| ([^ ]+) \| chat_first_output_timing route=/v1/chat/completions ingress_at_unix_ms=(\d+) first_output_at_unix_ms=(\d+) first_output_event=text$`).FindStringSubmatch(timings[0])
		require.Len(t, fields, 4, timings[0])
		require.Equal(t, id, fields[1])
		ingressAt, err := strconv.ParseInt(fields[2], 10, 64)
		require.NoError(t, err)
		outputAt, err := strconv.ParseInt(fields[3], 10, 64)
		require.NoError(t, err)
		require.GreaterOrEqual(t, atEntry.enteredAt.UnixMilli(), started)
		require.GreaterOrEqual(t, ingressAt, atEntry.enteredAt.UnixMilli())
		require.GreaterOrEqual(t, outputAt, ingressAt)
		require.LessOrEqual(t, outputAt, time.Now().UnixMilli())
		require.GreaterOrEqual(t, clientTextAt.UnixMilli(), ingressAt)

		require.Len(t, dispatchTimings, 1)
		dispatch := dispatchTimings[0]
		require.Contains(t, dispatch, fmt.Sprintf(" | %s | chat_pre_dispatch_timing route=/v1/chat/completions ingress_at_unix_ms=%d stream=true ", id, ingressAt))
		require.Contains(t, dispatch, " last_phase=upstream_headers ")
		for _, phase := range []string{
			"authentication", "rate_limit", "routing", "body_read_and_store", "validation",
			"token_metadata", "token_estimate", "input_limit", "pricing", "preconsume",
			"attempt_preparation", "conversion", "dispatch_admission",
		} {
			require.Regexp(t, " "+phase+"_ms=[0-9]+", dispatch)
		}
		httpFields := regexp.MustCompile(` first_generation_http_at_unix_ms=(\d+) first_generation_http_ms=\d+ first_generation_headers_at_unix_ms=(\d+)$`).FindStringSubmatch(dispatch)
		require.Len(t, httpFields, 3, dispatch)
		httpStartedAt, err := strconv.ParseInt(httpFields[1], 10, 64)
		require.NoError(t, err)
		headersAt, err := strconv.ParseInt(httpFields[2], 10, 64)
		require.NoError(t, err)
		require.GreaterOrEqual(t, httpStartedAt, ingressAt)
		require.GreaterOrEqual(t, headersAt, httpStartedAt)
		require.GreaterOrEqual(t, outputAt, headersAt)
		for _, sensitive := range []string{"synthetic-private-prompt", "synthetic-query-marker", fixture.tokenKey, "synthetic-header-access"} {
			require.NotContains(t, dispatch, sensitive)
		}
	}
	require.EqualValues(t, 2, fixture.calls.Load())
	require.Zero(t, fixture.external.Load())
}

type chatFirstOutputFailingWriter struct {
	*httptest.ResponseRecorder
}

func (w chatFirstOutputFailingWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("failed-delta")) {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(p)
}

func TestResponsesChatFirstOutputTimingSkipsControlFramesAndFailedWrites(t *testing.T) {
	for _, test := range []struct {
		name, frame, want string
		failed, canceled  bool
	}{
		{name: "no output"},
		{name: "reasoning", frame: `{"choices":[{"delta":{"reasoning_content":"private-reasoning"}}]}`, want: "reasoning"},
		{name: "tool call", frame: `{"choices":[{"delta":{"tool_calls":[{"function":{"name":"private-tool"}}]}}]}`, want: "tool_call"},
		{name: "mixed", frame: `{"choices":[{"delta":{"content":"private-text","reasoning":"private-reasoning"}}]}`, want: "mixed"},
		{name: "failed write", frame: `{"choices":[{"delta":{"content":"failed-delta"}}]}`, failed: true},
		{name: "canceled", frame: `{"choices":[{"delta":{"content":"private-text"}}]}`, canceled: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MYAPI_CHAT_FIRST_OUTPUT_TIMING_ENABLED", "true")
			readTimings := captureChatTimingLogs(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			engine := gin.New()
			engine.Use(middleware.RequestId(), helper.ChatFirstOutputTiming)
			engine.POST("/v1/chat/completions", func(c *gin.Context) {
				common.SetContextKey(c, constant.ContextKeyIsStream, true)
				helper.SetEventStreamHeaders(c)
				require.NoError(t, helper.PingData(c))
				for _, frame := range []string{
					`{"choices":[{"delta":{"role":"assistant","content":""}}]}`,
					`{"choices":[{"delta":{"tool_calls":[{}]},"finish_reason":"stop"}]}`,
					`{"usage":{"total_tokens":10}}`,
					`{"error":{"message":"private-upstream-error"}}`,
				} {
					require.NoError(t, helper.StringData(c, frame))
				}
				if test.canceled {
					cancel()
					require.ErrorIs(t, helper.StringData(c, test.frame), context.Canceled)
					return
				}
				if test.frame != "" {
					require.NoError(t, helper.StringData(c, test.frame))
					require.NoError(t, helper.StringData(c, `{"choices":[{"delta":{"content":"later-private-text"}}]}`))
				}
				helper.Done(c)
			})
			rec := httptest.NewRecorder()
			var out http.ResponseWriter = rec
			if test.failed {
				out = chatFirstOutputFailingWriter{rec}
			}
			engine.ServeHTTP(out, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx))

			timings := readTimings("chat_first_output_timing")
			require.Len(t, timings, 1)
			require.Contains(t, timings[0], "ingress_at_unix_ms=")
			require.NotContains(t, timings[0], "private-")
			require.NotContains(t, timings[0], "failed-delta")
			if test.want == "" {
				require.NotContains(t, timings[0], " first_output_event=")
				require.NotContains(t, timings[0], " first_output_at_unix_ms=")
			} else {
				require.Contains(t, timings[0], "first_output_at_unix_ms=")
				require.True(t, strings.HasSuffix(timings[0], " first_output_event="+test.want))
			}
		})
	}
}

func TestResponsesChatPreDispatchTimingRecordsEarlyExit(t *testing.T) {
	for _, test := range []struct {
		name         string
		cancel       bool
		nonStreaming bool
	}{
		{name: "validation_rejected"},
		{name: "request_canceled", cancel: true},
		{name: "known_nonstreaming", nonStreaming: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MYAPI_CHAT_FIRST_OUTPUT_TIMING_ENABLED", "true")
			readTimings := captureChatTimingLogs(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			application := gin.New()
			application.Use(middleware.RequestId(), helper.ChatFirstOutputTiming)
			application.POST("/v1/chat/completions", func(c *gin.Context) {
				common.MarkChatDispatchStage(c, common.ChatDispatchValidation)
				if test.nonStreaming {
					common.SetContextKey(c, constant.ContextKeyIsStream, false)
				}
				if test.cancel {
					cancel()
					return
				}
				c.AbortWithStatus(http.StatusBadRequest)
			})
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
			application.ServeHTTP(response, request)

			require.Empty(t, readTimings("chat_first_output_timing"))
			timings := readTimings("chat_pre_dispatch_timing")
			if test.nonStreaming {
				require.Empty(t, timings)
				return
			}
			require.Len(t, timings, 1)
			requestID := response.Header().Get(common.RequestIdKey)
			require.NotEmpty(t, requestID)
			require.Contains(t, timings[0], " | "+requestID+" | chat_pre_dispatch_timing ")
			require.Contains(t, timings[0], " stream=unknown ")
			require.Contains(t, timings[0], " last_phase=validation ")
			require.Regexp(t, ` validation_ms=\d+$`, timings[0])
			require.NotContains(t, timings[0], "first_generation_http")
		})
	}
}
