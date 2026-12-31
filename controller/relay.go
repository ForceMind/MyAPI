package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	taskdto "github.com/ForceMind/MyAPI/dto"
	"github.com/ForceMind/MyAPI/i18n"
	"github.com/ForceMind/MyAPI/logger"
	"github.com/ForceMind/MyAPI/middleware"
	"github.com/ForceMind/MyAPI/model"
	perfmetrics "github.com/ForceMind/MyAPI/pkg/perf_metrics"
	"github.com/ForceMind/MyAPI/relay"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	relayconstant "github.com/ForceMind/MyAPI/relay/constant"
	"github.com/ForceMind/MyAPI/relay/helper"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/ForceMind/MyAPI/service"
	"github.com/ForceMind/MyAPI/setting"
	"github.com/ForceMind/MyAPI/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func logBillingRefundFailure(c *gin.Context, scope string, err error) {
	if errors.Is(err, model.ErrAccountQuotaRefundManualRequired) || errors.Is(err, model.ErrAccountQuotaRefundFactUnknown) {
		logger.LogError(c, scope+" billing refund requires manual verification: "+err.Error())
		return
	}
	logger.LogWarn(c, scope+" durable billing refund pending: "+err.Error())
}

func relayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		err = relay.ImageHelper(c, info)
	case relayconstant.RelayModeAudioSpeech:
		fallthrough
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err = relay.AudioHelper(c, info)
	case relayconstant.RelayModeRerank:
		err = relay.RerankHelper(c, info)
	case relayconstant.RelayModeEmbeddings:
		err = relay.EmbeddingHelper(c, info)
	case relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		err = relay.ResponsesHelper(c, info)
	case relayconstant.RelayModeAlphaSearch:
		err = relay.AlphaSearchHelper(c, info)
	default:
		err = relay.TextHelper(c, info)
	}
	return err
}

func geminiRelayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	if strings.Contains(c.Request.URL.Path, "embed") {
		err = relay.GeminiEmbeddingHandler(c, info)
	} else {
		err = relay.GeminiHelper(c, info)
	}
	return err
}

// writeChatCompletionStreamError writes a terminal frame to an already committed stream.
func writeChatCompletionStreamError(c *gin.Context, clientCtx context.Context, displayError types.OpenAIError) {
	body, err := common.Marshal(gin.H{"error": displayError})
	if err != nil || (clientCtx != nil && clientCtx.Err() != nil) {
		return
	}
	frame := append([]byte("data: "), body...)
	frame = append(frame, '\n', '\n')
	helper.ExtendWriteDeadline(c)
	n, err := c.Writer.Write(frame)
	if err != nil || n != len(frame) || (clientCtx != nil && clientCtx.Err() != nil) {
		return
	}
	_ = http.NewResponseController(c.Writer).Flush()
}

