package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/model"
	"gorm.io/gorm"
)

const (
	codexMigrationPackageLifetime = 15 * time.Minute
	codexMigrationApprovalPrefix  = "channel.codex.migration:"
)

var (
	ErrCodexMigrationNoEligibleChannel = errors.New("a selected Codex channel is ineligible")
	ErrCodexMigrationPreviewChanged    = errors.New("Codex migration preview changed")
)

func CodexMigrationApprovalScope(planSHA string) string {
	return codexMigrationApprovalPrefix + planSHA
}

func IsCodexMigrationApprovalScope(scope string) bool {
	digest, found := strings.CutPrefix(scope, codexMigrationApprovalPrefix)
	if !found || len(digest) != 64 || digest != strings.ToLower(digest) {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

type CodexMigrationPreview struct {
	RequestID string                         `json:"request_id"`
	Channels  []CodexMigrationChannelPreview `json:"channels"`
	PlanSHA   string                         `json:"plan_sha256,omitempty"`
}

type CodexMigrationProgress struct {
	PackageID       string                              `json:"package_id"`
	State           string                              `json:"state"`
	ExpiresAt       int64                               `json:"expires_at"`
	CiphertextSHA   string                              `json:"ciphertext_sha256,omitempty"`
	Channels        []model.CodexMigrationAccountStatus `json:"channels"`
}

func PreviewCodexMigration(ctx context.Context, receiverFile []byte, fingerprint string, channelIDs []int, now time.Time) (CodexMigrationPreview, error) {
	receiver, err := codexmigration.ParseReceiver(receiverFile, fingerprint, now)
	if err != nil {
		return CodexMigrationPreview{}, err
	}
	entries, err := lookupCodexMigrationChannels(ctx, channelIDs, now)
	if err != nil {
		return CodexMigrationPreview{}, err
	}
	return codexMigrationPreview(receiver, fingerprint, entries), nil
}

func codexMigrationPreview(receiver codexmigration.Receiver, fingerprint string, entries []codexMigrationChannel) CodexMigrationPreview {
	result := CodexMigrationPreview{RequestID: receiver.RequestID(), Channels: make([]CodexMigrationChannelPreview, 0, len(entries))}
	for _, entry := range entries {
		result.Channels = append(result.Channels, entry.preview)
	}
	// The statement confirmed by Root binds the public destination and exact
	// selected account set. It contains no access/refresh token material.
	type boundChannel struct {
		ChannelID int
		Subject   string
	}
	members := make([]boundChannel, 0, len(entries))
	for _, entry := range entries {
		if entry.preview.Reason != "" {
			return result
		}
		members = append(members, boundChannel{entry.preview.ChannelID, entry.subject})
	}
	body, err := common.Marshal([]any{receiver.RequestID(), fingerprint, receiver.ExpiresAt(), members})
	if err == nil {
		sum := sha256.Sum256(body)
		result.PlanSHA = hex.EncodeToString(sum[:])
	}
	return result
}

func BeginCodexMigrationExport(ctx context.Context, ownerID int, sourceID string, receiverFile []byte, fingerprint, approvedPlan string, channelIDs []int, now time.Time) (CodexMigrationProgress, error) {
	receiver, err := codexmigration.ParseReceiver(receiverFile, fingerprint, now)
	if err != nil {
		return CodexMigrationProgress{}, err
	}
	entries, err := lookupCodexMigrationChannels(ctx, channelIDs, now)
	if err != nil {
		return CodexMigrationProgress{}, err
	}
	preview := codexMigrationPreview(receiver, fingerprint, entries)
	if preview.PlanSHA == "" {
		return CodexMigrationProgress{}, ErrCodexMigrationNoEligibleChannel
	}
	if preview.PlanSHA != approvedPlan {
		return CodexMigrationProgress{}, ErrCodexMigrationPreviewChanged
	}
	now = now.UTC().Truncate(time.Second)
	expires := now.Add(codexMigrationPackageLifetime)
	if receiver.ExpiresAt().Before(expires) {
		expires = receiver.ExpiresAt()
	}
	members := make([]model.CodexMigrationMember, 0, len(entries))
	runtime := codexMigrationRuntime.Load()
	for _, entry := range entries {
		if runtime == nil || !runtime.enabled || sourceID != runtime.sourceID || !runtime.watched[entry.subject] {
			return CodexMigrationProgress{}, ErrCodexMigrationPreviewChanged
		}
		credentialExpiry, err := time.Parse(time.RFC3339, entry.snapshot.Credentials.ExpiresAt)
		if err != nil {
			return CodexMigrationProgress{}, ErrCodexMigrationNoEligibleChannel
		}
		if credentialExpiry.Before(expires) {
			expires = credentialExpiry
		}
		members = append(members, model.CodexMigrationMember{ChannelID: entry.preview.ChannelID, Identity: entry.subject})
	}
	if !expires.Truncate(time.Second).After(now) {
		return CodexMigrationProgress{}, codexmigration.ErrExpired
	}
	batch, err := model.ReserveCodexMigrationBatch(ctx, model.DB, model.CodexMigrationExportBinding{
		ReceiverRequestID: receiver.RequestID(), SourceInstanceID: sourceID, RecipientFingerprint: fingerprint,
		ReceiverFile: receiverFile, OwnerID: ownerID, IssuedAt: now.Unix(), ExpiresAt: expires.Unix(),
		ReceiptTargetID: runtime.receiptTargetID, ReceiptPublicKey: runtime.receiptPublicKey,
	}, members)
	if err != nil {
		return CodexMigrationProgress{}, err
	}
	return readCodexMigrationProgress(ctx, batch, now)
}

func ReadCodexMigrationProgress(ctx context.Context, ownerID int, packageID, requestID string, now time.Time) (CodexMigrationProgress, error) {
	if (packageID == "") == (requestID == "") {
		return CodexMigrationProgress{}, model.ErrCodexMigrationInvalid
	}
	query := model.DB.WithContext(ctx).Model(&model.CodexMigrationBatch{}).Omit("ciphertext", "receiver_file").Where("owner_id = ?", ownerID)
	if packageID != "" {
		query = query.Where("package_id = ?", packageID)
	} else {
		query = query.Where("receiver_request_id = ?", requestID)
	}
	var batch model.CodexMigrationBatch
	if err := query.Take(&batch).Error; err != nil {
		return CodexMigrationProgress{}, err
	}
	return readCodexMigrationProgress(ctx, batch, now)
}

func readCodexMigrationProgress(ctx context.Context, batch model.CodexMigrationBatch, now time.Time) (CodexMigrationProgress, error) {
	var channels []model.CodexMigrationAccountStatus
	if batch.HasCiphertext() && batch.ReceiptPublicKey != "" {
		// Issuance was recorded only after all work had drained. Use the
		// immutable membership so released rows remain visible in this batch.
		var receipts []model.CodexMigrationReceiptChannel
		if err := model.DB.WithContext(ctx).Where("package_id = ?", batch.PackageID).Order("channel_id").
			Find(&receipts).Error; err != nil {
			return CodexMigrationProgress{}, err
		}
		if len(receipts) == 0 {
			return CodexMigrationProgress{}, model.ErrCodexMigrationInvalid
		}
		for _, member := range receipts {
			state := member.State
			if state == "" {
				state = codexmigration.ReceiptUnknown
			}
			channels = append(channels, model.CodexMigrationAccountStatus{
				ChannelID: member.ChannelID, ReceiptState: string(state), TargetAccountID: member.TargetAccountID,
			})
		}
	} else {
		var err error
		channels, err = model.ReadCodexMigrationStatus(ctx, model.DB, batch.PackageID)
		if err != nil {
			return CodexMigrationProgress{}, err
		}
	}
	data := CodexMigrationProgress{PackageID: batch.PackageID, ExpiresAt: batch.ExpiresAt, Channels: channels}
	if batch.HasCiphertext() {
		data.CiphertextSHA = batch.CiphertextDigest
	}
	switch {
	case batch.ExpiresAt <= now.Unix():
		data.State = "expired"
	case batch.HasCiphertext():
		data.State = "downloadable"
	default:
		data.State = "ready_to_generate"
		for _, channel := range channels {
			if channel.UnknownEffects > 0 {
				data.State = "awaiting_evidence"
				break
			}
			if channel.ActiveRelays > 0 || channel.ActiveRefresh > 0 {
				data.State = "draining"
			}
		}
	}
	return data, nil
}

func GenerateCodexMigrationBundle(ctx context.Context, ownerID int, packageID string, now time.Time) (CodexMigrationProgress, error) {
	var batch model.CodexMigrationBatch
	if err := model.DB.WithContext(ctx).Omit("ciphertext").Where("package_id = ? AND owner_id = ?", packageID, ownerID).
		Take(&batch).Error; err != nil {
		return CodexMigrationProgress{}, err
	}
	progress, err := readCodexMigrationProgress(ctx, batch, now)
	if err != nil || progress.State != "ready_to_generate" {
		return progress, err
	}
	var members []model.CodexMigrationAccount
	if err := model.DB.WithContext(ctx).Where("package_id = ?", packageID).Order("channel_id").Find(&members).Error; err != nil {
		return CodexMigrationProgress{}, err
	}
	channelIDs := make([]int, 0, len(members))
	for _, member := range members {
		channelIDs = append(channelIDs, member.ChannelID)
	}
	entries, err := lookupCodexMigrationChannels(ctx, channelIDs, now)
	if err != nil {
		return CodexMigrationProgress{}, err
	}
	snapshots := make([]codexmigration.AccountSnapshot, 0, len(entries))
	bindings := make(map[int]string, len(entries))
	for i, entry := range entries {
		if entry.preview.Reason != "" || entry.subject != members[i].Identity {
			return CodexMigrationProgress{}, ErrCodexMigrationPreviewChanged
		}
		snapshots = append(snapshots, entry.snapshot)
		bindings[entry.snapshot.ChannelID] = codexmigration.AccountReceiptBinding(
			packageID, entry.snapshot.ChannelID, entry.snapshot.Credentials.ChatGPTAccountID,
		)
	}
	receiver, err := codexmigration.ParseReceiver(batch.ReceiverFile, batch.RecipientFingerprint, now)
	if err != nil {
		return CodexMigrationProgress{}, err
	}
	if batch.ReceiverRequestID == nil || *batch.ReceiverRequestID != receiver.RequestID() {
		return CodexMigrationProgress{}, model.ErrCodexMigrationInvalid
	}
	file, err := codexmigration.EncryptBundle(receiver, batch.SourceInstanceID, batch.PackageID, time.Unix(batch.IssuedAt, 0), time.Unix(batch.ExpiresAt, 0), snapshots)
	if err != nil {
		return CodexMigrationProgress{}, err
	}
	stored, err := model.SaveCodexMigrationCiphertext(ctx, model.DB, ownerID, batch.PackageID, file.Ciphertext, bindings, now.Unix())
	if err != nil {
		return CodexMigrationProgress{}, err
	}
	return readCodexMigrationProgress(ctx, stored, now)
}

func ApplyCodexMigrationReceipt(ctx context.Context, ownerID int, packageID string, receipt []byte, now time.Time) (CodexMigrationProgress, error) {
	if err := model.ApplyCodexMigrationReceipt(ctx, model.DB, ownerID, packageID, receipt); err != nil {
		return CodexMigrationProgress{}, err
	}
	return ReadCodexMigrationProgress(ctx, ownerID, packageID, "", now)
}

func DownloadCodexMigrationBundle(ctx context.Context, ownerID int, packageID string, now time.Time) ([]byte, error) {
	var batch model.CodexMigrationBatch
	if err := model.DB.WithContext(ctx).Where("package_id = ? AND owner_id = ? AND expires_at > ?", packageID, ownerID, now.Unix()).Take(&batch).Error; err != nil {
		return nil, err
	}
	if len(batch.Ciphertext) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	sum := sha256.Sum256(batch.Ciphertext)
	if batch.CiphertextDigest != hex.EncodeToString(sum[:]) {
		return nil, model.ErrCodexMigrationInvalid
	}
	return batch.Ciphertext, nil
}
