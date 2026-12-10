package router

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCodexMigrationHTTPConsumerFixture(t *testing.T) {
	fixture := newManagementHTTPFixture(t)
	flags := false
	const sourceID = "myapi-codex-migration-ci"
	const path = "/api/channel/codex-migration"
	const origin = "http://myapi.local"
	registerCodexMigrationRoutes(fixture.engine.Group("/api"), sourceID, func() bool { return flags })

	db := model.DB
	require.NoError(t, db.AutoMigrate(
		&model.CodexMigrationBatch{}, &model.CodexMigrationAccount{}, &model.CodexMigrationOperation{},
		&model.ChannelQuotaIdentityKeyRegistry{}, &model.ChannelQuotaIdentityKeyVersion{}, &model.ChannelQuotaIdentityAlias{},
		&model.ChannelQuotaSamplingTarget{}, &model.ChannelQuotaSnapshot{},
	))
	secret := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("c", 32)))
	t.Setenv(common.ChannelQuotaIdentityKeysEnv, "active:migration-http-test:"+secret)
	keyring, err := common.LoadChannelQuotaIdentityKeyring()
	require.NoError(t, err)
	ctx := t.Context()
	require.NoError(t, model.EnsureChannelQuotaIdentityKeyring(ctx, db, keyring))
	now := time.Now().UTC().Truncate(time.Second)
	var subjects []string
	for _, id := range []int{1, 2} {
		suffix := strconv.Itoa(id)
		accountID := "fixture-codex-" + suffix
		claims, err := common.Marshal(map[string]any{
			"https://api.openai.com/auth": map[string]string{"chatgpt_account_id": accountID},
		})
		require.NoError(t, err)
		token := "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9." +
			base64.RawURLEncoding.EncodeToString(claims) + ".c3ludGhldGljLXNpZ25hdHVyZQ"
		raw, err := common.Marshal(service.CodexOAuthKey{
			AccountID: accountID, AccessToken: token, RefreshToken: "fixture-refresh-" + suffix,
			Expired: now.Add(time.Hour).Format(time.RFC3339),
		})
		require.NoError(t, err)
		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", id).Updates(map[string]any{
			"type": constant.ChannelTypeCodex, "key": string(raw), "models": "codex", "model_mapping": `{"codex":"codex"}`,
		}).Error)
		provider := "channel_type_" + strconv.Itoa(constant.ChannelTypeCodex)
		identity, err := model.ResolveChannelQuotaIdentity(ctx, db, keyring, provider, common.ChannelQuotaIdentityKindCredential, raw)
		require.NoError(t, err)
		account, err := model.ResolveChannelQuotaIdentity(ctx, db, keyring, provider, common.ChannelQuotaIdentityKindProviderAccount, []byte(accountID))
		require.NoError(t, err)
		subject, err := model.CodexMigrationSubjectDigest(account.SubjectRef)
		require.NoError(t, err)
		subjects = append(subjects, subject)
		require.NoError(t, db.Create(&model.ChannelQuotaSamplingTarget{
			ChannelID: id, SubjectRef: identity.SubjectRef, IdentityQuality: identity.Quality, ConfirmedSubjectRef: account.SubjectRef,
			Active: true, LastResult: "sampled", CreatedAt: now.Unix(), UpdatedAt: now.Unix(),
		}).Error)
		require.NoError(t, db.Create(&model.ChannelQuotaSnapshot{
			ChannelId: id, SubjectRef: account.SubjectRef, IdentityQuality: account.Quality,
			CodexObservationQualified: true, ObservedAt: now.Unix(), MetricType: "codex_rate_limit", WindowType: "five_hour",
			WindowSeconds: 18000, ResetAt: now.Unix() + 18000, Source: "codex_wham_usage_primary", Status: "success", Unit: "percent",
		}).Error)
	}

	publicFile, fingerprint, localIdentity := newCodexMigrationHTTPReceiver(t, now)
	input := codexMigrationHTTPRequest{ReceiverFile: string(publicFile), Fingerprint: fingerprint, ChannelIDs: []int{1, 2}}
	body, err := common.Marshal(input)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, fixture.request(http.MethodPost, path+"/preview", fixture.session, string(body), origin, "").Code)
	flags = true
	require.Equal(t, http.StatusUnauthorized, fixture.request(http.MethodPost, path+"/preview", fixture.pat, string(body), origin, "").Code)
	require.Equal(t, http.StatusForbidden, fixture.request(http.MethodPost, path+"/preview", fixture.adminSession, string(body), origin, "").Code)
	require.Equal(t, http.StatusForbidden, fixture.request(http.MethodPost, path+"/preview", fixture.session, string(body), "http://wrong.example", "").Code)

	token := fixture.session
	rootIdentity, err := service.ParseAccessToken(token)
	require.NoError(t, err)
	unapproved := input
	unapproved.ChannelIDs = []int{4}
	invalidBody, err := common.Marshal(unapproved)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, fixture.request(http.MethodPost, path+"/preview", token, string(invalidBody), origin, "").Code)
	unapproved = input
	unapproved.Fingerprint = strings.Repeat("0", 64)
	invalidBody, err = common.Marshal(unapproved)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, fixture.request(http.MethodPost, path+"/preview", token, string(invalidBody), origin, "").Code)
	preview := fixture.request(http.MethodPost, path+"/preview", token, string(body), origin, "")
	require.Equal(t, http.StatusOK, preview.Code, preview.Body.String())
	assert.NotContains(t, preview.Body.String(), "fixture-refresh")
	var public struct{ Data service.CodexMigrationPreview }
	require.NoError(t, common.Unmarshal(preview.Body.Bytes(), &public))
	require.Len(t, public.Data.Channels, 2)
	assert.Empty(t, public.Data.Channels[0].Reason)
	assert.Empty(t, public.Data.Channels[1].Reason)
	require.NotEmpty(t, public.Data.PlanSHA)
	input.PlanSHA = public.Data.PlanSHA
	body, err = common.Marshal(input)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, fixture.request(http.MethodPost, path+"/exports", token, string(body), origin, "").Code)
	proof, _, err := service.IssueSecurityProof(rootIdentity, "passkey", []string{service.CodexMigrationApprovalScope(input.PlanSHA)})
	require.NoError(t, err)
	wrongProof, _, err := service.IssueSecurityProof(rootIdentity, "passkey", []string{service.CodexMigrationApprovalScope(strings.Repeat("0", 64))})
	require.NoError(t, err)
	inFlight, err := model.StartCodexMigrationOperation(ctx, db, subjects[0], model.CodexMigrationRelay)
	require.NoError(t, err)
	begin := func(securityProof string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, origin+path+"/exports", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Origin", origin)
		request.Header.Set("X-Security-Proof", securityProof)
		response := httptest.NewRecorder()
		fixture.engine.ServeHTTP(response, request)
		return response
	}
	require.Equal(t, http.StatusForbidden, begin(wrongProof).Code)
	start := func() service.CodexMigrationProgress {
		response := begin(proof)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var envelope struct{ Data service.CodexMigrationProgress }
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
		return envelope.Data
	}
	batch := start()
	require.Equal(t, "draining", batch.State)
	require.Equal(t, batch.PackageID, start().PackageID)
	_, err = model.StartCodexMigrationOperation(ctx, db, subjects[1], model.CodexMigrationRefresh)
	require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	status := fixture.request(http.MethodGet, path+"/exports?request_id="+public.Data.RequestID, token, "", "", "")
	require.Equal(t, http.StatusOK, status.Code)
	assert.Contains(t, status.Body.String(), batch.PackageID)
	generatePath := path + "/exports/" + batch.PackageID + "/generate"
	response := fixture.request(http.MethodPost, generatePath, token, "", origin, "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"state":"draining"`)
	require.NoError(t, model.FinishCodexMigrationOperation(ctx, db, subjects[0], inFlight, true))
	response = fixture.request(http.MethodPost, generatePath, token, "", origin, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var generation struct{ Data service.CodexMigrationProgress }
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &generation))
	require.Equal(t, "downloadable", generation.Data.State)
	require.Len(t, generation.Data.CiphertextSHA, 64)
	downloadPath := path + "/exports/" + batch.PackageID + "/download"
	file := fixture.request(http.MethodGet, downloadPath, token, "", "", "")
	require.Equal(t, http.StatusOK, file.Code)
	assert.Equal(t, "no-store, no-cache, must-revalidate, private, max-age=0", file.Header().Get("Cache-Control"))
	assert.Equal(t, "application/octet-stream", file.Header().Get("Content-Type"))
	require.Equal(t, generation.Data.CiphertextSHA, fmt.Sprintf("%x", sha256.Sum256(file.Body.Bytes())))
	second := fixture.request(http.MethodGet, downloadPath, token, "", "", "")
	require.Equal(t, file.Body.Bytes(), second.Body.Bytes())
	if localIdentity != nil {
		assertLocalCodexMigrationContents(t, file.Body.Bytes(), localIdentity)
	} else {
		writeCodexMigrationHTTPFixture(t, file.Body.Bytes(), generation.Data.CiphertextSHA)
	}
}

