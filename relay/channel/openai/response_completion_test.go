package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/constant"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	relayconstant "github.com/ForceMind/MyAPI/relay/constant"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/ForceMind/MyAPI/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const completionContentChunk = `{"id":"chatcmpl-completion","object":"chat.completion.chunk","model":"gpt-test","choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":null}]}`
const completionFinishChunk = `{"id":"chatcmpl-completion","object":"chat.completion.chunk","model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`

func completionTestRelayInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: "gpt-test"},
		IsStream:    true,
		DisablePing: true,
		RelayMode:   relayconstant.RelayModeChatCompletions,
		RelayFormat: types.RelayFormatOpenAI,
	}
}

func TestNativeChatFlushesFirstTextBeforeNextUpstreamEvent(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	const role = `data: {"object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant"}}]}` + "\n\n"
	const text = "data: " + completionContentChunk + "\n\n"
	const finish = "data: " + completionFinishChunk + "\n\n"
	const reported = `data: {"object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}` + "\n\n"
	const done = "data: [DONE]\n\n"
	for _, tc := range []struct {
		name, prefix, tail, expected string
		includeUsage                bool
	}{
		{"filter usage", "", finish + reported + done, finish + done, false},
		{"preserve role and usage", role, finish + reported + done, finish + reported + done, true},
		{"text is final data", "", done, done, false},
		{"interrupted after text", "", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, upstream := io.Pipe()
			type result struct {
				usage *dto.Usage
				err   *types.NewAPIError
			}
			resultCh := make(chan result, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, _ := gin.CreateTestContext(w)
				c.Request = r
				info := completionTestRelayInfo()
				info.ShouldIncludeUsage = tc.includeUsage
				usage, apiErr := OaiStreamHandler(c, info, &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/event-stream"}},
					Body:       io.NopCloser(io.MultiReader(strings.NewReader(tc.prefix+text), reader)),
				})
				resultCh <- result{usage, apiErr}
			}))
			defer server.Close()
			defer upstream.Close()
			defer reader.Close()

			client := server.Client()
			client.Timeout = 5 * time.Second
			resp, err := client.Post(server.URL+"/v1/chat/completions", "application/json", nil)
			require.NoError(t, err)
			defer resp.Body.Close()
			// The upstream pipe remains open and empty until the client has
			// actually read the entire first text event, including its boundary.
			first := make([]byte, len(tc.prefix+text))
			_, err = io.ReadFull(resp.Body, first)
			require.NoError(t, err)
			require.Equal(t, tc.prefix+text, string(first))
			if tc.tail != "" {
				_, err = io.WriteString(upstream, tc.tail)
				require.NoError(t, err)
			}
			require.NoError(t, upstream.Close())
			rest, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, string(rest))

			got := <-resultCh
			if tc.tail == "" {
				require.NotNil(t, got.err)
				assert.True(t, types.IsSkipRetryError(got.err))
				assert.Nil(t, got.usage)
				return
			}
			require.Nil(t, got.err)
			require.NotNil(t, got.usage)
			require.NotNil(t, got.usage.BillingUsage)
			if tc.tail == done {
				assert.True(t, got.usage.BillingUsage.Estimated)
			} else {
				assert.Equal(t, 5, got.usage.TotalTokens)
				assert.False(t, got.usage.BillingUsage.Estimated)
			}
		})
	}
}

