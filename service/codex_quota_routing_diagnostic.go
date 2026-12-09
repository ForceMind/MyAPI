package service

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
)

const (
	CodexRouteKeyEligible           = "eligible"
	CodexRouteKeyQuotaExhausted     = "quota_exhausted"
	CodexRouteKeyCredentialInvalid  = "credential_invalid"
	CodexRouteKeyCredentialDisabled = "credential_disabled"
)

// Diagnostic records contain only key indexes and normalized routing facts.
// Raw keys, provider account IDs and non-reversible identity references never
// leave this service boundary or appear in default JSON/debug output.
type CodexQuotaKeyDiagnostic struct {
	Index      int    `json:"-"`
	ReasonCode string `json:"-"`
	ResetAt    int64  `json:"-"`
	ObservedAt int64  `json:"-"`
	Source     string `json:"-"`
}

type CodexQuotaRoutingDiagnostic struct {
	ChannelID      int                       `json:"-"`
	ChannelEnabled bool                      `json:"-"`
	HasEligibleKey bool                      `json:"-"`
	RouteEligible  bool                      `json:"-"`
	AsOf           int64                     `json:"-"`
	Keys           []CodexQuotaKeyDiagnostic `json:"-"`
	excluded       map[int]bool
}

func (CodexQuotaRoutingDiagnostic) String() string {
	return "CodexQuotaRoutingDiagnostic{Private:[REDACTED]}"
}
func (d CodexQuotaRoutingDiagnostic) GoString() string { return d.String() }

// InspectCodexQuotaRouting uses exactly the same account eligibility decision
// as ordinary relay routing. It is DB-only: no upstream request, key rotation,
// polling cursor, channel status or quota marker is changed by a read.
func InspectCodexQuotaRouting(ctx context.Context, channel *model.Channel) (*CodexQuotaRoutingDiagnostic, error) {
	return inspectCodexQuotaRouting(ctx, channel, true)
}