// The receiver can be supplied by the real target route in a paired Actions job.
func newCodexMigrationHTTPReceiver(t *testing.T, now time.Time) ([]byte, string, *age.X25519Identity) {
	t.Helper()
	if input := os.Getenv("CODEX_MIGRATION_REQUEST_FILE"); input != "" {
		receiver, err := os.ReadFile(input)
		require.NoError(t, err)
		fingerprint, err := os.ReadFile(os.Getenv("CODEX_MIGRATION_RECIPIENT_SHA256_FILE"))
		require.NoError(t, err)
		return receiver, strings.TrimSpace(string(fingerprint)), nil
	}
	key, err := age.GenerateX25519Identity()
	require.NoError(t, err)
	id, err := uuid.NewRandom()
	require.NoError(t, err)
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(key.Recipient().String())))
	receiver, err := common.Marshal(map[string]any{
		"version": 1, "request_id": id.String(), "recipient": key.Recipient().String(),
		"recipient_sha256": fingerprint, "expires_at": now.Add(30 * time.Minute).Format(time.RFC3339),
	})
	require.NoError(t, err)
	return receiver, fingerprint, key
}

func assertLocalCodexMigrationContents(t *testing.T, ciphertext []byte, key *age.X25519Identity) {
	t.Helper()
	reader, err := age.Decrypt(bytes.NewReader(ciphertext), key)
	require.NoError(t, err)
	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	defer clear(decoded)
	var payload struct {
		Accounts []struct {
			ChannelID int `json:"channel_id"`
			Credentials struct {
				ModelMapping map[string]string `json:"model_mapping"`
			} `json:"credentials"`
		} `json:"accounts"`
	}
	require.NoError(t, common.Unmarshal(decoded, &payload))
	require.Len(t, payload.Accounts, 2)
	assert.Equal(t, 1, payload.Accounts[0].ChannelID)
	assert.Equal(t, 2, payload.Accounts[1].ChannelID)
	for _, account := range payload.Accounts {
		assert.Equal(t, map[string]string{"codex": "codex"}, account.Credentials.ModelMapping)
	}
}

func writeCodexMigrationHTTPFixture(t *testing.T, ciphertext []byte, digest string) {
	t.Helper()
	for _, output := range []struct {
		path string
		data []byte
	}{
		{os.Getenv("CODEX_MIGRATION_PACKAGE_FILE"), ciphertext},
		{os.Getenv("CODEX_MIGRATION_SHA256_FILE"), []byte(digest + "\n")},
	} {
		require.NotEmpty(t, output.path)
		file, err := os.OpenFile(output.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		require.NoError(t, err)
		_, err = file.Write(output.data)
		closeErr := file.Close()
		require.NoError(t, err)
		require.NoError(t, closeErr)
	}
}
