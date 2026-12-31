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
	CodexRouteKeyLowRemaining       = "quota_below_reserve"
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
	shareBlocked   bool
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
	type parsedCodexKey struct {
		index     int
		rawKey    string
		accountID string
		disabled  bool
		invalid   bool
	}
	parsedKeys := make([]parsedCodexKey, len(keys))
	uniqueAccountMaterials := make([][]byte, 0, len(keys))
	seenAccounts := make(map[string]struct{}, len(keys))
	credentialMaterials := make([][]byte, 0, len(keys))
	for index, key := range keys {
		pk := parsedCodexKey{index: index, rawKey: key}
		if channel.ChannelInfo.IsMultiKey {
			if status, exists := channel.ChannelInfo.MultiKeyStatusList[index]; exists && status != common.ChannelStatusEnabled {
				pk.disabled = true
				parsedKeys[index] = pk
				continue
			}
		}
		var credential struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		}
		if err := common.UnmarshalJsonStr(strings.TrimSpace(key), &credential); err != nil ||
			strings.TrimSpace(credential.AccessToken) == "" || strings.TrimSpace(credential.AccountID) == "" {
			pk.invalid = true
			parsedKeys[index] = pk
			continue
		}
		pk.accountID = strings.TrimSpace(credential.AccountID)
		parsedKeys[index] = pk
		if _, seen := seenAccounts[pk.accountID]; !seen {
			seenAccounts[pk.accountID] = struct{}{}
			uniqueAccountMaterials = append(uniqueAccountMaterials, []byte(pk.accountID))
		}
		if thresholdActive {
			credentialMaterials = append(credentialMaterials, []byte(key))
		}
	}

	providerKey := "channel_type_" + strconv.Itoa(channel.Type)
	var accountIdentities map[string]model.ChannelQuotaResolvedIdentity
	var credentialIdentities map[string]model.ChannelQuotaResolvedIdentity
	if keyring != nil && len(uniqueAccountMaterials) > 0 {
		accountIdentities, err = model.LookupChannelQuotaIdentities(ctx, readDB, *keyring,
			providerKey, common.ChannelQuotaIdentityKindProviderAccount, uniqueAccountMaterials)
		if err != nil {
			return nil, err
		}
		if thresholdActive && len(credentialMaterials) > 0 {
			credentialIdentities, err = model.LookupChannelQuotaIdentities(ctx, readDB, *keyring,
				providerKey, common.ChannelQuotaIdentityKindCredential, credentialMaterials)
			if err != nil {
				return nil, err
			}
		}
	}

	accountStates := make(map[string]model.CodexQuotaRouteState, len(seenAccounts))
	for _, pk := range parsedKeys {
		index := pk.index
		item := CodexQuotaKeyDiagnostic{Index: index}
		if pk.disabled {
			item.ReasonCode = CodexRouteKeyCredentialDisabled
			if includeDetails {
				diagnostic.Keys = append(diagnostic.Keys, item)
			}
			continue
		}
		if pk.invalid {
			item.ReasonCode = CodexRouteKeyCredentialInvalid
			diagnostic.excluded[index] = true
			if includeDetails {
				diagnostic.Keys = append(diagnostic.Keys, item)
			}
			continue
		}
		accountID := pk.accountID
		state, known := accountStates[accountID]
		if !known {
			subjectRef := ""
			if identity, found := accountIdentities[accountID]; found {
				subjectRef = identity.SubjectRef
			}
			legacyRef := model.ChannelQuotaAccountRef("codex", accountID)
			state, err = model.ReadCodexQuotaRouteState(ctx, readDB, subjectRef, legacyRef, routingNow)
			if err != nil {
				return nil, err
			}
			if !state.Blocked {
				paused, err := codexMigrationSubjectPaused(ctx, subjectRef, channel.Id, pk.rawKey)
				if err != nil {
					return nil, err
				}
				if token, managed := reverseCredential(channel.Id, pk.rawKey); managed {
					identity, digestErr := model.CodexMigrationSubjectDigest(subjectRef)
					paused = !paused || token == nil || digestErr != nil || token.receipt.Identity != identity ||
						token.account != accountID || channel.ChannelInfo.IsMultiKey
				}
				if paused {
					state = model.CodexQuotaRouteState{
						Blocked: true, ReasonCode: "codex_migration_paused", Source: "codex_migration",
					}
				}
			}
			if state.BelowReserve && !state.Blocked {
				state.Blocked, state.ReasonCode = true, CodexRouteKeyLowRemaining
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
					// The eligibility transaction can write the account gate and refresh the projection.
					eligible, err = model.CheckSubscriptionShareEligibility(ctx, model.DB, share.TokenID, subjectRef, routingNow)
				}
				if err != nil && !errors.Is(err, model.ErrSubscriptionShareDenied) && !errors.Is(err, model.ErrSubscriptionShareExceeded) && !errors.Is(err, model.ErrSubscriptionShareAwaitingSample) && !errors.Is(err, model.ErrSubscriptionShareUnavailable) {
					return nil, err
				}
				if !eligible || err != nil {
					diagnostic.shareBlocked = true
					state.Blocked, state.ReasonCode, state.Source = true, "subscription_share_not_eligible", "subscription_share"
					if err != nil {
						_, state.ReasonCode, _ = SubscriptionShareErrorDetails(err)
					}
				}
			}
			accountStates[accountID] = state
		}
		if thresholdActive && !state.Blocked && keyring != nil {
			if credentialIdentity, found := credentialIdentities[pk.rawKey]; found {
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
