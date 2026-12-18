// Command codex-return runs offline on the deployment host. It has no HTTP
// entry point. Both gateway processes must be drained and stopped for apply.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/glebarez/sqlite"
	"github.com/jackc/pgx/v5"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var denied = errors.New("handover refused")

func main() {
	if len(os.Args) != 3 || (os.Args[1] != "check" && os.Args[1] != "apply-offline") {
		fmt.Fprintln(os.Stderr, "usage: codex-return check|apply-offline CHANNEL_ID")
		os.Exit(2)
	}
	id, err := strconv.Atoi(os.Args[2])
	if err != nil || id < 1 || id > 3 || os.Getenv("MYAPI_CODEX_INDEPENDENT_CHANNELS") == "" {
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := run(ctx, id, os.Args[1] == "apply-offline"); err != nil {
		// Driver errors can include row contents. Emit only a fixed stage.
		fmt.Fprintln(os.Stderr, "handover stopped; reconcile both stores before retry")
		os.Exit(1)
	}
	fmt.Println(os.Args[1], id, "ok")
}

func destination(kind, dsn string) (*gorm.DB, error) {
	var driver gorm.Dialector
	if dsn == "" {
		return nil, denied
	}
	switch common.DatabaseType(kind) {
	case common.DatabaseTypeSQLite:
		if !strings.HasPrefix(dsn, "/") || strings.ContainsAny(dsn, "?#") {
			return nil, denied
		}
		driver = sqlite.Open("file:" + dsn + "?mode=rw&_pragma=busy_timeout(5000)")
	case common.DatabaseTypeMySQL:
		driver = mysql.Open(dsn)
	case common.DatabaseTypePostgreSQL:
		driver = postgres.Open(dsn)
	default:
		return nil, denied
	}
	common.SetDatabaseTypes(common.DatabaseType(kind), common.DatabaseType(kind))
	return gorm.Open(driver, &gorm.Config{Logger: logger.Discard})
}

func run(ctx context.Context, id int, apply bool) error {
	allowed := false
	for _, part := range strings.Split(os.Getenv("MYAPI_CODEX_INDEPENDENT_CHANNELS"), ",") {
		if strings.TrimSpace(part) == strconv.Itoa(id) {
			allowed = true
		}
	}
	if !allowed || os.Getenv("PGHOST") == "" || os.Getenv("PGDATABASE") == "" {
		return denied
	}
	db, err := destination(os.Getenv("RETURN_DB_KIND"), os.Getenv("RETURN_DB_DSN"))
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	source, err := pgx.Connect(ctx, "")
	if err != nil {
		return err
	}
	defer source.Close(ctx)
	return transfer(ctx, source, db, id, apply)
}

func transfer(ctx context.Context, source *pgx.Conn, db *gorm.DB, id int, apply bool) error {
	src, err := source.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return err
	}
	defer src.Rollback(context.Background())
	dst := db.WithContext(ctx).Begin()
	if dst.Error != nil {
		return dst.Error
	}
	defer dst.Rollback()
	// This single-purpose process has no workers. Reuse the credential gate,
	// quota identity resolver and model CAS within the same outer transaction.
	previous := model.DB
	model.DB = dst
	defer func() { model.DB = previous }()
	var ch model.Channel
	if err := dst.Where("id = ?", id).Take(&ch).Error; err != nil || ch.Type != constant.ChannelTypeCodex ||
		ch.Status != common.ChannelStatusEnabled || ch.ChannelInfo.IsMultiKey || strings.TrimRight(ch.GetBaseURL(), "/") != "https://chatgpt.com" {
		return denied
	}
	var holds []model.CodexMigrationAccount
	if err := dst.Where("channel_id = ? AND package_id <> ?", id, "").Find(&holds).Error; err != nil ||
		len(holds) != 1 || holds[0].HasIndependentCredential() {
		return denied
	}
	hold := holds[0]
	var receipt model.CodexMigrationReceiptChannel
	if err := dst.Where("package_id = ? AND channel_id = ? AND identity = ?", hold.PackageID, id, hold.Identity).Take(&receipt).Error; err != nil ||
		receipt.State != codexmigration.ReceiptTakenOver || receipt.TargetAccountID <= 0 {
		return denied
	}
	var pending int64
	if err := dst.Model(&model.CodexMigrationOperation{}).Where("identity = ?", hold.Identity).Count(&pending).Error; err != nil || pending != 0 {
		return denied
	}
	var quota model.ChannelQuotaSnapshot
	key, err := readSource(ctx, src, receipt, apply, &quota)
	if err != nil {
		return err
	}
	claimed, valid := service.ExtractCodexAccountIDFromJWT(key.AccessToken)
	if !valid || claimed != key.AccountID {
		return denied
	}
	ring, err := common.LoadChannelQuotaIdentityKeyring()
	if err != nil {
		return err
	}
	provider := "channel_type_" + strconv.Itoa(constant.ChannelTypeCodex)
	account, found, err := model.LookupChannelQuotaIdentity(ctx, dst, ring, provider, common.ChannelQuotaIdentityKindProviderAccount, []byte(claimed))
	if err != nil || !found || account.Quality != model.ChannelQuotaIdentityQualityProviderConfirmed {
		return denied
	}
	identity, err := model.CodexMigrationSubjectDigest(account.SubjectRef)
	if err != nil || identity != hold.Identity {
		return denied
	}
	old, found, err := model.LookupChannelQuotaIdentity(ctx, dst, ring, provider, common.ChannelQuotaIdentityKindCredential, []byte(ch.Key))
	if err != nil || !found || old.Quality != model.ChannelQuotaIdentityQualityCredentialScoped {
		return denied
	}
	subject, err := model.LookupTrustedChannelCredentialSubject(ctx, id, old.SubjectRef)
	if err != nil || subject != account.SubjectRef {
		return denied
	}
	raw, err := common.Marshal(key)
	if err != nil {
		return err
	}
	next, err := model.ResolveChannelQuotaIdentity(ctx, dst, ring, provider, common.ChannelQuotaIdentityKindCredential, raw)
	if err != nil || next.Quality != model.ChannelQuotaIdentityQualityCredentialScoped {
		return denied
	}
	err = model.WithChannelCredentialUpdateGate(ctx, id, func(gate context.Context) error {
		ok, err := model.UpdateIndependentCodexCredential(gate, id, ch.Key, string(raw), old.SubjectRef, next.SubjectRef, subject, model.CodexIndependentLogin)
		if err != nil || !ok {
			return denied
		}
		return nil
	})
	if err != nil {
		return err
	}
	if quota.ResetAt != 0 {
		quota.SubjectRef, quota.IdentityQuality = subject, account.Quality
		if err := model.RecordChannelQuotaSnapshotWithContext(ctx, &quota); err != nil {
			return err
		}
		state, err := model.ReadCodexQuotaRouteState(ctx, dst, subject, "", time.Now().Unix())
		if err != nil || !state.Blocked || state.ResetAt != quota.ResetAt {
			return denied
		}
	}
	if !apply {
		return nil // both transactions roll back
	}
	// Commit the source fence first. Ambiguous commits require offline
	// reconciliation, never a second refresh or an automatic restore.
	if err := isolateSource(ctx, src, receipt.TargetAccountID); err != nil {
		return err
	}
	if err := src.Commit(ctx); err != nil {
		return err
	}
	return dst.Commit().Error
}
