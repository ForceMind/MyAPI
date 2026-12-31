package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/ForceMind/MyAPI/setting/config"
	"github.com/ForceMind/MyAPI/setting/model_setting"
	"github.com/ForceMind/MyAPI/setting/ratio_setting"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	codexTwinModel           = "gpt-6.1-sol"
	codexTwinAccountA        = "synthetic-header-account"
	codexTwinAccountB        = "synthetic-second-codex-account"
	codexTwinAccessB         = "synthetic-second-codex-access"
	codexTwinFirstMessages   = `[{"role":"system","content":"synthetic instructions"},{"role":"user","content":"synthetic first question"}]`
	codexTwinContinued       = `[{"role":"system","content":"synthetic instructions"},{"role":"user","content":"synthetic first question"},{"role":"assistant","content":"synthetic answer"},{"role":"user","content":"synthetic follow-up"}]`
	codexTwinTools           = `[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"query":{"type":"string"}}}}}]`
	codexTwinOutputDelta     = `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"synthetic answer"}`
	codexTwinCachedDetails   = `,"input_tokens_details":{"cached_tokens":0}`
)

type codexTwinSend struct {
	Account      string
	Session      string
	CacheKey     string            `json:"prompt_cache_key"`
	Instructions string            `json:"instructions"`
	Input        []json.RawMessage `json:"input"`
	Tools        []json.RawMessage `json:"tools"`
	Stream       bool              `json:"stream"`
}

func codexTwinChatBody(modelName, messages string) []byte {
	return []byte(fmt.Sprintf(`{"model":%q,"messages":%s,"tools":%s,"stream":true,"stream_options":{"include_usage":true}}`,
		modelName, messages, codexTwinTools))
}

func codexTwinSuccessStream(modelName, cachedDetails string) string {
	completed := fmt.Sprintf(`{"type":"response.completed","response":{"id":"synthetic-twin-response","object":"response","status":"completed","model":%q,"output":[],"usage":{"input_tokens":20,"output_tokens":3,"total_tokens":23%s}}}`,
		modelName, cachedDetails)
	return "data: " + codexTwinOutputDelta + "\n\ndata: " + completed + "\n\ndata: [DONE]\n\n"
}

