package router

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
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
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/model"
	codexrelay "github.com/ForceMind/MyAPI/relay/channel/codex"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	relayconst "github.com/ForceMind/MyAPI/relay/constant"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/ForceMind/MyAPI/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCodexMigrationHTTPConsumerFixture(t *testing.T) {
	fixture := newManagementHTTPFixture(t)
	const sourceID = "myapi-codex-migration-ci"
	const path = "/api/channel/codex-migration"
	const origin = "http://myapi.local"

	db := model.DB
	require.NoError(t, db.AutoMigrate(
		&model.CodexMigrationBatch{}, &model.CodexMigrationAccount{}, &model.CodexMigrationOperation{},
		&model.CodexMigrationReceiptChannel{},
		&model.ChannelQuotaIdentityKeyRegistry{}, &model.ChannelQuotaIdentityKeyVersion{}, &model.ChannelQuotaIdentityAlias{},
		&model.ChannelQuotaSamplingTarget{}, &model.ChannelQuotaSnapshot{}, &model.SystemTaskLock{},
		&model.AssignedAccessPolicy{}, &model.SubscriptionSharePool{}, &model.SubscriptionShareAllocation{},
	))
	var relayToken model.Token
	require.NoError(t, db.Where("id = ? AND user_id = ?", 1, fixture.root.Id).Take(&relayToken).Error)
	secret := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("c", 32)))
	t.Setenv(common.ChannelQuotaIdentityKeysEnv, "active:migration-http-test:"+secret)
	keyring, err := common.LoadChannelQuotaIdentityKeyring()
	require.NoError(t, err)
	ctx := t.Context()
	require.NoError(t, model.EnsureChannelQuotaIdentityKeyring(ctx, db, keyring))
	now := time.Now().UTC().Truncate(time.Second)
	keys := map[int]string{}
	subjects := map[int]string{}
	for _, id := range []int{1, 2, 3} {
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
		keys[id] = string(raw)
		if id == 3 {
			require.NoError(t, db.Create(&model.Channel{Id: id, Name: "Unselected synthetic channel", Status: common.ChannelStatusEnabled}).Error)
		}
		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", id).Updates(map[string]any{
			"type": constant.ChannelTypeCodex, "key": string(raw), "models": "codex", "model_mapping": `{"codex":"codex"}`,
		}).Error)
		provider := "channel_type_" + strconv.Itoa(constant.ChannelTypeCodex)
		identity, err := model.ResolveChannelQuotaIdentity(ctx, db, keyring, provider, common.ChannelQuotaIdentityKindCredential, raw)
		require.NoError(t, err)
		account, err := model.ResolveChannelQuotaIdentity(ctx, db, keyring, provider, common.ChannelQuotaIdentityKindProviderAccount, []byte(accountID))
		require.NoError(t, err)
		subjects[id], err = model.CodexMigrationSubjectDigest(account.SubjectRef)
		require.NoError(t, err)
		require.NoError(t, db.Create(&model.ChannelQuotaSamplingTarget{
			ChannelID: id, SubjectRef: identity.SubjectRef, IdentityQuality: identity.Quality, ConfirmedSubjectRef: account.SubjectRef,
			Active: true, LastResult: "sampled", CreatedAt: now.Unix(), UpdatedAt: now.Unix(),
		}).Error)
		require.NoError(t, db.Create(&model.ChannelQuotaSnapshot{
			ChannelId: id, SubjectRef: account.SubjectRef, IdentityQuality: account.Quality,
			CodexObservationQualified: true, ObservedAt: now.Unix(), MetricType: "codex_rate_limit", WindowType: "five_hour",
			WindowSeconds: 18000, ResetAt: now.Unix() + 18000, Source: "codex_wham_usage_primary", Status: "success", Unit: "percent",
			Available: 80,
		}).Error)
	}

	publicFile, fingerprint, localIdentity := newCodexMigrationHTTPReceiver(t, now)
	input := codexMigrationHTTPRequest{ReceiverFile: string(publicFile), Fingerprint: fingerprint, ChannelIDs: []int{1, 2}}
	body, err := common.Marshal(input)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, fixture.request(http.MethodPost, path+"/preview", fixture.session, string(body), origin, "").Code)
	t.Setenv("MYAPI_CODEX_MIGRATION_ENABLED", "true")
	t.Setenv("MYAPI_CODEX_MIGRATION_SOURCE_INSTANCE_ID", sourceID)
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	receiptPath := os.Getenv("CODEX_MIGRATION_SIGNED_RECEIPT_FILE")
	targetID := "sub2api-codex-migration-ci"
	encodedPublicKey := base64.RawURLEncoding.EncodeToString(publicKey)
	if receiptPath != "" {
		require.Equal(t, targetID, os.Getenv("CODEX_MIGRATION_TARGET_INSTANCE_ID"))
		encodedPublicKey = os.Getenv("CODEX_MIGRATION_RECEIPT_PUBLIC_KEY")
		require.NotEmpty(t, encodedPublicKey)
	}
	t.Setenv("MYAPI_CODEX_MIGRATION_RECEIPT_TARGET_INSTANCE_ID", targetID)
	t.Setenv("MYAPI_CODEX_MIGRATION_RECEIPT_PUBLIC_KEY", encodedPublicKey)
	restore, err := service.InitializeCodexMigration(ctx, true)
	require.NoError(t, err)
	t.Cleanup(restore)
	capabilities := fixture.request(http.MethodGet, "/api/channel/ops", fixture.session, "", "", "")
	require.Equal(t, http.StatusOK, capabilities.Code)
	require.Contains(t, capabilities.Body.String(), `"codex_migration_enabled":true`)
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
	relayCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	relayCtx.Request = httptest.NewRequest(http.MethodPost, origin+"/v1/chat/completions", nil)
	relayInfo := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelId: 1, ChannelType: constant.ChannelTypeCodex, ApiKey: keys[1], ChannelBaseUrl: "https://upstream.invalid",
	}}
	relayInfo.RelayMode = relayconst.RelayModeResponses
	relayInfo.PriceData.FreeModel = true
	require.NoError(t, service.BindCodexMigrationRelay(relayCtx, relayInfo))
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
	for _, channelID := range []int{1, 3} {
		channel, err := model.GetChannelById(channelID, true)
		require.NoError(t, err)
		diagnostic, err := service.InspectCodexQuotaRouting(ctx, channel)
		require.NoError(t, err)
		require.Len(t, diagnostic.Keys, 1)
		if channelID == 1 {
			assert.False(t, diagnostic.RouteEligible)
			assert.Equal(t, "codex_migration_paused", diagnostic.Keys[0].ReasonCode)
		} else {
			assert.True(t, diagnostic.RouteEligible)
		}
	}
	require.ErrorIs(t, service.BindCodexMigrationRelay(relayCtx, relayInfo), model.ErrCodexMigrationPaused)
	client, err := service.GetHttpClientWithProxy("")
	require.NoError(t, err)
	originalTransport := client.Transport
	transport := &codexMigrationFixtureTransport{t: t}
	client.Transport = transport
	t.Cleanup(func() { client.Transport = originalTransport })
	assertCodexMigrationAdapterDenied(t, relayCtx, relayInfo)
	_, _, err = service.RefreshCodexChannelCredential(ctx, 2, service.CodexCredentialRefreshOptions{})
	require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	_, err = service.RefreshCodexChannelCredentialElement(ctx, 2, keys[2], "")
	require.ErrorIs(t, err, model.ErrCodexMigrationPaused)

	unselectedCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	unselectedCtx.Request = httptest.NewRequest(http.MethodPost, origin+"/v1/responses", nil)
	unselected := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelId: 3, ChannelType: constant.ChannelTypeCodex, ApiKey: keys[3], ChannelBaseUrl: "https://upstream.invalid",
	}}
	unselected.RelayMode = relayconst.RelayModeResponses
	unselected.PriceData.FreeModel = true
	unselected.UserId, unselected.TokenId = relayToken.UserId, relayToken.Id
	unselected.TokenCredentialVersion = relayToken.CredentialVersion
	unselectedResponse, err := (&codexrelay.Adaptor{}).DoRequest(unselectedCtx, unselected, strings.NewReader(`{"model":"codex","input":"synthetic"}`))
	require.NoError(t, err)
	require.Equal(t, 1, transport.sent)
	require.NoError(t, unselectedResponse.(*http.Response).Body.Close())
	service.FinishCodexMigrationRelays(unselectedCtx, unselected)
	status := fixture.request(http.MethodGet, path+"/exports?request_id="+public.Data.RequestID, token, "", "", "")
	require.Equal(t, http.StatusOK, status.Code)
	assert.Contains(t, status.Body.String(), batch.PackageID)
	generatePath := path + "/exports/" + batch.PackageID + "/generate"
	response := fixture.request(http.MethodPost, generatePath, token, "", origin, "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"state":"draining"`)
	service.FinishCodexMigrationRelays(relayCtx, relayInfo)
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
	if receiptPath != "" || localIdentity != nil {
		receiptEndpoint := path + "/exports/" + batch.PackageID + "/receipt"
		submit := func(receipt []byte, includeProof bool) *httptest.ResponseRecorder {
			request := httptest.NewRequest(http.MethodPost, origin+receiptEndpoint, bytes.NewReader(receipt))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+token)
			request.Header.Set("Origin", origin)
			if includeProof {
				digest := fmt.Sprintf("%x", sha256.Sum256(receipt))
				proof, _, err := service.IssueSecurityProof(rootIdentity, "passkey", []string{service.CodexMigrationApprovalScope(digest)})
				require.NoError(t, err)
				request.Header.Set("X-Security-Proof", proof)
			}
			response := httptest.NewRecorder()
			fixture.engine.ServeHTTP(response, request)
			return response
		}
		var receipt []byte
		if receiptPath != "" {
			require.Eventually(t, func() bool {
				receipt, err = os.ReadFile(receiptPath)
				return err == nil
			}, 2*time.Minute, 50*time.Millisecond, "target did not publish the signed synthetic receipt")
		} else {
			claims := map[string]any{
				"source_instance_id": sourceID, "target_instance_id": targetID, "request_id": public.Data.RequestID,
				"package_id": batch.PackageID, "recipient_sha256": fingerprint, "ciphertext_sha256": generation.Data.CiphertextSHA,
			}
			row := func(channelID int, state string) map[string]any {
				return map[string]any{
					"channel_id": channelID, "state": state, "account_binding_sha256": codexmigration.AccountReceiptBinding(
						batch.PackageID, channelID, "fixture-codex-"+strconv.Itoa(channelID),
					),
				}
			}
			receiptTime := time.Now().UTC().Format(time.RFC3339)
			first := row(1, "taken_over")
			first["target_account_id"], first["committed_at"] = 95, receiptTime
			claims["channels"] = []map[string]any{first, row(2, "unknown")}
			partial := submit(signCodexMigrationHTTPReceipt(t, privateKey, claims), true)
			require.Equal(t, http.StatusOK, partial.Code, partial.Body.String())
			require.Contains(t, partial.Body.String(), `"receipt_state":"unknown"`)
			_, err := model.StartCodexMigrationOperation(ctx, db, subjects[2], model.CodexMigrationRelay)
			require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
			second := row(2, "not_taken_over")
			second["committed_at"] = receiptTime
			claims["channels"] = []map[string]any{first, second}
			receipt = signCodexMigrationHTTPReceipt(t, privateKey, claims)
			_, untrusted, err := ed25519.GenerateKey(nil)
			require.NoError(t, err)
			invalid := submit(signCodexMigrationHTTPReceipt(t, untrusted, claims), true)
			require.Equal(t, http.StatusBadRequest, invalid.Code, invalid.Body.String())
			_, err = model.StartCodexMigrationOperation(ctx, db, subjects[2], model.CodexMigrationRelay)
			require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
		}
		require.Equal(t, http.StatusForbidden, submit(receipt, false).Code)
		for range 2 {
			accepted := submit(receipt, true)
			require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
			var result struct{ Data service.CodexMigrationProgress }
			require.NoError(t, common.Unmarshal(accepted.Body.Bytes(), &result))
			require.Len(t, result.Data.Channels, 2)
			assert.Equal(t, 1, result.Data.Channels[0].ChannelID)
			assert.Equal(t, "taken_over", result.Data.Channels[0].ReceiptState)
			require.Positive(t, result.Data.Channels[0].TargetAccountID)
			assert.Equal(t, 2, result.Data.Channels[1].ChannelID)
			assert.Equal(t, "not_taken_over", result.Data.Channels[1].ReceiptState)
		}
		if receiptPath != "" && os.Getenv(service.CodexReverseSocketEnv) != "" {
			stop, err := service.StartCodexReverseSync(true)
			require.NoError(t, err)
			defer stop()
			channel, err := model.GetChannelById(1, true)
			require.NoError(t, err)
			base := "https://chatgpt.com"
			channel.BaseURL = &base
			original, err := codexrelay.ParseOAuthKey(keys[1])
			require.NoError(t, err)
			send := func(raw, access string, count int) {
				t.Helper()
				channel.Key = raw
				state, err := service.InspectCodexQuotaRouting(ctx, channel)
				require.NoError(t, err)
				require.True(t, state.RouteEligible)
				attempt, _ := gin.CreateTestContext(httptest.NewRecorder())
				attempt.Request = httptest.NewRequest(http.MethodPost, origin+"/v1/responses", nil)
				info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
					ChannelId: 1, ChannelType: constant.ChannelTypeCodex, ApiKey: raw, ChannelBaseUrl: base,
				}}
				info.RelayMode = relayconst.RelayModeResponses
				info.PriceData.FreeModel = true
				info.UserId, info.TokenId = relayToken.UserId, relayToken.Id
				info.TokenCredentialVersion = relayToken.CredentialVersion
				transport.expected = access
				reply, err := (&codexrelay.Adaptor{}).DoRequest(attempt, info, strings.NewReader(`{"model":"codex","input":"synthetic"}`))
				require.NoError(t, err)
				require.NoError(t, reply.(*http.Response).Body.Close())
				service.FinishCodexMigrationRelays(attempt, info)
				require.Equal(t, count, transport.synced)
			}
			for round := 0; round < 2; round++ {
				var access string
				require.Eventually(t, func() bool {
					current, managed := service.SyncedCodexUsageToken(channel, keys[1])
					if !managed || current == "" {
						return false
					}
					access = current
					return round == 0 && current == original.AccessToken || round == 1 && strings.HasSuffix(current, ".renewed")
				}, 65*time.Second, 100*time.Millisecond)
				_, err = service.RefreshCodexChannelCredentialElement(ctx, 1, keys[1], "")
				require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
				send(keys[1], access, round+1)
				if round == 0 {
					require.NoError(t, os.WriteFile(receiptPath+".used", []byte("used"), 0o600))
				}
			}
			stop()
			assertCodexMigrationAdapterDenied(t, relayCtx, relayInfo)

			// No reverse worker or cached sub2api token is available from here on.
			t.Setenv("MYAPI_CODEX_INDEPENDENT_CHANNELS", "1")
			t.Setenv("MYAPI_CODEX_MIGRATION_ENABLED", "false")
			restoreIndependent, err := service.InitializeCodexMigration(ctx, true)
			require.NoError(t, err)
			_, err = service.RefreshCodexChannelCredentialElement(ctx, 1, keys[1], "")
			require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
			transport.grant = original.AccessToken + "-local"
			login, err := service.ExchangeCodexAuthorizationCode(ctx, "synthetic-code", "synthetic-verifier")
			require.NoError(t, err)
			updated, err := service.ReplaceCodexChannelCredentialFromOAuth(ctx, 1, keys[1], &service.CodexOAuthKey{
				AccessToken: login.AccessToken, RefreshToken: login.RefreshToken, Expired: login.ExpiresAt.Format(time.RFC3339),
			})
			require.NoError(t, err)
			require.True(t, updated)
			local, err := model.GetChannelById(1, true)
			require.NoError(t, err)
			send(local.Key, login.AccessToken, 3)
			restoreIndependent()
			restarted, err := service.InitializeCodexMigration(ctx, true)
			require.NoError(t, err)
			rotated, err := service.RefreshCodexChannelCredentialElement(ctx, 1, local.Key, "")
			require.NoError(t, err)
			require.Equal(t, transport.grant+"-rotated", rotated.AccessToken)
			require.Equal(t, 1, transport.refreshes)
			stored, err := model.GetChannelById(1, true)
			require.NoError(t, err)
			send(stored.Key, rotated.AccessToken, 4)
			_, managed := service.SyncedCodexUsageToken(channel, stored.Key)
			require.False(t, managed)
			code, usage, err := service.FetchCodexWhamUsage(ctx, client, base, rotated.AccessToken, rotated.AccountID)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, code)
			require.JSONEq(t, `{"rate_limit":{"primary_window":{"used_percent":17}}}`, string(usage))
			for _, stale := range []string{keys[1], local.Key} {
				access, blocked := service.SyncedCodexUsageToken(channel, stale)
				require.True(t, blocked)
				require.Empty(t, access)
			}
			assertCodexMigrationAdapterDenied(t, relayCtx, relayInfo)
			// Restore the signed receipt endpoint before the idempotency check.
			restarted()
			t.Setenv("MYAPI_CODEX_INDEPENDENT_CHANNELS", "")
			t.Setenv("MYAPI_CODEX_MIGRATION_ENABLED", "true")
		}
		operation, err := model.StartCodexMigrationOperation(ctx, db, subjects[2], model.CodexMigrationRelay)
		require.NoError(t, err)
		require.NoError(t, model.FinishCodexMigrationOperation(ctx, db, subjects[2], operation, true))
		_, err = model.StartCodexMigrationOperation(ctx, db, subjects[1], model.CodexMigrationRefresh)
		require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
		require.NoError(t, model.PauseCodexMigrationAccounts(ctx, db, uuid.NewString(),
			[]model.CodexMigrationMember{{ChannelID: 2, Identity: subjects[2]}}))
		require.Equal(t, http.StatusOK, submit(receipt, true).Code)
		_, err = model.StartCodexMigrationOperation(ctx, db, subjects[2], model.CodexMigrationRelay)
		require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	}
	t.Setenv("MYAPI_CODEX_MIGRATION_ENABLED", "false")
	restorePaused, err := service.InitializeCodexMigration(ctx, true)
	require.NoError(t, err)
	t.Cleanup(restorePaused)
	assertCodexMigrationAdapterDenied(t, relayCtx, relayInfo)
	relayInfo.ApiKey = keys[3]
	assertCodexMigrationAdapterDenied(t, relayCtx, relayInfo)
}

