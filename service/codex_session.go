package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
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

const codexSessionKey = "codex_session_route"

type codexSessionRoute struct {
	cache                   *channelAffinityCacheInstance
	key, namespace, group   string
	bound                   channelAccountAffinity
	continuation, switching bool
	switched, reused        bool
	outboundIdentity        string
	previousDigest          string
}

func codexSession(c *gin.Context) *codexSessionRoute {
	if c == nil {
		return nil
	}
	raw, _ := c.Get(codexSessionKey)
	route, _ := raw.(*codexSessionRoute)
	return route
}

// CodexSessionActive reports whether this request has an actual route binding
// policy. A global flag alone does not cover channel and protocol exclusions.
func CodexSessionActive(c *gin.Context) bool {
	return codexSession(c) != nil
}

func codexDigest(parts ...string) string {
	data, _ := common.Marshal(parts)
	return common.GenerateHMAC("codex-session-v1:" + string(data))
}

func codexSessionSeed(c *gin.Context) (string, string, bool) {
	if c.Request.URL.Path == "/v1/chat/completions" {
		raw, _ := c.Get(codexChatAffinityScopeKey)
		if scope, ok := raw.(codexChatAffinityScope); ok && scope.sessionSeed != "" {
			return scope.sessionSeed, "", true
		}
	}
	var req struct {
		PromptCacheKey string          `json:"prompt_cache_key"`
		Previous       string          `json:"previous_response_id"`
		Messages       []dto.Message   `json:"messages"`
		Input          json.RawMessage `json:"input"`
	}
	if common.UnmarshalBodyReusable(c, &req) != nil {
		return "", "", false
	}
	return codexSessionSeedFromInput(c, req.PromptCacheKey, req.Messages, req.Input), req.Previous, true
}

func codexSessionSeedFromInput(c *gin.Context, promptCacheKey string, messages []dto.Message, input json.RawMessage) string {
	for _, name := range []string{"Session_id", "Thread_id", "Conversation_id", "X-Session-Affinity", "X-Session-Id", "X-Opencode-Session", "X-Conversation-Id"} {
		if id := strings.TrimSpace(c.GetHeader(name)); id != "" {
			return codexDigest("session", id)
		}
	}
	if key := strings.TrimSpace(promptCacheKey); key != "" {
		return codexDigest("prompt", key)
	}
	if c.Request.URL.Path == "/v1/responses" {
		var text string
		if common.Unmarshal(input, &text) == nil && text != "" {
			data, _ := common.Marshal(text)
			return codexDigest("message", string(data))
		}
		if common.Unmarshal(input, &messages) != nil {
			return ""
		}
	}
	for _, msg := range messages {
		if msg.Role == "user" && msg.Content != nil {
			data, err := common.Marshal(msg.Content)
			if err == nil {
				return codexDigest("message", string(data))
			}
			break
		}
	}
	return ""
}

