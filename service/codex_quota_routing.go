package service

import (
	"context"
	"errors"
	"strings"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	"gorm.io/gorm"
)

var ErrCodexQuotaRoutingUnavailable = errors.New("Codex quota routing state is unavailable")

// CodexQuotaEligibleKeys evaluates the provider-confirmed account attached to
// each enabled credential. A 100% active window or exact usage-limit marker
// excludes that credential until reset or a later healthy provider sample.
// Invalid credentials are not counted as usable; unrelated providers and
// generic 429 observations do not change eligibility.
func CodexQuotaEligibleKeys(ctx context.Context, channel *model.Channel) (map[int]bool, bool, error) {
	state, err := accountEligibility(ctx, channel)
	if err != nil {
		return nil, false, err
	}
	return state.excluded, state.HasEligibleKey, nil
}

func accountEligibility(ctx context.Context, channel *model.Channel) (*CodexQuotaRoutingDiagnostic, error) {
	if channel == nil {
		return nil, ErrCodexQuotaRoutingUnavailable
	}
	if channel.Type != constant.ChannelTypeCodex {
		if share, ok := common.SubscriptionShareAdmissionFromContext(ctx); ok && share.Bound {
			return &CodexQuotaRoutingDiagnostic{shareBlocked: true}, nil
		}
		if _, active := common.AccountQuotaThresholdFromContext(ctx); active {
			return &CodexQuotaRoutingDiagnostic{}, nil
		}
		return &CodexQuotaRoutingDiagnostic{HasEligibleKey: true}, nil
	}
	if policy, active := common.AccountQuotaThresholdFromContext(ctx); active {
		if !common.ValidAccountQuotaThreshold(policy) {
			return nil, model.ErrAccountQuotaThresholdInvalid
		}
		if !accountThresholdChannelSupported(channel) {
			return &CodexQuotaRoutingDiagnostic{}, nil
		}
	}
	return inspectCodexQuotaRouting(ctx, channel, false)
}

// GetAvailableChannelRoutingPolicy applies the existing account eligibility gate
// to the shared model/endpoint policy. Preview and selection use this same view;
// final dispatch rechecks account state because observations can change.
func GetAvailableChannelRoutingPolicy(ctx context.Context, group, modelName, requestPath string) (model.ChannelRoutingPolicySnapshot, error) {
	view, err := model.GetRuntimeChannelRoutingPolicy(group, modelName, requestPath)
	if err != nil {
		return view, err
	}
	candidates := make([]model.ChannelRoutingCandidate, 0)
	rejected := view.Policy.Rejected
	for _, tier := range view.Policy.Tiers {
		for _, candidate := range tier.Candidates {
			candidates = append(candidates, evaluateRelayRoutingCandidate(ctx, candidate.ChannelRoutingCandidate, requestPath))
		}
	}
	candidates = append(candidates, rejected...)
	view.Policy = model.BuildChannelRoutingPolicy(candidates)
	return view, nil
}

// evaluateRelayRoutingCandidate intersects quota, transient health and request
// exclusions once. Preview and runtime selection consume the same result.
func evaluateRelayRoutingCandidate(ctx context.Context, value model.ChannelRoutingCandidate, path string) model.ChannelRoutingCandidate {
	value = assignedAccessRoutingCandidate(ctx, value, path)
	if value.RouteError != "" {
		return value
	}
	state := RelayFailoverFromContext(ctx)
	if state != nil && (value.ModelRoute == nil || value.ModelRoute.UpstreamModel != state.Target) {
		value.RouteError = "retry_target_mismatch"
		return value
	}
	_, thresholdActive := common.AccountQuotaThresholdFromContext(ctx)
	share, _ := common.SubscriptionShareAdmissionFromContext(ctx)
	needsQuota := value.ChannelType == constant.ChannelTypeCodex || thresholdActive || share.Bound
	needsHealth := common.RelayFailureCooldownSeconds > 0 && (value.ChannelType == constant.ChannelTypeOpenAI || value.ChannelType == constant.ChannelTypeCodex)
	if !needsQuota && !needsHealth && state == nil {
		return value
	}
	channel, err := model.CacheGetChannel(value.ChannelID)
	if err != nil {
		value.RouteError = "channel_state_unavailable"
		return value
	}
	account, err := accountEligibility(ctx, channel)
	if err != nil {
		value.RouteError = "account_state_unavailable"
		return value
	}
	if !account.HasEligibleKey {
		value.RouteError = "account_not_eligible"
		if account.shareBlocked {
			value.RouteError = string(SelectionShareDenied)
		}
		return value
	}
	excluded, eligible, recovery, err := RelayCooldownEligibleKeys(ctx, channel, path, account.excluded)
	value.CooldownUntil = recovery
	if err != nil {
		value.RouteError = "account_state_unavailable"
		return value
	}
	if !eligible {
		value.RouteError = "account_not_eligible"
		if recovery > 0 {
			value.RouteError = "account_cooling_down"
		}
		return value
	}
	if _, eligible := RelayFailoverEligibleKeys(ctx, channel, excluded); !eligible {
		value.RouteError = "request_failed_credentials"
	}
	return value
}

func (p *RetryParam) getRandomQuotaSatisfiedChannel(ctx context.Context, group string, retry int) (*model.Channel, error) {
	view, err := GetAvailableChannelRoutingPolicy(ctx, group, p.ModelName, p.RequestPath)
	if err != nil {
		p.Failure = SelectionRouteReadFailed
		return nil, err
	}
	if RelayFailoverFromContext(ctx) != nil {
		retry = 0
	}
	channelID, found, err := model.SelectChannelFromRoutingPolicy(view.Policy, retry)
	if err != nil {
		p.Failure = ""
		return nil, err
	}
	if !found {
		// Empty auto groups must not erase evidence from a previous group.
		// Conceal shared-account access restrictions in the public response.
		for _, candidate := range view.Policy.Rejected {
			switch candidate.RouteError {
			case string(SelectionShareDenied):
				p.Failure = SelectionShareDenied
			case "channel_state_unavailable", "account_state_unavailable":
				if p.Failure != SelectionShareDenied {
					p.Failure = SelectionStateUnavailable
				}
			default:
				if p.Failure == "" {
					p.Failure = SelectionChannelMissing
				}
			}
		}
		return nil, nil
	}
	p.Failure = ""
	if p.Ctx != nil {
		p.Ctx.Set(weightedSelectionKey, weightedSelection{channelID, view.Policy})
	}
	channel, err := model.CacheGetChannel(channelID)
	if err != nil {
		p.Failure = SelectionChannelMissing
		if !common.MemoryCacheEnabled && !errors.Is(err, gorm.ErrRecordNotFound) {
			p.Failure = SelectionRouteReadFailed
		}
	}
	return channel, err
}

func accountThresholdChannelSupported(channel *model.Channel) bool {
	return channel != nil && channel.Type == constant.ChannelTypeCodex && !common.TLSInsecureSkipVerify && strings.TrimRight(strings.TrimSpace(channel.GetBaseURL()), "/") == "https://chatgpt.com" && len(channel.GetHeaderOverride()) == 0 && len(channel.GetParamOverride()) == 0
}
