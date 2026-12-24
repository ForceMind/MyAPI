package router

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCodexChatSessionNeverReplaysRefusals(t *testing.T) {
	for _, code := range []string{"usage_limit_reached", "account_rate_limit_exceeded", "rate_limit_exceeded", "unknown"} {
		t.Run(code, func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
			t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
			t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "true")
			f := newCodexSessionHeadersFixture(t, codexTwinModel, false, false, "", func(f *codexSessionHeadersFixture) {
				f.observedBodies = make(chan []byte, 4)
				f.responseSSE = codexTwinSuccessStream(codexTwinModel, codexTwinCachedDetails)
				f.handleUpstream = func(w http.ResponseWriter, req *http.Request) bool {
					if req.Header.Get("ChatGPT-Account-Id") != codexTwinAccountA {
						return false
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = fmt.Fprintf(w, `{"error":{"message":"synthetic refusal","type":%q,"code":%q}}`, code, code)
					return true
				}
			})
			common.LogConsumeEnabled = true
			codexTwinAddAccount(t, f, false)
			common.RetryTimes = 3
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-6.1-sol":0.01}`))
			var before model.Token
			require.NoError(t, model.DB.Where("key = ?", f.tokenKey).First(&before).Error)
			body := codexTwinChatBody(codexTwinModel, codexTwinFirstMessages)
			sends, _, _ := codexTwinRequest(t, f, body, http.StatusTooManyRequests, 1, false)
			require.Equal(t, "A", sends[0].Account)
			var after model.Token
			require.NoError(t, model.DB.First(&after, before.Id).Error)
			require.Equal(t, before.RemainQuota, after.RemainQuota)
			require.Equal(t, before.UsedQuota, after.UsedQuota)
		})
	}
}

func TestCodexChatSessionSwitchBeforeSend(t *testing.T) {
	for _, multi := range []bool{false, true} {
		t.Run(fmt.Sprintf("multi_key_%t", multi), func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
			t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
			t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "true")
			f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
			backup := codexTwinAddAccount(t, f, multi)
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-6.1-sol":0.01}`))
			body := codexTwinChatBody(codexTwinModel, codexTwinFirstMessages)
			first, _, _ := codexTwinRequest(t, f, body, http.StatusOK, 1, false)
			var before model.Token
			require.NoError(t, model.DB.Where("key = ?", f.tokenKey).First(&before).Error)
			exhaustCodexTwinAfterSelection(t, f)
			sends, response, id := codexTwinRequest(t, f, body, http.StatusOK, 1, false)
			require.Equal(t, "0", codexTwinAssertSSE(t, response))
			log := codexTwinConsumeLog(t, id, before.Id, backup, 5000)
			require.JSONEq(t, fmt.Sprintf(`{"channel_id":%d,"binding":"switched","prefix_injected":true}`, backup),
				gjson.Get(log.Other, "admin_info.model_audit.codex").Raw)
			require.True(t, gjson.Get(log.Other, "admin_info.codex_session.switched").Bool())
			var after model.Token
			require.NoError(t, model.DB.First(&after, before.Id).Error)
			require.EqualValues(t, 5000, before.RemainQuota-after.RemainQuota)
			require.Equal(t, "A", first[0].Account)
			require.Equal(t, "B", sends[0].Account)
			require.NotEqual(t, first[0].CacheKey, sends[0].CacheKey)
			require.NotEqual(t, first[0].Session, sends[0].Session)
			require.NotEqual(t, first[0].Instructions, sends[0].Instructions)
			for _, send := range []codexTwinSend{first[0], sends[0]} {
				require.Equal(t, 1, strings.Count(send.Instructions, "[cache:"))
				require.NotContains(t, send.Instructions, codexTwinAccountA)
				require.NotContains(t, send.Instructions, codexTwinAccountB)
			}
			next, _, _ := codexTwinRequest(t, f, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, false)
			require.Equal(t, "B", next[0].Account)
			require.Equal(t, sends[0].Instructions, next[0].Instructions)
			require.Equal(t, sends[0].CacheKey, next[0].CacheKey)
			require.Equal(t, sends[0].Session, next[0].Session)
		})
	}
}

