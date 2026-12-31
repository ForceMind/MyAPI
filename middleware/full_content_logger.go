package middleware

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/ForceMind/MyAPI/common"

	"github.com/gin-gonic/gin"
)

const (
	fullContentLogEnabledEnv        = "FULL_CONTENT_LOG_ENABLED"
	fullContentLogDirEnv            = "FULL_CONTENT_LOG_DIR"
	fullContentLogMaxMBEnv          = "FULL_CONTENT_LOG_MAX_MB"
	fullContentLogMaxFilesEnv       = "FULL_CONTENT_LOG_MAX_FILES"
	defaultFullContentLogMB         = 100
	defaultFullContentLogQueueSize  = 2048
	defaultFullContentLogBufferSize = 64 << 10
	defaultFullContentLogMaxQueued  = 64 << 20
	fullContentLogDropLogInterval   = 5 * time.Second
)

type fullContentLogEntry struct {
	DispatchTiming *common.DispatchDurations `json:"dispatch_timing,omitempty"`

	ModelAudit  *common.ModelAudit  `json:"model_audit,omitempty"`
	Timestamp   string              `json:"timestamp"`
	RequestID   string              `json:"request_id"`
	Phase       string              `json:"phase"`
	Sequence    int64               `json:"sequence,omitempty"`
	Method      string              `json:"method"`
	Path        string              `json:"path"`
	ContentType string              `json:"content_type,omitempty"`
	Encoding    string              `json:"encoding,omitempty"`
	Body        string              `json:"body,omitempty"`
	BodyBytes   int64               `json:"body_bytes,omitempty"`
	Status      int                 `json:"status,omitempty"`
	DurationMS  int64               `json:"duration_ms,omitempty"`
	UserID      int                 `json:"user_id,omitempty"`
	TokenID     int                 `json:"token_id,omitempty"`
	TokenName   string              `json:"token_name,omitempty"`
	ClientIP    string              `json:"client_ip,omitempty"`
	Headers     map[string][]string `json:"headers,omitempty"`
	Query       map[string][]string `json:"query,omitempty"`
	Error       string              `json:"error,omitempty"`
	ChannelID   int                 `json:"channel_id,omitempty"`
	Attempt     int64               `json:"upstream_attempt,omitempty"`
	Capture     string              `json:"capture_state,omitempty"`
}

type fullContentWriteJob struct {
	entry       fullContentLogEntry
	rawBody     []byte
	hasRawBody  bool
	redactJSON  bool
	queuedBytes int64
	onError     func()
	errorFlag   *atomic.Bool
	flushDone   chan error
	flushOnly   bool
	closeOnly   bool
	closeFile   string
}

type fullContentFileWriter struct {
	dir            string
	maxBytes       int64
	maxFiles       int
	queueSize      int
	maxQueuedBytes int64

	// Owned exclusively by the single background worker goroutine.
	file *os.File
	buf  *bufio.Writer
	size int64

	workerOnce    sync.Once
	workerStarted atomic.Bool
	queue         chan fullContentWriteJob
	queuedBytes   atomic.Int64
	lastDropLogNs atomic.Int64
	beforeWrite   func(phase string) // test hook; nil in production
}

type fullContentFileWriterConfig struct {
	dir      string
	maxBytes int64
	maxFiles int
}

type fullContentRequestIdentity struct {
	requestID string
	method    string
	path      string
	userID    int
	tokenID   int
	tokenName string
	clientIP  string
}

type fullContentResponseWriter struct {
	gin.ResponseWriter
	logWriter  *fullContentFileWriter
	startedAt  time.Time
	identity   fullContentRequestIdentity
	sequence   int64
	bodyBytes  int64
	writeError atomic.Bool
	omitBody   bool
}

var (
	fullContentLogLifecycleMu sync.RWMutex
	fullContentLogWriters     sync.Map
	fullContentLogWriterPool  sync.Map
)

