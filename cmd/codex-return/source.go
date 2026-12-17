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
func readSource(ctx context.Context, src pgx.Tx, r model.CodexMigrationReceiptChannel, apply bool) (*service.CodexOAuthKey, error) {
	var key service.CodexOAuthKey
	var digest, expiry, status string
	var scheduled bool
	err := src.QueryRow(ctx, `SELECT r.identity_sha256, a.status, a.schedulable,
		a.credentials->>'chatgpt_account_id', a.credentials->>'access_token',
		a.credentials->>'refresh_token', a.credentials->>'expires_at'
		FROM accounts a JOIN codex_migration_receipts r ON r.target_account_id=a.id
		WHERE a.id=$1 AND r.package_id=$2 AND r.channel_id=$3 AND r.state='taken_over'
		AND a.platform='openai' AND a.type='oauth' AND a.deleted_at IS NULL
		AND (a.expires_at IS NULL OR a.expires_at>now())
		AND (a.rate_limit_reset_at IS NULL OR a.rate_limit_reset_at<=now())
		AND (SELECT count(*) FROM codex_migration_receipts WHERE target_account_id=a.id AND state='taken_over')=1
		AND NOT EXISTS (SELECT 1 FROM accounts b WHERE b.id<>a.id AND b.deleted_at IS NULL
			AND (b.credentials->>'chatgpt_account_id'=a.credentials->>'chatgpt_account_id'
			OR b.credentials->>'refresh_token'=a.credentials->>'refresh_token'))
		FOR UPDATE OF a, r`, r.TargetAccountID, r.PackageID, r.ChannelID).
		Scan(&digest, &status, &scheduled, &key.AccountID, &key.AccessToken, &key.RefreshToken, &expiry)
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