func inspectCodexQuotaRouting(ctx context.Context, channel *model.Channel, includeDetails bool) (*CodexQuotaRoutingDiagnostic, error) {
	if channel == nil || channel.Type != constant.ChannelTypeCodex {
		return nil, ErrCodexQuotaRoutingUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var keyring *common.ChannelQuotaIdentityKeyring
	if os.Getenv(common.ChannelQuotaIdentityKeysEnv) != "" {
		loaded, err := common.LoadChannelQuotaIdentityKeyring()
		if err != nil {
			return nil, err
		}
		keyring = &loaded
	}
	readDB := model.ReadDB()
	routingNow, err := model.ReadDatabaseUnixTime(ctx, readDB)
	if err != nil {
		return nil, err
	}
	if keyring == nil {
		required, err := model.HasVersionedCodexQuotaEvidence(ctx, readDB)
		if err != nil {
			return nil, err
		}
		if required {
			return nil, ErrCodexQuotaRoutingUnavailable
		}
	}
	keys := []string{channel.Key}
	if channel.ChannelInfo.IsMultiKey {
		keys = channel.GetKeys()
	}
	diagnostic := &CodexQuotaRoutingDiagnostic{
		ChannelID: channel.Id, ChannelEnabled: channel.Status == common.ChannelStatusEnabled,
		AsOf:     routingNow,
		excluded: make(map[int]bool, len(keys)),
	}
	if includeDetails {
		diagnostic.Keys = make([]CodexQuotaKeyDiagnostic, 0, len(keys))
	}
	threshold, thresholdActive := common.AccountQuotaThresholdFromContext(ctx)
	accountStates := make(map[string]model.CodexQuotaRouteState, len(keys))
	for index, key := range keys {
		item := CodexQuotaKeyDiagnostic{Index: index}
		if channel.ChannelInfo.IsMultiKey {
			if status, exists := channel.ChannelInfo.MultiKeyStatusList[index]; exists && status != common.ChannelStatusEnabled {
				item.ReasonCode = CodexRouteKeyCredentialDisabled
				if includeDetails {
					diagnostic.Keys = append(diagnostic.Keys, item)
				}
				continue
			}
		}
		var credential struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		}
		if err := common.UnmarshalJsonStr(strings.TrimSpace(key), &credential); err != nil ||
			strings.TrimSpace(credential.AccessToken) == "" || strings.TrimSpace(credential.AccountID) == "" {
			item.ReasonCode = CodexRouteKeyCredentialInvalid
			diagnostic.excluded[index] = true
			if includeDetails {
				diagnostic.Keys = append(diagnostic.Keys, item)
			}
			continue
		}
		accountID := strings.TrimSpace(credential.AccountID)
		state, known := accountStates[accountID]
		if !known {
			subjectRef := ""
			if keyring != nil {
				identity, found, err := model.LookupChannelQuotaIdentity(ctx, readDB, *keyring,
					"channel_type_"+strconv.Itoa(channel.Type), common.ChannelQuotaIdentityKindProviderAccount, []byte(accountID))
				if err != nil {
					return nil, err
				}
				if found {
					subjectRef = identity.SubjectRef
				}
			}
			legacyRef := model.ChannelQuotaAccountRef("codex", accountID)
			state, err = model.ReadCodexQuotaRouteState(ctx, readDB, subjectRef, legacyRef, routingNow)
			if err != nil {
				return nil, err
			}
			if thresholdActive && !state.Blocked {
				checked, err := model.ReadCodexAccountThresholdState(ctx, readDB, subjectRef, legacyRef, routingNow, threshold)
				if err != nil {
					return nil, err
				}
				state.Blocked, state.ReasonCode, state.ObservedAt, state.ResetAt = !checked.Eligible, checked.Reason, checked.ObservedAt, checked.ResetAt
				if state.Blocked {
					state.Source = "codex_account_threshold"
				}
			}
			if share, ok := common.SubscriptionShareAdmissionFromContext(ctx); ok && !state.Blocked && (share.Bound || subjectRef != "") {
				eligible := false
				var err error
				if subjectRef == "" {
					err = model.ErrSubscriptionShareUnavailable
				} else {
					eligible, err = model.CheckSubscriptionShareEligibility(ctx, readDB, share.TokenID, subjectRef, routingNow)
				}
				if err != nil && !errors.Is(err, model.ErrSubscriptionShareDenied) && !errors.Is(err, model.ErrSubscriptionShareExceeded) && !errors.Is(err, model.ErrSubscriptionShareAwaitingSample) && !errors.Is(err, model.ErrSubscriptionShareUnavailable) {
					return nil, err
				}
				if !eligible || err != nil {
					state.Blocked, state.ReasonCode, state.Source = true, "subscription_share_not_eligible", "subscription_share"
					if err != nil {
						_, state.ReasonCode, _ = SubscriptionShareErrorDetails(err)
					}
				}
			}
			accountStates[accountID] = state
		}
		if thresholdActive && !state.Blocked && keyring != nil {
			credentialIdentity, found, err := model.LookupChannelQuotaIdentity(ctx, readDB, *keyring, "channel_type_"+strconv.Itoa(channel.Type), common.ChannelQuotaIdentityKindCredential, []byte(key))
			if err != nil {
				return nil, err
			}
			if found {
				failed, err := model.CodexThresholdCredentialFailedAfter(ctx, readDB, credentialIdentity.SubjectRef, state.ObservedAt)
				if err != nil {
					return nil, err
				}
				if failed {
					state.Blocked = true
					state.ReasonCode = "threshold_credential_unavailable"
				}
			}
		}
		if state.Blocked {
			item.ReasonCode = CodexRouteKeyQuotaExhausted
			if state.ReasonCode != "" {
				item.ReasonCode = state.ReasonCode
			}
			item.ResetAt, item.ObservedAt, item.Source = state.ResetAt, state.ObservedAt, state.Source
			diagnostic.excluded[index] = true
		} else {
			item.ReasonCode = CodexRouteKeyEligible
			diagnostic.HasEligibleKey = true
		}
		if includeDetails {
			diagnostic.Keys = append(diagnostic.Keys, item)
		}
	}
	diagnostic.RouteEligible = diagnostic.ChannelEnabled && diagnostic.HasEligibleKey
	return diagnostic, nil
}
