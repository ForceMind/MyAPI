package middleware

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFullContentLoggerCapturesRequestAndStreamingResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logDir := t.TempDir()
	t.Setenv(fullContentLogEnabledEnv, "true")
	t.Setenv(fullContentLogDirEnv, logDir)
	t.Setenv(fullContentLogMaxMBEnv, "1")
	t.Setenv(fullContentLogMaxFilesEnv, "0")

	engine := gin.New()
	engine.Use(BodyStorageCleanup())
	group := engine.Group("/v1")
	group.Use(func(c *gin.Context) {
		c.Set(common.RequestIdKey, "request-123")
		c.Set("id", 7)
		c.Set("token_id", 9)
		c.Set("token_name", "integration-test")
		c.Next()
	})
	group.Use(FullContentLogger())

	var handlerBody string
	group.POST("/responses", func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		handlerBody = string(body)
		common.RecordModelDispatch(c, "public", "mapped", &common.CodexDispatch{ChannelID: 3, Binding: "reused", PrefixInjected: common.GetPointer(true)})
		common.ObserveResponseModel(c, "actual", "response.completed")
		c.Header("Content-Type", "text/event-stream")
		_, err = c.Writer.WriteString("data: first\n\n")
		require.NoError(t, err)
		c.Writer.Flush()
		_, err = c.Writer.Write([]byte("data: second\n\n"))
		require.NoError(t, err)
	})

	requestJSON := `{"messages":[{"role":"user","content":"hello"}],"api_key":"should-hide","nested":{"password":"also-hide","access_token":"access-hide","refresh_token":"refresh-hide","id_token":"identity-hide"}}`
	request := httptest.NewRequest(http.MethodPost, "/v1/responses?api_key=query-secret", strings.NewReader(requestJSON))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer header-secret")
	request.Header.Set("Cookie", "session=cookie-secret")
	request.Header.Set("User-Agent", "OpenClaw-AI/1.0")
	request.Header.Set("X-Request-Source", "openclaw")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, requestJSON, handlerBody, "logging must leave a replayable request body for downstream handlers")
	assert.Equal(t, "data: first\n\ndata: second\n\n", recorder.Body.String())

	files, err := filepath.Glob(filepath.Join(logDir, "full-content-*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 1)

	dirInfo, err := os.Stat(logDir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0700), dirInfo.Mode().Perm())
	fileInfo, err := os.Stat(files[0])
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), fileInfo.Mode().Perm())

	logBytes, err := os.ReadFile(files[0])
	require.NoError(t, err)
	logText := string(logBytes)
	assert.NotContains(t, logText, "should-hide")
	assert.NotContains(t, logText, "also-hide")
	assert.NotContains(t, logText, "access-hide")
	assert.NotContains(t, logText, "refresh-hide")
	assert.NotContains(t, logText, "identity-hide")
	assert.NotContains(t, logText, "header-secret")
	assert.NotContains(t, logText, "cookie-secret")
	assert.NotContains(t, logText, "query-secret")

	lines := strings.Split(strings.TrimSpace(logText), "\n")
	require.Len(t, lines, 4)
	entries := make([]fullContentLogEntry, 0, len(lines))
	for _, line := range lines {
		var entry fullContentLogEntry
		require.NoError(t, common.Unmarshal([]byte(line), &entry))
		entries = append(entries, entry)
	}

	requestEntry := entries[0]
	assert.Equal(t, "request", requestEntry.Phase)
	assert.Equal(t, "request-123", requestEntry.RequestID)
	assert.Equal(t, http.MethodPost, requestEntry.Method)
	assert.Equal(t, "/v1/responses", requestEntry.Path)
	assert.Equal(t, "json", requestEntry.Encoding)
	assert.Equal(t, int64(len(requestJSON)), requestEntry.BodyBytes)
	assert.Contains(t, requestEntry.Body, `"content":"hello"`)
	assert.Contains(t, requestEntry.Body, `"api_key":"[REDACTED]"`)
	assert.Contains(t, requestEntry.Body, `"password":"[REDACTED]"`)
	assert.Contains(t, requestEntry.Body, `"access_token":"[REDACTED]"`)
	assert.Contains(t, requestEntry.Body, `"refresh_token":"[REDACTED]"`)
	assert.Contains(t, requestEntry.Body, `"id_token":"[REDACTED]"`)
	assert.Equal(t, 7, requestEntry.UserID)
	assert.Equal(t, 9, requestEntry.TokenID)
	assert.Equal(t, "integration-test", requestEntry.TokenName)
	assert.Equal(t, []string{"OpenClaw-AI/1.0"}, requestEntry.Headers["User-Agent"])
	assert.Equal(t, []string{"openclaw"}, requestEntry.Headers["X-Request-Source"])
	assert.Equal(t, []string{"[REDACTED]"}, requestEntry.Headers["Authorization"])
	assert.Equal(t, []string{"[REDACTED]"}, requestEntry.Headers["Cookie"])
	assert.Equal(t, []string{"[REDACTED]"}, requestEntry.Query["api_key"])

	assert.Equal(t, "response_chunk", entries[1].Phase)
	assert.Equal(t, int64(1), entries[1].Sequence)
	assert.Equal(t, "data: first\n\n", entries[1].Body)
	assert.Equal(t, "response_chunk", entries[2].Phase)
	assert.Equal(t, int64(2), entries[2].Sequence)
	assert.Equal(t, "data: second\n\n", entries[2].Body)

	endEntry := entries[3]
	assert.Nil(t, requestEntry.ModelAudit)
	assert.Equal(t, &common.ModelAudit{Requested: "public", Sent: "mapped", Returned: "actual", Status: "mismatch", Codex: &common.CodexDispatch{ChannelID: 3, Binding: "reused", PrefixInjected: common.GetPointer(true)}}, endEntry.ModelAudit)
	assert.Equal(t, "response_end", endEntry.Phase)
	assert.Equal(t, http.StatusOK, endEntry.Status)
	assert.Equal(t, int64(2), endEntry.Sequence)
	assert.Equal(t, int64(len("data: first\n\ndata: second\n\n")), endEntry.BodyBytes)
	assert.Equal(t, []string{"text/event-stream"}, endEntry.Headers["Content-Type"])
}

func TestFullContentLoggerDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logDir := filepath.Join(t.TempDir(), "disabled")
	t.Setenv(fullContentLogEnabledEnv, "false")
	t.Setenv(fullContentLogDirEnv, logDir)

	engine := gin.New()
	engine.Use(FullContentLogger())
	engine.POST("/v1/responses", func(c *gin.Context) {
		c.String(http.StatusOK, "OK")
	})

	request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"input":"hello"}`))
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusOK, recorder.Code)
	_, err := os.Stat(logDir)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestFullContentLoggerReusesWriterForMatchingConfiguration(t *testing.T) {
	logDir := t.TempDir()
	t.Setenv(fullContentLogEnabledEnv, "true")
	t.Setenv(fullContentLogDirEnv, logDir)
	t.Setenv(fullContentLogMaxMBEnv, "7")
	t.Setenv(fullContentLogMaxFilesEnv, "3")

	first := getFullContentLogWriter()
	second := getFullContentLogWriter()

	assert.Same(t, first, second)
	assert.Equal(t, logDir, first.dir)
	assert.Equal(t, int64(7<<20), first.maxBytes)
	assert.Equal(t, 3, first.maxFiles)
}

func TestFullContentWriterRotationKeepsConfiguredFileLimit(t *testing.T) {
	writer := &fullContentFileWriter{
		dir:      t.TempDir(),
		maxBytes: 1,
		maxFiles: 2,
	}

	for sequence := int64(1); sequence <= 4; sequence++ {
		require.NoError(t, writer.write(fullContentLogEntry{
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
			RequestID: "rotation-test",
			Phase:     "response_chunk",
			Sequence:  sequence,
			Body:      "x",
		}))
	}

	files, err := filepath.Glob(filepath.Join(writer.dir, "full-content-*.jsonl"))
	require.NoError(t, err)
	assert.Len(t, files, 2)
}

func TestEncodeFullContentLogBodyUsesBase64ForBinaryData(t *testing.T) {
	body := []byte{0xff, 0x00, 0x01}
	encoded, encoding := encodeFullContentLogBody("application/octet-stream", body, false)

	assert.Equal(t, "base64", encoding)
	assert.Equal(t, base64.StdEncoding.EncodeToString(body), encoded)
}

func TestFullContentLogRedactsIdempotencyKeys(t *testing.T) {
	headerSecrets := map[string]string{
		"Idempotency-Key":   "header-hyphen-secret",
		"IDEMPOTENCY_KEY":   "header-underscore-secret",
		"X-Idempotency-Key": "header-alias-hyphen-secret",
		"X_IDEMPOTENCY_KEY": "header-alias-underscore-secret",
	}
	headers := map[string][]string{
		"X-Trace-ID": {"trace-123"},
	}
	for key, secret := range headerSecrets {
		headers[key] = []string{secret}
	}

	bodySecrets := []string{"body-hyphen-secret", "body-alias-secret"}
	body, encoding := encodeFullContentLogBody(
		"application/json",
		[]byte(`{"Idempotency-Key":"body-hyphen-secret","nested":{"x_idempotency_key":"body-alias-secret"},"operation":"create"}`),
		true,
	)
	entry := fullContentLogEntry{
		Phase:    "request",
		Headers:  redactFullContentLogValues(headers),
		Body:     body,
		Encoding: encoding,
	}
	encodedEntry, err := common.Marshal(entry)
	require.NoError(t, err)

	assert.Equal(t, "json", entry.Encoding)
	assert.Equal(t, []string{"trace-123"}, entry.Headers["X-Trace-ID"])
	for key, secret := range headerSecrets {
		assert.Equal(t, []string{"[REDACTED]"}, entry.Headers[key])
		assert.NotContains(t, string(encodedEntry), secret)
	}
	for _, secret := range bodySecrets {
		assert.NotContains(t, entry.Body, secret)
		assert.NotContains(t, string(encodedEntry), secret)
	}
	assert.Contains(t, entry.Body, `"Idempotency-Key":"[REDACTED]"`)
	assert.Contains(t, entry.Body, `"x_idempotency_key":"[REDACTED]"`)
	assert.Contains(t, entry.Body, `"operation":"create"`)
}

func TestEncodeFullContentLogBodyRedactsArraysWithoutMatchingApproximateKeys(t *testing.T) {
	body, encoding := encodeFullContentLogBody(
		"application/json",
		[]byte(`[{"idempotency_key":"array-secret"},{"X-Idempotency-Key":"alias-secret"},{"idempotency_key_hint":"keep-standard","x_idempotency_key_suffix":"keep-alias"}]`),
		true,
	)

	assert.Equal(t, "json", encoding)
	assert.NotContains(t, body, "array-secret")
	assert.NotContains(t, body, "alias-secret")
	assert.Contains(t, body, `"idempotency_key":"[REDACTED]"`)
	assert.Contains(t, body, `"X-Idempotency-Key":"[REDACTED]"`)
	assert.Contains(t, body, `"idempotency_key_hint":"keep-standard"`)
	assert.Contains(t, body, `"x_idempotency_key_suffix":"keep-alias"`)
}

func TestFullContentLoggerRedactsIdempotencyFieldsWithoutSuppressingUnrelatedContent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logDir := t.TempDir()
	t.Setenv(fullContentLogEnabledEnv, "true")
	t.Setenv(fullContentLogDirEnv, logDir)
	t.Setenv(fullContentLogMaxMBEnv, "1")
	t.Setenv(fullContentLogMaxFilesEnv, "0")

	const headerValue = "v"
	const visibleRequestValue = "request-visible-v"
	const visibleResponseValue = "response-visible-v"

	engine := gin.New()
	engine.Use(BodyStorageCleanup(), FullContentLogger())
	engine.POST("/v1/responses", func(c *gin.Context) {
		c.String(http.StatusOK, visibleResponseValue)
	})

	requestBody := `{"echo":"` + visibleRequestValue + `","idempotency_key":"body-key"}`
	request := httptest.NewRequest(http.MethodPost, "/v1/responses?echo="+visibleRequestValue, strings.NewReader(requestBody))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", headerValue)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, visibleResponseValue, recorder.Body.String())

	files, err := filepath.Glob(filepath.Join(logDir, "full-content-*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	logBytes, err := os.ReadFile(files[0])
	require.NoError(t, err)
	logText := string(logBytes)
	lines := strings.Split(strings.TrimSpace(logText), "\n")
	var requestEntry fullContentLogEntry
	var responseEntry fullContentLogEntry
	for _, line := range lines {
		var entry fullContentLogEntry
		require.NoError(t, common.Unmarshal([]byte(line), &entry))
		switch entry.Phase {
		case "request":
			requestEntry = entry
		case "response_chunk":
			responseEntry = entry
		}
	}

	assert.Contains(t, requestEntry.Body, visibleRequestValue)
	assert.Contains(t, requestEntry.Body, `"idempotency_key":"[REDACTED]"`)
	assert.Equal(t, []string{"[REDACTED]"}, requestEntry.Headers["Idempotency-Key"])
	assert.Equal(t, []string{visibleRequestValue}, requestEntry.Query["echo"])
	assert.Equal(t, visibleResponseValue, responseEntry.Body)
	assert.Equal(t, "utf-8", responseEntry.Encoding)
}

func TestDeleteFullContentLogFileRotatesActiveWriter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logDir := t.TempDir()
	t.Setenv(fullContentLogEnabledEnv, "true")
	t.Setenv(fullContentLogDirEnv, logDir)

	engine := gin.New()
	engine.Use(BodyStorageCleanup(), FullContentLogger())
	engine.POST("/v1/responses", func(c *gin.Context) {
		c.String(http.StatusOK, "OK")
	})

	request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"input":"first"}`))
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code)

	files, err := filepath.Glob(filepath.Join(logDir, "full-content-*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	deletedBytes, err := DeleteFullContentLogFile(filepath.Base(files[0]))
	require.NoError(t, err)
	assert.Positive(t, deletedBytes)
	_, err = os.Stat(files[0])
	assert.ErrorIs(t, err, os.ErrNotExist)

	request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"input":"second"}`))
	recorder = httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code)
	files, err = filepath.Glob(filepath.Join(logDir, "full-content-*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 1)
}

func TestFullContentLogFilePathRejectsTraversal(t *testing.T) {
	t.Setenv(fullContentLogDirEnv, t.TempDir())

	_, err := FullContentLogFilePath("../full-content-stolen.jsonl")
	assert.Error(t, err)
	_, err = FullContentLogFilePath("oneapi.log")
	assert.Error(t, err)
}

func TestFullContentLoggerDecouplesRequestAndChunkWritesFromHotPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logDir := t.TempDir()
	t.Setenv(fullContentLogEnabledEnv, "true")
	t.Setenv(fullContentLogDirEnv, logDir)
	t.Setenv(fullContentLogMaxMBEnv, "1")
	t.Setenv(fullContentLogMaxFilesEnv, "0")

	writer := getFullContentLogWriter()
	requestWriteStarted := make(chan struct{})
	releaseDiskWrite := make(chan struct{})
	writer.beforeWrite = func(phase string) {
		if phase == "request" {
			close(requestWriteStarted)
			<-releaseDiskWrite
		}
	}

	engine := gin.New()
	engine.Use(BodyStorageCleanup())
	group := engine.Group("/v1")
	group.Use(func(c *gin.Context) {
		c.Set(common.RequestIdKey, "async-req-1")
		c.Next()
	})
	group.Use(FullContentLogger())

	chunksWrittenBeforeDiskUnblock := false
	group.POST("/chat/completions", func(c *gin.Context) {
		select {
		case <-requestWriteStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("background writer did not start request entry")
		}
		c.Header("Content-Type", "text/event-stream")
		_, err := c.Writer.WriteString("data: chunk-1\n\n")
		require.NoError(t, err)
		c.Writer.Flush()
		_, err = c.Writer.Write([]byte("data: chunk-2\n\n"))
		require.NoError(t, err)
		chunksWrittenBeforeDiskUnblock = true
		// Unblock the disk writer after all SSE chunks have already been written
		// to the HTTP response without waiting on file I/O.
		close(releaseDiskWrite)
	})

	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-test","api_key":"secret-async-val"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.True(t, chunksWrittenBeforeDiskUnblock)
	assert.Equal(t, "data: chunk-1\n\ndata: chunk-2\n\n", recorder.Body.String())

	FlushFullContentLogs()
	files, err := filepath.Glob(filepath.Join(logDir, "full-content-*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	logBytes, err := os.ReadFile(files[0])
	require.NoError(t, err)
	logText := string(logBytes)
	assert.NotContains(t, logText, "secret-async-val")

	lines := strings.Split(strings.TrimSpace(logText), "\n")
	require.Len(t, lines, 4)
	phases := make([]string, 0, len(lines))
	for _, line := range lines {
		var entry fullContentLogEntry
		require.NoError(t, common.Unmarshal([]byte(line), &entry))
		phases = append(phases, entry.Phase)
	}
	assert.Equal(t, []string{"request", "response_chunk", "response_chunk", "response_end"}, phases)
}

func TestFullContentLoggerBackpressureDropsWithoutBlockingHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logDir := t.TempDir()
	t.Setenv(fullContentLogEnabledEnv, "true")
	t.Setenv(fullContentLogDirEnv, logDir)
	t.Setenv(fullContentLogMaxMBEnv, "1")
	t.Setenv(fullContentLogMaxFilesEnv, "0")

	writer := getFullContentLogWriter()
	writer.maxQueuedBytes = 16

	engine := gin.New()
	engine.Use(BodyStorageCleanup(), FullContentLogger())
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		c.String(http.StatusOK, "response-payload-exceeds-sixteen-bytes")
	})

	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"tiny"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "response-payload-exceeds-sixteen-bytes", recorder.Body.String())

	files, err := filepath.Glob(filepath.Join(logDir, "full-content-*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	logBytes, err := os.ReadFile(files[0])
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(logBytes)), "\n")
	require.NotEmpty(t, lines)
	var endEntry fullContentLogEntry
	require.NoError(t, common.Unmarshal([]byte(lines[len(lines)-1]), &endEntry))
	assert.Equal(t, "response_end", endEntry.Phase)
	assert.Equal(t, "one or more response chunks could not be written to the content log", endEntry.Error)
}