func FullContentLogger() gin.HandlerFunc {
	if !fullContentLogEnabled() {
		return func(c *gin.Context) {
			c.Next()
		}
	}

	writer := getFullContentLogWriter()

	return func(c *gin.Context) {
		common.MarkChatDispatchStage(c, common.ChatDispatchRequestLog)
		startedAt := time.Now()
		identity := captureFullContentRequestIdentity(c)
		responseWriter := &fullContentResponseWriter{
			ResponseWriter: c.Writer,
			logWriter:      writer,
			startedAt:      startedAt,
			identity:       identity,
			omitBody:       c.GetString("playground_original_path") != "",
		}
		c.Writer = responseWriter
		if upstreamDiagnosticEnabled() && !responseWriter.omitBody {
			c.Set(common.UpstreamDiagnosticContextKey, &upstreamDiagnosticObserver{writer: writer, identity: identity})
		}

		requestEntry := newFullContentLogEntry(identity, "request")
		requestEntry.ContentType = c.GetHeader("Content-Type")
		requestEntry.Headers = redactFullContentLogValues(c.Request.Header)
		requestEntry.Query = redactFullContentLogValues(c.Request.URL.Query())
		var (
			requestRawBody []byte
			hasRequestBody bool
		)
		if c.Request.Body != nil {
			storage, err := common.GetBodyStorage(c)
			if err != nil {
				requestEntry.Error = err.Error()
			} else if body, err := storage.Bytes(); err != nil {
				requestEntry.Error = err.Error()
			} else {
				requestEntry.BodyBytes = int64(len(body))
				if responseWriter.omitBody {
					requestEntry.Encoding = "omitted_playground_content"
				} else {
					requestRawBody = append([]byte(nil), body...)
					hasRequestBody = true
				}

				// GetBodyStorage consumes and closes the original request body. Restore a
				// fresh reader so handlers that read c.Request.Body directly still work.
				reader, replayErr := storage.NewReader()
				if replayErr != nil {
					requestEntry.Error = replayErr.Error()
				} else {
					c.Request.Body = reader
					c.Request.GetBody = storage.NewReader
					c.Request.ContentLength = storage.Size()
					defer reader.Close()
				}
			}
		}
		writer.enqueueAsync(fullContentWriteJob{
			entry:      requestEntry,
			rawBody:    requestRawBody,
			hasRawBody: hasRequestBody,
			redactJSON: true,
		})

		c.Next()

		endEntry := newFullContentLogEntry(identity, "response_end")
		if !responseWriter.omitBody {
			endEntry.ModelAudit = common.ModelAuditSnapshot(c)
			endEntry.DispatchTiming = common.DispatchTimingSnapshot(c)
		}
		endEntry.Status = c.Writer.Status()
		endEntry.Headers = redactFullContentLogValues(c.Writer.Header())
		endEntry.Sequence = atomic.LoadInt64(&responseWriter.sequence)
		endEntry.BodyBytes = atomic.LoadInt64(&responseWriter.bodyBytes)
		endEntry.DurationMS = time.Since(startedAt).Milliseconds()
		if err := writer.enqueueSync(fullContentWriteJob{
			entry:     endEntry,
			errorFlag: &responseWriter.writeError,
		}); err != nil {
			common.SysError(fmt.Sprintf("failed to write full content log: %v", err))
		}
	}
}

// getFullContentLogWriter returns one process-wide writer for each effective
// logging configuration. FullContentLogger is installed on several relay route
// groups; sharing the writer keeps rotation global and prevents one middleware
// instance from pruning a file that another instance still has open.
func getFullContentLogWriter() *fullContentFileWriter {
	config := fullContentFileWriterConfig{
		dir:      FullContentLogDirectory(),
		maxBytes: int64(fullContentLogEnvInt(fullContentLogMaxMBEnv, defaultFullContentLogMB)) << 20,
		maxFiles: fullContentLogEnvInt(fullContentLogMaxFilesEnv, 0),
	}
	candidate := &fullContentFileWriter{
		dir:            config.dir,
		maxBytes:       config.maxBytes,
		maxFiles:       config.maxFiles,
		queueSize:      defaultFullContentLogQueueSize,
		maxQueuedBytes: defaultFullContentLogMaxQueued,
	}
	actual, _ := fullContentLogWriterPool.LoadOrStore(config, candidate)
	writer := actual.(*fullContentFileWriter)
	fullContentLogWriters.Store(writer, struct{}{})
	return writer
}