func signCodexMigrationHTTPReceipt(t *testing.T, signer ed25519.PrivateKey, claims map[string]any) []byte {
	t.Helper()
	payload, err := common.Marshal(claims)
	require.NoError(t, err)
	signature := ed25519.Sign(signer, append([]byte("myapi-codex-migration-receipt-v1\x00"), payload...))
	receipt, err := common.Marshal(map[string]any{
		"version": 1, "payload": base64.RawURLEncoding.EncodeToString(payload),
		"signature": base64.RawURLEncoding.EncodeToString(signature),
	})
	require.NoError(t, err)
	return receipt
}

func assertCodexMigrationAdapterDenied(t *testing.T, c *gin.Context, info *relaycommon.RelayInfo) {
	t.Helper()
	_, err := (&codexrelay.Adaptor{}).DoRequest(c, info, strings.NewReader(`{"model":"codex","input":"synthetic"}`))
	var relayErr *types.NewAPIError
	require.ErrorAs(t, err, &relayErr)
	assert.Equal(t, http.StatusServiceUnavailable, relayErr.StatusCode)
	assert.Equal(t, types.ErrorCode(service.CodexMigrationDispatchErrorCode), relayErr.GetErrorCode())
	assert.True(t, types.IsSkipRetryError(relayErr))
}

