package model

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestNormalizeSQLiteDriverDSN(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantExact   string
		wantBase    string
		wantPragmas []string
		forbidKey   string
	}{
		{
			name:        "translates default legacy busy_timeout",
			input:       common.DefaultSQLitePath,
			wantBase:    "my-api.db",
			wantPragmas: []string{"busy_timeout(30000)", "journal_mode(WAL)"},
			forbidKey:   "_busy_timeout",
		},
		{
			name:        "preserves custom legacy busy_timeout value",
			input:       "one-api.db?_busy_timeout=15000",
			wantBase:    "one-api.db",
			wantPragmas: []string{"busy_timeout(15000)", "journal_mode(WAL)"},
			forbidKey:   "_busy_timeout",
		},
		{
			name:        "adds default pragmas to bare file path",
			input:       "/data/my-api.db",
			wantBase:    "/data/my-api.db",
			wantPragmas: []string{"busy_timeout(30000)", "journal_mode(WAL)"},
		},
		{
			name:        "preserves explicit driver pragmas without duplicating",
			input:       "/data/my-api.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(DELETE)",
			wantBase:    "/data/my-api.db",
			wantPragmas: []string{"busy_timeout(5000)", "journal_mode(DELETE)"},
		},
		{
			name:        "read-only URI skips WAL pragma",
			input:       "file:/data/my-api.db?mode=ro",
			wantBase:    "file:/data/my-api.db",
			wantPragmas: []string{"busy_timeout(30000)"},
		},
		{
			name:        "shared memory URI skips WAL pragma",
			input:       "file:memdb?mode=memory&cache=shared",
			wantBase:    "file:memdb",
			wantPragmas: []string{"busy_timeout(30000)"},
		},
		{
			name:      "bare in-memory DSN stays verbatim",
			input:     ":memory:",
			wantExact: ":memory:",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeSQLiteDriverDSN(tc.input)
			if tc.wantExact != "" {
				require.Equal(t, tc.wantExact, got)
				return
			}
			base, rawQuery, ok := strings.Cut(got, "?")
			require.True(t, ok, "expected query string in %q", got)
			assert.Equal(t, tc.wantBase, base)
			query, err := url.ParseQuery(rawQuery)
			require.NoError(t, err)
			if tc.forbidKey != "" {
				assert.False(t, query.Has(tc.forbidKey))
			}
			assert.ElementsMatch(t, tc.wantPragmas, query["_pragma"])
		})
	}
}

func TestChooseDBAppliesSQLiteBusyTimeoutWALAndPoolDefaults(t *testing.T) {
	previousPath := common.SQLitePath
	t.Cleanup(func() { common.SQLitePath = previousPath })

	dbFile := filepath.Join(t.TempDir(), "my-api.db")
	common.SQLitePath = dbFile + "?_busy_timeout=30000"
	t.Setenv("SQL_DSN", "")
	t.Setenv("SQL_MAX_OPEN_CONNS", "")
	t.Setenv("SQL_MAX_IDLE_CONNS", "")
	t.Setenv("SQL_MAX_LIFETIME", "")

	db, dbType, err := chooseDB("SQL_DSN", false)
	require.NoError(t, err)
	require.Equal(t, common.DatabaseTypeSQLite, dbType)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })

	configureDatabasePool(sqlDB, dbType)

	var busyTimeout int
	require.NoError(t, db.Raw("PRAGMA busy_timeout").Scan(&busyTimeout).Error)
	assert.Equal(t, 30000, busyTimeout)

	var journalMode string
	require.NoError(t, db.Raw("PRAGMA journal_mode").Scan(&journalMode).Error)
	assert.Equal(t, "wal", strings.ToLower(journalMode))

	assert.Equal(t, 1, sqlDB.Stats().MaxOpenConnections)

	t.Setenv("SQL_MAX_OPEN_CONNS", "4")
	configureDatabasePool(sqlDB, dbType)
	assert.Equal(t, 4, sqlDB.Stats().MaxOpenConnections)
}