func TestCodexChatSessionMatchesWithAndWithoutLegacyAffinity(t *testing.T) {
	t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "true")
	f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	body := codexTwinChatBody(codexTwinModel, codexTwinFirstMessages)
	explicit := strings.TrimSuffix(string(body), "}") + `,"prompt_cache_key":"synthetic-key"`
	unknown := []byte(explicit + `,"previous_response_id":"unknown"}`)
	codexTwinRequest(t, f, unknown, http.StatusServiceUnavailable, 0, false)
	first, _, _ := codexTwinRequest(t, f, []byte(explicit+"}"), http.StatusOK, 1, false)
	require.NotEmpty(t, first[0].Session)
	require.NotEmpty(t, first[0].CacheKey)
	require.NotEqual(t, "synthetic-key", first[0].CacheKey)
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "false")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "false")
	next, _, _ := codexTwinRequest(t, f, []byte(explicit+"}"), http.StatusOK, 1, false)
	require.Equal(t, first[0], next[0])
	distinct, _, _ := codexTwinRequest(t, f, body, http.StatusOK, 1, false)
	require.NotEqual(t, first[0].CacheKey, distinct[0].CacheKey)
	require.NotEqual(t, first[0].Session, distinct[0].Session)
}

func TestCodexChatSessionPreservesLegacyOverrideInput(t *testing.T) {
	t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "true")
	f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	override := `{"operations":[{"mode":"copy","from":"prompt_cache_key","to":"messages.0.content"}]}`
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Update("param_override", override).Error)
	sends, _, _ := codexTwinRequest(t, f, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, false)
	require.Contains(t, sends[0].Instructions, "]\nmyapi-codex-")
	require.NotEmpty(t, sends[0].CacheKey)
	require.NotContains(t, sends[0].CacheKey, "myapi-codex-")
}

func TestCodexChatSessionStopsAtTypeOnlyRefusal(t *testing.T) {
	t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
	f := newCodexSessionHeadersFixture(t, codexTwinModel, false, false, "", func(f *codexSessionHeadersFixture) {
		f.observedBodies = make(chan []byte, 4)
		f.handleUpstream = func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = fmt.Fprint(w, `{"error":{"message":"refused","type":"account_rate_limit_exceeded"}}`)
			return true
		}
	})
	codexTwinAddAccount(t, f, false)
	common.RetryTimes = 3
	sends, _, _ := codexTwinRequest(t, f, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusTooManyRequests, 1, false)
	require.Equal(t, "A", sends[0].Account)
}

func TestCodexChatSessionKeepsIdentityAcrossShorterHistoryAndCacheMiss(t *testing.T) {
	t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "true")
	f := newCodexSessionHeadersFixture(t, codexTwinModel, false, false, "", func(f *codexSessionHeadersFixture) {
		f.observedBodies = make(chan []byte, 2)
		f.responseSSE = codexTwinSuccessStream(codexTwinModel, codexTwinCachedDetails)
		f.handleUpstream = func(w http.ResponseWriter, r *http.Request) bool {
			if f.calls.Load() != 1 {
				return false
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, codexTwinSuccessStream(codexTwinModel, `,"input_tokens_details":{"cached_tokens":8}`))
			return true
		}
	})
	common.LogConsumeEnabled = true
	codexTwinAddAccount(t, f, true)
	first, hit, firstID := codexTwinRequest(t, f, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, false)
	next, miss, nextID := codexTwinRequest(t, f, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, false)
	require.Len(t, first[0].Input, 3)
	require.Len(t, next[0].Input, 1)
	require.JSONEq(t, string(first[0].Input[0]), string(next[0].Input[0]))
	require.NotEmpty(t, first[0].CacheKey)
	require.NotEmpty(t, first[0].Session)
	require.Equal(t, first[0].Account, next[0].Account)
	require.Equal(t, first[0].Session, next[0].Session)
	require.Equal(t, first[0].CacheKey, next[0].CacheKey)
	require.Equal(t, first[0].Instructions, next[0].Instructions)
	require.Equal(t, first[0].Tools, next[0].Tools)
	require.Equal(t, "8", codexTwinAssertSSE(t, hit))
	require.Equal(t, "0", codexTwinAssertSSE(t, miss))
	require.NotEqual(t, firstID, nextID)
	for id, want := range map[string]int{firstID: 8, nextID: 0} {
		var logs []model.Log
		require.NoError(t, model.LOG_DB.Where("type = ? AND request_id = ?", model.LogTypeConsume, id).Find(&logs).Error)
		require.Len(t, logs, 1)
		var other struct {
			Evidence struct {
				Cache *int `json:"cache_read_tokens"`
			} `json:"token_usage_evidence"`
		}
		require.NoError(t, common.Unmarshal([]byte(logs[0].Other), &other))
		var metadata struct {
			Admin struct {
				Audit *common.ModelAudit `json:"model_audit"`
			} `json:"admin_info"`
		}
		require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &metadata))
		binding := "new"
		if id == nextID {
			binding = "reused"
		}
		require.Equal(t, &common.ModelAudit{
			Requested: codexTwinModel, Sent: codexTwinModel, Returned: codexTwinModel, Status: "match",
			Codex: &common.CodexDispatch{ChannelID: f.channelID, Binding: binding, PrefixInjected: common.GetPointer(true)},
		}, metadata.Admin.Audit)
		require.NotNil(t, other.Evidence.Cache)
		require.Equal(t, want, *other.Evidence.Cache)
	}
}

