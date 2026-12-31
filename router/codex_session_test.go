package router

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	"gorm.io/gorm"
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
			require.JSONEq(t, fmt.Sprintf(`{"channel_id":%d,"binding":"switched","cache_key_scoped":true}`, backup),
				gjson.Get(log.Other, "admin_info.model_audit.codex").Raw)
			require.True(t, gjson.Get(log.Other, "admin_info.codex_session.switched").Bool())
			var after model.Token
			require.NoError(t, model.DB.First(&after, before.Id).Error)
			require.EqualValues(t, 5000, before.RemainQuota-after.RemainQuota)
			require.Equal(t, "A", first[0].Account)
			require.Equal(t, "B", sends[0].Account)
			require.NotEqual(t, first[0].CacheKey, sends[0].CacheKey)
			require.NotEqual(t, first[0].Session, sends[0].Session)
			require.Equal(t, first[0].Instructions, sends[0].Instructions)
			for _, send := range []codexTwinSend{first[0], sends[0]} {
				require.Equal(t, "synthetic instructions", send.Instructions)
				require.NotEmpty(t, send.CacheKey)
				require.NotEmpty(t, send.Session)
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
	require.True(t, strings.HasPrefix(sends[0].Instructions, "myapi-codex-"))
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
		decision := &common.ChannelDecision{
			ChannelID: f.channelID, Name: "synthetic-header-channel", Group: "default", Kind: "weighted",
			Candidates: []common.ChannelCandidate{{ChannelID: f.channelID, Name: "synthetic-header-channel", Weight: 1, Share: 1, Reason: "selected"}},
		}
		if id == nextID {
			binding = "reused"
			decision = &common.ChannelDecision{ChannelID: f.channelID, Name: "synthetic-header-channel", Group: "default", Kind: "reused"}
		}
		require.Equal(t, &common.ModelAudit{
			Requested: codexTwinModel, Sent: codexTwinModel, Returned: codexTwinModel, Status: "match",
			Codex: &common.CodexDispatch{ChannelID: f.channelID, Binding: binding, CacheKeyScoped: common.GetPointer(true)},
			Route: decision,
		}, metadata.Admin.Audit)
		require.NotNil(t, other.Evidence.Cache)
		require.Equal(t, want, *other.Evidence.Cache)
	}
}

func TestAssignedAccessRoutingStopsBeforeDispatchAndBilling(t *testing.T) {
	for _, tc := range []struct {
		name, path, failure string
		status              int
	}{
		{"client canceled during policy read", "/v1/chat/completions", "request_canceled", 499},
		{"policy query failed", "/v1/responses", "policy_read_failed", http.StatusServiceUnavailable},
		{"only database operation canceled", "/v1/chat/completions", "policy_read_failed", http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
			logs := captureDistributorErrors(t)
			var before model.Token
			require.NoError(t, model.DB.Where("key = ?", f.tokenKey).Take(&before).Error)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reads := 0
			require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register("test:policy_read", func(tx *gorm.DB) {
				if _, ok := tx.Statement.Dest.(*[]model.AssignedAccessPolicy); !ok {
					return
				}
				reads++
				switch tc.name {
				case "client canceled during policy read":
					cancel()
				case "policy query failed":
					tx.AddError(errors.New("private-database-diagnostic"))
				default:
					tx.AddError(context.Canceled)
				}
			}))
			body := fmt.Sprintf(`{"model":%q,"input":"private-input","messages":[{"role":"user","content":"private-input"}]}`, codexTwinModel)
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(body)).WithContext(ctx)
			req.Header.Set("Authorization", "Bearer sk-"+f.tokenKey)
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			f.engine.ServeHTTP(response, req)
			require.Equal(t, 1, reads)
			require.Equal(t, tc.status, response.Code)
			code := "query_data_error"
			if tc.status == 499 {
				code = "request_canceled"
				require.Empty(t, response.Body.String())
			} else {
				require.Equal(t, code, gjson.Get(response.Body.String(), "error.code").String())
			}
			metadata := logs()
			require.Contains(t, metadata, fmt.Sprintf("type=distributor.%s code=%s status=%d", tc.failure, code, tc.status))
			for _, secret := range []string{"private-database-diagnostic", "private-input", f.tokenKey, "model_not_found"} {
				require.NotContains(t, response.Body.String()+metadata, secret)
			}
			require.Zero(t, f.calls.Load())
			require.Zero(t, f.external.Load())
			var after model.Token
			require.NoError(t, model.DB.First(&after, before.Id).Error)
			require.Equal(t, before.RemainQuota, after.RemainQuota)
			require.Equal(t, before.UsedQuota, after.UsedQuota)
			var count int64
			require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}

