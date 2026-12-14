package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	taskdto "github.com/ForceMind/MyAPI/dto"
	"github.com/ForceMind/MyAPI/middleware"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/relay"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/ForceMind/MyAPI/service"
	"github.com/ForceMind/MyAPI/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelayTaskLegacyRetriesAndRetainsOnlyUncertainReservations(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		wantCalls  int32
		wantStatus int
		wantCode   string
		wantState  string
	}{
		{"disconnect after reading POST", 0, 1, http.StatusBadGateway, relay.TaskSubmissionOutcomeUnknownCode, model.LegacyUsageUnknown},
		{"unverified upstream 502", http.StatusBadGateway, 1, http.StatusBadGateway, relay.TaskSubmissionOutcomeUnknownCode, model.LegacyUsageUnknown},
		{"unusable upstream 200", http.StatusOK, 1, http.StatusBadGateway, relay.TaskSubmissionOutcomeUnknownCode, model.LegacyUsageUnknown},
		{"explicit rate limit", http.StatusTooManyRequests, 2, http.StatusTooManyRequests, "fail_to_fetch_task", model.LegacyUsageRefunded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupDurableRelayTestDB(t)
			require.NoError(t, db.AutoMigrate(&model.Ability{}, &model.LegacyUsageReservation{}, &model.AccountQuotaRefundFact{}))
			require.NoError(t, db.Model(&model.QuotaWriterEpoch{}).Where("id = ?", 1).
				Update("mode", string(model.QuotaWriterModeLegacy)).Error)

			oldRetryTimes := common.RetryTimes
			oldRecoveryEnabled := common.TaskRecoveryNewSubmissionsEnabled
			oldRedis, oldMemoryCache, oldBatch := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled
			oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
			oldPrices, oldGroupRatios := ratio_setting.ModelPrice2JSONString(), ratio_setting.GroupRatio2JSONString()
			t.Cleanup(func() {
				common.RetryTimes = oldRetryTimes
				common.TaskRecoveryNewSubmissionsEnabled = oldRecoveryEnabled
				common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled = oldRedis, oldMemoryCache, oldBatch
				common.SetDatabaseTypes(oldMainType, oldLogType)
				model.InitColumnNamesForTest()
				require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrices))
				require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroupRatios))
			})
			common.RetryTimes = 1
			common.TaskRecoveryNewSubmissionsEnabled = true // No idempotency header still takes the legacy path.
			common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled = false, false, false
			common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
			model.InitColumnNamesForTest()
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"kling":0.05}`))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))

			const startQuota int64 = 500000
			user := model.User{Username: "legacy-task", Status: common.UserStatusEnabled, Quota: startQuota}
			require.NoError(t, db.Create(&user).Error)
			token := model.Token{UserId: user.Id, Key: "legacy-task-fixture", Status: common.TokenStatusEnabled, RemainQuota: startQuota, ExpiredTime: -1}
			require.NoError(t, db.Create(&token).Error)

			var sent atomic.Int32
			var disconnected atomic.Bool
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				read, err := io.Copy(io.Discard, req.Body)
				if req.Method != http.MethodPost || err != nil || read <= 0 {
					http.Error(w, "invalid test request", http.StatusBadRequest)
					return
				}
				sent.Add(1)
				if tc.status == 0 {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err == nil {
						disconnected.Store(true)
						_ = conn.Close()
						return
					}
					http.Error(w, "test hijack failed", http.StatusInternalServerError)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, "not a task response")
			}))
			t.Cleanup(upstream.Close)
			t.Cleanup(service.SetHttpClientForTest(upstream.Client()))

			channel := model.Channel{
				Type: constant.ChannelTypeKling, Name: "synthetic task upstream", Key: "sk-synthetic-upstream",
				BaseURL: common.GetPointer(upstream.URL), Status: common.ChannelStatusEnabled, Group: "default",
				Models: "kling", AutoBan: common.GetPointer(0),
			}
			require.NoError(t, db.Create(&channel).Error)
			require.NoError(t, db.Create(&model.Ability{
				Group: "default", Model: "kling", ChannelId: channel.Id, Enabled: true, Weight: 1,
			}).Error)

			const requestID = "legacy-task-dispatch"
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"kling","prompt":"fixture"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(common.RequestIdKey, requestID)
			common.SetContextKey(c, constant.ContextKeyUserId, user.Id)
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			common.SetContextKey(c, constant.ContextKeyTokenId, token.Id)
			common.SetContextKey(c, constant.ContextKeyTokenCredentialVersion, token.CredentialVersion)
			common.SetContextKey(c, constant.ContextKeyTokenKey, token.Key)
			common.SetContextKey(c, constant.ContextKeyTokenGroup, "default")
			common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{BillingPreference: "wallet_only"})
			require.Nil(t, middleware.SetupContextForSelectedChannel(c, &channel, "kling"))

			RelayTask(c)

			require.Equal(t, tc.wantStatus, recorder.Code, recorder.Body.String())
			var taskErr taskdto.TaskError
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &taskErr))
			assert.Equal(t, tc.wantCode, taskErr.Code)
			assert.Equal(t, tc.wantCalls, sent.Load())
			assert.Equal(t, tc.status == 0, disconnected.Load())

			var reservation model.LegacyUsageReservation
			require.NoError(t, db.First(&reservation, "request_id = ?", requestID).Error)
			assert.Equal(t, tc.wantState, reservation.State)
			assert.Nil(t, reservation.ActualQuota)
			expectedReserve := int64(common.QuotaFromFloat(0.05 * common.QuotaPerUnit))
			assert.Equal(t, expectedReserve, reservation.ReservedQuota)
			assert.Equal(t, expectedReserve, reservation.TokenReservedQuota)
			require.NoError(t, db.First(&user, user.Id).Error)
			require.NoError(t, db.First(&token, token.Id).Error)

			var refundCount, taskCount int64
			require.NoError(t, db.Model(&model.AccountQuotaRefundFact{}).Where("request_id = ?", requestID).Count(&refundCount).Error)
			require.NoError(t, db.Model(&model.Task{}).Count(&taskCount).Error)
			assert.Zero(t, taskCount)
			if tc.wantState == model.LegacyUsageUnknown {
				assert.Equal(t, "missing", reservation.Reason)
				assert.Zero(t, refundCount)
				assert.Equal(t, startQuota-expectedReserve, user.Quota)
				assert.Equal(t, startQuota-expectedReserve, token.RemainQuota)
			} else {
				assert.EqualValues(t, 1, refundCount)
				assert.Equal(t, startQuota, user.Quota)
				assert.Equal(t, startQuota, token.RemainQuota)
			}
		})
	}
}
