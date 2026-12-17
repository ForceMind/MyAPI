package service

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/gin-gonic/gin"
)

const codexMigrationSourceEnv = "MYAPI_CODEX_MIGRATION_SOURCE_INSTANCE_ID"
const codexMigrationReceiptTargetEnv = "MYAPI_CODEX_MIGRATION_RECEIPT_TARGET_INSTANCE_ID"
const codexMigrationReceiptKeyEnv = "MYAPI_CODEX_MIGRATION_RECEIPT_PUBLIC_KEY"
const CodexMigrationDispatchErrorCode = "codex_migration_unavailable"

var codexMigrationPilotChannels = []int{1, 2, 3}
var codexMigrationRuntime atomic.Pointer[codexMigrationRuntimeState]

type codexMigrationRuntimeState struct {
	enabled          bool
	sourceID         string
	receiptTargetID  string
	receiptPublicKey string
	watched          map[string]bool
	independent      map[int]string
}

type codexMigrationOperation struct {
	identity string
	id       string
}

// InitializeCodexMigration runs before workers and HTTP admission. Turning the
// export screen off does not stop enforcement for an already paused account.
func InitializeCodexMigration(ctx context.Context, fullEdition bool) (func(), error) {
	sourceID := strings.TrimSpace(os.Getenv(codexMigrationSourceEnv))
	enabled := common.GetEnvOrDefaultBool("MYAPI_CODEX_MIGRATION_ENABLED", false)
	if enabled && (!fullEdition || len(sourceID) == 0 || len(sourceID) > 200 || strings.ContainsAny(sourceID, "\x00\r\n")) {
		return nil, errors.New("Codex migration requires Full and a stable source identity")
	}
	var targetID, publicKey string
	if enabled {
		targetID = strings.TrimSpace(os.Getenv(codexMigrationReceiptTargetEnv))
		publicKey = strings.TrimSpace(os.Getenv(codexMigrationReceiptKeyEnv))
		key, err := base64.RawURLEncoding.Strict().DecodeString(publicKey)
		if len(targetID) == 0 || len(targetID) > 200 || strings.ContainsAny(targetID, "\x00\r\n") ||
			err != nil || len(key) != ed25519.PublicKeySize || base64.RawURLEncoding.EncodeToString(key) != publicKey {
			return nil, errors.New("Codex migration requires a trusted target identity and an Ed25519 public key")
		}
	}
	var held []model.CodexMigrationAccount
	if err := model.DB.WithContext(ctx).Select("identity", "channel_id").Where("package_id <> ?", "").Find(&held).Error; err != nil {
		return nil, err
	}
	independent := make(map[int]string)
	if raw := os.Getenv("MYAPI_CODEX_INDEPENDENT_CHANNELS"); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			id, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil || !fullEdition || id <= 0 || independent[id] != "" || common.TLSInsecureSkipVerify {
				return nil, errors.New("invalid independent Codex channel configuration")
			}
			for _, member := range held {
				if member.ChannelID == id {
					if independent[id] != "" {
						return nil, model.ErrCodexMigrationInvalid
					}
					independent[id] = member.Identity
				}
			}
			if independent[id] == "" {
				return nil, model.ErrCodexMigrationPaused
			}
		}
	}
	if !enabled && len(held) == 0 {
		previous := codexMigrationRuntime.Swap(nil)
		return func() { codexMigrationRuntime.CompareAndSwap(nil, previous) }, nil
	}
	watched := make(map[string]bool)
	for _, member := range held {
		watched[member.Identity] = true
	}
	if enabled {
		candidates, err := lookupCodexMigrationChannels(ctx, codexMigrationPilotChannels, time.Now())
		if err != nil {
			return nil, err
		}
		for _, candidate := range candidates {
			if candidate.subject != "" {
				watched[candidate.subject] = true
			}
		}
	}
	state := &codexMigrationRuntimeState{
		enabled: enabled, sourceID: sourceID, receiptTargetID: targetID, receiptPublicKey: publicKey, watched: watched, independent: independent,
	}
	previous := codexMigrationRuntime.Swap(state)
	return func() { codexMigrationRuntime.CompareAndSwap(state, previous) }, nil
}