func captureDistributorErrors(t *testing.T) func() string {
	t.Helper()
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
	return func() string {
		data, err := os.ReadFile(file.Name())
		require.NoError(t, err)
		return string(data)
	}
}

func TestCodexSessionHeadersRejectionMetadata(t *testing.T) {
	t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
	f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	readLogs := captureDistributorErrors(t)
	for _, raw := range []string{`"private-owner"`, `{"id":"private-owner"}`} {
		body := fmt.Sprintf(`{"model":%q,"input":"private-input","previous_response_id":%s,"stream":true}`, codexTwinModel, raw)
		response := f.request(t, "/v1/responses", []byte(body), false)
		require.Equal(t, http.StatusServiceUnavailable, response.Code)
		require.Contains(t, response.Body.String(), "get_channel_failed")
		require.NotContains(t, response.Body.String(), "distributor.")
	}
	require.Zero(t, f.calls.Load())
	require.Zero(t, f.external.Load())
	logs := readLogs()
	for _, reason := range []string{"session_owner_unavailable", "session_invalid_input"} {
		require.Equal(t, 1, strings.Count(logs, "type=distributor."+reason+" code=get_channel_failed status=503"))
	}
	for _, secret := range []string{"private-owner", "private-input", f.tokenKey} {
		require.NotContains(t, logs, secret)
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
	t.Setenv("MYAPI_CHAT_FIRST_OUTPUT_TIMING_ENABLED", "false")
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
			timing := ends[0].Get("dispatch_timing")
			require.Equal(t, "memory", timing.Get("body_storage").String())
			require.Equal(t, gjson.Number, timing.Get("body_reader_ms").Type)
			require.LessOrEqual(t, timing.Get("body_reader_ms").Int(), timing.Get("body_read_and_store_ms").Int())
			for _, field := range []string{"body_read_and_store_ms", "routing_ms"} {
				require.Equal(t, gjson.Number, timing.Get(field).Type)
				require.GreaterOrEqual(t, timing.Get(field).Int(), int64(0))
			}
			dispatch := ends[0].Get("model_audit.codex")
			decision := ends[0].Get("model_audit.route")
			if tc.refused {
				require.Equal(t, http.StatusServiceUnavailable, response.Code)
				require.Zero(t, f.calls.Load())
				require.False(t, dispatch.Exists())
				require.False(t, decision.Exists())
				require.False(t, timing.Get("first_generation_http_ms").Exists())
				require.False(t, timing.Get("first_generation_headers_received").Exists())
				return
			}
			require.Equal(t, "weighted", decision.Get("kind").String())
			require.EqualValues(t, f.channelID, decision.Get("channel_id").Int())
			require.Equal(t, http.StatusOK, response.Code)
			require.Len(t, f.observedBodies, 1)
			wire := <-f.observedBodies
			require.Empty(t, gjson.GetBytes(wire, "instructions").String())
			scoped := tc.enabled == "true"
			if scoped {
				key := gjson.GetBytes(wire, "prompt_cache_key").String()
				require.NotEmpty(t, key)
				require.NotContains(t, dispatch.Raw, key)
			}
			want := fmt.Sprintf(`{"channel_id":%d,"binding":%q,"cache_key_scoped":%t}`, f.channelID, tc.binding, scoped)
			require.JSONEq(t, want, dispatch.Raw)
			var log model.Log
			require.NoError(t, model.LOG_DB.Where("type = ? AND request_id = ?", model.LogTypeConsume, ends[0].Get("request_id").String()).First(&log).Error)
			require.JSONEq(t, want, gjson.Get(log.Other, "admin_info.model_audit.codex").Raw)
			require.JSONEq(t, decision.Raw, gjson.Get(log.Other, "admin_info.model_audit.route").Raw)
			require.Equal(t, gjson.Number, timing.Get("first_generation_http_ms").Type)
			require.True(t, timing.Get("first_generation_headers_received").Bool())
			require.JSONEq(t, timing.Raw, gjson.Get(log.Other, "admin_info.dispatch_timing").Raw)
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

func TestCodexSessionHeadersAccountMetadata(t *testing.T) {
	t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
	f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	const turn = `{"session_id":"client-session","thread_id":"client-thread","turn_id":"turn-a","window_id":"window-a","sequence":9007199254740993}`
	override := fmt.Sprintf(`{"X-Codex-Turn-Metadata":%q,"X-Codex-Window-Id":"window-a"}`, turn)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Update("header_override", override).Error)
	codexTwinAddAccount(t, f, false)
	body := []byte(fmt.Sprintf(`{"model":%q,"stream":true,"instructions":"keep [cache:client]","input":[{"role":"user","content":"hello"}],"prompt_cache_key":"client-key",
		"client_metadata":{"session_id":"client-session","thread_id":"client-thread","installation_id":"install-a","x-codex-window-id":"window-a","x-codex-turn-metadata":%q,"note":"keep"}}`, codexTwinModel, turn))
	var last []string
	for i, account := range []string{codexTwinAccountA, codexTwinAccountB, codexTwinAccountB} {
		if i == 1 {
			exhaustCodexTwinAfterSelection(t, f)
		}
		response := f.request(t, "/v1/responses", body, true)
		require.Equal(t, http.StatusOK, response.Code)
		require.EqualValues(t, i+1, f.calls.Load())
		require.Len(t, f.observedBodies, 1)
		require.Len(t, f.observed, 1)
		headers, wire := <-f.observed, <-f.observedBodies
		require.Equal(t, account, headers.Get("ChatGPT-Account-Id"))
		require.Equal(t, "keep [cache:client]", gjson.GetBytes(wire, "instructions").String())
		meta := gjson.GetBytes(wire, "client_metadata")
		require.Equal(t, "keep", meta.Get("note").String())
		nested := meta.Get("x-codex-turn-metadata").String()
		require.Equal(t, "9007199254740993", gjson.Get(nested, "sequence").Raw)
		require.JSONEq(t, nested, headers.Get("X-Codex-Turn-Metadata"))
		require.Equal(t, headers.Get("Session_id"), meta.Get("session_id").String())
		require.Equal(t, headers.Get("Thread_id"), meta.Get("thread_id").String())
		require.Equal(t, headers.Get("Session_id"), gjson.Get(nested, "session_id").String())
		require.Equal(t, headers.Get("X-Codex-Window-Id"), gjson.Get(nested, "window_id").String())
		require.Equal(t, headers.Get("X-Codex-Window-Id"), meta.Get("x-codex-window-id").String())
		if i == 1 {
			require.Empty(t, headers.Get("X-Codex-Turn-State"))
		}
		values := []string{gjson.GetBytes(wire, "prompt_cache_key").String(), headers.Get("Session_id"), headers.Get("Thread_id"),
			meta.Get("installation_id").String(), meta.Get("x-codex-window-id").String(), gjson.Get(nested, "turn_id").String()}
		for j, original := range []string{"client-key", "client-session", "client-thread", "install-a", "window-a", "turn-a"} {
			require.NotEmpty(t, values[j])
			require.NotEqual(t, original, values[j])
			if i == 1 {
				require.NotEqual(t, last[j], values[j])
			}
			if i == 2 {
				require.Equal(t, last[j], values[j])
			}
		}
		last = values
	}
	require.Zero(t, f.external.Load())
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
		require.Equal(t, "keep", send.Instructions)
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
