package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/jackc/pgx/v5"
)

// This connection is exclusively to sub2api's PostgreSQL repository, not
// the MyAPI database. Never forward a credential via CLI, files or logs.
func readSource(ctx context.Context, src pgx.Tx, r model.CodexMigrationReceiptChannel, apply bool, quota *model.ChannelQuotaSnapshot) (*service.CodexOAuthKey, error) {
	var key service.CodexOAuthKey
	var digest, expiry, status string
	var scheduled bool
	var limited *time.Time
	var observed, reset string
	var weekly bool
	err := src.QueryRow(ctx, `SELECT r.identity_sha256, a.status, a.schedulable,
		a.credentials->>'chatgpt_account_id', a.credentials->>'access_token',
		a.credentials->>'refresh_token', a.credentials->>'expires_at', a.rate_limit_reset_at,
		COALESCE(a.extra->>'codex_usage_updated_at',''), COALESCE(a.extra->>'codex_7d_reset_at',''),
		COALESCE(a.extra->'codex_7d_used_percent'='100'::jsonb
			AND a.extra->'codex_7d_window_minutes'='10080'::jsonb
			AND a.extra->'codex_5h_window_minutes'='300'::jsonb
			AND jsonb_typeof(a.extra->'codex_5h_used_percent')='number'
			AND a.extra->'codex_5h_used_percent'>='0'::jsonb
			AND a.extra->'codex_5h_used_percent'<'100'::jsonb,false)
		FROM accounts a JOIN codex_migration_receipts r ON r.target_account_id=a.id
		WHERE a.id=$1 AND r.package_id=$2 AND r.channel_id=$3 AND r.state='taken_over'
		AND a.platform='openai' AND a.type='oauth' AND a.deleted_at IS NULL
		AND (a.expires_at IS NULL OR a.expires_at>now())
		AND (a.overload_until IS NULL OR a.overload_until<=now())
		AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until<=now())
		AND (SELECT count(*) FROM codex_migration_receipts WHERE target_account_id=a.id AND state='taken_over')=1
		AND NOT EXISTS (SELECT 1 FROM accounts b WHERE b.id<>a.id AND b.deleted_at IS NULL
			AND (b.credentials->>'chatgpt_account_id'=a.credentials->>'chatgpt_account_id'
			OR b.credentials->>'refresh_token'=a.credentials->>'refresh_token'))
		FOR UPDATE OF a, r`, r.TargetAccountID, r.PackageID, r.ChannelID).
		Scan(&digest, &status, &scheduled, &key.AccountID, &key.AccessToken, &key.RefreshToken, &expiry, &limited, &observed, &reset, &weekly)
	if err != nil || (status != "active" && status != "inactive") || apply && (scheduled || status != "inactive") ||
		key.AccountID == "" || strings.TrimSpace(key.RefreshToken) == "" || strings.TrimSpace(key.AccessToken) == "" ||
		digest != fmt.Sprintf("%x", sha256.Sum256([]byte(key.AccountID))) ||
		r.AccountBinding != codexmigration.AccountReceiptBinding(r.PackageID, r.ChannelID, key.AccountID) {
		return nil, denied
	}
	expires, err := time.Parse(time.RFC3339, expiry)
	if err != nil {
		seconds, err := strconv.ParseInt(expiry, 10, 64)
		if err != nil || seconds < 1 || seconds > 253402300799 {
			return nil, denied
		}
		expires = time.Unix(seconds, 0)
	}
	if !expires.After(time.Now()) {
		return nil, denied
	}
	key.Expired = expires.UTC().Format(time.RFC3339)
	key.Type = "codex"
	// sub2api stores both burst throttles and subscription exhaustion in
	// rate_limit_reset_at. Only a matching exhausted weekly window is transferable.
	now := time.Now()
	if limited != nil && limited.After(now) {
		at, atErr := time.Parse(time.RFC3339Nano, observed)
		end, endErr := time.Parse(time.RFC3339Nano, reset)
		if !weekly || atErr != nil || endErr != nil || at.After(now) || !end.After(now) ||
			end.Sub(at) > 7*24*time.Hour || end.Unix() != limited.Unix() {
			return nil, denied
		}
		full := 100.0
		*quota = model.ChannelQuotaSnapshot{
			ChannelId: r.ChannelID, ObservedAt: at.Unix(), ResetAt: end.Unix(),
			WindowType: "weekly", WindowSeconds: 604800, MetricType: "codex_rate_limit",
			Unit: "percent", Used: &full, Total: &full, Status: "success", Source: model.CodexHandoverQuotaSource,
		}
	}
	return &key, nil
}

func isolateSource(ctx context.Context, src pgx.Tx, id int64) error {
	var isolated bool
	err := src.QueryRow(ctx, `UPDATE accounts SET
		credentials=credentials-'access_token'-'refresh_token'-'id_token', updated_at=now()
		WHERE id=$1 AND status='inactive' AND NOT schedulable
		RETURNING NOT (credentials ?| array['access_token','refresh_token','id_token'])`, id).Scan(&isolated)
	if err != nil || !isolated {
		return denied
	}
	return nil
}