// SelectCodexSession runs inside the already authorized routing group. A missing
// continuation owner or a stale account must not become a random fallback.
// The second result is a fixed diagnostic code for internal logs only.
func SelectCodexSession(c *gin.Context, fallback *model.Channel, group, name string) (*model.Channel, string) {
	path := c.Request.URL.Path
	if fallback.Type != constant.ChannelTypeCodex || (path != "/v1/chat/completions" && path != "/v1/responses") ||
		!common.GetEnvOrDefaultBool("MYAPI_CODEX_SESSION_AFFINITY_ENABLED", false) || UpstreamAcceptanceModeEnabled() ||
		!operation_setting.GetChannelAffinitySetting().Enabled {
		return fallback, ""
	}
	if path == "/v1/chat/completions" && !codexChatAffinityChannelEligible(fallback, name) ||
		fallback.GetSetting().PassThroughBodyEnabled || model_setting.GetGlobalSettings().PassThroughRequestEnabled {
		return fallback, ""
	}
	user, token := common.GetContextKeyInt(c, constant.ContextKeyUserId), common.GetContextKeyInt(c, constant.ContextKeyTokenId)
	if user <= 0 || token <= 0 {
		return nil, "session_principal_missing"
	}
	seed, previous, valid := codexSessionSeed(c)
	if !valid {
		return nil, "session_invalid_input"
	}
	ns := codexDigest(strconv.Itoa(user), strconv.Itoa(token), strconv.FormatInt(common.GetContextKeyInt64(c, constant.ContextKeyTokenCredentialVersion), 10))
	route := &codexSessionRoute{cache: getChannelAffinityCacheInstance(), namespace: ns, group: group}
	if previous != "" {
		owner, found, err := route.cache.accounts.Get("response:" + codexDigest(ns, previous))
		if err != nil {
			return nil, "session_owner_read_failed"
		}
		if !found || owner.SessionKey == "" || owner.Group != group {
			return nil, "session_owner_unavailable"
		}
		route.key, route.bound, route.continuation = owner.SessionKey, owner, true
		route.previousDigest = codexDigest(ns, previous)
	} else {
		if seed == "" {
			// One-shot requests without usable input must never share a binding.
			seed = c.GetString(common.RequestIdKey)
			if seed == "" {
				return nil, "session_request_id_missing"
			}
		}
		route.key = "codex-session:v1:" + codexDigest(ns, seed)
	}
	c.Set(codexSessionKey, route)
	binding, found, err := route.cache.accounts.Get(route.key)
	if err != nil {
		return nil, "session_binding_read_failed"
	}
	if route.continuation && (!found || binding != route.bound) {
		return nil, "session_binding_mismatch"
	}
	if !found {
		return fallback, ""
	}
	if binding.Group != group || binding.Identity == "" {
		return nil, "session_binding_invalid"
	}
	route.bound = binding
	channel, err := model.CacheGetChannel(binding.ChannelID)
	if err != nil || channel == nil || channel.Type != constant.ChannelTypeCodex || channel.Status != common.ChannelStatusEnabled {
		return nil, "session_channel_unavailable"
	}
	if _, specified := common.GetContextKey(c, constant.ContextKeyTokenSpecificChannelId); specified && channel.Id != fallback.Id {
		return nil, "session_channel_conflict"
	}
	ctx := c.Request.Context()
	if !route.continuation && codexAccountSwitchReason(ctx, channel, binding.Identity) != "" {
		route.switching = true
		return fallback, ""
	}
	if codexChatAffinityChannelWithinGroup(ctx, channel.Id, group, name, path) == nil {
		return nil, "session_outside_policy"
	}
	if ValidateAssignedAccessSelection(c, channel, name) != nil {
		return nil, "session_access_denied"
	}
	if channel.GetSetting().PassThroughBodyEnabled || (path == "/v1/chat/completions" && !codexChatAffinityChannelEligible(channel, name)) {
		return nil, "session_transport_ineligible"
	}
	if !applyEligibleChannelAccountAffinity(c, channel, binding, "/v1/responses") {
		return nil, "session_account_ineligible"
	}
	return channel, ""
}

func codexAccountSwitchReason(ctx context.Context, channel *model.Channel, identity string) string {
	diag, err := InspectCodexQuotaRouting(ctx, channel)
	if err != nil {
		return ""
	}
	keys := []string{channel.Key}
	if channel.ChannelInfo.IsMultiKey {
		keys = channel.GetKeys()
	}
	for _, item := range diag.Keys {
		if (item.ReasonCode == CodexRouteKeyQuotaExhausted || item.ReasonCode == CodexRouteKeyLowRemaining) &&
			item.Index >= 0 && item.Index < len(keys) && RelayAccountIdentity(channel, keys[item.Index]) == identity {
			return item.ReasonCode
		}
	}
	return ""
}

// Prevent two concurrent first requests from sending to different accounts.
// Only scoped session keys use this compare-and-swap, never legacy entries.
var codexSessionMu sync.Mutex

func (r *codexSessionRoute) claim(ctx context.Context, next channelAccountAffinity) bool {
	cache := r.cache.accounts
	ttl := r.cache.codexSessionTTL
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		old, _ := common.Marshal(r.bound)
		value, _ := common.Marshal(next)
		const script = `local v=redis.call("GET",KEYS[1])
if (not v and ARGV[1]=="0") or v==ARGV[2] or v==ARGV[3] then
 redis.call("SET",KEYS[1],ARGV[3],"EX",ARGV[4])
 return 1
end
return 0`
		ok, err := common.RDB.Eval(ctx, script, []string{cache.FullKey(r.key)}, strconv.Itoa(len(r.bound.Identity)), string(old), string(value), int64(ttl/time.Second)).Int()
		return err == nil && ok == 1
	}
	codexSessionMu.Lock()
	defer codexSessionMu.Unlock()
	current, found, err := cache.Get(r.key)
	if err != nil || !found && r.bound.Identity != "" || found && current != r.bound && current != next {
		return false
	}
	return cache.SetWithTTL(r.key, next, ttl) == nil
}

