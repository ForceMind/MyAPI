package router

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/ForceMind/MyAPI/setting"
	"github.com/ForceMind/MyAPI/setting/config"
	"github.com/ForceMind/MyAPI/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

func TestCodexChatAccountAffinityIsolatesKeys(t *testing.T) {
	for _, wireIdentity := range []string{"false", "true"} {
		t.Run("wire_identity_"+wireIdentity, func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
			t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", wireIdentity)
			fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
			codexTwinAddAccount(t, fixture, true)
			var original model.Token
			require.NoError(t, model.DB.Where("key = ?", fixture.tokenKey).First(&original).Error)
			other := model.Token{
				UserId: original.UserId, Key: "syntheticaffinityotherkey", Status: common.TokenStatusEnabled,
				ExpiredTime: -1, RemainQuota: 1000000,
			}
			require.NoError(t, model.DB.Create(&other).Error)
			first := codexTwinChatBody(codexTwinModel, codexTwinFirstMessages)
			next := codexTwinChatBody(codexTwinModel, codexTwinContinued)
			var sent []codexTwinSend
			for _, flow := range []struct {
				key, account string
				body         []byte
			}{
				{original.Key, "A", first}, {other.Key, "B", first},
				{original.Key, "A", next}, {other.Key, "B", next},
			} {
				fixture.tokenKey = flow.key
				sends, response, _ := codexTwinRequest(t, fixture, flow.body, http.StatusOK, 1, false)
				require.Equal(t, flow.account, sends[0].Account)
				require.Equal(t, "0", codexTwinAssertSSE(t, response))
				sent = append(sent, sends[0])
			}
			if wireIdentity == "true" {
				require.NotEmpty(t, sent[0].Session)
				require.NotEmpty(t, sent[1].Session)
				require.NotEmpty(t, sent[0].CacheKey)
				require.NotEmpty(t, sent[1].CacheKey)
				require.NotEqual(t, sent[0].Session, sent[1].Session)
				require.NotEqual(t, sent[0].CacheKey, sent[1].CacheKey)
			} else {
				for _, send := range sent {
					require.Empty(t, send.Session)
					require.Empty(t, send.CacheKey)
				}
			}
			for i := 0; i < 2; i++ {
				require.Equal(t, sent[i].Session, sent[i+2].Session)
				require.Equal(t, sent[i].CacheKey, sent[i+2].CacheKey)
			}
			t.Logf("CODEX_CHAT_AFFINITY_EVIDENCE key_isolation wire_identity=%s upstream=A/B/A/B", wireIdentity)
		})
	}
}

func TestCodexChatAccountAffinityHonorsExplicitIdentity(t *testing.T) {
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "false")
	fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	codexTwinAddAccount(t, fixture, true)
	changedPrefix := `[{"role":"user","content":"different synthetic first message"}]`
	for _, flow := range []struct {
		messages, cacheKey, wantAccount string
	}{
		{codexTwinFirstMessages, "synthetic-cache-one", "A"},
		{codexTwinFirstMessages, "synthetic-cache-two", "B"},
		{changedPrefix, "synthetic-cache-one", "A"},
		{changedPrefix, "synthetic-cache-two", "B"},
	} {
		body := fmt.Appendf(nil, `%s,"prompt_cache_key":%q}`,
			strings.TrimSuffix(string(codexTwinChatBody(codexTwinModel, flow.messages)), "}"), flow.cacheKey)
		sends, _, _ := codexTwinRequest(t, fixture, body, http.StatusOK, 1, true)
		require.Equal(t, flow.wantAccount, sends[0].Account)
		require.Equal(t, flow.cacheKey, sends[0].CacheKey)
		require.Equal(t, "client-session", sends[0].Session)
	}
	t.Log("CODEX_CHAT_AFFINITY_EVIDENCE explicit_identity cache_key_precedes_shared_session=true changed_prefix_keeps_account=true")
}

func TestCodexChatAccountAffinityRemembersSuccessfulBackup(t *testing.T) {
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "true")
	fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, http.StatusTooManyRequests, false)
	backupID := codexTwinAddAccount(t, fixture, false)
	common.RetryTimes = 1
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-6.1-sol":0.01}`))
	var token model.Token
	require.NoError(t, model.DB.Where("key = ?", fixture.tokenKey).First(&token).Error)
	first, response, firstID := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 2, false)
	require.Equal(t, "A", first[0].Account)
	require.Equal(t, "B", first[1].Account)
	require.Equal(t, "0", codexTwinAssertSSE(t, response))
	codexTwinConsumeLog(t, firstID, token.Id, backupID, 5000)

	next, response, nextID := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, false)
	require.Equal(t, "B", next[0].Account)
	require.NotEmpty(t, first[1].Session)
	require.NotEmpty(t, first[1].CacheKey)
	require.Equal(t, first[1].Session, next[0].Session)
	require.Equal(t, first[1].CacheKey, next[0].CacheKey)
	require.Equal(t, "0", codexTwinAssertSSE(t, response))
	codexTwinConsumeLog(t, nextID, token.Id, backupID, 5000)
	var after model.Token
	require.NoError(t, model.DB.First(&after, token.Id).Error)
	require.EqualValues(t, 10000, token.RemainQuota-after.RemainQuota)
	t.Log("CODEX_CHAT_AFFINITY_EVIDENCE confirmed_backup upstream=A/B_then_B same_identity=true consume_logs=2 charge=10000")
}