func Relay(c *gin.Context, relayFormat types.RelayFormat) {
	common.MarkChatDispatchStage(c, common.ChatDispatchRelaySetup)
	var trackedRelay *relaycommon.RelayInfo
	defer func() { service.FinishCodexMigrationRelays(c, trackedRelay) }()
	defer service.FinishUpstreamAcceptanceRelayOperation(c)

	requestId := c.GetString(common.RequestIdKey)
	var clientCtx context.Context
	if c.Request != nil {
		clientCtx = c.Request.Context()
	}
	failover := service.BeginRelayFailover(c)
	defer failover.Close()
	c.Set("relay_success", false)
	//group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	//originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)

	var (
		newAPIError *types.NewAPIError
		ws          *websocket.Conn
	)

	if relayFormat == types.RelayFormatOpenAIRealtime {
		var err error
		ws, err = upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			helper.WssError(c, ws, types.NewError(err, types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry()).ToOpenAIError())
			return
		}
		defer ws.Close()
	}

	defer func() {
		if newAPIError != nil {
			sensitive := common.SensitiveRequestDiagnostics(c)
			committedSSE := c.Writer.Written() && strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream")
			chatCompletions := relayFormat == types.RelayFormatOpenAI && (c.FullPath() == "/v1/chat/completions" || c.FullPath() == "/pg/chat/completions")
			chatTerminalError := chatCompletions && committedSSE
			diagnostic := service.RelayErrorWithoutContent(c, newAPIError)
			displayError := newAPIError
			if sensitive || chatTerminalError {
				displayError = diagnostic
			}
			logger.LogErrorMetadata(c, diagnostic.ToOpenAIError().Type, string(diagnostic.GetErrorCode()), diagnostic.StatusCode)
			if !sensitive {
				if !chatTerminalError {
					displayError.SetMessage(common.MessageWithRequestId(displayError.Error(), requestId))
				}
			}
			if chatCompletions && clientCtx != nil && clientCtx.Err() != nil {
				return
			}
			if chatTerminalError {
				writeChatCompletionStreamError(c, clientCtx, displayError.ToOpenAIError())
				return
			}
			switch relayFormat {
			case types.RelayFormatOpenAIRealtime:
				helper.WssError(c, ws, displayError.ToOpenAIError())
			case types.RelayFormatClaude:
				c.JSON(displayError.StatusCode, gin.H{
					"type":  "error",
					"error": displayError.ToClaudeError(),
				})
			default:
				if sensitive && committedSSE {
					// Once a partial stream is written its HTTP status cannot change.
					// Emit a parseable terminal error event rather than bare JSON.
					_ = helper.ObjectData(c, gin.H{"error": displayError.ToOpenAIError()})
				} else {
					if sensitive || (chatCompletions && !c.Writer.Written()) {
						c.Header("Content-Type", "application/json")
					}
					c.JSON(displayError.StatusCode, gin.H{
						"error": displayError.ToOpenAIError(),
					})
				}
			}
		}
	}()

	common.MarkChatDispatchStage(c, common.ChatDispatchValidation)
	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		// Map "request body too large" to 413 so clients can handle it correctly
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest)
		}
		return
	}

	common.MarkChatDispatchStage(c, common.ChatDispatchRelayInfo)
	relayInfo, err := relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeGenRelayInfoFailed)
		return
	}

	trackedRelay = relayInfo
	common.MarkChatDispatchStage(c, common.ChatDispatchTokenMetadata)
	needSensitiveCheck := setting.ShouldCheckPromptSensitive()
	needCountToken := constant.CountToken
	// Avoid building huge CombineText (strings.Join) when token counting and sensitive check are both disabled.
	var meta *types.TokenCountMeta
	if needSensitiveCheck || needCountToken {
		meta = request.GetTokenCountMeta()
	} else {
		meta = fastTokenCountMetaForPricing(request)
	}

	common.MarkChatDispatchStage(c, common.ChatDispatchSensitiveCheck)
	if needSensitiveCheck && meta != nil {
		contains, words := service.CheckSensitiveText(meta.CombineText)
		if contains {
			logger.LogWarn(c, fmt.Sprintf("user sensitive words detected: %s", strings.Join(words, ", ")))
			newAPIError = types.NewError(err, types.ErrorCodeSensitiveWordsDetected)
			return
		}
	}

	common.MarkChatDispatchStage(c, common.ChatDispatchTokenEstimate)
	tokens, err := service.EstimateRequestToken(c, meta, relayInfo)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed)
		return
	}

	common.MarkChatDispatchStage(c, common.ChatDispatchInputLimit)
	relayInfo.SetEstimatePromptTokens(tokens)
	service.PrepareRequestInputEstimate(c, relayInfo)
	if inputErr := service.EnforceRequestInputLimit(c, relayInfo); inputErr != nil {
		newAPIError = inputErr
		return
	}

	common.MarkChatDispatchStage(c, common.ChatDispatchPricing)
	priceData, err := helper.ModelPriceHelper(c, relayInfo, tokens, meta)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		return
	}

	// common.SetContextKey(c, constant.ContextKeyTokenCountMeta, meta)

	common.MarkChatDispatchStage(c, common.ChatDispatchPreconsume)
	if priceData.FreeModel {
		logger.LogInfo(c, fmt.Sprintf("模型 %s 免费，跳过预扣费", relayInfo.OriginModelName))
	} else {
		newAPIError = service.PreConsumeBilling(c, priceData.QuotaToPreConsume, relayInfo)
		if newAPIError != nil {
			return
		}
	}

	defer func() {
		budgetHeld := service.FinalizeTokenBudgetDispatch(c, relayInfo)
		usageHeld := service.FinalizeTextUsageDispatch(c, relayInfo) || service.FinalizeRealtimeUsageDispatch(c, relayInfo)
		// Only return quota if downstream failed and quota was actually pre-consumed
		if newAPIError != nil {
			newAPIError = service.NormalizeViolationFeeError(newAPIError)
			if relayInfo.Billing != nil && !budgetHeld && !usageHeld {
				if refundErr := relayInfo.Billing.Refund(c); refundErr != nil {
					logBillingRefundFailure(c, "relay", refundErr)
				}
			}
			service.ChargeViolationFeeIfNeeded(c, relayInfo, newAPIError)
		}
	}()

	common.MarkChatDispatchStage(c, common.ChatDispatchAttemptPreparation)
	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: c.Request.URL.Path,
		Retry:       common.GetPointer(0),
	}
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil

	maxRetries := common.RetryTimes
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			retryParam.IncreaseRetry()
		}
		relayInfo.RetryIndex = attempt
		common.ResetModelAudit(c)
		channel, channelErr := getChannel(c, relayInfo, retryParam)
		if channelErr != nil {
			logger.LogError(c, channelErr.Error())
			newAPIError = channelErr
			break
		}
		// Strict eligibility is checked before entering the protocol helper.
		// Capture the already-selected channel here; the helper will refresh the
		// same context before model conversion and final outbound qualification.
		if relayInfo.StrictTokenBudget {
			relayInfo.InitChannelMeta(c)
		}
		addUsedChannel(c, channel.Id)
		if attempt > 0 {
			service.PrepareRequestInputEstimate(c, relayInfo)
		}
		if inputErr := service.EnforceRequestInputLimit(c, relayInfo); inputErr != nil {
			newAPIError = inputErr
			break
		}
		failover.StartAttempt(c)
		if billingErr := service.PrepareTieredBillingForSelectedGroup(c, relayInfo); billingErr != nil {
			newAPIError = billingErr
			break
		}
		if budgetErr := service.ValidateTokenBudgetSelectedChannel(relayInfo); budgetErr != nil {
			newAPIError = service.TokenBudgetRelayError(c, budgetErr)
			break
		}
		if credentialErr := service.ValidateTokenCredentialDispatch(c.Request.Context(), relayInfo); credentialErr != nil {
			newAPIError = types.NewErrorWithStatusCode(errors.New(common.TranslateMessage(c, i18n.MsgInvalidParams)), types.ErrorCode("relay_eligibility_changed"), http.StatusForbidden, types.ErrOptionWithSkipRetry())
			break
		}

		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			// Ensure consistent 413 for oversized bodies even when error occurs later (e.g., retry path)
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
			} else {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		common.MarkChatDispatchStage(c, common.ChatDispatchConversion)
		switch relayFormat {
		case types.RelayFormatOpenAIRealtime:
			newAPIError = relay.WssHelper(c, relayInfo)
		case types.RelayFormatClaude:
			newAPIError = relay.ClaudeHelper(c, relayInfo)
		case types.RelayFormatGemini:
			newAPIError = geminiRelayHandler(c, relayInfo)
		default:
			newAPIError = relayHandler(c, relayInfo)
		}

		if newAPIError == nil {
			relayInfo.LastError = nil
			streamOK := relayInfo.StreamStatus == nil || (relayInfo.StreamStatus.IsNormalEnd() && !relayInfo.StreamStatus.HasErrors())
			if streamOK && !c.GetBool("relay_completion_unverified") && !service.TextUsageDispatchNeedsReview(relayInfo) {
				c.Set("relay_success", true)
				failover.FinishAttempt(c, "completed", 0, false)
			}
			return
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		relayInfo.LastError = newAPIError
		if newAPIError.GetErrorType() == types.ErrorTypeMyAPIError && newAPIError.GetErrorCode() == types.ErrorCode("relay_eligibility_changed") &&
			failover.ReselectExhaustedCodexAccount(c) {
			outcome := "quota_exhausted_before_send"
			if failover.BelowReserve {
				outcome = "quota_below_reserve_before_send"
			}
			failover.FinishAttempt(c, outcome, newAPIError.StatusCode, true)
			if retryParam.TokenGroup == "auto" {
				retryParam.TokenGroup = common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
			}
			// Reuse this admission even when transport retries are disabled.
			maxRetries = attempt + 1
			continue
		}
		outcome := "failed"
		if failover != nil && failover.ResponseRefused {
			outcome = "refused"
		}
		failover.FinishAttempt(c, outcome, newAPIError.StatusCode, false)
		if (relayInfo.StrictTokenBudget && strings.HasPrefix(string(newAPIError.GetErrorCode()), "token_budget_")) || strings.HasPrefix(string(newAPIError.GetErrorCode()), "account_threshold_") || isTextUsageDispatchGuardError(newAPIError) || newAPIError.GetErrorType() == types.ErrorTypeMyAPIError && newAPIError.GetErrorCode() == types.ErrorCode("relay_eligibility_changed") {
			break
		}

		if markerErr := processChannelError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), newAPIError); markerErr != nil {
			break
		}

		if service.FinalizeTextUsageDispatch(c, relayInfo) || service.FinalizeRealtimeUsageDispatch(c, relayInfo) {
			break
		}
		if relayInfo.StrictTokenBudget || channel.Type == constant.ChannelTypeCodex || service.CodexSessionActive(c) || !shouldRetry(c, newAPIError, maxRetries-attempt) {
			break
		}
		failover.FinishAttempt(c, "retryable_refusal", newAPIError.StatusCode, true)
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
	if newAPIError != nil {
		gopool.Go(func() {
			perfmetrics.RecordRelaySample(relayInfo, false, 0)
		})
	}
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime"}, // WS 握手支持的协议，如果有使用 Sec-WebSocket-Protocol，则必须在此声明对应的 Protocol TODO add other protocol
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

