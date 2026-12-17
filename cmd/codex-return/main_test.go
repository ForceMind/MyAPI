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
				type text, credentials jsonb, updated_at timestamptz, deleted_at timestamptz, expires_at timestamptz, rate_limit_reset_at timestamptz)`)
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
			sql("ALTER TABLE accounts ADD CONSTRAINT keep_grant CHECK (credentials ? 'refresh_token')")
			require.Error(t, transfer(ctx, source, db, 1, true), "source isolation failure")
			var saved model.Channel
			require.NoError(t, db.First(&saved, 1).Error)
			require.Equal(t, "retired", saved.Key)
			var hold model.CodexMigrationAccount
			require.NoError(t, db.First(&hold).Error)
			require.Equal(t, unbound.IndependentDigest, hold.IndependentDigest)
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
			_, err = model.StartIndependentCodexOperation(ctx, db, identity, model.CodexMigrationRefresh, 1, "retired")
			require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
			op, err := model.StartIndependentCodexOperation(ctx, db, identity, model.CodexMigrationRefresh, 1, saved.Key)
			require.NoError(t, err)
			require.NoError(t, model.FinishCodexMigrationOperation(ctx, db, identity, op, true))
		})
	}
}