func (w *fullContentResponseWriter) Write(body []byte) (int, error) {
	n, err := w.ResponseWriter.Write(body)
	if n > 0 {
		w.logResponseChunk(body[:n])
	}
	return n, err
}

func (w *fullContentResponseWriter) WriteString(body string) (int, error) {
	n, err := w.ResponseWriter.WriteString(body)
	if n > 0 {
		w.logResponseChunk([]byte(body[:n]))
	}
	return n, err
}

func (w *fullContentResponseWriter) logResponseChunk(body []byte) {
	entry := newFullContentLogEntry(w.identity, "response_chunk")
	entry.Sequence = atomic.AddInt64(&w.sequence, 1)
	entry.Status = w.ResponseWriter.Status()
	entry.ContentType = w.ResponseWriter.Header().Get("Content-Type")
	entry.BodyBytes = int64(len(body))
	var (
		rawBody    []byte
		hasRawBody bool
	)
	if w.omitBody {
		entry.Encoding = "omitted_playground_content"
	} else {
		rawBody = append([]byte(nil), body...)
		hasRawBody = true
	}
	atomic.AddInt64(&w.bodyBytes, int64(len(body)))
	w.logWriter.enqueueAsync(fullContentWriteJob{
		entry:      entry,
		rawBody:    rawBody,
		hasRawBody: hasRawBody,
		redactJSON: false,
		onError: func() {
			w.writeError.Store(true)
		},
	})
}

func captureFullContentRequestIdentity(c *gin.Context) fullContentRequestIdentity {
	path := c.Request.URL.Path
	if original := c.GetString("playground_original_path"); original != "" {
		path = original
	}
	return fullContentRequestIdentity{
		requestID: c.GetString(common.RequestIdKey),
		method:    c.Request.Method,
		path:      path,
		userID:    c.GetInt("id"),
		tokenID:   c.GetInt("token_id"),
		tokenName: c.GetString("token_name"),
		clientIP:  c.ClientIP(),
	}
}

func newFullContentLogEntry(identity fullContentRequestIdentity, phase string) fullContentLogEntry {
	return fullContentLogEntry{
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		RequestID: identity.requestID,
		Phase:     phase,
		Method:    identity.method,
		Path:      identity.path,
		UserID:    identity.userID,
		TokenID:   identity.tokenID,
		TokenName: identity.tokenName,
		ClientIP:  identity.clientIP,
	}
}

func writeFullContentLogEntry(writer *fullContentFileWriter, entry fullContentLogEntry) {
	if err := writer.write(entry); err != nil {
		common.SysError(fmt.Sprintf("failed to write full content log: %v", err))
	}
}

func (w *fullContentFileWriter) ensureWorker() {
	w.workerOnce.Do(func() {
		size := w.queueSize
		if size <= 0 {
			size = defaultFullContentLogQueueSize
		}
		w.queue = make(chan fullContentWriteJob, size)
		w.workerStarted.Store(true)
		go w.runWorker()
	})
}

func (w *fullContentFileWriter) maxQueuedLimit() int64 {
	if w.maxQueuedBytes > 0 {
		return w.maxQueuedBytes
	}
	return defaultFullContentLogMaxQueued
}

