package router

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/i18n"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/ForceMind/MyAPI/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaintenanceAdmissionControlRequiresOperationsSessionWhilePaused(t *testing.T) {
	require.NoError(t, i18n.Init())
	admission := service.NewMaintenanceAdmission()
	engine := gin.New()
	engine.Use(admitDuringMaintenance(admission))
	setAPIRouter(engine, admission)
	initial := admission.Status()
	paused, ok := admission.Pause(initial.Instance, initial.Generation, time.Minute)
	require.True(t, ok)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(method, "/api/operations/admission", nil))
		assert.Equal(t, http.StatusUnauthorized, response.Code)
		assert.NotContains(t, response.Body.String(), paused.Instance)
	}
	assert.Equal(t, paused, admission.Status())
}

func TestMaintenanceAdmissionDrainsChatAndKeepsSingleSettlement(t *testing.T) {
	const modelName = "synthetic-maintenance-model"
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	finishStream := func() { releaseOnce.Do(func() { close(release) }) }
	fixture := newCodexSessionHeadersFixture(t, modelName, false, false, "", func(f *codexSessionHeadersFixture) {
		f.handleUpstream = func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+`{"type":"response.created","response":{"id":"synthetic-maintenance","model":"synthetic-maintenance-model","created_at":1710000000}}`+"\n\n"+
				"data: "+`{"type":"response.output_text.delta","delta":"synthetic output"}`+"\n\n")
			w.(http.Flusher).Flush()
			close(started)
			select {
			case <-release:
				_, _ = io.WriteString(w, "data: "+`{"type":"response.completed","response":{"id":"synthetic-maintenance","model":"synthetic-maintenance-model","status":"completed","usage":{"input_tokens":20,"output_tokens":3,"total_tokens":23,"input_tokens_details":{"cached_tokens":8}}}}`+"\n\ndata: [DONE]\n\n")
			case <-r.Context().Done():
			}
			return true
		}
	})
	common.LogConsumeEnabled = true
	oldCache, oldCompletion := ratio_setting.CacheRatio2JSONString(), ratio_setting.CompletionRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(`{"synthetic-maintenance-model":0.5}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"synthetic-maintenance-model":2}`))
	t.Cleanup(func() {
		assert.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(oldCache))
		assert.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(oldCompletion))
	})
	admission := service.NewMaintenanceAdmission()
	engine := gin.New()
	engine.Use(admitDuringMaintenance(admission))
	engine.GET("/api/status", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	engine.POST("/v1/chat/completions", gin.WrapH(fixture.engine))
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	t.Cleanup(finishStream)
	var before model.Token
	require.NoError(t, model.DB.Where("key = ?", fixture.tokenKey).First(&before).Error)
	payload, err := common.Marshal(map[string]any{
		"model": modelName, "stream": true, "stream_options": map[string]bool{"include_usage": true},
		"messages": []map[string]string{{"role": "user", "content": "synthetic input"}},
	})
	require.NoError(t, err)
	const relayPath = "/v1/chat/completions"
	request := func() *http.Request {
		req, err := http.NewRequest(http.MethodPost, srv.URL+relayPath, bytes.NewReader(payload))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer sk-"+fixture.tokenKey)
		return req
	}
	probe := srv.Client()
	health, err := probe.Get(srv.URL + "/api/status")
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, health.StatusCode)
	require.NoError(t, health.Body.Close())
	streamRequest := request()
	streamClient := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 8 * time.Second}
	type streamResult struct {
		status int
		body   []byte
		err    error
	}
	streamFinished := make(chan streamResult, 1)
	go func() {
		res, err := streamClient.Do(streamRequest)
		if err != nil {
			streamFinished <- streamResult{err: err}
			return
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		streamFinished <- streamResult{status: res.StatusCode, body: body, err: err}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("fake upstream never received the admitted request")
	}
	initial := admission.Status()
	paused, ok := admission.Pause(initial.Instance, initial.Generation, time.Minute)
	require.True(t, ok)
	require.Equal(t, 1, paused.ActiveRequests)
	rejected := request()
	var reused atomic.Bool
	rejected = rejected.WithContext(httptrace.WithClientTrace(rejected.Context(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused.Store(info.Reused) },
	}))
	res, err := probe.Do(rejected)
	require.NoError(t, err)
	require.Equal(t, http.StatusServiceUnavailable, res.StatusCode)
	require.True(t, reused.Load(), "the rejected request reused a connection established before the pause")
	assert.Equal(t, "1", res.Header.Get("Retry-After"))
	assert.Equal(t, "no-store", res.Header.Get("Cache-Control"))
	require.NoError(t, res.Body.Close())
	require.EqualValues(t, 1, fixture.calls.Load())
	finishStream()
	select {
	case result := <-streamFinished:
		require.NoError(t, result.err)
		require.Equal(t, http.StatusOK, result.status, string(result.body))
		assert.Contains(t, string(result.body), "synthetic output")
		assert.Contains(t, string(result.body), "data: [DONE]")
	case <-time.After(8 * time.Second):
		t.Fatal("admitted stream did not finish")
	}
	require.Eventually(t, func() bool { return admission.Status().ActiveRequests == 0 }, time.Second, 5*time.Millisecond)
	var after model.Token
	require.NoError(t, model.DB.First(&after, before.Id).Error)
	assert.EqualValues(t, 22, before.RemainQuota-after.RemainQuota)
	assert.EqualValues(t, 22, after.UsedQuota-before.UsedQuota)
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.EqualValues(t, 22, logs[0].Quota)
	assert.EqualValues(t, 1, fixture.calls.Load())
	assert.Zero(t, fixture.external.Load())
}
