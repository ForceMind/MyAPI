package openai

import (
	"strings"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	relayconstant "github.com/ForceMind/MyAPI/relay/constant"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponsesTerminalRequiredBeforeChatSuccess(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = old })

	for _, tc := range []struct{ name, tail string }{
		{"eof", ""},
		{"sentinel only", "data: [DONE]\n\n"},
		{"missing response", `data: {"type":"response.completed"}`},
		{"null response", `data: {"type":"response.done","response":null}`},
		{"in progress", `data: {"type":"response.done","response":{"status":"in_progress"}}`},
		{"flat error", `data: {"type":"error","code":"server_error","message":"private-test"}`},
		{"wrapped error", `data: {"type":"error","error":{"code":"server_error"}}`},
		{"cancelled", `data: {"type":"response.cancelled","response":{"status":"cancelled"}}`},
		{"canceled", `data: {"type":"response.canceled"}`},
		{"failed status", `data: {"type":"response.done","response":{"status":"failed"}}`},
		{"unfinished tool", `data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, stream := range []bool{false, true} {
				body := `data: {"type":"response.output_text.delta","delta":"partial"}` + "\n\n" + tc.tail + "\n\n"
				c, out, resp, info := newResponsesChatTestContext(t, body, stream)
				run := OaiResponsesToChatStreamHandler
				if !stream {
					run = OaiResponsesToChatBufferedStreamHandler
				}
				usage, failure := run(c, info, resp)
				require.NotNil(t, failure)
				assert.True(t, types.IsSkipRetryError(failure))
				assert.Nil(t, usage)
				assert.NotContains(t, out.Body.String(), "[DONE]")
				assert.NotContains(t, out.Body.String(), `"finish_reason":"stop"`)
				assert.NotContains(t, out.Body.String(), `"finish_reason":"tool_calls"`)
				assert.NotContains(t, out.Body.String(), "private-test")
				if !stream {
					assert.Empty(t, out.Body.String())
				}
			}
		})
	}

	c, out, resp, info := newResponsesChatTestContext(t, `{"status":"failed","error":{"code":"server_error"}}`, false)
	usage, failure := OaiResponsesToChatHandler(c, info, resp)
	require.NotNil(t, failure)
	assert.True(t, types.IsSkipRetryError(failure))
	assert.Nil(t, usage)
	assert.Empty(t, out.Body.String())
}

func TestResponsesChatZeroUsageAndFailedEvidence(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = old })
	for _, mode := range []string{"json", "buffered", "stream"} {
		t.Run(mode, func(t *testing.T) {
			for _, tc := range []struct {
				status, counters string
				evidence         bool
			}{
				{"completed", `{"input_tokens":0,"output_tokens":0,"total_tokens":0}`, false},
				{"completed", `{"input_tokens":0,"output_tokens":0,"total_tokens":0,"input_tokens_details":{"cached_tokens":0}}`, false},
				{"failed", `{"input_tokens":20,"output_tokens":3,"total_tokens":23}`, true},
				{"failed", `{"input_tokens":20,"output_tokens":3,"total_tokens":22}`, false},
				{"failed", `{"input_tokens":20}`, false},
				{"failed", "null", false},
			} {
				body := `{"status":"` + tc.status + `","usage":` + tc.counters + `}`
				run := OaiResponsesToChatHandler
				if mode != "json" {
					body = `data: {"type":"response.` + tc.status + `","response":` + body + "}\n\n"
					run = OaiResponsesToChatBufferedStreamHandler
					if mode == "stream" {
						run = OaiResponsesToChatStreamHandler
					}
				}
				c, out, resp, info := newResponsesChatTestContext(t, body, mode == "stream")
				info.SetEstimatePromptTokens(99)
				usage, failure := run(c, info, resp)
				evidence, ok := c.Get("failed_responses_usage")
				assert.Equal(t, tc.evidence, ok)
				if tc.evidence {
					assert.Equal(t, map[string]int{"input_tokens": 20, "output_tokens": 3}, evidence)
				}
				if tc.status == "failed" {
					require.NotNil(t, failure)
					assert.Nil(t, usage)
					continue
				}
				require.Nil(t, failure)
				require.NotNil(t, usage)
				assert.Zero(t, usage.TotalTokens)
				require.NotNil(t, usage.BillingUsage)
				assert.False(t, usage.BillingUsage.Estimated)
				assert.False(t, usage.BillingUsage.Incomplete)
				if strings.Contains(tc.counters, "cached_tokens") {
					require.NotNil(t, usage.BillingUsage.ResponsesTextEvidence)
					require.NotNil(t, usage.BillingUsage.ResponsesTextEvidence.CacheRead)
					assert.Zero(t, *usage.BillingUsage.ResponsesTextEvidence.CacheRead)
				} else {
					assert.Nil(t, usage.BillingUsage.ResponsesTextEvidence)
				}
				assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
				assert.Contains(t, out.Body.String(), `"prompt_tokens":0`)
			}
		})
	}
}

func TestNativeResponsesFailureRetainsCountersWithoutSuccess(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = old })
	for _, event := range []string{"response.failed", "response.cancelled", "response.canceled", "response.completed"} {
		body := `data: {"type":"` + event + `","response":{"usage":{"input_tokens":20,"output_tokens":3,"total_tokens":23}}}` + "\n\n"
		c, out, resp, info := newResponsesChatTestContext(t, body, true)
		usage, failure := OaiResponsesStreamHandler(c, info, resp)
		require.Nil(t, failure)
		require.NotNil(t, usage)
		assert.Equal(t, 23, usage.TotalTokens)
		assert.Contains(t, out.Body.String(), event)
		assert.Equal(t, event != "response.completed", c.GetBool("relay_completion_unverified"))
	}
}

func TestInterruptedChatDoesNotSynthesizeSuccess(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = old })
	prefix := `data: {"object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"partial"}}]}` + "\n\n"
	for _, include := range []bool{true, false} {
		body := prefix + `data: {"error":{"type":"server_error","message":"private-test"}}` + "\n\ndata: [DONE]\n\n"
		c, out, resp, info := newResponsesChatTestContext(t, body, true)
		info.RelayMode = relayconstant.RelayModeChatCompletions
		info.ShouldIncludeUsage = include
		usage, failure := OaiStreamHandler(c, info, resp)
		require.NotNil(t, failure)
		assert.True(t, types.IsSkipRetryError(failure))
		assert.Nil(t, usage)
		assert.Contains(t, out.Body.String(), "partial")
		assert.NotContains(t, out.Body.String(), "[DONE]")
		assert.NotContains(t, out.Body.String(), "prompt_tokens")
		assert.NotContains(t, out.Body.String(), "private-test")
	}
	for _, tail := range []string{"", "data: [DONE]\n\n"} {
		c, out, resp, info := newResponsesChatTestContext(t, prefix+tail, true)
		usage, failure := OaiChatToResponsesStreamHandler(c, info, resp)
		require.NotNil(t, failure)
		assert.Nil(t, usage)
		assert.NotContains(t, out.Body.String(), "response.completed")
	}
}

func TestNativeResponsesRequiresProtocolCompletion(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = old })
	for _, tc := range []struct {
		tail string
		hold bool
	}{
		{"", true},
		{"[DONE]", true},
		{`{"type":"response.completed"}`, true},
		{`{"type":"response.done","response":{"status":"failed","usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}}`, true},
		{`{"type":"response.done","response":{"status":"queued"}}`, true},
		{`{"type":"response.incomplete","response":{"status":"incomplete"}}`, false},
		{`{"type":"response.completed","response":{"status":"completed"}}`, false},
	} {
		body := "data: " + `{"type":"response.output_text.delta","delta":"partial"}` + "\n\n"
		if tc.tail != "" {
			body += "data: " + tc.tail + "\n\n"
		}
		c, _, resp, info := newResponsesChatTestContext(t, body, true)
		usage, failure := OaiResponsesStreamHandler(c, info, resp)
		require.Nil(t, failure)
		require.NotNil(t, usage)
		assert.Equal(t, tc.hold, c.GetBool("relay_completion_unverified"), tc.tail)
	}
	c, _, resp, info := newResponsesChatTestContext(t, `{"status":"failed","error":{"code":"server_error"}}`, false)
	_, failure := OaiResponsesHandler(c, info, resp)
	require.Nil(t, failure)
	assert.True(t, c.GetBool("relay_completion_unverified"))
	assert.Equal(t, "server_error", info.UpstreamErrorCode)
}

func TestChatToResponsesDistinguishesZeroMissingAndPartial(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = old })
	for _, tc := range []struct {
		raw        string
		incomplete bool
	}{
		{`{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}`, false},
		{`{"prompt_tokens":0}`, true},
		{`{"prompt_tokens":0,"completion_tokens":0,"total_tokens":5}`, true},
		{"null", false},
	} {
		for _, stream := range []bool{false, true} {
			body := `{"object":"chat.completion","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":` + tc.raw + "}"
			run := OaiChatToResponsesHandler
			if stream {
				body = `data: {"object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}` + "\n\n" +
					`data: {"object":"chat.completion.chunk","choices":[],"usage":` + tc.raw + "}\n\ndata: [DONE]\n\n"
				run = OaiChatToResponsesStreamHandler
			}
			c, out, resp, info := newResponsesChatTestContext(t, body, stream)
			info.RelayFormat = types.RelayFormatOpenAIResponses
			info.SetEstimatePromptTokens(17)
			usage, failure := run(c, info, resp)
			require.Nil(t, failure)
			require.NotNil(t, usage)
			if tc.raw == "null" {
				assert.Equal(t, 17, usage.PromptTokens)
				continue
			}
			require.NotNil(t, usage.BillingUsage, tc.raw)
			assert.Equal(t, tc.incomplete, usage.BillingUsage.Incomplete)
			assert.False(t, usage.BillingUsage.Estimated)
			if !tc.incomplete {
				assert.Zero(t, usage.TotalTokens)
				assert.Contains(t, out.Body.String(), `"total_tokens":0`)
				assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			}
		}
	}
}
