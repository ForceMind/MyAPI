package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/model"
)

var ErrCodexMigrationScope = errors.New("Codex migration channel outside the approved scope")

type CodexMigrationChannelPreview struct {
	ChannelID int    `json:"channel_id"`
	Name      string `json:"name"`
	Reason    string `json:"reason,omitempty"`
}

type codexMigrationChannel struct {
	preview  CodexMigrationChannelPreview
	subject  string
	snapshot codexmigration.AccountSnapshot
}

func lookupCodexMigrationChannels(ctx context.Context, channelIDs []int, now time.Time) ([]codexMigrationChannel, error) {
	// This temporary pilot authorizes only these three sources. Re-enabling or
	// adding a channel does not extend the scope.
	allowed := codexMigrationPilotChannels
	if len(channelIDs) == 0 || len(channelIDs) > len(allowed) {
		return nil, ErrCodexMigrationScope
	}
	selected := map[int]bool{}
	for _, id := range channelIDs {
		if !slices.Contains(allowed, id) || selected[id] {
			return nil, ErrCodexMigrationScope
		}
		selected[id] = true
	}
	channelIDs = slices.Clone(channelIDs)
	slices.Sort(channelIDs)
	var channels []model.Channel
	// Include disabled Codex channels: an automatically disabled alias can
	// still participate in background refresh. Only selected channels become
	// candidates for export.
	if err := model.DB.WithContext(ctx).Select("id", "name", "status", "key", "channel_info", "models", "model_mapping").
		Where("type = ?", constant.ChannelTypeCodex).Find(&channels).Error; err != nil {
		return nil, err
	}
	byID := make(map[int]*model.Channel, len(selected))
	accountChannels := make(map[string]map[int]bool)
	for i := range channels {
		channel := &channels[i]
		if selected[channel.Id] {
			byID[channel.Id] = channel
		}
		keys := []string{channel.Key}
		if channel.ChannelInfo.IsMultiKey {
			keys = channel.GetKeys()
		}
		for _, raw := range keys {
			key, err := parseCodexOAuthKey(strings.TrimSpace(raw))
			if err != nil {
				continue
			}
			tokenAccount, _ := ExtractCodexAccountIDFromJWT(key.AccessToken)
			for _, accountID := range []string{strings.TrimSpace(key.AccountID), tokenAccount} {
				if accountID == "" {
					continue
				}
				if accountChannels[accountID] == nil {
					accountChannels[accountID] = make(map[int]bool)
				}
				accountChannels[accountID][channel.Id] = true
			}
		}
	}
	result := make([]codexMigrationChannel, 0, len(channelIDs))
	for _, id := range channelIDs {
		result = append(result, qualifyCodexMigrationChannel(ctx, id, byID[id], accountChannels, now))
	}
	return result, nil
}

func qualifyCodexMigrationChannel(ctx context.Context, id int, channel *model.Channel, accountChannels map[string]map[int]bool, now time.Time) (entry codexMigrationChannel) {
	entry.preview.ChannelID = id
	if channel == nil {
		entry.preview.Reason = "channel_unavailable"
		return entry
	}
	entry.preview.Name = channel.Name
	if channel.Status != common.ChannelStatusEnabled {
		entry.preview.Reason = "channel_disabled"
		return entry
	}
	if channel.ChannelInfo.IsMultiKey {
		entry.preview.Reason = "multiple_credentials"
		return entry
	}
	key, err := parseCodexOAuthKey(strings.TrimSpace(channel.Key))
	if err != nil || strings.TrimSpace(key.RefreshToken) == "" {
		entry.preview.Reason = "credentials_unavailable"
		return entry
	}
	expiresAt, err := time.Parse(time.RFC3339, key.Expired)
	if err != nil || !expiresAt.After(now) {
		entry.preview.Reason = "credentials_expired"
		return entry
	}
	accountID, ok := ExtractCodexAccountIDFromJWT(key.AccessToken)
	if !ok || accountID != strings.TrimSpace(key.AccountID) {
		entry.preview.Reason = "account_unverified"
		return entry
	}
	subject, err := trustedCodexCredentialSubject(ctx, channel.Id, channel.Key)
	if err != nil {
		entry.preview.Reason = "account_unverified"
		return entry
	}
	providerSubject, err := lookupCodexProviderAccountSubject(ctx, accountID)
	if err != nil || subject != providerSubject {
		entry.preview.Reason = "account_unverified"
		return entry
	}
	subjectDigest, err := model.CodexMigrationSubjectDigest(providerSubject)
	if err != nil {
		entry.preview.Reason = "account_unverified"
		return entry
	}
	if len(accountChannels[accountID]) != 1 {
		entry.preview.Reason = "account_shared"
		return entry
	}
	modelMapping, err := codexSyncModelMapping(channel)
	if err != nil {
		entry.preview.Reason = "models_unavailable"
		return entry
	}
	entry.subject = subjectDigest
	entry.snapshot = codexmigration.AccountSnapshot{
		ChannelID: channel.Id, ChannelName: channel.Name,
		Credentials: codexmigration.Credentials{
			AccessToken: key.AccessToken, RefreshToken: key.RefreshToken, ChatGPTAccountID: accountID,
			ExpiresAt: expiresAt.UTC().Format(time.RFC3339), ClientID: codexOAuthClientID, ModelMapping: modelMapping,
		},
	}
	return entry
}
