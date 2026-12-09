package service

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type codexSyncFixture struct {
	db        *gorm.DB
	client    *http.Client
	socket    string
	channel   model.Channel
	root      model.User
	key       model.ManagementKeyMetadata
	secret    string
	oldAccess string
	newAccess string
	refreshes atomic.Int32
	auditMu   sync.Mutex
	audit     []string
}

func newCodexSyncFixture(t *testing.T) *codexSyncFixture {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Codex sync listens on Linux Unix sockets")
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sync.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, connection.Close()) })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.SystemTaskLock{}, &model.User{}, &model.ManagementKey{}, &model.ManagementKeyAudit{}))
	previousDB, previousCache := model.DB, common.MemoryCacheEnabled
	model.DB, common.MemoryCacheEnabled = db, false
	t.Cleanup(func() { model.DB, common.MemoryCacheEnabled = previousDB, previousCache })

	f := &codexSyncFixture{
		db:        db,
		root:      model.User{Username: "codex-sync-root", AffCode: "sync-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled},
		oldAccess: codexCredentialTestJWT(t, "synthetic-codex-account"),
	}
	f.newAccess = f.oldAccess + "-rotated"
	require.NoError(t, db.Create(&f.root).Error)
	mapping := `{"allowed-alias":"chain","chain":"upstream-model","not-allowed":"private-model"}`
	raw, err := common.Marshal(CodexOAuthKey{
		AccountID: "synthetic-codex-account", AccessToken: f.oldAccess, RefreshToken: "synthetic-private-refresh",
		IDToken: "synthetic-private-id", Email: "synthetic-private-email", Expired: time.Now().Add(15*time.Minute).UTC().Format(time.RFC3339),
	})
	require.NoError(t, err)
	f.channel = model.Channel{
		Type: constant.ChannelTypeCodex, Status: common.ChannelStatusEnabled, Name: "synthetic-source",
		Key: string(raw), Models: "allowed-alias,identity-model", ModelMapping: &mapping,
	}
	require.NoError(t, db.Create(&f.channel).Error)
	establishCodexCredentialSubjectEvidence(t, db, f.channel.Id, f.channel.Key, "synthetic-codex-account")
	f.key, f.secret, err = CreateManagementKey(f.root.ToBaseUser(), CreateManagementKeyInput{
		Name: "synthetic-sync", Scopes: []string{CodexSyncScope}, ChannelIDs: []int{f.channel.Id},
	})
	require.NoError(t, err)
	socketDir, err := os.MkdirTemp("", "myapi-sync-")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(socketDir)) })
	f.socket = filepath.Join(socketDir, "export.sock")
	t.Setenv(CodexSyncSocketEnv, f.socket)
	server, err := listenCodexSync(f.socket, func(message string) {
		f.auditMu.Lock()
		defer f.auditMu.Unlock()
		f.audit = append(f.audit, message)
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, server.Close()) })
	socket, err := os.Stat(f.socket)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o660), socket.Mode().Perm())
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", f.socket)
		},
	}
	f.client = &http.Client{Transport: transport, Timeout: 10 * time.Second}
	t.Cleanup(transport.CloseIdleConnections)

	upstream, err := GetHttpClientWithProxy("")
	require.NoError(t, err)
	oldTransport := upstream.Transport
	t.Cleanup(func() { upstream.Transport = oldTransport })
	upstream.Transport = codexCredentialRefreshRoundTripper(func(request *http.Request) (*http.Response, error) {
		f.refreshes.Add(1)
		data := `{"access_token":"` + f.newAccess + `","refresh_token":"synthetic-rotated-refresh","expires_in":3600}`
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(data)), Request: request,
		}, nil
	})
	return f
}

func (f *codexSyncFixture) request(t *testing.T, channelID int, key string, wantStatus int) ([]byte, codexSyncChannel) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, "http://localhost/api/internal/codex-sync/channels/"+strconv.Itoa(channelID), nil)
	require.NoError(t, err)
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	response, err := f.client.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Equal(t, wantStatus, response.StatusCode)
	assert.Equal(t, "no-store", response.Header.Get("Cache-Control"))
	var result struct {
		Success bool             `json:"success"`
		Data    codexSyncChannel `json:"data"`
	}
	require.NoError(t, common.Unmarshal(body, &result))
	assert.Equal(t, wantStatus == http.StatusOK, result.Success)
	if wantStatus != http.StatusOK {
		assert.NotContains(t, string(body), "access_token")
	}
	return body, result.Data
}

func (f *codexSyncFixture) rotate(t *testing.T) {
	t.Helper()
	refreshed, _, err := RefreshCodexChannelCredential(t.Context(), f.channel.Id, CodexCredentialRefreshOptions{})
	require.NoError(t, err)
	require.Equal(t, f.newAccess, refreshed.AccessToken)
	require.EqualValues(t, 1, f.refreshes.Load())
}

func TestCodexSyncDisabledByDefault(t *testing.T) {
	t.Setenv(CodexSyncSocketEnv, "")
	server, err := StartCodexSync()
	require.NoError(t, err)
	assert.Nil(t, server)
}