// IsolateCodexSession operates on the final outbound copy, never on the client
// history. A retry rebuilds this copy from the original request.
func IsolateCodexSession(c *gin.Context, info *relaycommon.RelayInfo, data []byte) ([]byte, error) {
	r := codexSession(c)
	if r == nil {
		return data, nil
	}
	identity := RelayAccountIdentity(&model.Channel{Type: info.ChannelType}, info.ApiKey)
	if identity == "" || info.ChannelType != constant.ChannelTypeCodex {
		return nil, ErrRelayEligibilityChanged
	}
	var body map[string]json.RawMessage
	if err := common.Unmarshal(data, &body); err != nil || body == nil {
		return nil, ErrRelayEligibilityChanged
	}
	var previous string
	if raw := body["previous_response_id"]; len(raw) > 0 && common.Unmarshal(raw, &previous) != nil {
		return nil, ErrRelayEligibilityChanged
	}
	if (previous != "") != r.continuation || r.continuation && codexDigest(r.namespace, previous) != r.previousDigest {
		return nil, ErrRelayEligibilityChanged
	}
	r.outboundIdentity = identity
	var instructions string
	if raw := body["instructions"]; len(raw) > 0 && common.Unmarshal(raw, &instructions) != nil {
		return nil, ErrRelayEligibilityChanged
	}
	if raw := body["client_metadata"]; len(raw) > 0 && string(raw) != "null" {
		scoped, err := r.scopeMetadata(c, raw, true)
		if err != nil {
			return nil, ErrRelayEligibilityChanged
		}
		body["client_metadata"] = scoped
	}
	body["prompt_cache_key"], _ = common.Marshal(codexDigest("cache", r.key, identity))
	return common.Marshal(body)
}

// Match the existing wire session for the current thread. Keep distinct
// references (for example a parent thread or a fork) distinct within the account.
func (r *codexSessionRoute) metadataID(c *gin.Context, name, value string) string {
	if value == "" {
		return value
	}
	var kind string
	switch strings.ToLower(name) {
	case "session_id", "session-id":
		kind = "session"
	case "thread_id", "thread-id", "parent_thread_id", "x-codex-parent-thread-id":
		kind = "thread"
	case "conversation_id", "conversation-id", "x-conversation-id":
		kind = "conversation"
	case "installation_id", "x-codex-installation-id":
		kind = "installation"
	case "turn_id", "turn-id":
		kind = "turn"
	case "window_id", "x-codex-window-id":
		kind = "window"
	case "x-client-request-id":
		kind = "request"
	default:
		return value
	}
	if kind == "session" || kind == "thread" {
		current := c.GetHeader(kind + "_id")
		if current == "" {
			current = c.GetHeader(kind + "-id")
		}
		parent := strings.EqualFold(name, "parent_thread_id") || strings.EqualFold(name, "x-codex-parent-thread-id")
		if current == value || (current == "" && !parent) {
			return codexDigest("session", r.key, r.outboundIdentity)
		}
	}
	return codexDigest("metadata", r.namespace, r.outboundIdentity, kind, value)
}

// Codex sends turn metadata as a header or as JSON inside client_metadata.
// Keep raw values for unrelated fields, including numbers and user content.
func (r *codexSessionRoute) scopeMetadata(c *gin.Context, raw []byte, client bool) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := common.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, ErrRelayEligibilityChanged
	}
	for name, encoded := range fields {
		var value string
		isString := len(encoded) > 0 && encoded[0] == '"'
		if isString && common.Unmarshal(encoded, &value) != nil {
			return nil, ErrRelayEligibilityChanged
		}
		if client && strings.EqualFold(name, "x-codex-turn-metadata") {
			if isString {
				encoded = []byte(value)
			}
			turn, err := r.scopeMetadata(c, encoded, false)
			if err != nil {
				delete(fields, name)
				continue
			}
			if isString {
				turn, _ = common.Marshal(string(turn))
			}
			fields[name] = turn
			continue
		}
		if r.switching && strings.EqualFold(name, "x-codex-turn-state") {
			delete(fields, name)
			continue
		}
		if isString {
			if next := r.metadataID(c, name, value); next != value {
				fields[name], _ = common.Marshal(next)
			}
		}
	}
	return common.Marshal(fields)
}