func TestSQLiteNormalizedConnectionHandlesConcurrentWritesWithoutBusy(t *testing.T) {
	previousPath := common.SQLitePath
	t.Cleanup(func() { common.SQLitePath = previousPath })

	dbFile := filepath.Join(t.TempDir(), "concurrent.db")
	common.SQLitePath = dbFile + "?_busy_timeout=30000"
	t.Setenv("SQL_DSN", "")
	t.Setenv("SQL_MAX_OPEN_CONNS", "")
	t.Setenv("SQL_MAX_IDLE_CONNS", "")
	t.Setenv("SQL_MAX_LIFETIME", "")

	db, dbType, err := chooseDB("SQL_DSN", false)
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	configureDatabasePool(sqlDB, dbType)

	require.NoError(t, db.Exec("CREATE TABLE lock_counter (id INTEGER PRIMARY KEY, count INTEGER NOT NULL)").Error)
	require.NoError(t, db.Exec("INSERT INTO lock_counter (id, count) VALUES (1, 0)").Error)

	const workers = 8
	const iterations = 3
	errCh := make(chan error, workers*iterations)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				txErr := db.Transaction(func(tx *gorm.DB) error {
					var current int
					if err := tx.Raw("SELECT count FROM lock_counter WHERE id = 1").Scan(&current).Error; err != nil {
						return err
					}
					return tx.Exec("UPDATE lock_counter SET count = ? WHERE id = 1", current+1).Error
				})
				if txErr != nil {
					errCh <- txErr
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for txErr := range errCh {
		require.NoError(t, txErr)
	}

	// Verify real PRAGMA busy_timeout waits cleanly for a brief external writer
	// instead of returning SQLITE_BUSY immediately.
	externalDB, err := sql.Open(sqlite.DriverName, dbFile)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, externalDB.Close()) })

	extTx, err := externalDB.Begin()
	require.NoError(t, err)
	_, err = extTx.Exec("UPDATE lock_counter SET count = count + 1 WHERE id = 1")
	require.NoError(t, err)

	releaseDone := make(chan error, 1)
	go func() {
		time.Sleep(50 * time.Millisecond)
		releaseDone <- extTx.Commit()
	}()

	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return tx.Exec("UPDATE lock_counter SET count = count + 1 WHERE id = 1").Error
	}))
	require.NoError(t, <-releaseDone)

	var finalCount int
	require.NoError(t, db.Raw("SELECT count FROM lock_counter WHERE id = 1").Scan(&finalCount).Error)
	assert.Equal(t, workers*iterations+2, finalCount)
}

func TestNormalizeSQLiteReadOnlyDriverDSN(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantOK      bool
		wantBase    string
		wantPragmas []string
	}{
		{
			name:        "file path converts busy timeout and enforces query_only",
			input:       "/data/my-api.db?_busy_timeout=15000",
			wantOK:      true,
			wantBase:    "/data/my-api.db",
			wantPragmas: []string{"busy_timeout(15000)", "query_only(ON)"},
		},
		{
			name:        "strips journal_mode pragma on read-only pool",
			input:       "/data/my-api.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)",
			wantOK:      true,
			wantBase:    "/data/my-api.db",
			wantPragmas: []string{"busy_timeout(5000)", "query_only(ON)"},
		},
		{
			name:   "bare memory skips read pool",
			input:  ":memory:",
			wantOK: false,
		},
		{
			name:   "shared memory URI skips read pool",
			input:  "file:memdb?mode=memory&cache=shared",
			wantOK: false,
		},
		{
			name:   "read-only URI skips duplicate read pool",
			input:  "file:/data/my-api.db?mode=ro",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := normalizeSQLiteReadOnlyDriverDSN(tc.input)
			require.Equal(t, tc.wantOK, ok)
			if !tc.wantOK {
				assert.Empty(t, got)
				return
			}
			base, rawQuery, hasQuery := strings.Cut(got, "?")
			require.True(t, hasQuery)
			assert.Equal(t, tc.wantBase, base)
			query, err := url.ParseQuery(rawQuery)
			require.NoError(t, err)
			assert.False(t, query.Has("_busy_timeout"))
			assert.ElementsMatch(t, tc.wantPragmas, query["_pragma"])
		})
	}
}