func newCodexTwinFixture(t *testing.T, modelName, cachedDetails string, status int, disconnect bool) *codexSessionHeadersFixture {
	t.Helper()
	fixture := newCodexSessionHeadersFixture(t, modelName, false, false, "", func(f *codexSessionHeadersFixture) {
		f.observedBodies = make(chan []byte, 4)
		f.responseSSE = codexTwinSuccessStream(modelName, cachedDetails)
		f.disconnect.Store(disconnect)
		if status != 0 {
			f.handleUpstream = func(w http.ResponseWriter, r *http.Request) bool {
				if r.Header.Get("ChatGPT-Account-Id") != codexTwinAccountA {
					return false
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"error":{"message":"synthetic request refused","type":"synthetic_error","code":"synthetic_error"}}`)
				return true
			}
		}
	})
	common.LogConsumeEnabled = true
	return fixture
}

func codexTwinAddAccount(t *testing.T, fixture *codexSessionHeadersFixture, polling bool) int {
	t.Helper()
	var channel model.Channel
	require.NoError(t, model.DB.First(&channel, fixture.channelID).Error)
	credential, err := common.Marshal(map[string]string{"access_token": codexTwinAccessB, "account_id": codexTwinAccountB})
	require.NoError(t, err)
	if polling {
		keys, err := common.Marshal([]json.RawMessage{json.RawMessage(channel.Key), json.RawMessage(credential)})
		require.NoError(t, err)
		channel.Key = string(keys)
		channel.ChannelInfo = model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling}
		require.NoError(t, model.DB.Model(&channel).Select("key", "channel_info").Updates(&channel).Error)
		return channel.Id
	}

	// A has the fixture's default priority. B is eligible at the next priority.
	priority := int64(-1)
	channel.Id = 0
	channel.Name = "synthetic-second-codex-channel"
	channel.Key = string(credential)
	channel.Priority = &priority
	require.NoError(t, model.DB.Create(&channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	policy := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	policy.ChannelIDs = []int{fixture.channelID, channel.Id}
	raw, err := common.Marshal(policy)
	require.NoError(t, err)
	require.NoError(t, config.UpdateConfigFromMap(config.GlobalConfig.Get("global"), map[string]string{
		"chat_completions_to_responses_policy": string(raw),
	}))
	return channel.Id
}

func codexTwinRequest(t *testing.T, fixture *codexSessionHeadersFixture, body []byte, wantStatus, wantSends int, withSession bool) ([]codexTwinSend, *httptest.ResponseRecorder, string) {
	t.Helper()
	return codexTwinRequestWithScope(t, fixture, body, wantStatus, wantSends, withSession, "")
}

func codexTwinRequestWithScope(t *testing.T, fixture *codexSessionHeadersFixture, body []byte, wantStatus, wantSends int, withSession bool, scopedAccount string) ([]codexTwinSend, *httptest.ResponseRecorder, string) {
	t.Helper()
	before := fixture.calls.Load()
	response := fixture.request(t, "/v1/chat/completions", body, withSession)
	require.Equal(t, wantStatus, response.Code)
	require.EqualValues(t, wantSends, fixture.calls.Load()-before)
	require.Zero(t, fixture.external.Load(), "transport must stay on the fake upstream listener")
	require.Len(t, fixture.observed, wantSends)
	require.Len(t, fixture.observedBodies, wantSends)
	sends := make([]codexTwinSend, wantSends)
	for i := range sends {
		headers := <-fixture.observed
		require.NoError(t, common.Unmarshal(<-fixture.observedBodies, &sends[i]))
		switch headers.Get("ChatGPT-Account-Id") {
		case codexTwinAccountA:
			sends[i].Account = "A"
			require.True(t, headers.Get("Authorization") == "Bearer synthetic-header-access", "fixture account A must use its own credential")
		case codexTwinAccountB:
			sends[i].Account = "B"
			require.True(t, headers.Get("Authorization") == "Bearer "+codexTwinAccessB, "fixture account B must use its own credential")
		default:
			t.Fatal("unexpected fake upstream account")
		}
		sends[i].Session = headers.Get("Session_id")
		if scopedAccount != "" {
			require.Equal(t, scopedAccount, sends[i].Account)
			require.NotEmpty(t, sends[i].Session)
			require.NotEqual(t, "client-session", sends[i].Session)
			require.Equal(t, sends[i].Session, headers.Get("Thread_id"))
			if scopedAccount == "B" {
				require.Empty(t, headers.Get("X-Codex-Turn-State"))
			} else {
				require.Equal(t, "client-turn-state", headers.Get("X-Codex-Turn-State"))
			}
		} else if withSession {
			require.Equal(t, "client-thread", headers.Get("Thread_id"))
			require.Equal(t, "client-turn-state", headers.Get("X-Codex-Turn-State"))
		} else {
			require.Empty(t, headers.Get("Thread_id"))
			require.Empty(t, headers.Get("X-Codex-Turn-State"))
		}
		require.Empty(t, headers.Get("Cookie"))
		require.Empty(t, headers.Get("X-Api-Key"))
		require.Empty(t, headers.Get("Proxy-Authorization"))
		require.True(t, sends[i].Stream)
	}
	return sends, response, fmt.Sprintf("synthetic-header-request-%d", before)
}

func codexTwinAssertSSE(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	dataEvents, content, done := 0, 0, 0
	var usage struct {
		Prompt     int                        `json:"prompt_tokens"`
		Completion int                        `json:"completion_tokens"`
		Total      int                        `json:"total_tokens"`
		Details    map[string]json.RawMessage `json:"prompt_tokens_details"`
	}
	for _, line := range strings.Split(response.Body.String(), "\n") {
		payload, ok := strings.CutPrefix(strings.TrimSpace(line), "data: ")
		if !ok {
			continue
		}
		require.Zero(t, done, "no frames after [DONE]")
		if payload == "[DONE]" {
			done++
			continue
		}
		require.NotContains(t, payload, `"billing_usage"`)
		var chunk struct {
			Usage   json.RawMessage `json:"usage"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		require.NoError(t, common.Unmarshal([]byte(payload), &chunk))
		for _, choice := range chunk.Choices {
			if choice.Delta.Content == "synthetic answer" {
				content++
			}
		}
		if len(chunk.Usage) == 0 || string(chunk.Usage) == "null" {
			continue
		}
		dataEvents++
		require.NoError(t, common.Unmarshal(chunk.Usage, &usage))
	}
	require.Equal(t, 1, content, "one actual content delta")
	require.Equal(t, 1, done)
	require.Equal(t, 1, dataEvents, "one downstream usage frame")
	require.Equal(t, 20, usage.Prompt)
	require.Equal(t, 3, usage.Completion)
	require.Equal(t, 23, usage.Total)
	return string(usage.Details["cached_tokens"])
}

func codexTwinConsumeLog(t *testing.T, requestID string, tokenID, channelID, charge int) model.Log {
	t.Helper()
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ? AND request_id = ?", model.LogTypeConsume, requestID).Find(&logs).Error)
	require.Len(t, logs, 1, "one charge log per successful request")
	require.Equal(t, tokenID, logs[0].TokenId)
	require.Equal(t, channelID, logs[0].ChannelId)
	require.Equal(t, charge, logs[0].Quota)
	return logs[0]
}

func TestCodexChatTwoAccountContinuation(t *testing.T) {
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "")
	for _, optIn := range []string{"false", "true"} {
		t.Run("cache_identity_"+optIn, func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", optIn)
			fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
			channelID := codexTwinAddAccount(t, fixture, true)
			var token model.Token
			require.NoError(t, model.DB.Where("key = ?", fixture.tokenKey).First(&token).Error)

			first, firstResponse, firstID := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, false)
			next, nextResponse, nextID := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, false)
			require.NotEqual(t, firstID, nextID)
			require.Len(t, first[0].Input, 1)
			require.Len(t, next[0].Input, 3)
			require.JSONEq(t, string(first[0].Input[0]), string(next[0].Input[0]))
			require.Equal(t, "synthetic instructions", first[0].Instructions)
			require.Equal(t, first[0].Instructions, next[0].Instructions)
			require.Len(t, first[0].Tools, 1)
			require.Equal(t, first[0].Tools, next[0].Tools)
			require.Equal(t, "0", codexTwinAssertSSE(t, firstResponse))
			require.Equal(t, "0", codexTwinAssertSSE(t, nextResponse))
			require.Equal(t, "A", first[0].Account)
			require.Equal(t, "B", next[0].Account)
			if optIn == "true" {
				require.NotEmpty(t, first[0].CacheKey)
				require.NotEmpty(t, next[0].CacheKey)
				require.NotEmpty(t, first[0].Session)
				require.NotEmpty(t, next[0].Session)
				require.NotEqual(t, first[0].CacheKey, next[0].CacheKey)
				require.NotEqual(t, first[0].Session, next[0].Session)
			} else {
				require.Empty(t, first[0].CacheKey)
				require.Empty(t, next[0].CacheKey)
				require.Empty(t, first[0].Session)
				require.Empty(t, next[0].Session)
			}

			var logs []model.Log
			require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).Order("id").Find(&logs).Error)
			require.Len(t, logs, 2)
			require.Equal(t, firstID, logs[0].RequestId)
			require.Equal(t, nextID, logs[1].RequestId)
			for _, entry := range logs {
				require.Equal(t, token.Id, entry.TokenId)
				require.Equal(t, channelID, entry.ChannelId)
				require.Positive(t, entry.Quota)
			}
			var charged model.Token
			require.NoError(t, model.DB.First(&charged, token.Id).Error)
			require.EqualValues(t, logs[0].Quota+logs[1].Quota, token.RemainQuota-charged.RemainQuota)
			t.Logf("CODEX_TWIN_EVIDENCE continuation opt_in=%s first=%s next=%s switched=%t key_present=%t key_equal=%t session_present=%t session_equal=%t consume_logs=2",
				optIn, first[0].Account, next[0].Account, first[0].Account != next[0].Account, first[0].CacheKey != "", first[0].CacheKey == next[0].CacheKey,
				first[0].Session != "", first[0].Session == next[0].Session)
		})
	}
}

