package router

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

func TestCodexChatSessionSwitchOnlyOnConfirmedAccountRefusal(t *testing.T) {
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
			backup := codexTwinAddAccount(t, f, false)
			common.RetryTimes = 3
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-6.1-sol":0.01}`))
			var before model.Token
			require.NoError(t, model.DB.Where("key = ?", f.tokenKey).First(&before).Error)
			body := codexTwinChatBody(codexTwinModel, codexTwinFirstMessages)
			if code == "rate_limit_exceeded" || code == "unknown" {
				sends, _, _ := codexTwinRequest(t, f, body, http.StatusTooManyRequests, 1, false)
				require.Equal(t, "A", sends[0].Account)
				return
			}
			sends, response, id := codexTwinRequest(t, f, body, http.StatusOK, 2, false)
			require.Equal(t, "0", codexTwinAssertSSE(t, response))
			codexTwinConsumeLog(t, id, before.Id, backup, 5000)
			var after model.Token
			require.NoError(t, model.DB.First(&after, before.Id).Error)
			require.EqualValues(t, 5000, before.RemainQuota-after.RemainQuota)
			require.Equal(t, "A", sends[0].Account)
			require.Equal(t, "B", sends[1].Account)
			require.NotEqual(t, sends[0].CacheKey, sends[1].CacheKey)
			require.NotEqual(t, sends[0].Session, sends[1].Session)
			require.NotEqual(t, sends[0].Instructions, sends[1].Instructions)
			for _, send := range sends {
				require.Equal(t, 1, strings.Count(send.Instructions, "[cache:"))
				require.NotContains(t, send.Instructions, codexTwinAccountA)
				require.NotContains(t, send.Instructions, codexTwinAccountB)
			}
			next, _, _ := codexTwinRequest(t, f, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, false)
			require.Equal(t, "B", next[0].Account)
			require.Equal(t, sends[1].Instructions, next[0].Instructions)
			require.Equal(t, sends[1].CacheKey, next[0].CacheKey)
			require.Equal(t, sends[1].Session, next[0].Session)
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

func TestCodexChatSessionStopsAfterSecondRefusal(t *testing.T) {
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
	sends, _, _ := codexTwinRequest(t, f, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusTooManyRequests, 2, false)
	require.Equal(t, "A", sends[0].Account)
	require.Equal(t, "B", sends[1].Account)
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
	require.Zero(t, f.external.Load())
}