// ApplyCodexSessionHeaders finalizes account isolation before dispatch guards
// inspect the request. BindCodexSession then verifies the same wire identity.
func ApplyCodexSessionHeaders(c *gin.Context, req *http.Request) {
	r := codexSession(c)
	if r == nil || r.outboundIdentity == "" {
		return
	}
	sid := codexDigest("session", r.key, r.outboundIdentity)
	req.Header.Set("Session_id", sid)
	for _, name := range []string{"Thread_id", "Thread-Id", "Session-Id"} {
		if req.Header.Get(name) != "" {
			req.Header.Set(name, sid)
		}
	}
	for _, name := range []string{"Conversation_id", "Conversation-Id", "X-Conversation-Id", "X-Codex-Parent-Thread-Id", "X-Codex-Installation-Id", "X-Codex-Window-Id", "X-Client-Request-Id", "Turn-Id", "Turn_id"} {
		if value := req.Header.Get(name); value != "" {
			req.Header.Set(name, r.metadataID(c, name, value))
		}
	}
	if raw := req.Header.Get("X-Codex-Turn-Metadata"); raw != "" {
		turn, err := r.scopeMetadata(c, []byte(raw), false)
		if err != nil {
			req.Header.Del("X-Codex-Turn-Metadata")
		} else {
			req.Header.Set("X-Codex-Turn-Metadata", string(turn))
		}
	}
	if r.switching {
		req.Header.Del("X-Codex-Turn-State")
	}
}

// BindCodexSession runs after channel and key selection, before any upstream I/O.
func BindCodexSession(c *gin.Context, req *http.Request, info *relaycommon.RelayInfo) bool {
	r := codexSession(c)
	if r == nil {
		return true
	}
	if info.ChannelType != constant.ChannelTypeCodex || info.ChannelSetting.PassThroughBodyEnabled ||
		(info.UsingGroup != "" && info.UsingGroup != "auto" && info.UsingGroup != r.group) {
		return false
	}
	identity := RelayAccountIdentity(&model.Channel{Type: info.ChannelType}, info.ApiKey)
	next := channelAccountAffinity{ChannelID: info.ChannelId, Identity: identity, Group: r.group, SessionKey: r.key}
	if r.bound.Identity != "" {
		if r.switching && identity == r.bound.Identity || !r.switching && next != r.bound {
			return false
		}
	}
	if identity == "" || r.outboundIdentity != identity ||
		req.Header.Get("Session_id") != codexDigest("session", r.key, identity) ||
		!r.claim(c.Request.Context(), next) {
		return false
	}
	r.reused = r.bound.Identity != "" && !r.switching
	r.switched = r.switching
	r.bound = next
	return true
}

// CodexDispatchEvidence is sampled only after an upstream response. The same
// channel can serve several accounts, so use the confirmed binding decision.
func CodexDispatchEvidence(c *gin.Context, info *relaycommon.RelayInfo) *common.CodexDispatch {
	if info.ChannelType != constant.ChannelTypeCodex || info.ChannelId <= 0 {
		return nil
	}
	audit := &common.CodexDispatch{ChannelID: info.ChannelId, Binding: "inactive"}
	r := codexSession(c)
	if r == nil {
		audit.CacheKeyScoped = common.GetPointer(false)
		return audit
	}
	if r.bound.ChannelID != info.ChannelId || r.bound.Identity == "" || r.bound.Identity != r.outboundIdentity {
		return nil
	}
	switch {
	case r.switched:
		audit.Binding = "switched"
	case r.reused:
		audit.Binding = "reused"
	default:
		audit.Binding = "new"
	}
	audit.CacheKeyScoped = common.GetPointer(true)
	return audit
}

func RecordCodexResponseOwner(c *gin.Context, id string) {
	r := codexSession(c)
	if r != nil && r.bound.Identity != "" && id != "" {
		err := r.cache.accounts.SetWithTTL("response:"+codexDigest(r.namespace, id), r.bound, r.cache.codexSessionTTL)
		if err != nil {
			common.SysError("Codex response owner cache write failed")
		}
	}
}

// ReselectExhaustedCodexAccount consumes only local dispatch-gate evidence.
// A provider refusal can clear DispatchPossible but never sets this evidence.
func (state *RelayFailover) ReselectExhaustedCodexAccount(c *gin.Context) bool {
	if state == nil || state.exhaustedAccount == "" || len(state.Attempts) != 1 ||
		state.DispatchPossible || state.ResponseRefused || c.Writer.Written() || c.Request.Context().Err() != nil {
		return false
	}
	if _, specified := common.GetContextKey(c, constant.ContextKeyTokenSpecificChannelId); specified {
		return false
	}
	if r := codexSession(c); r != nil {
		if r.continuation || r.outboundIdentity != state.exhaustedAccount ||
			r.bound.Identity != "" && r.bound.Identity != state.exhaustedAccount {
			return false
		}
		r.switching = true
	} else {
		var input struct {
			Previous string `json:"previous_response_id"`
		}
		if common.UnmarshalBodyReusable(c, &input) != nil || input.Previous != "" {
			return false
		}
	}
	return true
}