func TestCodexChatTwoAccountKeyIsolation(t *testing.T) {
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "true")
	fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	var firstKey model.Token
	require.NoError(t, model.DB.Where("key = ?", fixture.tokenKey).First(&firstKey).Error)
	secondKey := model.Token{
		UserId: firstKey.UserId, Key: "syntheticsecondheaderkey", Status: common.TokenStatusEnabled,
		ExpiredTime: -1, RemainQuota: 1000000,
	}
	require.NoError(t, model.DB.Create(&secondKey).Error)
	require.NotEqual(t, firstKey.Id, secondKey.Id)
	first, firstResponse, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, false)
	fixture.tokenKey = secondKey.Key
	other, otherResponse, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, false)
	fixture.tokenKey = firstKey.Key
	next, nextResponse, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, false)
	for _, sends := range [][]codexTwinSend{first, other, next} {
		require.Equal(t, "A", sends[0].Account)
		require.NotEmpty(t, sends[0].CacheKey)
		require.NotEmpty(t, sends[0].Session)
	}
	require.JSONEq(t, string(first[0].Input[0]), string(other[0].Input[0]))
	require.Equal(t, "0", codexTwinAssertSSE(t, firstResponse))
	require.Equal(t, "0", codexTwinAssertSSE(t, otherResponse))
	require.Equal(t, "0", codexTwinAssertSSE(t, nextResponse))
	require.Equal(t, first[0].CacheKey, next[0].CacheKey)
	require.Equal(t, first[0].Session, next[0].Session)
	require.NotEqual(t, first[0].CacheKey, other[0].CacheKey)
	require.NotEqual(t, first[0].Session, other[0].Session)
	t.Log("CODEX_TWIN_EVIDENCE key_isolation upstream=A/A/A same_owner=true distinct_keys=true same_key_stable=true different_key_isolated=true")
}

