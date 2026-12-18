package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func TestOfflineHandover(t *testing.T) {
	if os.Getenv("MYAPI_B2_DATABASE_TESTS") != "1" {
		t.Skip("requires isolated Actions databases")
	}
	for _, kind := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			source, err := pgx.Connect(ctx, os.Getenv("MYAPI_B2_POSTGRES_DSN"))
			require.NoError(t, err)
			defer source.Close(ctx)
			sql := func(query string, args ...any) {
				t.Helper()
				_, err := source.Exec(ctx, query, args...)
				require.NoError(t, err)
			}
			sql(`CREATE TEMP TABLE accounts(id bigint primary key, status text, schedulable boolean, platform text,
				type text, credentials jsonb, updated_at timestamptz, deleted_at timestamptz, expires_at timestamptz, rate_limit_reset_at timestamptz,
				extra jsonb, overload_until timestamptz, temp_unschedulable_until timestamptz)`)
			sql(`CREATE TEMP TABLE codex_migration_receipts(package_id uuid, channel_id bigint, target_account_id bigint, state text, identity_sha256 text)`)
			path := filepath.Join(t.TempDir(), "myapi.db")
			require.NoError(t, os.WriteFile(path, nil, 0600))
			dsn := map[string]string{"sqlite": path, "mysql": os.Getenv("MYAPI_B2_MYSQL_DSN"), "postgres": os.Getenv("MYAPI_B2_POSTGRES_DSN")}[kind]
			db, err := destination(kind, dsn)
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			defer pool.Close()
			require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.CodexMigrationAccount{}, &model.CodexMigrationOperation{},
				&model.CodexMigrationReceiptChannel{}, &model.ChannelQuotaIdentityKeyRegistry{}, &model.ChannelQuotaIdentityKeyVersion{},
				&model.ChannelQuotaIdentityAlias{}, &model.ChannelQuotaSamplingTarget{}, &model.ChannelQuotaSnapshot{}))
			t.Setenv(common.ChannelQuotaIdentityKeysEnv, "active:fixture:"+base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("c", 32))))
			ring, err := common.LoadChannelQuotaIdentityKeyring()
			require.NoError(t, err)
			require.NoError(t, model.EnsureChannelQuotaIdentityKeyring(ctx, db, ring))
			const name = "synthetic-account"
			provider := "channel_type_" + strconv.Itoa(constant.ChannelTypeCodex)
			account, err := model.ResolveChannelQuotaIdentity(ctx, db, ring, provider, common.ChannelQuotaIdentityKindProviderAccount, []byte(name))
			require.NoError(t, err)
			old, err := model.ResolveChannelQuotaIdentity(ctx, db, ring, provider, common.ChannelQuotaIdentityKindCredential, []byte("retired"))
			require.NoError(t, err)
			base := "https://chatgpt.com"
			channel := model.Channel{Id: 1, Name: "fixture", Type: constant.ChannelTypeCodex, Key: "retired", Status: common.ChannelStatusEnabled, BaseURL: &base}
			require.NoError(t, db.Create(&channel).Error)
			now := time.Now().Unix()
			require.NoError(t, db.Create(&model.ChannelQuotaSamplingTarget{ChannelID: 1, SubjectRef: old.SubjectRef, IdentityQuality: old.Quality,
				ConfirmedSubjectRef: account.SubjectRef, Active: true, LastResult: "sampled", CreatedAt: now, UpdatedAt: now}).Error)
			require.NoError(t, db.Create(&model.ChannelQuotaSnapshot{ChannelId: 1, SubjectRef: account.SubjectRef, IdentityQuality: account.Quality,
				CodexObservationQualified: true, ObservedAt: now, MetricType: "codex_rate_limit", WindowType: "five_hour",
				WindowSeconds: 18000, ResetAt: now + 18000, Source: "codex_wham_usage_primary", Status: "success", Unit: "percent"}).Error)
			identity, err := model.CodexMigrationSubjectDigest(account.SubjectRef)
			require.NoError(t, err)
			pkg := uuid.NewString()
			require.NoError(t, db.Create(&model.CodexMigrationAccount{Identity: identity, ChannelID: 1, PackageID: pkg}).Error)
			receipt := model.CodexMigrationReceiptChannel{Identity: identity, PackageID: pkg, ChannelID: 1, TargetAccountID: 17,
				AccountBinding: codexmigration.AccountReceiptBinding(pkg, 1, name), State: codexmigration.ReceiptTakenOver}
			require.NoError(t, db.Create(&receipt).Error)
			sql("INSERT INTO codex_migration_receipts VALUES ($1,1,17,'taken_over',$2)", pkg, fmt.Sprintf("%x", sha256.Sum256([]byte(name))))
			access := "test." + base64.RawURLEncoding.EncodeToString([]byte(`{"https://api.openai.com/auth":{"chatgpt_account_id":"synthetic-account"}}`)) + ".signature"
			body, err := common.Marshal(map[string]string{"access_token": access, "refresh_token": "new-session", "chatgpt_account_id": name,
				"expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "id_token": "private", "other": "preserved"})
			require.NoError(t, err)
			sql("INSERT INTO accounts VALUES (17,'active',true,'openai','oauth',$1)", string(body))
			var unbound model.CodexMigrationAccount
			require.NoError(t, db.First(&unbound).Error)
			if kind == "postgres" {
				require.Equal(t, strings.Repeat(" ", 64), unbound.IndependentDigest)
			} else {
				require.Empty(t, unbound.IndependentDigest)
			}
			require.False(t, unbound.HasIndependentCredential())
			require.NoError(t, transfer(ctx, source, db, 1, false))
			require.Error(t, transfer(ctx, source, db, 1, true), "live owner")
			sql("UPDATE accounts SET status='inactive',schedulable=false, rate_limit_reset_at=now()+interval '1 hour'")
			require.Error(t, transfer(ctx, source, db, 1, true), "upstream limit")
			sql("UPDATE accounts SET rate_limit_reset_at=NULL, credentials=jsonb_set(credentials,'{expires_at}','\"1\"')")
			require.Error(t, transfer(ctx, source, db, 1, true), "expired")
			sql("UPDATE accounts SET credentials=$1", string(body))
			sql("UPDATE codex_migration_receipts SET target_account_id=18")
			require.Error(t, transfer(ctx, source, db, 1, true), "mismatched target")
			sql("UPDATE codex_migration_receipts SET target_account_id=17")
			reset := now + 360000
			sql(`UPDATE accounts SET rate_limit_reset_at=to_timestamp($1)+interval '0.373942 seconds',
				extra=jsonb_build_object('codex_7d_used_percent',99,'codex_7d_window_minutes',10080,
					'codex_5h_used_percent',0,'codex_5h_window_minutes',300,
					'codex_usage_updated_at',$2::text,'codex_7d_reset_at',$3::text)`,
				float64(reset), time.Unix(now-3600, 0).UTC().Format(time.RFC3339), time.Unix(reset, 0).UTC().Format(time.RFC3339))
			require.Error(t, transfer(ctx, source, db, 1, true), "partial usage cannot explain a throttle")
			sql(`UPDATE accounts SET extra=jsonb_set(extra,'{codex_7d_used_percent}','100'), rate_limit_reset_at=rate_limit_reset_at+interval '1 second'`)
			require.Error(t, transfer(ctx, source, db, 1, true), "different reset")
			sql(`UPDATE accounts SET rate_limit_reset_at=rate_limit_reset_at-interval '1 second'`)
			require.NoError(t, transfer(ctx, source, db, 1, false))
			sql("ALTER TABLE accounts ADD CONSTRAINT keep_grant CHECK (credentials ? 'refresh_token')")
			require.Error(t, transfer(ctx, source, db, 1, true), "source isolation failure")
			var saved model.Channel
			require.NoError(t, db.First(&saved, 1).Error)
			require.Equal(t, "retired", saved.Key)
			var hold model.CodexMigrationAccount
			require.NoError(t, db.First(&hold).Error)
			require.Equal(t, unbound.IndependentDigest, hold.IndependentDigest)
			var count int64
			require.NoError(t, db.Model(&model.ChannelQuotaSnapshot{}).Where("source = ?", model.CodexHandoverQuotaSource).Count(&count).Error)
			require.Zero(t, count)
			sql("ALTER TABLE accounts DROP CONSTRAINT keep_grant")
			require.NoError(t, transfer(ctx, source, db, 1, true))
			require.Error(t, transfer(ctx, source, db, 1, true), "no replay")
			var isolated bool
			require.NoError(t, source.QueryRow(ctx, "SELECT NOT (credentials ?| array['refresh_token','access_token','id_token']) AND credentials->>'other'='preserved' FROM accounts").Scan(&isolated))
			require.True(t, isolated)
			require.NoError(t, db.First(&saved, 1).Error)
			var key service.CodexOAuthKey
			require.NoError(t, common.UnmarshalJsonStr(saved.Key, &key))
			require.Equal(t, "new-session", key.RefreshToken)
			require.Equal(t, access, key.AccessToken)
			require.NoError(t, db.First(&hold).Error)
			require.True(t, hold.IndependentUsageAllowed(db, 1, saved.Key))
			state, err := model.ReadCodexQuotaRouteState(ctx, db, account.SubjectRef, "", now)
			require.NoError(t, err)
			require.True(t, state.Blocked)
			require.Equal(t, reset, state.ResetAt)
			require.Equal(t, model.CodexHandoverQuotaSource, state.Source)
			previous := model.DB
			model.DB = db
			defer func() { model.DB = previous }()
			early := model.ChannelQuotaSnapshot{ChannelId: 1, SubjectRef: account.SubjectRef, IdentityQuality: account.Quality,
				CodexObservationQualified: true, CodexThresholdQualified: true, ObservedAt: now - 1, MetricType: "codex_rate_limit",
				WindowType: "weekly", WindowSeconds: 604800, ResetAt: now + 604799, Available: 100,
				Source: "codex_wham_usage_secondary", Status: "success", Unit: "percent"}
			require.NoError(t, db.Create(&early).Error)
			// Replace the old exhausted five-hour fixture with a healthy native window.
			short := early
			short.Id, short.Source, short.WindowType, short.WindowSeconds = 0, "codex_wham_usage_primary", "five_hour", 18000
			short.ObservedAt, short.ResetAt = now+1, now+18001
			require.NoError(t, db.Create(&short).Error)
			state, err = model.ReadCodexQuotaRouteState(ctx, db, account.SubjectRef, "", now+1)
			require.NoError(t, err)
			require.False(t, state.Blocked, "a verified new weekly window supersedes the imported reset")
			rows, err := model.ListChannelQuotaAggregateRows(ctx, now-3600, now, []int{1}, "codex_rate_limit", "weekly", "")
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, early.Source, rows[0].Source)
			require.Equal(t, 100.0, rows[0].Available)
			history, err := model.ListChannelQuotaAggregateRows(ctx, now-3600, now, []int{1}, "codex_rate_limit", "weekly", model.CodexHandoverQuotaSource)
			require.NoError(t, err)
			require.Len(t, history, 1)
			require.Equal(t, reset, history[0].ResetAt)
			require.NoError(t, db.Model(&early).Update("codex_threshold_qualified", false).Error)
			state, err = model.ReadCodexQuotaRouteState(ctx, db, account.SubjectRef, "", now+1)
			require.NoError(t, err)
			require.True(t, state.Blocked, "unqualified positive cannot override the imported reset")
			require.NoError(t, db.Model(&early).Updates(map[string]any{"codex_threshold_qualified": true, "reset_at": reset}).Error)
			state, err = model.ReadCodexQuotaRouteState(ctx, db, account.SubjectRef, "", now+1)
			require.NoError(t, err)
			require.True(t, state.Blocked, "no new window")
			require.NoError(t, db.Delete(&early).Error)
			require.NoError(t, db.Delete(&short).Error)
			state, err = model.ReadCodexQuotaRouteState(ctx, db, account.SubjectRef, "", reset)
			require.NoError(t, err)
			require.True(t, state.Blocked, "clock alone does not prove recovery")
			require.NoError(t, db.Create(&model.ChannelQuotaSnapshot{ChannelId: 1, SubjectRef: account.SubjectRef, IdentityQuality: account.Quality,
				CodexObservationQualified: true, ObservedAt: reset, MetricType: "codex_rate_limit", WindowType: "five_hour",
				WindowSeconds: 18000, ResetAt: reset + 18000, Available: 100, Source: "codex_wham_usage_primary", Status: "success", Unit: "percent"}).Error)
			state, err = model.ReadCodexQuotaRouteState(ctx, db, account.SubjectRef, "", reset)
			require.NoError(t, err)
			require.True(t, state.Blocked, "five-hour capacity cannot clear weekly exhaustion")
			require.NoError(t, db.Create(&model.ChannelQuotaSnapshot{ChannelId: 1, SubjectRef: account.SubjectRef, IdentityQuality: account.Quality,
				CodexObservationQualified: true, ObservedAt: reset, MetricType: "codex_rate_limit", WindowType: "weekly",
				WindowSeconds: 604800, ResetAt: reset + 604800, Available: 100, Source: "codex_wham_usage_secondary", Status: "success", Unit: "percent"}).Error)
			state, err = model.ReadCodexQuotaRouteState(ctx, db, account.SubjectRef, "", reset)
			require.NoError(t, err)
			require.False(t, state.Blocked)
			_, err = model.StartIndependentCodexOperation(ctx, db, identity, model.CodexMigrationRefresh, 1, "retired")
			require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
			op, err := model.StartIndependentCodexOperation(ctx, db, identity, model.CodexMigrationRefresh, 1, saved.Key)
			require.NoError(t, err)
			require.NoError(t, model.FinishCodexMigrationOperation(ctx, db, identity, op, true))
		})
	}
}
