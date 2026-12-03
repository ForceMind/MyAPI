package router

import (
	"bufio"
	"bytes"
	"context"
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
	"github.com/ForceMind/MyAPI/relay/helper"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func captureChatFirstOutputTiming(t *testing.T) func() []string {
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
	return func() []string {
		data, err := os.ReadFile(file.Name())
		require.NoError(t, err)
		var result []string
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, " | chat_first_output_timing ") {
				result = append(result, strings.TrimSpace(line))
			}
		}
		return result
	}
}

func TestResponsesChatFirstOutputTimingMatchesClientRequestID(t *testing.T) {
	readTimings := captureChatFirstOutputTiming(t)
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

		timings := readTimings()
		if !enabled {
			baseline = body
			require.Empty(t, timings)
			continue
		}
		require.Equal(t, baseline, body)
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
			readTimings := captureChatFirstOutputTiming(t)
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

			timings := readTimings()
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