func (w *fullContentFileWriter) logDroppedEntry(reason string) {
	now := time.Now().UnixNano()
	last := w.lastDropLogNs.Load()
	if last == 0 || now-last >= int64(fullContentLogDropLogInterval) {
		if w.lastDropLogNs.CompareAndSwap(last, now) {
			common.SysError(fmt.Sprintf("full content log dropped entry (%s)", reason))
		}
	}
}

func (w *fullContentFileWriter) enqueueAsync(job fullContentWriteJob) bool {
	w.ensureWorker()
	payloadBytes := int64(len(job.rawBody))
	if payloadBytes > 0 {
		next := w.queuedBytes.Add(payloadBytes)
		if next > w.maxQueuedLimit() {
			w.queuedBytes.Add(-payloadBytes)
			if job.onError != nil {
				job.onError()
			}
			w.logDroppedEntry("memory budget exceeded")
			return false
		}
		job.queuedBytes = payloadBytes
	}

	fullContentLogLifecycleMu.RLock()
	select {
	case w.queue <- job:
		fullContentLogLifecycleMu.RUnlock()
		return true
	default:
		fullContentLogLifecycleMu.RUnlock()
		if job.queuedBytes > 0 {
			w.queuedBytes.Add(-job.queuedBytes)
		}
		if job.onError != nil {
			job.onError()
		}
		w.logDroppedEntry("queue full")
		return false
	}
}

func (w *fullContentFileWriter) enqueueSync(job fullContentWriteJob) error {
	w.ensureWorker()
	done := make(chan error, 1)
	job.flushDone = done

	fullContentLogLifecycleMu.RLock()
	w.queue <- job
	fullContentLogLifecycleMu.RUnlock()

	return <-done
}

func (w *fullContentFileWriter) write(entry fullContentLogEntry) error {
	return w.enqueueSync(fullContentWriteJob{entry: entry})
}

func (w *fullContentFileWriter) flush() error {
	if !w.workerStarted.Load() {
		return nil
	}
	return w.enqueueSync(fullContentWriteJob{flushOnly: true})
}

func (w *fullContentFileWriter) closeMatchingFileLocked(filename string) {
	if !w.workerStarted.Load() {
		return
	}
	done := make(chan error, 1)
	w.queue <- fullContentWriteJob{
		closeOnly: true,
		closeFile: filename,
		flushDone: done,
	}
	<-done
}

func (w *fullContentFileWriter) runWorker() {
	for job := range w.queue {
		if job.queuedBytes > 0 {
			w.queuedBytes.Add(-job.queuedBytes)
		}
		if job.closeOnly {
			err := w.closeFileInWorker(job.closeFile)
			if job.flushDone != nil {
				job.flushDone <- err
			}
			continue
		}
		if job.flushOnly {
			err := w.flushBufferInWorker()
			if job.flushDone != nil {
				job.flushDone <- err
			}
			continue
		}

		err := w.writeJobInWorker(job)
		if err != nil {
			if job.onError != nil {
				job.onError()
			}
			if job.flushDone == nil {
				common.SysError(fmt.Sprintf("failed to write full content log: %v", err))
			}
		}

		if job.flushDone != nil {
			flushErr := w.flushBufferInWorker()
			if err == nil {
				err = flushErr
			}
			job.flushDone <- err
		} else if len(w.queue) == 0 {
			if flushErr := w.flushBufferInWorker(); flushErr != nil {
				if job.onError != nil {
					job.onError()
				}
				common.SysError(fmt.Sprintf("failed to flush full content log: %v", flushErr))
			}
		}
	}
}

func (w *fullContentFileWriter) writeJobInWorker(job fullContentWriteJob) error {
	if w.beforeWrite != nil {
		w.beforeWrite(job.entry.Phase)
	}
	entry := job.entry
	if job.hasRawBody {
		entry.Body, entry.Encoding = encodeFullContentLogBody(entry.ContentType, job.rawBody, job.redactJSON)
	}
	if job.errorFlag != nil && job.errorFlag.Load() && entry.Error == "" {
		entry.Error = "one or more response chunks could not be written to the content log"
	}

	encoded, err := common.Marshal(entry)
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')

	if err := w.ensureFile(int64(len(encoded))); err != nil {
		return err
	}
	n, err := w.buf.Write(encoded)
	w.size += int64(n)
	return err
}