func CodexMigrationRuntimeAvailable() bool {
	runtime := codexMigrationRuntime.Load()
	return runtime != nil && runtime.enabled && len(runtime.watched) != 0
}

func CodexMigrationSourceID() string {
	runtime := codexMigrationRuntime.Load()
	if runtime == nil || !runtime.enabled {
		return ""
	}
	return runtime.sourceID
}

func independentCodexIdentity(id int) string {
	if runtime := codexMigrationRuntime.Load(); runtime != nil {
		return runtime.independent[id]
	}
	return ""
}

func independentCodexReady(ctx context.Context, id int, raw string) bool {
	var account model.CodexMigrationAccount
	identity := independentCodexIdentity(id)
	return identity != "" && model.DB.WithContext(ctx).Where("identity = ?", identity).Take(&account).Error == nil &&
		account.MatchesIndependentCredential(id, raw)
}

func codexMigrationSubjectPaused(ctx context.Context, subjectRef string, id int, raw string) (bool, error) {
	runtime := codexMigrationRuntime.Load()
	if runtime == nil || subjectRef == "" {
		return false, nil
	}
	identity, err := model.CodexMigrationSubjectDigest(subjectRef)
	if err != nil || !runtime.watched[identity] {
		return false, err
	}
	if independentCodexIdentity(id) == identity && independentCodexReady(ctx, id, raw) {
		return false, nil
	}
	var count int64
	err = model.DB.WithContext(ctx).Model(&model.CodexMigrationAccount{}).
		Where("identity = ? AND package_id <> ?", identity, "").Count(&count).Error
	return count != 0, err
}

func startCodexMigrationWork(ctx context.Context, channelID int, key *CodexOAuthKey, raw string, kind model.CodexMigrationOperationKind) (codexMigrationOperation, error) {
	runtime := codexMigrationRuntime.Load()
	if runtime == nil {
		return codexMigrationOperation{}, nil
	}
	if kind == model.CodexMigrationRefresh {
		if s := reverseSync.Load(); s != nil && s.channels[channelID] != nil && !independentCodexReady(ctx, channelID, raw) {
			return codexMigrationOperation{}, model.ErrCodexMigrationPaused
		}
	}
	if key == nil {
		return codexMigrationOperation{}, ErrCodexCredentialSubjectUnknown
	}
	accountID, ok := ExtractCodexAccountIDFromJWT(key.AccessToken)
	if !ok || accountID != strings.TrimSpace(key.AccountID) {
		return codexMigrationOperation{}, ErrCodexCredentialSubjectUnknown
	}
	keyring, err := common.LoadChannelQuotaIdentityKeyring()
	if err != nil {
		return codexMigrationOperation{}, err
	}
	provider := fmt.Sprintf("channel_type_%d", constant.ChannelTypeCodex)
	account, found, err := model.LookupChannelQuotaIdentity(ctx, model.DB, keyring, provider, common.ChannelQuotaIdentityKindProviderAccount, []byte(accountID))
	if err != nil {
		return codexMigrationOperation{}, err
	}
	if !found || account.Quality != model.ChannelQuotaIdentityQualityProviderConfirmed {
		if slices.Contains(codexMigrationPilotChannels, channelID) {
			return codexMigrationOperation{}, ErrCodexCredentialSubjectUnknown
		}
		// Unrelated accounts without a confirmed identity were not eligible
		// to acquire a migration hold.
		return codexMigrationOperation{}, nil
	}
	identity, err := model.CodexMigrationSubjectDigest(account.SubjectRef)
	if err != nil {
		return codexMigrationOperation{}, err
	}
	if expected := runtime.independent[channelID]; expected != "" {
		if expected != identity {
			return codexMigrationOperation{}, model.ErrCodexMigrationPaused
		}
		id, err := model.StartIndependentCodexOperation(ctx, model.DB, identity, kind, channelID, raw)
		return codexMigrationOperation{identity: identity, id: id}, err
	}
	if !runtime.watched[identity] {
		if slices.Contains(codexMigrationPilotChannels, channelID) {
			var held int64
			if err := model.DB.WithContext(ctx).Model(&model.CodexMigrationAccount{}).
				Where("channel_id = ? AND package_id <> ?", channelID, "").Count(&held).Error; err != nil {
				return codexMigrationOperation{}, err
			}
			if held != 0 {
				return codexMigrationOperation{}, model.ErrCodexMigrationPaused
			}
		}
		return codexMigrationOperation{}, nil
	}
	id, err := model.StartCodexMigrationOperation(ctx, model.DB, identity, kind)
	return codexMigrationOperation{identity: identity, id: id}, err
}