type codexMigrationFixtureTransport struct {
	t    *testing.T
	sent int
	expected string
	synced int
	grant string
	refreshes int
}

func (guard *codexMigrationFixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if guard.grant != "" && request.URL.String() == "https://auth.openai.com/oauth/token" {
		require.NoError(guard.t, request.ParseForm())
		access, refresh := guard.grant, "local-refresh"
		switch request.PostForm.Get("grant_type") {
		case "authorization_code":
			require.Equal(guard.t, "synthetic-code", request.PostForm.Get("code"))
		case "refresh_token":
			require.Equal(guard.t, "local-refresh", request.PostForm.Get("refresh_token"))
			guard.refreshes++
			access, refresh = guard.grant+"-rotated", "local-refresh-rotated"
		default:
			guard.t.Fatal("unexpected OAuth grant")
		}
		body := `{"access_token":"` + access + `","refresh_token":"` + refresh + `","expires_in":3600}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	if guard.expected != "" && request.URL.Host == "chatgpt.com" &&
		request.Header.Get("chatgpt-account-id") == "fixture-codex-1" &&
		request.Header.Get("Authorization") == "Bearer "+guard.expected {
		if request.URL.Path == "/backend-api/wham/usage" && guard.grant != "" {
			body := `{"rate_limit":{"primary_window":{"used_percent":17}}}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		guard.synced++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"object":"response"}`))}, nil
	}
	if request.URL.Host == "upstream.invalid" && request.Header.Get("chatgpt-account-id") == "fixture-codex-3" {
		guard.sent++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"object":"response"}`))}, nil
	}
	guard.t.Error("a paused migration account reached the upstream HTTP transport")
	return nil, errors.New("upstream access is disabled in the migration fixture")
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