func (w *fullContentFileWriter) flushBufferInWorker() error {
	if w.buf == nil {
		return nil
	}
	return w.buf.Flush()
}

func (w *fullContentFileWriter) closeFileInWorker(filename string) error {
	if w.file == nil {
		return nil
	}
	if filename != "" && filepath.Base(w.file.Name()) != filename {
		return nil
	}
	flushErr := w.flushBufferInWorker()
	closeErr := w.file.Close()
	w.file = nil
	w.buf = nil
	w.size = 0
	if flushErr != nil {
		return flushErr
	}
	return closeErr
}

func (w *fullContentFileWriter) ensureFile(nextBytes int64) error {
	rotate := w.file == nil
	if !rotate && w.maxBytes > 0 && w.size > 0 && w.size+nextBytes > w.maxBytes {
		rotate = true
	}
	if !rotate {
		return nil
	}

	if w.file != nil {
		if err := w.closeFileInWorker(""); err != nil {
			return err
		}
	}

	if err := os.MkdirAll(w.dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(w.dir, 0700); err != nil {
		return err
	}

	filename := fmt.Sprintf("full-content-%s.jsonl", time.Now().UTC().Format("20060102T150405.000000000Z"))
	path := filepath.Join(w.dir, filename)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return err
	}
	w.file = file
	w.buf = bufio.NewWriterSize(file, defaultFullContentLogBufferSize)
	w.size = 0

	if w.maxFiles > 0 {
		w.removeExpiredFiles()
	}
	return nil
}

func (w *fullContentFileWriter) removeExpiredFiles() {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type().IsRegular() && strings.HasPrefix(name, "full-content-") && strings.HasSuffix(name, ".jsonl") {
			files = append(files, name)
		}
	}
	sort.Strings(files)
	for len(files) > w.maxFiles {
		_ = os.Remove(filepath.Join(w.dir, files[0]))
		files = files[1:]
	}
}

func fullContentLogEnabled() bool {
	enabled, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(fullContentLogEnabledEnv)))
	return err == nil && enabled
}

// FullContentLogEnabled reports whether complete relay content logging is on.
func FullContentLogEnabled() bool {
	return fullContentLogEnabled()
}

// FullContentLogDirectory returns the directory shared by the logger and the
// administrator log viewer.
func FullContentLogDirectory() string {
	logDir := strings.TrimSpace(os.Getenv(fullContentLogDirEnv))
	if logDir != "" {
		return filepath.Clean(logDir)
	}
	baseDir := "logs"
	if common.LogDir != nil && strings.TrimSpace(*common.LogDir) != "" {
		baseDir = strings.TrimSpace(*common.LogDir)
	}
	return filepath.Join(baseDir, "full-content")
}

// FullContentLogFilePath resolves a managed JSONL file without allowing path
// traversal or non-log files.
func FullContentLogFilePath(filename string) (string, error) {
	filename = strings.TrimSpace(filename)
	if filename == "" || filepath.Base(filename) != filename || !strings.HasPrefix(filename, "full-content-") || !strings.HasSuffix(filename, ".jsonl") {
		return "", fmt.Errorf("invalid full content log filename")
	}
	return filepath.Join(FullContentLogDirectory(), filename), nil
}

// DeleteFullContentLogFile safely closes a matching active writer before the
// file is removed. Future writes automatically open a new file.
func DeleteFullContentLogFile(filename string) (int64, error) {
	path, err := FullContentLogFilePath(filename)
	if err != nil {
		return 0, err
	}

	fullContentLogLifecycleMu.Lock()
	defer fullContentLogLifecycleMu.Unlock()
	closeFullContentLogWriters(filename)

	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("full content log is not a regular file")
	}
	if err := os.Remove(path); err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// DeleteAllFullContentLogFiles closes every active writer and removes all