func TestSQLiteReadPoolAllowsConcurrentReadsWhileWriterHoldsTransaction(t *testing.T) {
	previousPath := common.SQLitePath
	previousDB := DB
	previousLogDB := LOG_DB
	t.Cleanup(func() {
		setSQLiteReadPool(true, nil, nil)
		setSQLiteReadPool(false, nil, nil)
		DB = previousDB
		LOG_DB = previousLogDB
		common.SQLitePath = previousPath
	})

	dbFile := filepath.Join(t.TempDir(), "wal-readpool.db")
	common.SQLitePath = dbFile + "?_busy_timeout=30000"
	t.Setenv("SQL_DSN", "")
	t.Setenv("SQL_MAX_OPEN_CONNS", "")
	t.Setenv("SQL_MAX_IDLE_CONNS", "")
	t.Setenv("SQLITE_READ_MAX_OPEN_CONNS", "4")
	t.Setenv("SQLITE_READ_MAX_IDLE_CONNS", "2")

	writerDB, dbType, err := chooseDB("SQL_DSN", false)
	require.NoError(t, err)
	require.Equal(t, common.DatabaseTypeSQLite, dbType)
	writerSQLDB, err := writerDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, writerSQLDB.Close()) })
	configureDatabasePool(writerSQLDB, dbType)
	require.Equal(t, 1, writerSQLDB.Stats().MaxOpenConnections)

	require.NoError(t, writerDB.Exec("CREATE TABLE read_pool_items (id INTEGER PRIMARY KEY, val INTEGER NOT NULL)").Error)
	require.NoError(t, writerDB.Exec("INSERT INTO read_pool_items (id, val) VALUES (1, 10)").Error)

	DB = writerDB
	LOG_DB = writerDB
	require.NoError(t, initSQLiteReadPool("SQL_DSN", false, DB))

	readerDB := ReadDB()
	require.NotSame(t, writerDB, readerDB)
	assert.Same(t, readerDB, LogReadDB())

	readerSQLDB, err := readerDB.DB()
	require.NoError(t, err)
	assert.Equal(t, 4, readerSQLDB.Stats().MaxOpenConnections)

	// Hold the sole writer connection inside an uncommitted write transaction.
	tx := writerDB.Begin()
	require.NoError(t, tx.Error)
	require.NoError(t, tx.Exec("UPDATE read_pool_items SET val = 42 WHERE id = 1").Error)

	// Concurrent reads on ReadDB must complete immediately without blocking on
	// the single writer connection and must observe the committed snapshot (10).
	const readers = 4
	done := make(chan int, readers)
	errCh := make(chan error, readers)
	for i := 0; i < readers; i++ {
		go func() {
			var v int
			if qErr := ReadDB().Raw("SELECT val FROM read_pool_items WHERE id = 1").Scan(&v).Error; qErr != nil {
				errCh <- qErr
				return
			}
			done <- v
		}()
	}
	for i := 0; i < readers; i++ {
		select {
		case qErr := <-errCh:
			require.NoError(t, qErr)
		case v := <-done:
			assert.Equal(t, 10, v)
		case <-time.After(2 * time.Second):
			t.Fatal("ReadDB blocked while writer held the single write connection")
		}
	}

	// Engine-level query_only(ON) must reject mutations on ReadDB.
	assert.Error(t, ReadDB().Exec("INSERT INTO read_pool_items (id, val) VALUES (2, 99)").Error)

	require.NoError(t, tx.Commit().Error)

	// Once committed, ReadDB immediately observes the new WAL state.
	var afterCommit int
	require.NoError(t, ReadDB().Raw("SELECT val FROM read_pool_items WHERE id = 1").Scan(&afterCommit).Error)
	assert.Equal(t, 42, afterCommit)
}

func TestReadDBFallsBackWhenTestReplacesGlobalDB(t *testing.T) {
	previousPath := common.SQLitePath
	previousDB := DB
	t.Cleanup(func() {
		setSQLiteReadPool(false, nil, nil)
		DB = previousDB
		common.SQLitePath = previousPath
	})

	dbFile := filepath.Join(t.TempDir(), "owner-check.db")
	common.SQLitePath = dbFile
	t.Setenv("SQL_DSN", "")
	t.Setenv("SQLITE_READ_MAX_OPEN_CONNS", "4")

	primaryDB, _, err := chooseDB("SQL_DSN", false)
	require.NoError(t, err)
	primarySQLDB, err := primaryDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, primarySQLDB.Close()) })

	DB = primaryDB
	require.NoError(t, initSQLiteReadPool("SQL_DSN", false, DB))
	require.NotSame(t, primaryDB, ReadDB())

	replacementDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	replacementSQLDB, err := replacementDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, replacementSQLDB.Close()) })

	DB = replacementDB
	assert.Same(t, replacementDB, ReadDB())
}