func TestCodexSessionHeadersRejectionMetadata(t *testing.T) {
	t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
	f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	file, err := os.CreateTemp(t.TempDir(), "routing")
	require.NoError(t, err)
	common.LogWriterMu.Lock()
	previous := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = file
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = previous
		common.LogWriterMu.Unlock()
		require.NoError(t, file.Close())
	})

	for _, raw := range []string{`"private-owner"`, `{"id":"private-owner"}`} {
		body := fmt.Sprintf(`{"model":%q,"input":"private-input","previous_response_id":%s,"stream":true}`, codexTwinModel, raw)
		response := f.request(t, "/v1/responses", []byte(body), false)
		require.Equal(t, http.StatusServiceUnavailable, response.Code)
		require.Contains(t, response.Body.String(), "get_channel_failed")
		require.NotContains(t, response.Body.String(), "distributor.")
	}
	require.Zero(t, f.calls.Load())
	require.Zero(t, f.external.Load())
	logs, err := os.ReadFile(file.Name())
	require.NoError(t, err)
	for _, reason := range []string{"session_owner_unavailable", "session_invalid_input"} {
		require.Equal(t, 1, strings.Count(string(logs), "type=distributor."+reason+" code=get_channel_failed status=503"))
	}
	for _, secret := range []string{"private-owner", "private-input", f.tokenKey} {
		require.NotContains(t, string(logs), secret)
	}
}

func TestCodexSessionHeadersLegacyMessageHistory(t *testing.T) {
	f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	body := []byte(fmt.Sprintf(`{"model":%q,"stream":true,"input":[
		{"type":"message","role":"assistant","id":"resp_chatcmpl-old_msg_0","content":"resp_chatcmpl-old_msg_0"},
		{"type":"item_reference","id":"resp_chatcmpl-old_msg_0"},
		{"type":"message","role":"assistant","id":"msg_native","content":"ok"},
		{"type":"function_call","id":"resp_chatcmpl-tool_msg_0","call_id":"call_1","name":"lookup","arguments":"{}"},
		{"type":"function_call_output","call_id":"call_1","output":"ok"},
		{"role":"user","content":"continue"}
	]}`, codexTwinModel))
	response := f.request(t, "/v1/responses", body, true)
	require.Equal(t, http.StatusOK, response.Code)
	require.Len(t, f.observedBodies, 1)
	var sent struct {
		Input []map[string]any `json:"input"`
	}
	require.NoError(t, common.Unmarshal(<-f.observedBodies, &sent))
	require.Len(t, sent.Input, 6)
	require.Regexp(t, "^msg_[a-f0-9]{32}$", sent.Input[0]["id"])
	require.Equal(t, sent.Input[0]["id"], sent.Input[1]["id"])
	require.Equal(t, "resp_chatcmpl-old_msg_0", sent.Input[0]["content"])
	require.Equal(t, "msg_native", sent.Input[2]["id"])
	require.Equal(t, "resp_chatcmpl-tool_msg_0", sent.Input[3]["id"])
	require.Equal(t, "call_1", sent.Input[4]["call_id"])
	require.EqualValues(t, 1, f.calls.Load())
	require.Zero(t, f.external.Load())
}

func TestCodexSessionHeadersDispatchLogs(t *testing.T) {
	for _, tc := range []struct {
		name, enabled, binding string
		refused                bool
	}{
		{"bound", "true", "new", false},
		{"inactive", "false", "inactive", false},
		{"refused locally", "true", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("FULL_CONTENT_LOG_DIR", dir)
			t.Setenv("FULL_CONTENT_LOG_MAX_FILES", "0")
			t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", tc.enabled)
			f := newCodexSessionHeadersFixture(t, codexTwinModel, false, false, "", func(f *codexSessionHeadersFixture) {
				f.contentLog = true
				f.observedBodies = make(chan []byte, 1)
				f.responseSSE = codexTwinSuccessStream(codexTwinModel, codexTwinCachedDetails)
			})
			common.LogConsumeEnabled = true
			if tc.refused {
				exhaustCodexTwinAfterSelection(t, f)
			}
			body := []byte(fmt.Sprintf(`{"model":%q,"stream":true,"input":[{"role":"user","content":"hello"}]}`, codexTwinModel))
			response := f.request(t, "/v1/responses", body, true)
			require.Zero(t, f.external.Load())
			files, err := filepath.Glob(filepath.Join(dir, "full-content-*.jsonl"))
			require.NoError(t, err)
			require.Len(t, files, 1)
			data, err := os.ReadFile(files[0])
			require.NoError(t, err)
			var ends []gjson.Result
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				phase := gjson.Get(line, "phase").String()
				require.NotEqual(t, "upstream_request", phase)
				if phase == "response_end" {
					ends = append(ends, gjson.Parse(line))
				}
			}
			require.Len(t, ends, 1)
			dispatch := ends[0].Get("model_audit.codex")
			if tc.refused {
				require.Equal(t, http.StatusServiceUnavailable, response.Code)
				require.Zero(t, f.calls.Load())
				require.False(t, dispatch.Exists())
				return
			}
			require.Equal(t, http.StatusOK, response.Code)
			require.Len(t, f.observedBodies, 1)
			injected := strings.HasPrefix(gjson.GetBytes(<-f.observedBodies, "instructions").String(), "[cache:")
			require.Equal(t, tc.enabled == "true", injected)
			want := fmt.Sprintf(`{"channel_id":%d,"binding":%q,"prefix_injected":%t}`, f.channelID, tc.binding, injected)
			require.JSONEq(t, want, dispatch.Raw)
			var log model.Log
			require.NoError(t, model.LOG_DB.Where("type = ? AND request_id = ?", model.LogTypeConsume, ends[0].Get("request_id").String()).First(&log).Error)
			require.JSONEq(t, want, gjson.Get(log.Other, "admin_info.model_audit.codex").Raw)
		})
	}
}