func TestCodexChatAccountAffinitySkipsIneligibleAccounts(t *testing.T) {
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "false")
	for _, reason := range []string{"disabled", "cooldown"} {
		t.Run(reason, func(t *testing.T) {
			t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
			fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
			codexTwinAddAccount(t, fixture, true)
			first, _, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, false)
			require.Equal(t, "A", first[0].Account)
			var channel model.Channel
			require.NoError(t, model.DB.First(&channel, fixture.channelID).Error)
			if reason == "disabled" {
				channel.ChannelInfo.MultiKeyStatusList = map[int]int{0: common.ChannelStatusManuallyDisabled}
				require.NoError(t, channel.SaveChannelInfo())
			} else {
				common.RelayFailureCooldownSeconds = 60
				keys := channel.GetKeys()
				require.Len(t, keys, 2)
				recorded, err := model.RecordRelayAccountHold(context.Background(), model.DB, &channel, keys[0], service.RelayAccountIdentity(&channel, keys[0]), 60)
				require.NoError(t, err)
				require.True(t, recorded)
			}
			next, _, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, false)
			require.Equal(t, "B", next[0].Account)
			t.Logf("CODEX_CHAT_AFFINITY_EVIDENCE ineligible_account reason=%s upstream=A_then_B", reason)
		})
	}
}

func TestCodexChatAccountAffinityRespectsAutoGroupOrder(t *testing.T) {
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "false")
	fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	backupID := codexTwinAddAccount(t, fixture, false)
	oldUsable, oldMax := setting.UserUsableGroups2JSONString(), setting.GetMaxTokenAutoGroups()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(oldUsable))
		require.NoError(t, setting.UpdateMaxTokenAutoGroups(strconv.Itoa(oldMax)))
	})
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP","auto":"Auto"}`))
	require.NoError(t, setting.UpdateMaxTokenAutoGroups("2"))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, model.DB.Model(&model.Token{}).Where("key = ?", fixture.tokenKey).Updates(map[string]any{
		"group": "auto", "auto_groups": `["default","vip"]`,
	}).Error)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", backupID).Update("group", "vip").Error)
	require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", backupID).Update("group", "vip").Error)
	require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", fixture.channelID).Update("enabled", false).Error)
	first, _, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, false)
	require.Equal(t, "B", first[0].Account)
	require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", fixture.channelID).Update("enabled", true).Error)
	next, _, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, false)
	require.Equal(t, "A", next[0].Account)
	t.Log("CODEX_CHAT_AFFINITY_EVIDENCE auto_group upstream=B_then_A restored_higher_group_selected=true")
}

func TestCodexChatAccountAffinityRespectsConfiguredRule(t *testing.T) {
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "false")
	fixture := newCodexTwinFixture(t, codexTwinModel, codexTwinCachedDetails, 0, false)
	codexTwinAddAccount(t, fixture, true)
	require.NoError(t, config.UpdateConfigFromMap(config.GlobalConfig.Get("channel_affinity_setting"), map[string]string{
		"rules": `[{"name":"operator chat","model_regex":["^gpt-6\\.1-sol$"],"path_regex":["^/v1/chat/completions$"],"key_sources":[{"type":"request_header","key":"Session_id"}],"include_rule_name":true}]`,
	}))
	service.RebuildChannelAffinityCache()
	first, _, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, true)
	next, _, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, true)
	require.Equal(t, "A", first[0].Account)
	require.Equal(t, "B", next[0].Account)
	t.Log("CODEX_CHAT_AFFINITY_EVIDENCE configured_rule upstream=A_then_B legacy_rule_preserved=true")
}

func TestCodexChatAccountAffinityIgnoresUnverifiedCompletion(t *testing.T) {
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "false")
	fixture := newCodexSessionHeadersFixture(t, codexTwinModel, false, false, "", func(f *codexSessionHeadersFixture) {
		f.observedBodies = make(chan []byte, 4)
		f.responseSSE = codexTwinSuccessStream(codexTwinModel, codexTwinCachedDetails)
		f.handleUpstream = func(w http.ResponseWriter, r *http.Request) bool {
			if r.Header.Get("ChatGPT-Account-Id") != codexTwinAccountA {
				return false
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", codexTwinOutputDelta, `{"type":"response.failed","response":{"status":"failed","error":{"code":"synthetic_error","message":"synthetic failure"}}}`)
			return true
		}
	})
	codexTwinAddAccount(t, fixture, true)
	common.RetryTimes = 1
	first, response, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinFirstMessages), http.StatusOK, 1, false)
	require.Equal(t, "A", first[0].Account)
	require.Contains(t, response.Body.String(), "synthetic answer")
	require.Contains(t, response.Body.String(), `"error"`)
	next, response, _ := codexTwinRequest(t, fixture, codexTwinChatBody(codexTwinModel, codexTwinContinued), http.StatusOK, 1, false)
	require.Equal(t, "B", next[0].Account)
	require.Equal(t, "0", codexTwinAssertSSE(t, response))
	t.Log("CODEX_CHAT_AFFINITY_EVIDENCE partial_stream first_only_A_then_B=true")
}