// managed JSONL files while holding the lifecycle lock.
func DeleteAllFullContentLogFiles() (int, int64, error) {
	fullContentLogLifecycleMu.Lock()
	defer fullContentLogLifecycleMu.Unlock()
	closeFullContentLogWriters("")

	entries, err := os.ReadDir(FullContentLogDirectory())
	if os.IsNotExist(err) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}

	deleted := 0
	var freedBytes int64
	for _, entry := range entries {
		path, resolveErr := FullContentLogFilePath(entry.Name())
		if resolveErr != nil {
			continue
		}
		info, infoErr := os.Lstat(path)
		if infoErr != nil || !info.Mode().IsRegular() {
			continue
		}
		if removeErr := os.Remove(path); removeErr != nil {
			return deleted, freedBytes, removeErr
		}
		deleted++
		freedBytes += info.Size()
	}
	return deleted, freedBytes, nil
}

// FlushFullContentLogs flushes all active async full-content log writers.
// Call during graceful shutdown after HTTP draining finishes.
func FlushFullContentLogs() {
	fullContentLogWriters.Range(func(key, _ any) bool {
		writer, ok := key.(*fullContentFileWriter)
		if !ok {
			return true
		}
		if err := writer.flush(); err != nil {
			common.SysError(fmt.Sprintf("failed to flush full content log: %v", err))
		}
		return true
	})
}

func closeFullContentLogWriters(filename string) {
	fullContentLogWriters.Range(func(key, _ any) bool {
		writer, ok := key.(*fullContentFileWriter)
		if !ok {
			return true
		}
		writer.closeMatchingFileLocked(filename)
		return true
	})
}

func fullContentLogEnvInt(name string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return fallback
	}
	return parsed
}

func encodeFullContentLogBody(contentType string, body []byte, redactJSON bool) (string, string) {
	if redactJSON && (strings.Contains(strings.ToLower(contentType), "json") || looksLikeJSON(body)) {
		var value any
		if err := common.Unmarshal(body, &value); err == nil {
			redactFullContentLogSecrets(value)
			if encoded, err := common.Marshal(value); err == nil {
				return string(encoded), "json"
			}
		}
	}
	if utf8.Valid(body) {
		return string(body), "utf-8"
	}
	return base64.StdEncoding.EncodeToString(body), "base64"
}

func looksLikeJSON(body []byte) bool {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return false
	}
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}

func redactFullContentLogSecrets(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if isFullContentLogSecretKey(key) {
				typed[key] = "[REDACTED]"
				continue
			}
			redactFullContentLogSecrets(child)
		}
	case []any:
		for _, child := range typed {
			redactFullContentLogSecrets(child)
		}
	}
}

func isFullContentLogSecretKey(key string) bool {
	if isFullContentLogIdempotencyKey(key) {
		return true
	}
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(key), "-", "_"))
	switch normalized {
	case "api_key", "x_api_key", "key", "authorization", "proxy_authorization", "x_auth_token", "cookie", "set_cookie", "token", "access_token", "refresh_token", "id_token", "password", "secret", "client_secret", "session_secret", "jwt":
		return true
	default:
		return false
	}
}

func isFullContentLogIdempotencyKey(key string) bool {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(key), "-", "_"))
	return normalized == "idempotency_key" || normalized == "x_idempotency_key"
}

func redactFullContentLogValues(values map[string][]string) map[string][]string {
	if len(values) == 0 {
		return nil
	}
	redacted := make(map[string][]string, len(values))
	for key, entries := range values {
		if isFullContentLogSecretKey(key) {
			redacted[key] = []string{"[REDACTED]"}
			continue
		}
		redacted[key] = append([]string(nil), entries...)
	}
	return redacted
}