func TestChatResponseCompletionMarkerRequiresFinishedDeliveredStream(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	for _, tc := range []struct {
		name        string
		body        string
		completed   bool
		interrupted bool
	}{
		{name: "finished stream", body: "data: " + completionContentChunk + "\n\ndata: " + completionFinishChunk + "\n\ndata: [DONE]\n\n", completed: true},
		{name: "malformed terminator", interrupted: true, body: "data: " + completionContentChunk + "\n\ndata: " + completionFinishChunk + "\n\ndata: [DONE]garbage\n\n"},
		{name: "missing finish reason", body: "data: " + completionContentChunk + "\n\ndata: [DONE]\n\n"},
		{name: "empty stream", interrupted: true},
		{name: "eof after content", interrupted: true, body: "data: " + completionContentChunk + "\n\n"},
		{name: "eof without done", interrupted: true, body: "data: " + completionContentChunk + "\n\ndata: " + completionFinishChunk + "\n\n"},
		{name: "error envelope", interrupted: true, body: "data: " + completionContentChunk + "\n\ndata: {\"error\":{\"type\":\"server_error\",\"message\":\"upstream failed\"}}\n\ndata: [DONE]\n\n"},
		{name: "parse failure", body: "data: {bad}\n\ndata: [DONE]\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := completionTestRelayInfo()
			usage, apiErr := OaiStreamHandler(ctx, info, &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			if tc.interrupted {
				require.NotNil(t, apiErr)
				assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
				assert.True(t, types.IsSkipRetryError(apiErr))
				assert.Nil(t, usage)
				assert.False(t, ctx.GetBool("relay_response_completed"))
				assert.NotContains(t, recorder.Body.String(), "[DONE]")
				assert.NotContains(t, recorder.Body.String(), `"usage"`)
				return
			}
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			require.NotNil(t, usage.BillingUsage)
			assert.True(t, usage.BillingUsage.Estimated, "missing upstream usage stays explicitly estimated")
			assert.Equal(t, tc.completed, ctx.GetBool("relay_response_completed"))
			if tc.completed {
				assert.Contains(t, recorder.Body.String(), "answer")
				assert.Contains(t, recorder.Body.String(), "data: [DONE]\n\n")
			}
		})
	}
}

func TestOpenaiHandlerErrorEnvelopeWithoutDiagnosticsIsNotCompletionEvidence(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAI,
		RelayMode:   relayconstant.RelayModeChatCompletions,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: "gpt-test"},
	}
	body := `{"error":{"message":"upstream failed"}}`
	usage, apiErr := OpenaiHandler(ctx, info, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	})

	require.Nil(t, apiErr, "metadata evidence must not change the existing diagnostics-off response contract")
	require.NotNil(t, usage)
	require.NotNil(t, usage.BillingUsage)
	assert.True(t, usage.BillingUsage.Estimated)
	assert.Contains(t, recorder.Body.String(), "upstream failed")
	assert.False(t, ctx.GetBool("relay_response_completed"))
}

func TestOpenaiHandlerEmptySuccessShapeIsNotCompletionEvidence(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAI,
		RelayMode:   relayconstant.RelayModeChatCompletions,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: "gpt-test"},
	}
	usage, apiErr := OpenaiHandler(ctx, info, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{}`)),
	})

	require.Nil(t, apiErr, "metadata evidence must not change the existing diagnostics-off response contract")
	require.NotNil(t, usage)
	assert.Contains(t, recorder.Body.String(), `"usage"`)
	assert.False(t, ctx.GetBool("relay_response_completed"))
}

func TestOpenaiHandlerValidResponseIsCompletionEvidence(t *testing.T) {
	// OpenaiHandler estimates missing usage from the returned text. Production
	// initializes this process-lifetime dependency before serving requests.
	service.InitTokenEncoders()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAI,
		RelayMode:   relayconstant.RelayModeChatCompletions,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: "gpt-test"},
	}
	body := `{"id":"chatcmpl-completion","choices":[{"index":0,"message":{"role":"assistant","content":"answer"},"finish_reason":"stop"}]}`
	usage, apiErr := OpenaiHandler(ctx, info, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	})

	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	require.NotNil(t, usage.BillingUsage)
	assert.True(t, usage.BillingUsage.Estimated)
	assert.Contains(t, recorder.Body.String(), "answer")
	assert.True(t, ctx.GetBool("relay_response_completed"))
}

type completionWriteFailure struct {
	*httptest.ResponseRecorder
}

func (w *completionWriteFailure) Write(data []byte) (int, error) {
	if strings.Contains(string(data), "[DONE]") {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(data)
}

func (w *completionWriteFailure) WriteString(data string) (int, error) {
	return w.Write([]byte(data))
}

func TestChatResponseCompletionMarkerRejectsDownstreamWriteFailure(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	writer := &completionWriteFailure{ResponseRecorder: httptest.NewRecorder()}
	ctx, _ := gin.CreateTestContext(writer)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := completionTestRelayInfo()
	body := "data: " + completionContentChunk + "\n\ndata: " + completionFinishChunk + "\n\ndata: [DONE]\n\n"
	usage, apiErr := OaiStreamHandler(ctx, info, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	})
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.False(t, ctx.GetBool("relay_response_completed"))
	assert.False(t, info.StreamStatus.HasErrors(), "metadata observation must not change ordinary retry or affinity semantics")
}