// Publish a real snapshot only after the distributor has selected A. The
// controller must reselect before the fake provider observes any traffic.
func exhaustCodexTwinAfterSelection(t *testing.T, f *codexSessionHeadersFixture) {
	t.Helper()
	f.afterSelection = func(c *gin.Context) {
		f.afterSelection = nil
		require.Equal(t, f.channelID, c.GetInt("channel_id"))
		key := common.GetContextKeyString(c, constant.ContextKeyChannelKey)
		account := model.ChannelQuotaAccountRef("codex", codexTwinAccountA)
		require.Equal(t, account, service.RelayAccountIdentity(&model.Channel{Type: constant.ChannelTypeCodex}, key))
		now := time.Now().Unix()
		require.NoError(t, model.RecordChannelQuotaSnapshot(&model.ChannelQuotaSnapshot{
			ChannelId: f.channelID, AccountRef: account, ObservedAt: now, ResetAt: now + 3600,
			MetricType: "codex_rate_limit", WindowType: "five_hour", Source: "codex_wham_usage_primary",
			Status: "success", Available: 0, Unit: "percent", SampleID: "synthetic-window",
		}))
	}
}

func TestCodexChatTwoAccountReserveBeforeSend(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("after_selection_%t", late), func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", "true")
			t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
			f := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
			backupID := codexTwinAddAccount(t, f, false)
			common.RetryTimes = 1
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-6.1-sol":0.01}`))
			var before model.Token
			require.NoError(t, model.DB.Where("key = ?", f.tokenKey).First(&before).Error)
			record := func(used float64, sample string) {
				now, total := time.Now().Unix(), 100.0
				require.NoError(t, model.RecordChannelQuotaSnapshot(&model.ChannelQuotaSnapshot{
					ChannelId: f.channelID, AccountRef: model.ChannelQuotaAccountRef("codex", codexTwinAccountA),
					ObservedAt: now, ResetAt: now + 3600, WindowSeconds: 604800,
					MetricType: "codex_rate_limit", WindowType: "weekly", Source: "codex_wham_usage_secondary",
					Status: "success", Unit: "percent", Available: 100 - used, Used: &used, Total: &total,
					SampleID: sample, CodexThresholdQualified: true,
				}))
			}
			record(99, "at-limit")
			first, _, id := codexTwinRequestWithScope(t, f, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, true, "A")
			codexTwinConsumeLog(t, id, before.Id, f.channelID, 5000)
			if late {
				f.afterSelection = func(c *gin.Context) {
					f.afterSelection = nil
					require.Equal(t, f.channelID, c.GetInt("channel_id"))
					record(99.5, "below")
				}
			} else {
				record(99.5, "below")
			}
			next, _, nextID := codexTwinRequestWithScope(t, f, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, true, "B")
			require.NotEqual(t, first[0].Session, next[0].Session)
			require.NotEmpty(t, first[0].CacheKey)
			require.NotEmpty(t, next[0].CacheKey)
			require.NotEqual(t, first[0].CacheKey, next[0].CacheKey)
			codexTwinConsumeLog(t, nextID, before.Id, backupID, 5000)
			var after model.Token
			require.NoError(t, model.DB.First(&after, before.Id).Error)
			require.EqualValues(t, 10000, before.RemainQuota-after.RemainQuota)
		})
	}
}