func addUsedChannel(c *gin.Context, channelId int) {
	useChannel := c.GetStringSlice("use_channel")
	useChannel = append(useChannel, fmt.Sprintf("%d", channelId))
	c.Set("use_channel", useChannel)
}

func fastTokenCountMetaForPricing(request dto.Request) *types.TokenCountMeta {
	if request == nil {
		return &types.TokenCountMeta{}
	}
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	switch r := request.(type) {
	case *dto.GeneralOpenAIRequest:
		maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
		maxTokens := lo.FromPtrOr(r.MaxTokens, uint(0))
		if maxCompletionTokens > maxTokens {
			meta.MaxTokens = int(maxCompletionTokens)
		} else {
			meta.MaxTokens = int(maxTokens)
		}
	case *dto.OpenAIResponsesRequest:
		meta.MaxTokens = int(lo.FromPtrOr(r.MaxOutputTokens, uint(0)))
	case *dto.ClaudeRequest:
		meta.MaxTokens = int(lo.FromPtr(r.MaxTokens))
	case *dto.ImageRequest:
		// Pricing for image requests depends on ImagePriceRatio; safe to compute even when CountToken is disabled.
		return r.GetTokenCountMeta()
	default:
		// Best-effort: leave CombineText empty to avoid large allocations.
	}
	return meta
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *types.NewAPIError) {
	if info.ChannelMeta == nil {
		if policyErr := middleware.EnforceAccessPolicyForSelectedGroup(
			c,
			currentRelayPolicyGroup(c, common.GetContextKeyString(c, constant.ContextKeyUsingGroup)),
			info.OriginModelName,
		); policyErr != nil {
			return nil, policyErr
		}
		autoBan := c.GetBool("auto_ban")
		autoBanInt := 1
		if !autoBan {
			autoBanInt = 0
		}
		return &model.Channel{
			Id:      c.GetInt("channel_id"),
			Type:    c.GetInt("channel_type"),
			Name:    c.GetString("channel_name"),
			AutoBan: &autoBanInt,
		}, nil
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)
	if err != nil {
		if errors.Is(err, service.ErrAssignedAccessDenied) {
			return nil, types.NewError(errors.New(common.TranslateMessage(c, i18n.MsgDistributorPolicyDenied, map[string]any{"Group": selectGroup})), types.ErrorCodeAccessDenied, types.ErrOptionWithStatusCode(http.StatusForbidden), types.ErrOptionWithSkipRetry())
		}
		return nil, types.NewError(fmt.Errorf("获取分组 %s 下模型 %s 的可用渠道失败（retry）: %s", selectGroup, info.OriginModelName, err.Error()), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if channel == nil {
		if info.LastError != nil && info.LastError.GetErrorCode() == types.ErrorCode("relay_eligibility_changed") {
			if state := service.RelayFailoverFromContext(c.Request.Context()); state != nil && state.BelowReserve {
				return nil, types.NewErrorWithStatusCode(errors.New(common.TranslateMessage(c, i18n.MsgAccountThresholdUnavailable)), types.ErrorCode(service.CodexRouteKeyLowRemaining), http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
			}
			return nil, types.NewErrorWithStatusCode(errors.New(common.TranslateMessage(c, i18n.MsgCodexQuotaExhausted)), types.ErrorCode(service.CodexRouteKeyQuotaExhausted), http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
		}
		return nil, types.NewError(fmt.Errorf("分组 %s 下模型 %s 的可用渠道不存在（retry）", selectGroup, info.OriginModelName), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if policyErr := middleware.EnforceAccessPolicyForSelectedGroup(c, selectGroup, info.OriginModelName); policyErr != nil {
		return nil, policyErr
	}

	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName)
	if newAPIError != nil {
		return nil, newAPIError
	}
	return channel, nil
}

// currentRelayPolicyGroup returns the actual auto-routing group when one was
// selected. Locked-channel retries do not call CacheGetRandomSatisfiedChannel,
// so they must preserve the final group that the original selection recorded.
func currentRelayPolicyGroup(c *gin.Context, fallback string) string {
	if selectedGroup := common.GetContextKeyString(c, constant.ContextKeyAutoGroup); selectedGroup != "" {
		return selectedGroup
	}
	return fallback
}

func isTextUsageDispatchGuardError(err *types.NewAPIError) bool {
	return err != nil && err.GetErrorType() == types.ErrorTypeMyAPIError && err.GetErrorCode() == types.ErrorCode("usage_dispatch_unresolved") && types.IsSkipRetryError(err)
}

func shouldRetry(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	if service.UpstreamAcceptanceModeEnabled() && c != nil && c.GetInt("channel_type") == constant.ChannelTypeCodex {
		return false
	}
	if openaiErr == nil {
		return false
	}
	if c != nil && c.GetBool("text_http_dispatched") {
		return false
	}
	if retryTimes <= 0 || types.IsSkipRetryError(openaiErr) || service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if c != nil {
		if c.Writer != nil && c.Writer.Written() {
			return false
		}
		if c.Request != nil {
			if c.Request.Context().Err() != nil {
				return false
			}
			if state := service.RelayFailoverFromContext(c.Request.Context()); state != nil && state.DispatchPossible {
				return false
			}
		}
		if _, ok := c.Get("specific_channel_id"); ok {
			return false
		}
	}
	if types.IsChannelError(openaiErr) {
		return true
	}
	code := openaiErr.StatusCode
	if code >= 200 && code < 300 {
		return false
	}
	if code < 100 || code > 599 {
		return true
	}
	if operation_setting.IsAlwaysSkipRetryCode(openaiErr.GetErrorCode()) {
		return false
	}
	return operation_setting.ShouldRetryByStatusCode(code)
}

func processChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError) error {
	displayError := service.SafeRelayError(c, err)
	diagnostic := service.RelayErrorWithoutContent(c, err)
	logger.LogErrorMetadata(c, diagnostic.ToOpenAIError().Type, string(diagnostic.GetErrorCode()), diagnostic.StatusCode)
	usageLimit := channelError.ChannelType == constant.ChannelTypeCodex && service.IsCodexUsageLimitError(err)
	var markerErr error
	if usageLimit {
		markerErr = service.RecordCodexUsageLimit(c.Request.Context(), channelError.ChannelId, channelError.UsingKey)
		if markerErr != nil {
			logger.LogError(c, "failed to persist Codex usage-limit routing marker: "+markerErr.Error())
		}
	}
	// 不要使用context获取渠道信息，异步处理时可能会出现渠道信息不一致的情况
	// do not use context to get channel info, there may be inconsistent channel info when processing asynchronously
	if !usageLimit && service.ShouldDisableChannel(err) && channelError.AutoBan {
		gopool.Go(func() {
			service.DisableChannel(channelError, displayError.ErrorWithStatusCode())
		})
	}

	if constant.ErrorLogEnabled && types.IsRecordErrorLog(err) {
		// 保存错误日志到mysql中
		userId := c.GetInt("id")
		tokenName := c.GetString("token_name")
		modelName := c.GetString("original_model")
		tokenId := c.GetInt("token_id")
		userGroup := c.GetString("group")
		channelId := c.GetInt("channel_id")
		other := make(map[string]interface{})
		if path := common.DiagnosticRequestPath(c); path != "" {
			other["request_path"] = path
		}
		other["error_type"] = displayError.GetErrorType()
		other["error_code"] = displayError.GetErrorCode()
		other["status_code"] = displayError.StatusCode
		if common.SensitiveRequestDiagnostics(c) {
			other["error_type"] = displayError.ToOpenAIError().Type
			other["upstream_status_code"] = displayError.UpstreamStatusCode
		}
		other["channel_id"] = channelId
		other["channel_name"] = c.GetString("channel_name")
		other["channel_type"] = c.GetInt("channel_type")
		if estimate, ok := c.Get("request_input_estimate"); ok {
			other["request_input_estimate"] = estimate
		}
		adminInfo := make(map[string]interface{})
		adminInfo["use_channel"] = c.GetStringSlice("use_channel")
		isMultiKey := common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey)
		if isMultiKey {
			adminInfo["is_multi_key"] = true
			adminInfo["multi_key_index"] = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
		}
		service.AppendChannelAffinityAdminInfo(c, adminInfo)
		service.AppendRelayFailoverAdminInfo(c, adminInfo)
		common.AppendModelAudit(c, adminInfo)
		other["admin_info"] = adminInfo
		startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
		if startTime.IsZero() {
			startTime = time.Now()
		}
		useTimeSeconds := int(time.Since(startTime).Seconds())
		model.RecordErrorLog(c, userId, channelId, modelName, tokenName, displayError.MaskSensitiveErrorWithStatusCode(), tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
	}
	return markerErr
}

func RelayMidjourney(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": fmt.Sprintf("failed to generate relay info: %s", err.Error()),
			"type":        "upstream_error",
			"code":        4,
		})
		return
	}

	var mjErr *taskdto.MidjourneyResponse
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify:
		mjErr = relay.RelayMidjourneyNotify(c)
	case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition:
		mjErr = relay.RelayMidjourneyTask(c, relayInfo.RelayMode)
	case relayconstant.RelayModeMidjourneyTaskImageSeed:
		mjErr = relay.RelayMidjourneyTaskImageSeed(c)
	case relayconstant.RelayModeSwapFace:
		mjErr = relay.RelaySwapFace(c, relayInfo)
	default:
		mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		statusCode := http.StatusBadRequest
		if mjErr.Code == 30 {
			mjErr.Result = "当前分组负载已饱和，请稍后再试，或升级账户以提升服务质量。"
			statusCode = http.StatusTooManyRequests
		}
		c.JSON(statusCode, gin.H{
			"description": fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result),
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
		channelId := c.GetInt("channel_id")
		logger.LogError(c, fmt.Sprintf("relay error (channel #%d, status code %d): %s", channelId, statusCode, fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)))
	}
}

