package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/ForceMind/MyAPI/setting/model_setting"
	"github.com/ForceMind/MyAPI/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

const codexChatCachePrefix = "codex-chat:v1:"
const codexChatAffinityScopeKey = "codex_chat_affinity_scope"

type codexChatAffinityScope struct {
	modelName   string
	digest      [sha256.Size]byte
	sessionSeed string
}

func codexChatAffinityScopeFromRequest(c *gin.Context, modelName string) (codexChatAffinityScope, bool) {
	userID := common.GetContextKeyInt(c, constant.ContextKeyUserId)
	tokenID := common.GetContextKeyInt(c, constant.ContextKeyTokenId)
	if userID <= 0 || tokenID <= 0 {
		return codexChatAffinityScope{}, false
	}
	var request struct {
		dto.GeneralOpenAIRequest
		Previous json.RawMessage `json:"previous_response_id"`
	}
	if common.UnmarshalBodyReusable(c, &request) != nil || request.Model == "" {
		return codexChatAffinityScope{}, false
	}
	session := strings.TrimSpace(c.GetHeader("Session_id"))
	if session == "" {
		session = strings.TrimSpace(c.GetHeader("Thread_id"))
	}
	input, ok := relaycommon.CodexChatSessionInput(&request.GeneralOpenAIRequest, session)
	if !ok {
		return codexChatAffinityScope{}, false
	}
	payload, err := common.Marshal(struct {
		UserID       int                             `json:"user_id"`
		TokenID      int                             `json:"token_id"`
		TokenVersion int64                           `json:"token_version"`
		Model        string                          `json:"model"`
		Session      relaycommon.CodexChatSessionSeed `json:"session"`
	}{
		UserID: userID, TokenID: tokenID,
		TokenVersion: common.GetContextKeyInt64(c, constant.ContextKeyTokenCredentialVersion),
		Model: modelName, Session: input,
	})
	if err != nil {
		return codexChatAffinityScope{}, false
	}
	digest, err := common.CanonicalJSONObjectDigest(payload)
	scope := codexChatAffinityScope{modelName: modelName, digest: digest}
	// Share the decoded Chat input, not the legacy key or the request body.
	// A continuation still needs the session parser's strict owner checks.
	if err == nil && len(request.Previous) == 0 && common.GetEnvOrDefaultBool("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", false) {
		scope.sessionSeed = codexSessionSeedFromInput(c, request.PromptCacheKey, request.Messages, nil)
	}
	return scope, err == nil
}

func (scope codexChatAffinityScope) cacheKey(group string) string {
	digest := sha256.Sum256(append(scope.digest[:], group...))
	return codexChatCachePrefix + hex.EncodeToString(digest[:])
}

func codexChatAffinityChannelEligible(channel *model.Channel, modelName string) bool {
	if channel == nil || channel.Type != constant.ChannelTypeCodex || channel.Status != common.ChannelStatusEnabled {
		return false
	}
	if channel.Setting != nil && *channel.Setting != "" {
		var channelSettings dto.ChannelSettings
		if common.UnmarshalJsonStr(*channel.Setting, &channelSettings) != nil || channelSettings.PassThroughBodyEnabled {
			return false
		}
	}
	settings := model_setting.GetGlobalSettings()
	return !settings.PassThroughRequestEnabled &&
		ShouldChatCompletionsUseResponsesPolicy(settings.ChatCompletionsToResponsesPolicy, channel.Id, channel.Type, modelName)
}

// Prefer an eligible account within the group selected by normal routing.
// Explicit channel and affinity rules are evaluated before reaching this path.
func preferCodexChatAccount(c *gin.Context, ctx context.Context, fallback *model.Channel, group, modelName string) *model.Channel {
	if c == nil || c.Request == nil || c.Request.URL == nil || c.Request.URL.Path != "/v1/chat/completions" || group == "" ||
		!common.GetEnvOrDefaultBool("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", false) || UpstreamAcceptanceModeEnabled() ||
		common.GetContextKeyBool(c, constant.ContextKeyStrictTokenBudget) {
		return fallback
	}
	if _, specified := common.GetContextKey(c, constant.ContextKeyTokenSpecificChannelId); specified {
		return fallback
	}
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil || !setting.Enabled || !codexChatAffinityChannelEligible(fallback, modelName) {
		return fallback
	}
	if _, _, configured := getChannelAffinityContext(c); configured {
		return fallback
	}
	scope, ok := codexChatAffinityScopeFromRequest(c, modelName)
	if !ok {
		return fallback
	}
	c.Set(codexChatAffinityScopeKey, scope)
	binding, found, err := getChannelAffinityCacheInstance().accounts.Get(scope.cacheKey(group))
	if err != nil || !found || !binding.CodexChat || binding.Identity == "" {
		return fallback
	}
	preferred := fallback
	if binding.ChannelID != fallback.Id {
		preferred = codexChatAffinityChannelWithinGroup(ctx, binding.ChannelID, group, modelName, c.Request.URL.Path)
		if !codexChatAffinityChannelEligible(preferred, modelName) {
			return fallback
		}
	}
	// Honor holds for the Codex Responses transport at the affinity lookup.
	if !applyEligibleChannelAccountAffinity(c, preferred, binding, "/v1/responses") {
		return fallback
	}
	return preferred
}

func codexChatAffinityChannelWithinGroup(ctx context.Context, id int, group, modelName, path string) *model.Channel {
	view, err := GetAvailableChannelRoutingPolicy(ctx, group, modelName, path)
	if err != nil {
		return nil
	}
	for _, tier := range view.Policy.Tiers {
		for _, candidate := range tier.Candidates {
			if candidate.ChannelID == id && candidate.ChannelType == constant.ChannelTypeCodex {
				channel, err := model.CacheGetChannel(id)
				if err == nil {
					return channel
				}
				return nil
			}
		}
	}
	return nil
}

func recordCodexChatAccountAffinity(c *gin.Context) {
	if c == nil || !c.GetBool("relay_success") {
		return
	}
	rawScope, _ := c.Get(codexChatAffinityScopeKey)
	scope, ok := rawScope.(codexChatAffinityScope)
	if !ok {
		return
	}
	rawChannel, _ := c.Get(relayDispatchChannelKey)
	channel, ok := rawChannel.(*model.Channel)
	if !ok || !codexChatAffinityChannelEligible(channel, scope.modelName) {
		return
	}
	group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	if group == "auto" {
		group = common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
	}
	if group == "" {
		return
	}
	instance := getChannelAffinityCacheInstance()
	storeChannelAccountAffinity(c, channel, scope.cacheKey(group), time.Duration(instance.defaultTTLSeconds)*time.Second, instance, true)
}
