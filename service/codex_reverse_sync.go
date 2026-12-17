package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/model"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
)

const CodexReverseSocketEnv = "MYAPI_CODEX_REVERSE_SYNC_SOCKET"

type reverseToken struct {
	receipt model.CodexMigrationReceiptChannel
	local   [32]byte
	account string
	access  string
	expires time.Time
}

type reverseChannel struct {
	current atomic.Pointer[reverseToken]
}

type codexReverseSync struct {
	channels map[int]*reverseChannel
	client   *http.Client
	secret   []byte
}

var reverseSync atomic.Pointer[codexReverseSync]

func StartCodexReverseSync(full bool) (func(), error) {
	path := os.Getenv(CodexReverseSocketEnv)
	if path == "" {
		return func() {}, nil
	}
	invalid := errors.New("invalid private Codex reverse sync configuration")
	parent, err := os.Lstat(filepath.Dir(path))
	if !full || runtime.GOOS != "linux" || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		err != nil || !parent.IsDir() || parent.Mode().Perm()&0o027 != 0 || codexMigrationRuntime.Load() == nil {
		return nil, invalid
	}
	keyPath := os.Getenv("MYAPI_CODEX_REVERSE_SYNC_KEY_FILE")
	fi, err := os.Lstat(keyPath)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 || fi.Size() != 32 {
		return nil, invalid
	}
	key, err := os.ReadFile(keyPath)
	if err != nil || len(key) != 32 {
		return nil, invalid
	}
	s := &codexReverseSync{channels: make(map[int]*reverseChannel), secret: key}
	for _, value := range strings.Split(os.Getenv("MYAPI_CODEX_REVERSE_SYNC_CHANNELS"), ",") {
		id, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || id <= 0 || s.channels[id] != nil {
			return nil, invalid
		}
		s.channels[id] = &reverseChannel{}
	}
	s.client = &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		}},
	}
	if !reverseSync.CompareAndSwap(nil, s) {
		return nil, invalid
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for id, slot := range s.channels {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				if err := s.pull(ctx, id, slot); err != nil && ctx.Err() == nil {
					common.SysError(fmt.Sprintf("Codex reverse sync unavailable for channel %d", id))
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	return func() {
		reverseSync.CompareAndSwap(s, nil)
		cancel()
		wg.Wait()
	}, nil
}

func (s *codexReverseSync) pull(ctx context.Context, id int, slot *reverseChannel) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var channel model.Channel
	if err := model.DB.WithContext(ctx).Where("id = ?", id).Take(&channel).Error; err != nil {
		slot.current.Store(nil)
		return err
	}
	if channel.Status != common.ChannelStatusEnabled || channel.Type != constant.ChannelTypeCodex || channel.ChannelInfo.IsMultiKey {
		slot.current.Store(nil)
		return nil
	}
	key, err := parseCodexOAuthKey(channel.Key)
	if err != nil {
		slot.current.Store(nil)
		return ErrCodexCredentialSubjectUnknown
	}
	account, ok := ExtractCodexAccountIDFromJWT(key.AccessToken)
	subject, err := trustedCodexCredentialSubject(ctx, id, channel.Key)
	if err != nil || !ok || account != key.AccountID {
		slot.current.Store(nil)
		return ErrCodexCredentialSubjectUnknown
	}
	confirmed, err := lookupCodexProviderAccountSubject(ctx, account)
	if err != nil || confirmed != subject {
		slot.current.Store(nil)
		return ErrCodexCredentialSubjectUnknown
	}
	identity, err := model.CodexMigrationSubjectDigest(subject)
	if err != nil {
		slot.current.Store(nil)
		return err
	}
	var hold model.CodexMigrationAccount
	var receipt model.CodexMigrationReceiptChannel
	db := model.DB.WithContext(ctx)
	if db.Where("identity = ? AND channel_id = ?", identity, id).Take(&hold).Error != nil || hold.PackageID == "" ||
		db.Where("package_id = ? AND channel_id = ? AND identity = ?", hold.PackageID, id, identity).Take(&receipt).Error != nil ||
		receipt.State != codexmigration.ReceiptTakenOver || receipt.TargetAccountID <= 0 {
		slot.current.Store(nil)
		return model.ErrCodexMigrationPaused
	}
	if independentCodexIdentity(id) != "" && hold.HasIndependentCredential() {
		slot.current.Store(nil)
		return nil
	}
	local := sha256.Sum256([]byte(channel.Key))
	old := slot.current.Load()
	if old != nil && (old.receipt != receipt || old.local != local) {
		slot.current.Store(nil)
		old = nil
	}

	path := fmt.Sprintf("/api/internal/codex-sync/channels/%d?package=%s&target=%d", id, receipt.PackageID, receipt.TargetAccountID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost"+path, nil)
	if err != nil {
		return err
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	challenge := hex.EncodeToString(nonce[:])
	req.Header.Set("X-Sync-Nonce", challenge)
	mac := hmac.New(sha256.New, s.secret)
	fmt.Fprintf(mac, "request\n%s\n%s", path, challenge)
	req.Header.Set("Authorization", "HMAC "+hex.EncodeToString(mac.Sum(nil)))
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return errors.New("reverse sync source unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil {
		return err
	}
	mac.Reset()
	fmt.Fprintf(mac, "response\n%s\n%s\n", path, challenge)
	_, _ = mac.Write(raw)
	var data codexSyncChannel
	if resp.StatusCode != http.StatusOK || len(raw) > 65536 ||
		!hmac.Equal([]byte(resp.Header.Get("X-Sync-Proof")), []byte(hex.EncodeToString(mac.Sum(nil)))) ||
		common.Unmarshal(raw, &data) != nil || data.ChannelID != id || !data.Enabled {
		slot.current.Store(nil)
		return model.ErrCodexMigrationPaused
	}
	next, err := verifiedReverseToken(data, account, time.Now(), old)
	if err != nil {
		slot.current.Store(nil)
		return err
	}
	next.receipt, next.local = receipt, local
	slot.current.Store(next)
	return nil
}

func verifiedReverseToken(data codexSyncChannel, account string, now time.Time, old *reverseToken) (*reverseToken, error) {
	expiry, err := time.Parse(time.RFC3339, data.ExpiresAt)
	id, ok := ExtractCodexAccountIDFromJWT(data.AccessToken)
	if err != nil || !ok || id != account || data.AccountID != account || strings.ContainsAny(data.AccessToken, " \t\r\n") {
		return nil, ErrCodexCredentialSubjectUnknown
	}
	claims, _ := decodeJWTClaims(data.AccessToken)
	if raw, exists := claims["exp"]; exists {
		exp, ok := raw.(float64)
		if !ok || exp <= 0 || exp > 253402300799 {
			return nil, ErrCodexCredentialSubjectUnknown
		}
		if limit := time.Unix(int64(exp), 0); limit.Before(expiry) {
			expiry = limit
		}
	}
	if !now.Before(expiry) || old != nil && (expiry.Before(old.expires) || expiry.Equal(old.expires) && old.access != data.AccessToken) {
		return nil, model.ErrCodexMigrationPaused
	}
	return &reverseToken{account: account, access: data.AccessToken, expires: expiry}, nil
}

func reverseCredential(channelID int, raw string) (*reverseToken, bool) {
	s := reverseSync.Load()
	if identity := independentCodexIdentity(channelID); identity != "" {
		var hold model.CodexMigrationAccount
		if model.DB.Where("identity = ?", identity).Take(&hold).Error != nil {
			return nil, true
		}
		if hold.HasIndependentCredential() {
			return nil, !hold.IndependentUsageAllowed(model.DB, channelID, raw)
		}
		if s == nil || s.channels[channelID] == nil {
			return nil, true
		}
	}
	if s == nil || s.channels[channelID] == nil {
		return nil, false
	}
	token := s.channels[channelID].current.Load()
	if token == nil || token.local != sha256.Sum256([]byte(raw)) || !time.Now().Before(token.expires) {
		return nil, true
	}
	return token, true
}

func codexDispatchToken(id int, raw, original string) string {
	if token, managed := reverseCredential(id, raw); managed {
		if token == nil {
			return ""
		}
		return token.access
	}
	return strings.TrimSpace(original)
}

// SyncedCodexUsageToken never returns a refresh token or sends access to a custom host.
func SyncedCodexUsageToken(channel *model.Channel, raw string) (string, bool) {
	token, managed := reverseCredential(channel.Id, raw)
	if !managed && independentCodexIdentity(channel.Id) != "" {
		if channel.Status != common.ChannelStatusEnabled || channel.ChannelInfo.IsMultiKey ||
			strings.TrimRight(channel.GetBaseURL(), "/") != "https://chatgpt.com" || common.TLSInsecureSkipVerify {
			return "", true
		}
		return "", false
	}
	if token == nil || channel.Status != common.ChannelStatusEnabled || channel.ChannelInfo.IsMultiKey ||
		strings.TrimRight(channel.GetBaseURL(), "/") != "https://chatgpt.com" || common.TLSInsecureSkipVerify {
		return "", managed
	}
	return token.access, true
}

// ApplySyncedCodexAuthorization runs after overrides and before the account guards.
func ApplySyncedCodexAuthorization(req *http.Request, info *relaycommon.RelayInfo) error {
	if info.ChannelType != constant.ChannelTypeCodex {
		return nil
	}
	token, managed := reverseCredential(info.ChannelId, info.ApiKey)
	if !managed {
		if independentCodexIdentity(info.ChannelId) == "" {
			return nil
		}
		key, err := parseCodexOAuthKey(info.ApiKey)
		if err != nil {
			return model.ErrCodexMigrationPaused
		}
		token = &reverseToken{account: key.AccountID, access: key.AccessToken}
	}
	if token == nil || common.TLSInsecureSkipVerify || req.URL == nil || req.URL.Scheme != "https" ||
		req.URL.Host != "chatgpt.com" || req.URL.User != nil || req.Method != http.MethodPost ||
		req.Host != "" && req.Host != "chatgpt.com" || len(req.Header.Values("ChatGPT-Account-ID")) != 1 ||
		req.Header.Get("ChatGPT-Account-ID") != token.account || len(req.Header.Values("Authorization")) != 1 {
		return model.ErrCodexMigrationPaused
	}
	switch req.URL.EscapedPath() {
	case "/backend-api/codex/responses", "/backend-api/codex/responses/compact", "/backend-api/codex/alpha/search":
	default:
		return model.ErrCodexMigrationPaused
	}
	key, err := parseCodexOAuthKey(info.ApiKey)
	if err != nil || req.Header.Get("Authorization") != "Bearer "+key.AccessToken {
		return model.ErrCodexMigrationPaused
	}
	req.Header.Set("Authorization", "Bearer "+token.access)
	return nil
}
