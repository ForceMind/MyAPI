package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/relay/channel"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/ForceMind/MyAPI/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetrySafetyGuardsPrecedeChannelErrors(t *testing.T) {
	for _, name := range []string{"budget exhausted", "skip retry", "specific channel", "response started", "canceled"} {
		t.Run(name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			remaining := 1
			err := types.NewError(errors.New("fixture"), types.ErrorCodeChannelInvalidKey)
			switch name {
			case "budget exhausted":
				remaining = 0
			case "skip retry":
				err = types.NewError(errors.New("fixture"), types.ErrorCodeChannelInvalidKey, types.ErrOptionWithSkipRetry())
			case "specific channel":
				c.Set("specific_channel_id", 1)
			case "response started":
				c.Writer.WriteString("data: fixture\n\n")
			case "canceled":
				ctx, cancel := context.WithCancel(c.Request.Context())
				cancel()
				c.Request = c.Request.WithContext(ctx)
			}
			assert.False(t, shouldRetry(c, err, remaining))
		})
	}
}

func TestGeminiRefusalCannotSelectAnotherUpstream(t *testing.T) {
	db := subscriptionShareControllerFixture(t)
	require.NoError(t, db.AutoMigrate(&model.AssignedAccessPolicy{}))
	var token model.Token
	require.NoError(t, db.First(&token, 11).Error)
	service.InitHttpClient()
	var first, second atomic.Int32
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":429,"message":"synthetic"}}`))
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { second.Add(1) }))
	defer b.Close()
	for _, path := range []string{"/v1beta/models/gemini:generateContent", "/v1/models/gemini:streamGenerateContent"} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, path+"?alt=sse", nil)
		info := &relaycommon.RelayInfo{
			UserId: token.UserId, TokenId: token.Id, TokenCredentialVersion: token.CredentialVersion,
			Request: &dto.GeminiChatRequest{}, ChannelMeta: &relaycommon.ChannelMeta{},
		}
		first.Store(0)
		for _, target := range []string{a.URL, b.URL} {
			req, err := http.NewRequest(http.MethodPost, target, strings.NewReader("{}"))
			require.NoError(t, err)
			resp, err := channel.DoRequest(c, req, info)
			require.NoError(t, err)
			require.Nil(t, req.GetBody)
			apiErr := service.RelayErrorHandler(c.Request.Context(), resp, false)
			require.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
			if !shouldRetry(c, apiErr, 1) {
				break
			}
		}
		assert.EqualValues(t, 1, first.Load())
		assert.Zero(t, second.Load())
	}
}