func TestCodexChatTwoAccountFailoverAccounting(t *testing.T) {
	for _, test := range []struct {
		name          string
		upstream      int
		disconnect    bool
		wantStatus    int
		wantSendCount int
	}{
		{name: "explicit_429", upstream: http.StatusTooManyRequests, wantStatus: http.StatusTooManyRequests, wantSendCount: 1},
		{name: "ambiguous_503", upstream: http.StatusServiceUnavailable, wantStatus: http.StatusServiceUnavailable, wantSendCount: 1},
		{name: "transport_disconnect", disconnect: true, wantStatus: http.StatusInternalServerError, wantSendCount: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "true")
			fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, test.upstream, test.disconnect)
			backupID := codexTwinAddAccount(t, fixture, false)
			common.RetryTimes = 1
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-6.1-sol":0.01}`))
			var before model.Token
			require.NoError(t, model.DB.Where("key = ?", fixture.tokenKey).First(&before).Error)
			body := codexTwinChatBody(codexTwinModel, codexTwinFirstMessages)
			sends, _, requestID := codexTwinRequest(t, fixture, body, test.wantStatus, test.wantSendCount, false)
			require.Equal(t, "A", sends[0].Account)
			var after model.Token
			require.NoError(t, model.DB.First(&after, before.Id).Error)
			if test.upstream == http.StatusTooManyRequests {
				require.Equal(t, before.RemainQuota, after.RemainQuota)
				require.Equal(t, before.UsedQuota, after.UsedQuota)
				var count int64
				require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&count).Error)
				require.Zero(t, count)

				exhaustCodexTwinAfterSelection(t, fixture)
				backup, response, secondID := codexTwinRequest(t, fixture, body, http.StatusOK, 1, false)
				require.NotEqual(t, requestID, secondID)
				require.NoError(t, model.DB.First(&after, before.Id).Error)
				require.EqualValues(t, 5000, before.RemainQuota-after.RemainQuota)
				require.Equal(t, "B", backup[0].Account)
				require.NotEmpty(t, sends[0].CacheKey)
				require.NotEmpty(t, backup[0].CacheKey)
				require.NotEmpty(t, sends[0].Session)
				require.NotEmpty(t, backup[0].Session)
				require.NotEqual(t, sends[0].CacheKey, backup[0].CacheKey)
				require.NotEqual(t, sends[0].Session, backup[0].Session)
				require.Equal(t, "0", codexTwinAssertSSE(t, response))
				require.EqualValues(t, 5000, after.UsedQuota-before.UsedQuota)
				log := codexTwinConsumeLog(t, secondID, before.Id, backupID, 5000)
				var other struct {
					Admin struct {
						Attempts []service.RelayAttempt `json:"relay_attempts"`
						Audit    common.ModelAudit      `json:"model_audit"`
					} `json:"admin_info"`
				}
				require.NoError(t, common.Unmarshal([]byte(log.Other), &other))
				require.NotNil(t, other.Admin.Audit.Route)
				require.Equal(t, "switched", other.Admin.Audit.Route.Kind)
				require.Equal(t, backupID, other.Admin.Audit.Route.ChannelID)
				require.Len(t, other.Admin.Attempts, 2)
				require.Equal(t, fixture.channelID, other.Admin.Attempts[0].ChannelID)
				require.Equal(t, http.StatusForbidden, other.Admin.Attempts[0].Status)
				require.Equal(t, "quota_exhausted_before_send", other.Admin.Attempts[0].Outcome)
				require.Equal(t, backupID, other.Admin.Attempts[1].ChannelID)
				require.Equal(t, "completed", other.Admin.Attempts[1].Outcome)

				// New request with identical input and Key, selecting B directly.
				require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", fixture.channelID).Update("enabled", false).Error)
				direct, directResponse, directID := codexTwinRequest(t, fixture, body, http.StatusOK, 1, false)
				require.NotEqual(t, secondID, directID)
				require.Equal(t, "B", direct[0].Account)
				require.Equal(t, backup[0].CacheKey, direct[0].CacheKey)
				require.Equal(t, backup[0].Session, direct[0].Session)
				require.Equal(t, "0", codexTwinAssertSSE(t, directResponse))
				codexTwinConsumeLog(t, directID, before.Id, backupID, 5000)
				t.Log("CODEX_TWIN_EVIDENCE 429=A refunded=true new_request_unsent_quota_switch=B charge=5000")
				return
			}
			require.EqualValues(t, 5000, before.RemainQuota-after.RemainQuota)
			var count int64
			require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&count).Error)
			require.Zero(t, count, "uncertain dispatch must not become a successful charge")
			review, err := model.GetUsageReview(context.Background(), model.DB, before.UserId, requestID)
			require.NoError(t, err)
			require.Equal(t, "usage_unknown", review.State)
			require.Nil(t, review.ActualQuota)
			t.Logf("CODEX_TWIN_EVIDENCE failover %s upstream=A consume_logs=0 held=5000 usage_unknown=true", test.name)
		})
	}
}