func TestCodexSessionHeadersResponsesPreSendQuota(t *testing.T) {
	for _, backup := range []bool{false, true} {
		t.Run(fmt.Sprintf("backup_%t", backup), func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
			f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
			if backup {
				codexTwinAddAccount(t, f, false)
			}
			exhaustCodexTwinAfterSelection(t, f)
			body := []byte(fmt.Sprintf(`{"model":%q,"stream":true,"input":[{"role":"user","content":"hello"}]}`, codexTwinModel))
			var before model.Token
			require.NoError(t, model.DB.Where("key = ?", f.tokenKey).First(&before).Error)
			response := f.request(t, "/v1/responses", body, true)
			require.Zero(t, f.external.Load())
			if !backup {
				require.Equal(t, http.StatusServiceUnavailable, response.Code)
				require.Contains(t, response.Body.String(), "quota_exhausted")
				require.Zero(t, f.calls.Load())
				var after model.Token
				require.NoError(t, model.DB.First(&after, before.Id).Error)
				require.Equal(t, before.RemainQuota, after.RemainQuota)
				return
			}
			require.Equal(t, http.StatusOK, response.Code)
			require.EqualValues(t, 1, f.calls.Load())
			require.Len(t, f.observed, 1)
			headers := <-f.observed
			require.Equal(t, codexTwinAccountB, headers.Get("ChatGPT-Account-Id"))
			require.Empty(t, headers.Get("X-Codex-Turn-State"))
		})
	}
}

func TestCodexSessionHeadersResponsesOwnerAndIsolation(t *testing.T) {
	t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
	f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	codexTwinAddAccount(t, f, true)
	request := func(previous string) []byte {
		return []byte(fmt.Sprintf(`{"model":%q,"stream":true,"input":[{"role":"user","content":"hello"}],"instructions":"keep","prompt_cache_key":"explicit","previous_response_id":%q}`, codexTwinModel, previous))
	}
	unknown := f.request(t, "/v1/responses", request("unverified"), true)
	require.Equal(t, http.StatusServiceUnavailable, unknown.Code)
	require.Zero(t, f.calls.Load())
	var first codexTwinSend
	for i, previous := range []string{"", "synthetic-twin-response"} {
		response := f.request(t, "/v1/responses", request(previous), true)
		require.Equal(t, http.StatusOK, response.Code)
		require.Len(t, f.observed, 1)
		require.Len(t, f.observedBodies, 1)
		headers := <-f.observed
		var send codexTwinSend
		require.NoError(t, common.Unmarshal(<-f.observedBodies, &send))
		send.Session = headers.Get("Session_id")
		send.Account = headers.Get("ChatGPT-Account-Id")
		require.NotEmpty(t, send.Session)
		require.NotEqual(t, "client-session", send.Session)
		require.Equal(t, send.Session, headers.Get("Thread_id"))
		require.NotEqual(t, "explicit", send.CacheKey)
		require.True(t, strings.HasSuffix(send.Instructions, "]\nkeep"))
		if i == 0 {
			first = send
		} else {
			require.Equal(t, first.Account, send.Account)
			require.Equal(t, first.Session, send.Session)
			require.Equal(t, first.CacheKey, send.CacheKey)
		}
	}
	exhaustCodexTwinAfterSelection(t, f)
	denied := f.request(t, "/v1/responses", request("synthetic-twin-response"), true)
	require.Equal(t, http.StatusForbidden, denied.Code)
	require.EqualValues(t, 2, f.calls.Load())
	require.Zero(t, f.external.Load())
}
