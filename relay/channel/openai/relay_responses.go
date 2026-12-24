package openai

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/logger"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/ForceMind/MyAPI/relay/helper"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/ForceMind/MyAPI/service"

	"github.com/gin-gonic/gin"
)

func OaiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	// read response body
	var responsesResponse dto.OpenAIResponsesResponse
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	err = common.Unmarshal(responseBody, &responsesResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if oaiError := responsesResponse.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		return nil, types.WithOpenAIError(*oaiError, resp.StatusCode)
	}

	common.ObserveResponseModel(c, responsesResponse.Model, "")
	service.RecordCodexResponseOwner(c, responsesResponse.ID)
	// 写入新的 response body
	service.IOCopyBytesGracefully(c, resp, responseBody)

	// compute usage
	usage := dto.Usage{}
	if responsesResponse.Usage != nil {
		usage = responsesUsageForBilling(responsesResponse.Usage)
		markResponsesUsageEvidence(&usage, responseBody, false)
	}
	// Count actual tool invocations from Output (not tool declarations).
	for _, output := range responsesResponse.Output {
		switch output.Type {
		case dto.BuildInCallWebSearchCall:
			info.CountBillableToolCall(dto.BuildInCallWebSearchCall, "")
		case dto.BuildInCallFileSearchCall:
			info.CountBillableToolCall(dto.BuildInCallFileSearchCall, "")
		case dto.BuildInCallFunctionCall:
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, output.Name)
		}
	}

	imageCounter := &relaycommon.ImageGenerationCallCounter{}
	if !relaycommon.IsNonBillableResponsesStatus(responsesResponse.Status) {
		for i := range responsesResponse.Output {
			idx := i
			imageCounter.Observe(&responsesResponse.Output[i], &idx)
		}
	}
	imageCounter.Commit(info)

	return &usage, nil
}

// Keep only a diagnostic classification. Never rewrite the error passed to
// billing, retry or the client, and never persist free text in this field.
func recordResponsesErrorCode(info *relaycommon.RelayInfo, upstreamErr *types.OpenAIError) {
	if upstreamErr == nil || (info.UpstreamErrorCode != "" && info.UpstreamErrorCode != "unknown_error") {
		return
	}
	code, _ := upstreamErr.Code.(string)
	code = common.SafeDiagnosticIdentifier(code)
	switch code {
	case "context_length_exceeded", "context_window_exceeded", "rate_limit_exceeded", "usage_limit_reached", "insufficient_quota", "invalid_api_key", "model_not_found", "server_error", "content_filter", "policy_violation", "content_policy_violation", "prompt_blocked":
		info.UpstreamErrorCode = code
		return
	case "invalid_prompt", "invalid_request_error":
		info.UpstreamErrorCode = code
	default:
		info.UpstreamErrorCode = "unknown_error"
	}
	// An invalid request alone says nothing about policy. Some failed events
	// omit the machine code but explicitly flag the prompt in the message.
	if upstreamErr.Type == "invalid_request_error" {
		message := strings.ToLower(strings.TrimSpace(upstreamErr.Message))
		if strings.HasPrefix(message, "invalid prompt") && strings.Contains(message, "flagged as potentially violating") &&
			(strings.Contains(message, "usage policy") || strings.Contains(message, "usage policies")) {
			info.UpstreamErrorCode = string(types.ErrorCodePromptBlocked)
		}
	}
}

func OaiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, "invalid response or response body")
		return nil, types.NewError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse)
	}

	defer service.CloseResponseBodyGracefully(resp)

	var usage = &dto.Usage{}
	hasUpstreamUsage := false
	var responseTextBuilder strings.Builder
	imageCounter := &relaycommon.ImageGenerationCallCounter{}
	imageCommitted := false

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {

		// 检查当前数据是否包含 completed 状态和 usage 信息
		var streamResponse dto.ResponsesStreamResponse
		if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
			logger.LogError(c, "failed to unmarshal stream response: "+err.Error())
			sr.Error(err)
			return
		}
		if streamResponse.Response != nil {
			common.ObserveResponseModel(c, streamResponse.Response.Model, streamResponse.Type)
		}
		sendResponsesStreamData(c, streamResponse, data)
		// Preserve a safe machine code for diagnosis without storing upstream
		// free text, credentials, or treating a failed stream as zero usage.
		if info.UpstreamErrorCode == "" || info.UpstreamErrorCode == "unknown_error" {
			var envelope struct {
				Error any `json:"error"`
			}
			var upstreamErr *types.OpenAIError
			if streamResponse.Response != nil {
				upstreamErr = streamResponse.Response.GetOpenAIError()
			}
			if upstreamErr == nil && streamResponse.Type == "error" && common.UnmarshalJsonStr(data, &envelope) == nil {
				upstreamErr = dto.GetOpenAIError(envelope.Error)
			}
			recordResponsesErrorCode(info, upstreamErr)
		}
		switch streamResponse.Type {
		case "response.completed", "response.done":
			if streamResponse.Response != nil {
				service.RecordCodexResponseOwner(c, streamResponse.Response.ID)
				if streamResponse.Response.Usage != nil {
					*usage = responsesUsageForBilling(streamResponse.Response.Usage)
					markResponsesUsageEvidence(usage, []byte(data), true)
					hasUpstreamUsage = true
				}
				if !imageCommitted {
					if relaycommon.IsNonBillableResponsesStatus(streamResponse.Response.Status) {
						imageCounter.Reset()
						imageCounter.Commit(info)
						imageCommitted = true
					} else {
						for i := range streamResponse.Response.Output {
							idx := i
							imageCounter.Observe(&streamResponse.Response.Output[i], &idx)
						}
						imageCounter.Commit(info)
						imageCommitted = true
					}
				}
			} else if !imageCommitted {
				imageCounter.Commit(info)
				imageCommitted = true
			}
		case "error", "response.error", "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
			if streamResponse.Type != "response.incomplete" {
				c.Set("relay_completion_unverified", true)
			}
			if streamResponse.Response != nil && streamResponse.Response.Usage != nil {
				*usage = responsesUsageForBilling(streamResponse.Response.Usage)
				markResponsesUsageEvidence(usage, []byte(data), true)
				hasUpstreamUsage = true
			}
			if !imageCommitted {
				imageCounter.Reset()
				imageCounter.Commit(info)
				imageCommitted = true
			}
		case "response.output_text.delta":
			// 处理输出文本
			responseTextBuilder.WriteString(streamResponse.Delta)
		case dto.ResponsesOutputTypeItemDone:
			if streamResponse.Item != nil {
				switch streamResponse.Item.Type {
				case dto.BuildInCallWebSearchCall:
					info.CountBillableToolCall(dto.BuildInCallWebSearchCall, "")
				case dto.BuildInCallFileSearchCall:
					info.CountBillableToolCall(dto.BuildInCallFileSearchCall, "")
				case dto.BuildInCallFunctionCall:
					info.CountBillableToolCall(dto.BuildInCallFunctionCall, streamResponse.Item.Name)
				case dto.ResponsesOutputTypeImageGenerationCall:
					if !imageCommitted {
						imageCounter.Observe(streamResponse.Item, streamResponse.OutputIndex)
					}
				}
			}
		}
	})

	if hasUpstreamUsage {
		return usage, nil
	}

	if usage.CompletionTokens == 0 {
		// 计算输出文本的 token 数量
		tempStr := responseTextBuilder.String()
		if len(tempStr) > 0 {
			// 非正常结束，使用输出文本的 token 数量
			completionTokens := service.CountTextToken(tempStr, info.UpstreamModelName)
			usage.CompletionTokens = completionTokens
		}
	}

	if usage.PromptTokens == 0 && usage.CompletionTokens != 0 {
		usage.PromptTokens = info.GetEstimatePromptTokens()
	}

	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	usage.InputTokens = usage.PromptTokens
	usage.OutputTokens = usage.CompletionTokens
	*usage = responsesUsageForBilling(usage)
	usage.BillingUsage.Estimated = true

	return usage, nil
}