func RelayNotImplemented(c *gin.Context) {
	err := types.OpenAIError{
		Message: "API not implemented",
		Type:    string(types.ErrorTypeMyAPIError),
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	err := types.OpenAIError{
		Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}

func RelayTaskFetch(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if taskErr := relay.RelayTaskFetch(c, relayInfo.RelayMode); taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

func RelayTask(c *gin.Context) {
	if common.IsTaskRecoveryNewSubmissionEnabled() {
		if opKind, originID, ok := service.DetectTaskOperationKind(c.Request.Method, c.Request.URL.Path, map[string]string{"video_id": c.Param("video_id")}); ok {
			if service.HasTaskSubmissionIdempotencyHeader(c.Request.Header) {
				relayTaskDurable(c, opKind, originID)
				return
			}
		}
	}

	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}

	if taskErr := relay.ResolveOriginTask(c, relayInfo); taskErr != nil {
		respondTaskError(c, taskErr)
		return
	}

	var result *relay.TaskSubmitResult
	var taskErr *taskdto.TaskError
	defer func() {
		if taskErr != nil && taskErr.Code != relay.TaskSubmissionOutcomeUnknownCode && relayInfo.Billing != nil {
			if refundErr := relayInfo.Billing.Refund(c); refundErr != nil {
				logBillingRefundFailure(c, "task", refundErr)
			}
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: c.Request.URL.Path,
		Retry:       common.GetPointer(0),
	}

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		var channel *model.Channel

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
			if policyErr := middleware.EnforceAccessPolicyForSelectedGroup(c, currentRelayPolicyGroup(c, relayInfo.TokenGroup), relayInfo.OriginModelName); policyErr != nil {
				taskErr = service.TaskErrorWrapperLocal(policyErr.Err, "access_policy_denied", policyErr.StatusCode)
				break
			}
			if retryParam.GetRetry() > 0 {
				if setupErr := middleware.SetupContextForSelectedChannel(c, channel, relayInfo.OriginModelName); setupErr != nil {
					taskErr = service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError)
					break
				}
			}
		} else {
			var channelErr *types.NewAPIError
			channel, channelErr = getChannel(c, relayInfo, retryParam)
			if channelErr != nil {
				logger.LogError(c, channelErr.Error())
				taskErr = taskChannelSelectionError(channelErr)
				break
			}
		}

		addUsedChannel(c, channel.Id)
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusRequestEntityTooLarge)
			} else {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		result, taskErr = relay.RelayTaskSubmit(c, relayInfo)
		if taskErr == nil {
			break
		}
		if taskErr.Code == relay.TaskSubmissionOutcomeUnknownCode {
			if session, ok := relayInfo.Billing.(*service.BillingSession); ok {
				if holdErr := session.HoldUnknownUsage(c.Request.Context(), "missing", `{"request_outcome":"unknown","usage_outcome":"unknown"}`); holdErr != nil {
					logger.LogError(c, "task submission reconciliation persistence requires attention: "+holdErr.Error())
				}
			}
		}
		if relayInfo.TokenCredentialDispatchAdmissionID != "" {
			if admissionErr := service.MarkTokenCredentialDispatchAdmissionUnknown(c.Request.Context(), relayInfo, "provider_outcome_unknown"); admissionErr != nil {
				common.SysError("mark task dispatch admission unknown: " + admissionErr.Error())
			}
		}

		if !taskErr.LocalError {
			if markerErr := processChannelError(c,
				*types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey,
					common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()),
				types.NewOpenAIError(taskErr.Error, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode)); markerErr != nil {
				break
			}
		}

		if !shouldRetryTaskRelay(c, channel.Id, taskErr, common.RetryTimes-retryParam.GetRetry(), relayInfo.TokenCredentialDispatchAdmissionID) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	// ── 成功：结算 + 日志 + 插入任务 ──
	if taskErr == nil {
		if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
			common.SysError("settle task billing error: " + settleErr.Error())
		}
		service.LogTaskConsumption(c, relayInfo)

		task := model.InitTask(result.Platform, relayInfo)
		task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
		task.PrivateData.BillingSource = relayInfo.BillingSource
		task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
		task.PrivateData.TokenId = relayInfo.TokenId
		task.PrivateData.NodeName = common.NodeName
		task.PrivateData.BillingContext = model.NewTaskBillingContext(relayInfo)
		task.Quota = result.Quota
		task.Data = result.TaskData
		task.Action = relayInfo.Action
		if insertErr := task.Insert(); insertErr != nil {
			common.SysError("insert task error: " + insertErr.Error())
			if admissionErr := service.MarkTokenCredentialDispatchAdmissionUnknown(c.Request.Context(), relayInfo, "task_persistence_failed"); admissionErr != nil {
				common.SysError("mark task dispatch admission unknown: " + admissionErr.Error())
			}
		} else if admissionErr := service.CompleteTokenCredentialDispatchAdmission(c.Request.Context(), relayInfo, task.ID); admissionErr != nil {
			common.SysError("complete task dispatch admission: " + admissionErr.Error())
			if markErr := service.MarkTokenCredentialDispatchAdmissionUnknown(c.Request.Context(), relayInfo, "task_link_failed"); markErr != nil {
				common.SysError("mark task dispatch admission unknown: " + markErr.Error())
			}
		}
	}

	if taskErr != nil {
		if admissionErr := service.MarkTokenCredentialDispatchAdmissionUnknown(c.Request.Context(), relayInfo, "provider_outcome_unknown"); admissionErr != nil {
			common.SysError("mark task dispatch admission unknown: " + admissionErr.Error())
		}
		respondTaskError(c, taskErr)
	}
}