func TestCodexChatTwoAccountRetryOverrides(t *testing.T) {
	const explicitKey = "synthetic-client-cache-key"
	const deleteIdentity = `{"operations":[{"mode":"delete_header","path":"Session_id"},{"mode":"delete","path":"prompt_cache_key"}]}`
	for _, test := range []struct {
		name              string
		primaryOperations string
		backupHeader      string
		backupOperations  string
		wantSession       [2]string
		wantCacheKey      [2]string
	}{
		{
			name: "client_values", wantSession: [2]string{"client-session", "client-session"},
			wantCacheKey: [2]string{explicitKey, explicitKey},
		},
		{
			name: "channel_override",
			primaryOperations: `{"operations":[{"mode":"set_header","path":"Session_id","value":"primary-session"}]}`,
			backupHeader: `{"Session_id":"backup-session"}`,
			wantSession: [2]string{"primary-session", "backup-session"}, wantCacheKey: [2]string{explicitKey, explicitKey},
		},
		{
			name: "backup_deletion", backupHeader: `{"Session_id":"backup-session"}`, backupOperations: deleteIdentity,
			wantSession: [2]string{"client-session", ""}, wantCacheKey: [2]string{explicitKey, ""},
		},
		{
			name: "primary_deletion", primaryOperations: deleteIdentity,
			wantSession: [2]string{"", "client-session"}, wantCacheKey: [2]string{"", explicitKey},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "true")
			fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, http.StatusTooManyRequests, false)
			backupID := codexTwinAddAccount(t, fixture, false)
			common.RetryTimes = 1
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", fixture.channelID).Update("param_override", test.primaryOperations).Error)
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", backupID).Updates(map[string]any{
				"header_override": test.backupHeader, "param_override": test.backupOperations,
			}).Error)
			body := fmt.Appendf(nil, `%s,"prompt_cache_key":%q}`, strings.TrimSuffix(string(codexTwinChatBody(codexTwinModel, codexTwinFirstMessages)), "}"), explicitKey)
			first, _, _ := codexTwinRequest(t, fixture, body, http.StatusTooManyRequests, 1, true)
			exhaustCodexTwinAfterSelection(t, fixture)
			backup, response, _ := codexTwinRequest(t, fixture, body, http.StatusOK, 1, true)
			sends := append(first, backup...)
			require.Equal(t, "A", sends[0].Account)
			require.Equal(t, "B", sends[1].Account)
			for i := range sends {
				require.Equal(t, test.wantSession[i], sends[i].Session)
				require.Equal(t, test.wantCacheKey[i], sends[i].CacheKey)
			}
			require.Equal(t, "0", codexTwinAssertSSE(t, response))
			t.Logf("CODEX_TWIN_EVIDENCE retry_overrides case=%s upstream=A/B expected_values=true", test.name)
		})
	}
}