func (operation codexMigrationOperation) finish(ctx context.Context, settled bool) {
	if operation.id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := model.FinishCodexMigrationOperation(ctx, model.DB, operation.identity, operation.id, settled); err != nil {
		common.SysError("failed to finish Codex migration operation")
	}
}

const codexMigrationRelayKey = "codex_migration_relay_operations"

// BindCodexMigrationRelay registers the actual credentials used for an
// outbound attempt. The controller releases the slot after billing cleanup.
func BindCodexMigrationRelay(c *gin.Context, info *relaycommon.RelayInfo, requests ...*http.Request) error {
	if codexMigrationRuntime.Load() == nil || info.ChannelType != constant.ChannelTypeCodex {
		return nil
	}
	key, err := parseCodexOAuthKey(strings.TrimSpace(info.ApiKey))
	if err != nil {
		return err
	}
	var operation codexMigrationOperation
	if token, managed := reverseCredential(info.ChannelId, info.ApiKey); managed {
		if token == nil || len(requests) != 1 || requests[0] == nil ||
			requests[0].Header.Get("Authorization") != "Bearer "+token.access || token.account != key.AccountID {
			return model.ErrCodexMigrationPaused
		}
		operation.identity = token.receipt.Identity
		operation.id, err = model.StartSyncedCodexRelay(c.Request.Context(), model.DB, token.receipt, info.ApiKey)
	} else {
		operation, err = startCodexMigrationWork(c.Request.Context(), info.ChannelId, key, info.ApiKey, model.CodexMigrationRelay)
	}
	if err != nil || operation.id == "" {
		return err
	}
	value, _ := c.Get(codexMigrationRelayKey)
	operations, _ := value.([]codexMigrationOperation)
	c.Set(codexMigrationRelayKey, append(operations, operation))
	return nil
}

func FinishCodexMigrationRelays(c *gin.Context, info *relaycommon.RelayInfo) {
	if _, ok := c.Get(codexMigrationRelayKey); !ok {
		return
	}
	settled := false
	if info != nil {
		if billing, ok := info.Billing.(*BillingSession); ok {
			billing.mu.Lock()
			settled = (billing.settled || billing.refunded) && !billing.usageUnknown && !billing.settlementPending && !billing.refundRecoveryScheduled &&
				!(billing.writerMode == model.QuotaWriterModeLegacy && common.BatchUpdateEnabled)
			billing.mu.Unlock()
		} else {
			settled = info.PriceData.FreeModel && info.Billing == nil
		}
	}
	FinishCodexMigrationChannelTest(c, settled)
}

// FinishCodexMigrationChannelTest closes outbound slots after a connection
// test has completed its own accounting, which does not use BillingSession.
func FinishCodexMigrationChannelTest(c *gin.Context, settled bool) {
	value, _ := c.Get(codexMigrationRelayKey)
	operations, _ := value.([]codexMigrationOperation)
	for _, operation := range operations {
		operation.finish(c.Request.Context(), settled)
	}
}