func taskChannelSelectionError(channelErr *types.NewAPIError) *taskdto.TaskError {
	if channelErr == nil {
		return service.TaskErrorWrapperLocal(errors.New("channel selection failed"), "get_channel_failed", http.StatusInternalServerError)
	}
	code := "get_channel_failed"
	if channelErr.GetErrorCode() == types.ErrorCodeAccessDenied {
		code = "access_policy_denied"
	}
	return service.TaskErrorWrapperLocal(channelErr.Err, code, channelErr.StatusCode)
}

// respondTaskError 统一输出 Task 错误响应（含 429 限流提示改写）
func respondTaskError(c *gin.Context, taskErr *taskdto.TaskError) {
	if taskErr.StatusCode == http.StatusTooManyRequests {
		taskErr.Message = "当前分组上游负载已饱和，请稍后再试"
	}
	c.JSON(taskErr.StatusCode, taskErr)
}

func shouldRetryTaskRelay(c *gin.Context, channelId int, taskErr *taskdto.TaskError, retryTimes int, dispatchAdmissionID string) bool {
	if taskErr == nil {
		return false
	}
	if dispatchAdmissionID != "" || taskErr.Code == relay.TaskSubmissionOutcomeUnknownCode {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	if taskErr.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if taskErr.StatusCode == 307 {
		return true
	}
	if taskErr.StatusCode/100 == 5 {
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			return false
		}
		return true
	}
	if taskErr.StatusCode == http.StatusBadRequest {
		return false
	}
	if taskErr.StatusCode == 408 {
		// azure处理超时不重试
		return false
	}
	if taskErr.LocalError {
		return false
	}
	if taskErr.StatusCode/100 == 2 {
		return false
	}
	return true
}
