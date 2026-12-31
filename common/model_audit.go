package common

import (
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// CodexDispatch contains only displayable facts about the outbound request.
// A missing object is not evidence of an unchanged account or absent prefix.
type CodexDispatch struct {
	ChannelID      int    `json:"channel_id"`
	Binding        string `json:"binding"`
	PrefixInjected *bool  `json:"prefix_injected,omitempty"` // Historical instruction marker.
	CacheKeyScoped *bool  `json:"cache_key_scoped,omitempty"`
}

// ModelAudit is log-only evidence from one attempt. It is never a source
// for pricing, route selection or a response sent to the client.
type ModelAudit struct {
	Requested string           `json:"requested,omitempty"`
	Sent      string           `json:"sent"`
	Returned  string           `json:"returned,omitempty"`
	Status    string           `json:"model_consistency,omitempty"`
	Codex     *CodexDispatch   `json:"codex,omitempty"`
	Route     *ChannelDecision `json:"route,omitempty"`
}

const modelAuditKey = "relay_model_audit"

func ValidModelConsistency(value string) bool {
	switch value {
	case "", "match", "mismatch", "variant", "conflict", "missing", "unrecorded":
		return true
	}
	return false
}

var auditModelSuffix = regexp.MustCompile(`-(latest|[0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{8})$`)

func auditModelName(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 256 || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	return s
}

// OutboundModel reads the final serialized request before body storage may
// spill to disk. Keep only the name, never the backing request buffer.
func OutboundModel(body []byte) string {
	value := gjson.GetBytes(body, "model")
	if value.Type != gjson.String {
		return ""
	}
	return strings.Clone(auditModelName(value.Str))
}

func ResetModelAudit(c *gin.Context) {
	c.Set(modelAuditKey, nil)
	c.Set(channelDecisionKey, nil)
}

// RecordModelDispatch is called after receiving an upstream HTTP response,
// not during route selection (which may be followed by a local refusal).
func RecordModelDispatch(c *gin.Context, requested, sent string, codex *CodexDispatch) {
	if sent = auditModelName(sent); sent != "" {
		c.Set(modelAuditKey, ModelAudit{Requested: auditModelName(requested), Sent: sent, Status: "missing", Codex: codex})
	}
}

func ModelAuditSnapshot(c *gin.Context) *ModelAudit {
	if c == nil {
		return nil
	}
	v, _ := c.Get(modelAuditKey)
	a, ok := v.(ModelAudit)
	decision, _ := c.Get(channelDecisionKey)
	a.Route, _ = decision.(*ChannelDecision)
	if !ok && a.Route == nil {
		return nil
	}
	return &a
}

// ObserveResponseModel sees provider values only, before client conversion.
// Conflicts remain visible even when the final declaration matches the request.
func ObserveResponseModel(c *gin.Context, name, event string) {
	name = auditModelName(name)
	if name == "" || c == nil {
		return
	}
	v, _ := c.Get(modelAuditKey)
	a, ok := v.(ModelAudit)
	if !ok || strings.EqualFold(name, a.Returned) {
		return
	}
	if a.Returned != "" {
		a.Status = "conflict"
		switch event {
		case "response.completed", "response.done", "response.incomplete", "response.failed", "response.cancelled", "response.canceled":
			a.Returned = name
		}
	} else {
		a.Returned = name
		sent, returned := strings.ToLower(a.Sent), strings.ToLower(name)
		switch {
		case sent == returned:
			a.Status = "match"
		case auditModelSuffix.ReplaceAllString(sent, "") == auditModelSuffix.ReplaceAllString(returned, ""):
			a.Status = "variant"
		default:
			a.Status = "mismatch"
		}
	}
	c.Set(modelAuditKey, a)
}

func AppendModelAudit(c *gin.Context, admin map[string]any) {
	if timing := DispatchTimingSnapshot(c); timing != nil {
		admin["dispatch_timing"] = timing
	}
	if a := ModelAuditSnapshot(c); a != nil {
		admin["model_audit"] = a
	}
}
