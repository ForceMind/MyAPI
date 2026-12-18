package service

import (
	"context"
	"strings"

	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/setting/billing_setting"
	"github.com/ForceMind/MyAPI/setting/ratio_setting"
	"gorm.io/gorm"
)

type TokenBudgetCapabilities struct {
	Strict    bool `json:"strict"`
	Fee       bool `json:"fee"`
	Threshold bool `json:"threshold"`
}

// Use configured routes, not transient health or the outcome of a single
// random channel selection. Every reachable route must support the policy.
func ReadTokenBudgetCapabilities(ctx context.Context, db *gorm.DB, policy model.TokenBudget) (TokenBudgetCapabilities, error) {
	var none TokenBudgetCapabilities
	db = db.WithContext(ctx)
	var user model.User
	var token model.Token
	if err := db.Select("id", "group", "account_tier_id").First(&user, policy.UserID).Error; err != nil {
		return none, err
	}
	if err := db.Omit("key").Where("id = ? AND user_id = ?", policy.TokenID, user.Id).First(&token).Error; err != nil {
		return none, err
	}
	groups, err := AssignedAccessGroups(&user, &token)
	if err != nil || len(groups) == 0 {
		return none, err
	}
	state, err := loadAssignedAccessState(ctx, db, user.Id, token.Id)
	if err != nil {
		return none, err
	}
	abilities, channels, err := model.TokenBudgetRoutes(db, groups)
	if err != nil {
		return none, err
	}
	caps := TokenBudgetCapabilities{Strict: true, Fee: true, Threshold: true}
	found := false
	pricing := billing_setting.GetBillingSnapshot()
	for _, a := range abilities {
		ch, ok := channels[a.ChannelId]
		if !ok {
			continue
		}
		for _, endpoint := range []string{"/v1/responses", "/v1/chat/completions"} {
			route, err := model.ResolveChannelModelRoute(&ch, a.Model, endpoint)
			if err == model.ErrModelRouteEndpoint {
				continue
			}
			if err != nil {
				return none, err
			}
			target := route.UpstreamModel
			if len(state.Reasons(a.Model, target, ch.Id)) != 0 || !assignedLegacyPolicyAllows(&user, &token, a.Group, a.Model, target) {
				continue
			}
			found = true
			base := strings.TrimRight(ch.GetBaseURL(), "/")
			caps.Threshold = caps.Threshold && ch.Type == constant.ChannelTypeCodex && base == "https://chatgpt.com"
			caps.Strict = caps.Strict && ch.Type == constant.ChannelTypeOpenAI && base == "https://api.openai.com" &&
				len(ch.GetParamOverride()) == 0 && len(ch.GetHeaderOverride()) == 0
			if !caps.Strict && !caps.Threshold {
				return none, nil
			}
			if !caps.Strict {
				caps.Fee = false
				continue
			}
			if pricing.GetBillingMode(a.Model) == billing_setting.BillingModeTieredExpr {
				expr, ok := pricing.GetBillingExpr(a.Model)
				if !ok || strings.TrimSpace(expr) == "" {
					return none, nil
				}
				_, published := model.PublishedModelPriceForExpression(a.Model, expr)
				caps.Fee = caps.Fee && published && a.Model == target
			} else {
				_, perCall := ratio_setting.GetModelPrice(a.Model, false)
				ratio, configured, _ := ratio_setting.GetModelRatio(a.Model)
				if perCall || !configured || ratio <= 0 {
					return none, nil
				}
				caps.Fee = false
			}
		}
	}
	if !found {
		return none, nil
	}
	return caps, nil
}

func ValidateTokenBudgetCapabilities(tx *gorm.DB, next model.TokenBudget) error {
	caps, err := ReadTokenBudgetCapabilities(tx.Statement.Context, tx, next)
	if err != nil {
		return err
	}
	if next.Enabled && !caps.Strict || next.FeeEnabled && !caps.Fee || next.AccountThresholdEnabled && !caps.Threshold {
		return model.ErrTokenBudgetInvalid
	}
	return nil
}