func TestCodexSyncSocketAuthorizationAndRefresh(t *testing.T) {
	f := newCodexSyncFixture(t)
	id := f.channel.Id
	_, readKey, err := CreateManagementKey(f.root.ToBaseUser(), CreateManagementKeyInput{
		Name: "generic-reader", Scopes: []string{"channels.read"}, ChannelIDs: []int{id},
	})
	require.NoError(t, err)
	for _, test := range []struct {
		key    string
		target int
		status int
	}{
		{"", id, http.StatusUnauthorized},
		{model.ManagementKeyPrefix + strings.Repeat("0", 64), id, http.StatusUnauthorized},
		{readKey, id, http.StatusForbidden},
		{f.secret, id + 1, http.StatusForbidden},
	} {
		f.request(t, test.target, test.key, test.status)
	}
	for _, forbidden := range []CreateManagementKeyInput{
		{Name: "no-channel", Scopes: []string{CodexSyncScope}},
		{Name: "mixed", Scopes: []string{CodexSyncScope, "channels.read"}, ChannelIDs: []int{id}},
		{Name: "token-scope", Scopes: []string{CodexSyncScope}, ChannelIDs: []int{id}, TokenIDs: []int{1}},
	} {
		_, secret, err := CreateManagementKey(f.root.ToBaseUser(), forbidden)
		require.ErrorIs(t, err, ErrManagementKeyInput)
		assert.Empty(t, secret)
	}

	body, before := f.request(t, id, f.secret, http.StatusOK)
	assert.Equal(t, f.oldAccess, before.AccessToken)
	assert.Equal(t, "synthetic-codex-account", before.AccountID)
	assert.Equal(t, map[string]string{"allowed-alias": "upstream-model", "identity-model": "identity-model"}, before.ModelMapping)
	for _, secret := range []string{"refresh_token", "id_token", "synthetic-private", f.secret, "not-allowed", "private-model"} {
		assert.NotContains(t, string(body), secret)
	}
	_, again := f.request(t, id, f.secret, http.StatusOK)
	assert.Equal(t, before.Version, again.Version)
	assert.Zero(t, f.refreshes.Load())

	originalKey := f.channel.Key
	original, err := parseCodexOAuthKey(originalKey)
	require.NoError(t, err)
	original.Expired = time.Now().Add(-time.Hour).Format(time.RFC3339)
	expired, err := common.Marshal(original)
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&f.channel).Update("key", string(expired)).Error)
	f.request(t, id, f.secret, http.StatusConflict)
	require.NoError(t, f.db.Model(&f.channel).Update("key", originalKey).Error)

	f.rotate(t)
	_, after := f.request(t, id, f.secret, http.StatusOK)
	assert.Equal(t, before.AccountID, after.AccountID)
	assert.Equal(t, f.newAccess, after.AccessToken)
	assert.NotEqual(t, before.Version, after.Version)
	assert.Greater(t, after.ExpiresAt, before.ExpiresAt)
	require.NoError(t, f.db.Model(&f.channel).Update("models", "allowed-alias").Error)
	_, remapped := f.request(t, id, f.secret, http.StatusOK)
	assert.Equal(t, map[string]string{"allowed-alias": "upstream-model"}, remapped.ModelMapping)
	assert.NotEqual(t, after.Version, remapped.Version)
	require.NoError(t, f.db.Model(&f.channel).Update("status", common.ChannelStatusManuallyDisabled).Error)
	body, disabled := f.request(t, id, f.secret, http.StatusOK)
	assert.False(t, disabled.Enabled)
	assert.NotContains(t, string(body), "access_token")
	assert.NotEqual(t, remapped.Version, disabled.Version)
	require.NoError(t, model.RevokeManagementKey(f.root.Id, f.key.ID, time.Now().Unix()))
	f.request(t, id, f.secret, http.StatusUnauthorized)
	f.auditMu.Lock()
	defer f.auditMu.Unlock()
	logs := strings.Join(f.audit, "\n")
	assert.Contains(t, logs, "status=200")
	for _, secret := range []string{f.secret, f.oldAccess, f.newAccess, "synthetic-private-refresh", "synthetic-rotated-refresh"} {
		assert.NotContains(t, logs, secret)
	}
}

// Optional cross-repository integration. The probe consumes only this temporary
// socket and its synthetic principal. It receives no inherited credentials.
func TestCodexSyncSocketConsumerProbe(t *testing.T) {
	probePath := os.Getenv("MYAPI_CODEX_SYNC_PROBE")
	if probePath == "" {
		t.Skip("a pinned consumer probe was not supplied")
	}
	f := newCodexSyncFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "python3", "-B", probePath, "--source-socket", f.socket, "--channel-id", strconv.Itoa(f.channel.Id))
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "MYAPI_CODEX_SYNC_TOKEN=" + f.secret}
	input, err := command.StdinPipe()
	require.NoError(t, err)
	output, err := command.StdoutPipe()
	require.NoError(t, err)
	// Discard stderr to keep failures from printing any raw fixture data.
	command.Stderr = io.Discard
	require.NoError(t, command.Start())
	t.Cleanup(func() { _ = command.Wait() })
	scan := bufio.NewScanner(output)
	waitFor := func(stage string) {
		t.Helper()
		require.True(t, scan.Scan(), "consumer did not reach %s", stage)
		require.True(t, bytes.Equal(scan.Bytes(), []byte(stage)), "unexpected consumer output at %s", stage)
	}
	waitFor("created")
	f.rotate(t)
	_, err = io.WriteString(input, "rotate\n")
	require.NoError(t, err)
	waitFor("rotated")
	require.NoError(t, f.db.Model(&f.channel).Update("status", common.ChannelStatusManuallyDisabled).Error)
	_, err = io.WriteString(input, "disable\n")
	require.NoError(t, err)
	waitFor("disabled")
	require.NoError(t, input.Close())
	require.NoError(t, command.Wait())
}
