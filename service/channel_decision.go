package service

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/gin-gonic/gin"
)

const weightedSelectionKey = "channel_weighted_selection"

type weightedSelection struct {
	id     int
	policy model.ChannelRoutingPolicy
}

// ObserveChannelDispatch runs only after an HTTP response. The selected fallback
// may have been replaced by an existing binding before dispatch. Never attribute
// a draw (or its probabilities) to the overriding account.
func ObserveChannelDispatch(c *gin.Context, info *relaycommon.RelayInfo) {
	if c == nil || info == nil || info.ChannelMeta == nil || info.ChannelId <= 0 {
		return
	}
	id := info.ChannelId
	group := info.UsingGroup
	if group == "auto" || group == "" {
		group = common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
	}
	d := &common.ChannelDecision{ChannelID: id, Name: channelDisplayName(common.GetContextKeyString(c, constant.ContextKeyChannelName)), Group: group}
	raw, _ := c.Get(weightedSelectionKey)
	selection, _ := raw.(weightedSelection)
	specified, _ := common.GetContextKey(c, constant.ContextKeyTokenSpecificChannelId)
	session := codexSession(c)
	account, _ := c.Get(accountAffinityIndexKey)
	binding, _ := account.(channelAccountAffinity)
	affinity, _ := c.Get(ginKeyChannelAffinityLogInfo)
	meta, _ := affinity.(map[string]interface{})
	switchedBeforeSend := false
	if info.RetryIndex == 1 && c.Request != nil {
		state := RelayFailoverFromContext(c.Request.Context())
		switchedBeforeSend = state != nil && len(state.Attempts) == 2 &&
			(state.Attempts[0].Outcome == "quota_exhausted_before_send" || state.Attempts[0].Outcome == "quota_below_reserve_before_send") &&
			state.Attempts[1].ChannelID == id
	}
	switch {
	case specified == strconv.Itoa(id):
		d.Kind = "specified"
	case switchedBeforeSend || session != nil && session.switched:
		d.Kind = "switched"
	case session != nil && session.reused:
		d.Kind = "reused"
	case binding.CodexChat && binding.ChannelID == id && info.RetryIndex == 0:
		// The Chat account preference can win even when the discarded
		// weighted draw happened to pick the same channel.
		d.Kind = "reused"
	case selection.id != id && meta["channel_id"] == id:
		d.Kind = "reused"
	case selection.id == id && info.RetryIndex == 0:
		d.Kind = "weighted"
	case selection.id == id:
		d.Kind = "retry"
	default:
		return
	}
	if selection.id == id && (d.Kind == "weighted" || d.Kind == "retry" || d.Kind == "switched") {
		appendRoutingCandidates(d, selection.policy)
	}
	common.RecordChannelDecision(c, d)
}

func channelDisplayName(name string) string {
	if len(name) > 96 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return ""
	}
	return name
}

// Bound the evidence in the two existing logs, keeping the selected candidate
// even for a large pool. Never pass on a provider error, mapping or credential.
func appendRoutingCandidates(d *common.ChannelDecision, policy model.ChannelRoutingPolicy) {
	const maxCandidates = 64
	var tierIndex int
	found := false
	for i, tier := range policy.Tiers {
		for _, v := range tier.Candidates {
			if v.ChannelID == d.ChannelID {
				tierIndex, found = i, true
				d.Candidates = append(d.Candidates, common.ChannelCandidate{
					ChannelID: v.ChannelID, Name: channelDisplayName(v.ChannelName), Priority: v.Priority,
					Weight: v.EffectiveWeight, Share: v.ExpectedShare, Reason: "selected",
				})
			}
		}
	}
	if !found {
		return
	}
	for i, tier := range policy.Tiers {
		for _, v := range tier.Candidates {
			if v.ChannelID == d.ChannelID {
				continue
			}
			if len(d.Candidates) == maxCandidates {
				d.Truncated = true
				return
			}
			candidate := common.ChannelCandidate{ChannelID: v.ChannelID, Name: channelDisplayName(v.ChannelName), Priority: v.Priority, Weight: v.EffectiveWeight}
			switch {
			case i > tierIndex:
				candidate.Reason = "lower_priority"
			case i != tierIndex:
				candidate.Reason = "other_tier"
			case v.EffectiveWeight == 0:
				candidate.Reason = "zero_weight"
			default:
				candidate.Reason, candidate.Share = "not_drawn", v.ExpectedShare
			}
			d.Candidates = append(d.Candidates, candidate)
		}
	}
	for _, v := range policy.Rejected {
		if len(d.Candidates) == maxCandidates {
			d.Truncated = true
			return
		}
		reason := "excluded"
		switch v.RouteError {
		case "account_cooling_down", "account_not_eligible", "retry_target_mismatch", "request_failed_credentials":
			reason = v.RouteError
		case "account_state_unavailable", "channel_state_unavailable":
			reason = "state_unavailable"
		}
		d.Candidates = append(d.Candidates, common.ChannelCandidate{ChannelID: v.ChannelID, Name: channelDisplayName(v.ChannelName), Priority: v.Priority, Weight: v.Weight, Reason: reason})
	}
}
