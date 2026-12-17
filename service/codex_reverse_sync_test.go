package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/model"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCodexReverseRotationAndExpiry(t *testing.T) {
	now := time.Unix(1800000000, 0)
	data := codexSyncChannel{AccountID: "account", AccessToken: codexCredentialTestJWT(t, "account"), ExpiresAt: now.Add(time.Hour).Format(time.RFC3339)}
	old, err := verifiedReverseToken(data, "account", now, nil)
	require.NoError(t, err)
	_, err = verifiedReverseToken(data, "account", now.Add(time.Hour), nil)
	require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	data.AccessToken += "-rotated"
	_, err = verifiedReverseToken(data, "account", now, old)
	require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	data.ExpiresAt = now.Add(2*time.Hour).Format(time.RFC3339)
	next, err := verifiedReverseToken(data, "account", now, old)
	require.NoError(t, err)
	require.Equal(t, data.AccessToken, next.access)
	data.AccessToken = codexCredentialTestJWT(t, "other")
	_, err = verifiedReverseToken(data, "account", now, old)
	require.ErrorIs(t, err, ErrCodexCredentialSubjectUnknown)
}

func TestCodexReversePrivatePullAndRevocation(t *testing.T) {
	f := newCodexSyncFixture(t)
	ctx := t.Context()
	id := f.channel.Id
	require.NoError(t, f.db.AutoMigrate(&model.CodexMigrationAccount{}, &model.CodexMigrationReceiptChannel{}))
	subject, err := trustedCodexCredentialSubject(ctx, id, f.channel.Key)
	require.NoError(t, err)
	identity, err := model.CodexMigrationSubjectDigest(subject)
	require.NoError(t, err)
	pkg := uuid.NewString()
	hold := model.CodexMigrationAccount{Identity: identity, ChannelID: id, PackageID: pkg}
	require.NoError(t, f.db.Create(&hold).Error)
	receipt := model.CodexMigrationReceiptChannel{Identity: identity, ChannelID: id, PackageID: pkg, State: codexmigration.ReceiptTakenOver, TargetAccountID: 17}
	require.NoError(t, f.db.Create(&receipt).Error)
	slot := &reverseChannel{}
	s := &codexReverseSync{channels: map[int]*reverseChannel{id: slot}, secret: []byte(strings.Repeat("x", 32))}
	previous := reverseSync.Swap(s)
	t.Cleanup(func() { reverseSync.Store(previous) })
	mode := "ok"
	calls := 0
	s.client = &http.Client{Transport: codexCredentialRefreshRoundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, fmt.Sprintf("/api/internal/codex-sync/channels/%d?package=%s&target=17", id, pkg), r.URL.RequestURI())
		if mode == "offline" {
			return nil, errors.New("synthetic outage")
		}
		body, err := common.Marshal(codexSyncChannel{ChannelID: id, Enabled: mode != "disabled", AccountID: "synthetic-codex-account",
			AccessToken: f.newAccess, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
		require.NoError(t, err)
		mac := hmac.New(sha256.New, s.secret)
		fmt.Fprintf(mac, "response\n%s\n%s\n", r.URL.RequestURI(), r.Header.Get("X-Sync-Nonce"))
		_, _ = mac.Write(body)
		header := make(http.Header)
		if mode != "forged" {
			header.Set("X-Sync-Proof", hex.EncodeToString(mac.Sum(nil)))
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body))), Header: header}, nil
	})}
	base := "https://chatgpt.com"
	f.channel.BaseURL = &base
	require.NoError(t, s.pull(ctx, id, slot))
	mode = "offline"
	require.Error(t, s.pull(ctx, id, slot))
	access, managed := SyncedCodexUsageToken(&f.channel, f.channel.Key)
	require.True(t, managed)
	require.Equal(t, f.newAccess, access)
	access, _ = SyncedCodexUsageToken(&f.channel, "replacement")
	require.Empty(t, access)
	expired := *slot.current.Load()
	expired.expires = time.Now().Add(-time.Second)
	slot.current.Store(&expired)
	access, _ = SyncedCodexUsageToken(&f.channel, f.channel.Key)
	require.Empty(t, access)
	for _, failure := range []string{"disabled", "forged"} {
		mode = "ok"
		slot.current.Store(nil)
		require.NoError(t, s.pull(ctx, id, slot))
		mode = failure
		require.Error(t, s.pull(ctx, id, slot))
		require.Nil(t, slot.current.Load())
	}
	before := calls
	require.NoError(t, f.db.Model(&receipt).Update("state", codexmigration.ReceiptNotTakenOver).Error)
	require.ErrorIs(t, s.pull(ctx, id, slot), model.ErrCodexMigrationPaused)
	require.Equal(t, before, calls)
	require.Zero(t, f.refreshes.Load())
}

