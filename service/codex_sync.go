package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	"gorm.io/gorm"
)

const (
	CodexSyncScope     = "codex.sync.export"
	CodexSyncSocketEnv = "MYAPI_CODEX_SYNC_SOCKET"
	codexSyncPath      = "/api/internal/codex-sync/channels/{channel_id}"
)

type codexSyncChannel struct {
	ChannelID    int               `json:"channel_id"`
	Enabled      bool              `json:"enabled"`
	AccountID    string            `json:"account_id,omitempty"`
	AccessToken  string            `json:"access_token,omitempty"`
	ExpiresAt    string            `json:"expires_at,omitempty"`
	Version      string            `json:"version,omitempty"`
	ModelMapping map[string]string `json:"model_mapping,omitempty"`
}

// StartCodexSync is opt-in and never registers a handler on the public router.
func StartCodexSync() (*http.Server, error) {
	path := os.Getenv(CodexSyncSocketEnv)
	if path == "" {
		return nil, nil
	}
	return listenCodexSync(path, common.SysLog)
}

func listenCodexSync(path string, audit func(string)) (*http.Server, error) {
	if runtime.GOOS != "linux" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("Codex sync requires a clean absolute Linux socket path")
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parent.IsDir() || parent.Mode().Perm()&0o027 != 0 {
		return nil, errors.New("Codex sync socket parent must be a private directory")
	}
	keyring, err := common.LoadChannelQuotaIdentityKeyring()
	if err != nil {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, errors.New("could not bind the private Codex sync socket")
	}
	if err := os.Chmod(path, 0o660); err != nil {
		_ = listener.Close()
		return nil, errors.New("could not protect the private Codex sync socket")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+codexSyncPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		channelID, err := strconv.Atoi(r.PathValue("channel_id"))
		if err != nil {
			channelID = 0
		}
		keyID, data, status, code := readCodexSyncChannel(ctx, r.Header.Values("Authorization"), channelID, keyring.Active.Secret)
		audit(fmt.Sprintf("codex_sync_export key_id=%d channel_id=%d status=%d", keyID, channelID, status))
		payload := map[string]any{"success": status == http.StatusOK}
		if status == http.StatusOK {
			payload["data"] = data
		} else {
			payload["code"] = code
		}
		body, err := common.Marshal(payload)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	})
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 3 * time.Second,
		WriteTimeout:      8 * time.Second,
		IdleTimeout:       15 * time.Second,
		MaxHeaderBytes:    4096,
	}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			audit("codex_sync_listener_failed")
		}
	}()
	return server, nil
}