func TestCodexChatTwoAccountCacheUsagePresence(t *testing.T) {
	const usageModel = "synthetic-usage-model"
	for _, test := range []struct {
		name, details, client, evidence string
		charge                          int
	}{
		{name: "missing", details: `,"input_tokens_details":{}`, evidence: "null", charge: 26},
		{name: "null", details: `,"input_tokens_details":{"cached_tokens":null}`, client: "null", evidence: "null", charge: 26},
		{name: "zero", details: codexTwinCachedDetails, client: "0", evidence: "0", charge: 26},
		{name: "positive", details: `,"input_tokens_details":{"cached_tokens":8}`, client: "8", evidence: "8", charge: 22},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "false")
			fixture := newCodexTwinFixture(t, usageModel, test.details, 0, false)
			oldCache, oldCompletion := ratio_setting.CacheRatio2JSONString(), ratio_setting.CompletionRatio2JSONString()
			t.Cleanup(func() {
				require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(oldCache))
				require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(oldCompletion))
			})
			require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(`{"synthetic-usage-model":0.5}`))
			require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"synthetic-usage-model":2}`))
			var before model.Token
			require.NoError(t, model.DB.Where("key = ?", fixture.tokenKey).First(&before).Error)
			sends, response, requestID := codexTwinRequest(t, fixture, codexTwinChatBody(usageModel, codexTwinFirstMessages), http.StatusOK, 1, false)
			require.Equal(t, "A", sends[0].Account)
			require.Equal(t, test.client, codexTwinAssertSSE(t, response))

			log := codexTwinConsumeLog(t, requestID, before.Id, fixture.channelID, test.charge)
			var other struct {
				Evidence struct {
					Schema int             `json:"schema"`
					Input  int             `json:"input_tokens"`
					Output int             `json:"output_tokens"`
					Cache  json.RawMessage `json:"cache_read_tokens"`
				} `json:"token_usage_evidence"`
			}
			require.NoError(t, common.Unmarshal([]byte(log.Other), &other))
			require.Equal(t, 1, other.Evidence.Schema)
			require.Equal(t, 20, other.Evidence.Input)
			require.Equal(t, 3, other.Evidence.Output)
			require.Equal(t, test.evidence, string(other.Evidence.Cache))

			var after model.Token
			require.NoError(t, model.DB.First(&after, before.Id).Error)
			require.EqualValues(t, test.charge, before.RemainQuota-after.RemainQuota)
			require.EqualValues(t, test.charge, after.UsedQuota-before.UsedQuota)
			t.Logf("CODEX_TWIN_EVIDENCE cache_usage state=%s client=%q statistics=%s consume_logs=1 charge=%d", test.name, test.client, test.evidence, test.charge)
		})
	}
}

func TestCodexChatOverlappingStreamsSettleOncePerRequest(t *testing.T) {
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "false")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "false")
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var first atomic.Bool
	fixture := newCodexSessionHeadersFixture(t, codexTwinModel, false, false, "", func(f *codexSessionHeadersFixture) {
		f.responseSSE = codexTwinSuccessStream(codexTwinModel, codexTwinCachedDetails)
		f.handleUpstream = func(w http.ResponseWriter, r *http.Request) bool {
			if !first.CompareAndSwap(false, true) {
				return false
			}
			w.Header().Set("Content-Type", "text/event-stream")
			delta, tail, _ := strings.Cut(f.responseSSE, "\n\n")
			_, _ = io.WriteString(w, delta+"\n\n")
			w.(http.Flusher).Flush()
			close(firstStarted)
			select {
			case <-releaseFirst:
				_, _ = io.WriteString(w, tail)
			case <-r.Context().Done():
			}
			return true
		}
	})
	common.LogConsumeEnabled = true
	var before model.Token
	require.NoError(t, model.DB.Where("key = ?", fixture.tokenKey).First(&before).Error)
	var owner model.User
	require.NoError(t, model.DB.First(&owner, before.UserId).Error)
	send := func(messages string) *httptest.ResponseRecorder {
		body := codexTwinChatBody(codexTwinModel, messages)
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer sk-"+fixture.tokenKey)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		fixture.engine.ServeHTTP(response, req)
		return response
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- send(codexTwinFirstMessages) }()
	select {
	case <-firstStarted:
	case early := <-done:
		t.Fatalf("first request returned HTTP %d before the upstream sent a delta", early.Code)
	case <-time.After(10 * time.Second):
		close(releaseFirst)
		<-done
		t.Fatal("first request did not reach the synthetic upstream")
	}
	second := send(codexTwinContinued)
	close(releaseFirst)
	firstResponse := <-done
	require.Eventually(t, func() bool { return gopool.WorkerCount() == 0 }, 5*time.Second, time.Millisecond)
	for _, response := range []*httptest.ResponseRecorder{firstResponse, second} {
		require.Equal(t, http.StatusOK, response.Code)
		require.Equal(t, "0", codexTwinAssertSSE(t, response))
	}
	require.EqualValues(t, 2, fixture.calls.Load())
	require.Zero(t, fixture.external.Load())
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).Order("request_id").Find(&logs).Error)
	require.Len(t, logs, 2)
	for i, entry := range logs {
		require.Equal(t, fmt.Sprintf("synthetic-header-request-%d", i), entry.RequestId)
		require.Equal(t, before.Id, entry.TokenId)
		require.Equal(t, fixture.channelID, entry.ChannelId)
		require.Positive(t, entry.Quota)
	}
	var after model.Token
	var charged model.User
	require.NoError(t, model.DB.First(&after, before.Id).Error)
	require.NoError(t, model.DB.First(&charged, owner.Id).Error)
	total := logs[0].Quota + logs[1].Quota
	require.EqualValues(t, total, before.RemainQuota-after.RemainQuota)
	require.EqualValues(t, total, owner.Quota-charged.Quota)
}