func TestCodexReverseIndependentGrantAndRotation(t *testing.T) {
	f := newCodexSyncFixture(t)
	ctx, id := t.Context(), f.channel.Id
	require.NoError(t, f.db.AutoMigrate(&model.CodexMigrationAccount{}, &model.CodexMigrationReceiptChannel{}, &model.CodexMigrationOperation{}))
	subject, err := trustedCodexCredentialSubject(ctx, id, f.channel.Key)
	require.NoError(t, err)
	identity, err := model.CodexMigrationSubjectDigest(subject)
	require.NoError(t, err)
	pkg := uuid.NewString()
	require.NoError(t, f.db.Create(&model.CodexMigrationAccount{Identity: identity, ChannelID: id, PackageID: pkg}).Error)
	receipt := model.CodexMigrationReceiptChannel{Identity: identity, ChannelID: id, PackageID: pkg, State: codexmigration.ReceiptTakenOver, TargetAccountID: 17}
	require.NoError(t, f.db.Create(&receipt).Error)
	t.Setenv("MYAPI_CODEX_MIGRATION_ENABLED", "false")
	t.Setenv("MYAPI_CODEX_INDEPENDENT_CHANNELS", fmt.Sprint(id))
	restore, err := InitializeCodexMigration(ctx, true)
	require.NoError(t, err)
	defer restore()
	base := "https://chatgpt.com"
	f.channel.BaseURL = &base
	slot := &reverseChannel{}
	slot.current.Store(&reverseToken{access: "remote", expires: time.Now().Add(time.Hour), local: sha256.Sum256([]byte(f.channel.Key))})
	s := &codexReverseSync{channels: map[int]*reverseChannel{id: slot}}
	previous := reverseSync.Swap(s)
	defer reverseSync.Store(previous)
	grant := &CodexOAuthKey{AccessToken: f.oldAccess+"-fresh", RefreshToken: "synthetic-private-refresh", Expired: time.Now().Add(time.Hour).Format(time.RFC3339)}
	_, err = ReplaceCodexChannelCredentialFromOAuth(ctx, id, f.channel.Key, grant)
	require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	grant.RefreshToken = "new-local-session"
	_, err = ReplaceCodexChannelCredentialFromImport(ctx, id, f.channel.Key, grant)
	require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	access, managed := SyncedCodexUsageToken(&f.channel, f.channel.Key)
	require.True(t, managed)
	require.Equal(t, "remote", access)
	updated, err := ReplaceCodexChannelCredentialFromOAuth(ctx, id, f.channel.Key, grant)
	require.NoError(t, err)
	require.True(t, updated)
	require.NoError(t, s.pull(ctx, id, slot))
	require.Nil(t, slot.current.Load())
	f.rotate(t)
	current, err := model.GetChannelById(id, true)
	require.NoError(t, err)
	_, managed = SyncedCodexUsageToken(&f.channel, current.Key)
	require.False(t, managed)
	access, managed = SyncedCodexUsageToken(&f.channel, f.channel.Key)
	require.True(t, managed)
	require.Empty(t, access)
	require.NoError(t, f.db.Model(&receipt).Update("state", codexmigration.ReceiptNotTakenOver).Error)
	_, _, err = RefreshCodexChannelCredential(ctx, id, CodexCredentialRefreshOptions{})
	require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	require.EqualValues(t, 1, f.refreshes.Load())
	access, managed = SyncedCodexUsageToken(&f.channel, current.Key)
	require.True(t, managed)
	require.Empty(t, access)
}
