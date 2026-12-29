package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/relay/channel/claude"
	"github.com/ForceMind/MyAPI/relay/channel/gemini"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProviderConversionStopsBeforeSyntheticTail(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = old })
	for _, tc := range []struct {
		name, body string
		gemini     bool
	}{
		{"Claude EOF", `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}`, false},
		{"Gemini EOF", `data: {"candidates":[{"content":{"parts":[{"text":"partial"}],"role":"model"}}]}`, true},
		{"Gemini unfinished sibling", `data: {"candidates":[{"index":0,"finishReason":"STOP","content":{"parts":[{"text":"partial"}],"role":"model"}},{"index":1,"content":{"parts":[{"text":"partial"}]}}]}`, true},
		{"Gemini tool before EOF", "data: " + `{"candidates":[{"content":{"parts":[{"text":"partial"}]}}]}` + "\n\ndata: " + `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"lookup","args":{"id":1}}}]}}]}`, true},
		{"Gemini malformed", `data: {"candidates":[{"content":{"parts":[{"text":"partial"}],"role":"model"}}]}` + "\n\ndata: {invalid", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(out)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{
				RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "synthetic"},
				IsStream: true, DisablePing: true, ShouldIncludeUsage: true,
			}
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(tc.body + "\n\n"))}
			var failure *types.NewAPIError
			if tc.gemini {
				_, failure = gemini.GeminiChatStreamHandler(c, info, resp)
			} else {
				_, failure = claude.ClaudeStreamHandler(c, resp, info)
			}
			require.NotNil(t, failure)
			assert.True(t, types.IsSkipRetryError(failure))
			assert.Contains(t, out.Body.String(), "partial")
			assert.NotContains(t, out.Body.String(), "[DONE]")
			assert.NotContains(t, out.Body.String(), `"finish_reason":"stop"`)
			assert.NotContains(t, out.Body.String(), `"finish_reason":"tool_calls"`)
			assert.NotContains(t, out.Body.String(), "prompt_tokens")
		})
	}
}

func TestGeminiStopRequiresCompleteCandidatesButNotUsage(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = old })
	for _, tc := range []struct{ part, reason string }{
		{`{"text":"answer"}`, "stop"},
		{`{"functionCall":{"name":"lookup","args":{"id":1}}}`, "tool_calls"},
	} {
		out := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(out)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "synthetic"},
			IsStream: true, DisablePing: true,
		}
		body := `data: {"candidates":[{"index":0,"content":{"role":"model","parts":[` + tc.part + `]}}]}` + "\n\n" +
			`data: {"candidates":[{"index":0,"finishReason":"STOP"}]}` + "\n\n"
		resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}
		_, failure := gemini.GeminiChatStreamHandler(c, info, resp)
		require.Nil(t, failure)
		assert.Equal(t, 1, strings.Count(out.Body.String(), `"finish_reason":"`+tc.reason+`"`))
		assert.Equal(t, 1, strings.Count(out.Body.String(), "[DONE]"))
	}
}