func readCodexSyncChannel(ctx context.Context, authorization []string, channelID int, versionKey []byte) (int, *codexSyncChannel, int, string) {
	if len(authorization) != 1 {
		return 0, nil, http.StatusUnauthorized, "CODEX_SYNC_KEY_REQUIRED"
	}
	bearer, secret, ok := strings.Cut(authorization[0], " ")
	if !ok || !strings.EqualFold(bearer, "Bearer") || !strings.HasPrefix(secret, model.ManagementKeyPrefix) ||
		len(secret) != len(model.ManagementKeyPrefix)+64 {
		return 0, nil, http.StatusUnauthorized, "CODEX_SYNC_KEY_REQUIRED"
	}
	key, owner, err := model.FindLiveManagementKeyContext(ctx, secret, time.Now().Unix())
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil, http.StatusUnauthorized, "CODEX_SYNC_KEY_INVALID"
	}
	if err != nil {
		return 0, nil, http.StatusServiceUnavailable, "CODEX_SYNC_UNAVAILABLE"
	}
	grants, err := key.Metadata()
	if err != nil || owner.Role != common.RoleRootUser || owner.Status != common.UserStatusEnabled ||
		len(grants.Scopes) != 1 || grants.Scopes[0] != CodexSyncScope || len(grants.TokenIDs) != 0 ||
		channelID <= 0 || !slices.Contains(grants.ChannelIDs, channelID) {
		return key.ID, nil, http.StatusForbidden, "CODEX_SYNC_FORBIDDEN"
	}
	var channel model.Channel
	err = model.DB.WithContext(ctx).Select("id", "type", "status", "key", "models", "model_mapping", "channel_info").
		Where("id = ? AND type = ?", channelID, constant.ChannelTypeCodex).First(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return key.ID, nil, http.StatusNotFound, "CODEX_SYNC_CHANNEL_NOT_FOUND"
	}
	if err != nil {
		return key.ID, nil, http.StatusServiceUnavailable, "CODEX_SYNC_UNAVAILABLE"
	}

	if s := reverseSync.Load(); independentCodexIdentity(channelID) != "" || s != nil && s.channels[channelID] != nil {
		return key.ID, nil, http.StatusConflict, "CODEX_SYNC_CREDENTIAL_UNAVAILABLE"
	}
	data := &codexSyncChannel{ChannelID: channel.Id, Enabled: channel.Status == common.ChannelStatusEnabled}
	if data.Enabled {
		credential, err := parseCodexOAuthKey(channel.Key)
		if channel.ChannelInfo.IsMultiKey || err != nil || strings.TrimSpace(credential.AccessToken) == "" {
			return key.ID, nil, http.StatusConflict, "CODEX_SYNC_CREDENTIAL_UNAVAILABLE"
		}
		expires, err := time.Parse(time.RFC3339, credential.Expired)
		if err != nil || !expires.After(time.Now()) {
			return key.ID, nil, http.StatusConflict, "CODEX_SYNC_CREDENTIAL_UNAVAILABLE"
		}
		accountID, ok := ExtractCodexAccountIDFromJWT(credential.AccessToken)
		if !ok || accountID != strings.TrimSpace(credential.AccountID) {
			return key.ID, nil, http.StatusConflict, "CODEX_SYNC_ACCOUNT_UNVERIFIED"
		}
		credentialSubject, err := trustedCodexCredentialSubject(ctx, channel.Id, channel.Key)
		if err != nil {
			return key.ID, nil, http.StatusConflict, "CODEX_SYNC_ACCOUNT_UNVERIFIED"
		}
		accountSubject, err := lookupCodexProviderAccountSubject(ctx, accountID)
		if err != nil || credentialSubject != accountSubject {
			return key.ID, nil, http.StatusConflict, "CODEX_SYNC_ACCOUNT_UNVERIFIED"
		}
		mapping, err := codexSyncModelMapping(&channel)
		if err != nil {
			return key.ID, nil, http.StatusConflict, "CODEX_SYNC_MODELS_UNAVAILABLE"
		}
		data.AccessToken = credential.AccessToken
		data.AccountID = accountID
		data.ExpiresAt = expires.UTC().Format(time.RFC3339)
		data.ModelMapping = mapping
	}
	encoded, err := common.Marshal(data)
	if err != nil {
		return key.ID, nil, http.StatusServiceUnavailable, "CODEX_SYNC_UNAVAILABLE"
	}
	hash := hmac.New(sha256.New, versionKey)
	_, _ = hash.Write([]byte("myapi/codex-sync-version/v1\x00"))
	_, _ = hash.Write(encoded)
	data.Version = hex.EncodeToString(hash.Sum(nil))
	return key.ID, data, http.StatusOK, ""
}

// Export the effective mapping only for model names enabled on this channel.
func codexSyncModelMapping(channel *model.Channel) (map[string]string, error) {
	mapping := map[string]string{}
	if raw := strings.TrimSpace(channel.GetModelMapping()); raw != "" {
		if common.ValidateUniqueJSONKeys([]byte(raw)) != nil || common.UnmarshalJsonStr(raw, &mapping) != nil || mapping == nil {
			return nil, errors.New("invalid Codex model mapping")
		}
	}
	out := map[string]string{}
	for _, modelName := range channel.GetModels() {
		modelName = strings.TrimSpace(modelName)
		if modelName == "" {
			continue
		}
		current := modelName
		seen := map[string]bool{}
		for next := mapping[current]; next != "" && next != current; next = mapping[current] {
			if seen[current] || strings.TrimSpace(next) != next {
				return nil, errors.New("invalid Codex model route")
			}
			seen[current] = true
			current = next
		}
		out[modelName] = current
	}
	if len(out) == 0 {
		return nil, errors.New("no enabled Codex models")
	}
	return out, nil
}
