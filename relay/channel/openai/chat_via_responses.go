package openai

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/logger"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/ForceMind/MyAPI/relay/helper"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/ForceMind/MyAPI/relaykit/relayconvert"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/ForceMind/MyAPI/service"

	"github.com/gin-gonic/gin"
)

// A transport EOF or [DONE] alone does not complete a Responses request.
// Classify before conversion or owner registration. A transport EOF is not a
// terminal event, and a terminal event cannot override an explicit failure.
func responsesOutcome(event string, response *dto.OpenAIResponsesResponse, data []byte) (bool, *types.OpenAIError) {
	var upstream *types.OpenAIError
	var status string
	if response != nil {
		upstream = response.GetOpenAIError()
		if len(response.Status) != 0 && common.Unmarshal(response.Status, &status) != nil {
			return true, upstream
		}
	}
	switch event {
	case "error", "response.error", "response.failed", "response.cancelled", "response.canceled":
		if upstream == nil {
			var envelope struct {
				Error any `json:"error"`
			}
			if common.Unmarshal(data, &envelope) == nil {
				upstream = dto.GetOpenAIError(envelope.Error)
			}
			if upstream == nil && event == "error" {
				var flat types.OpenAIError
				if common.Unmarshal(data, &flat) == nil {
					upstream = &flat
				}
			}
		}
		return true, upstream
	case "", "response.completed", "response.done", "response.incomplete":
		if response == nil || (status != "" && status != "completed" && status != "incomplete") {
			return true, upstream
		}
	}
	return upstream != nil || status == "failed" || status == "cancelled" || status == "canceled", upstream
}

func responsesFailure(c *gin.Context, info *relaycommon.RelayInfo, event string, response *dto.OpenAIResponsesResponse, data []byte) *types.NewAPIError {
	failed, upstream := responsesOutcome(event, response, data)
	if !failed {
		return nil
	}
	recordResponsesErrorCode(info, upstream)
	if response != nil && response.Usage != nil && common.ValidateUniqueJSONKeys(data) == nil {
		// Keep only validated counters for reconciliation. Never pass a failed
		// generation to the normal settlement path.
		sanitizeResponsesChatAccounting(response.Usage)
		usage := responsesUsageForBilling(response.Usage)
		markResponsesUsageEvidence(&usage, data, event != "")
		if !usage.BillingUsage.Incomplete {
			c.Set("failed_responses_usage", map[string]int{
				"input_tokens":  usage.InputTokens,
				"output_tokens": usage.OutputTokens,
			})
		}
	}
	if upstream != nil && upstream.Type != "" {
		return types.WithOpenAIError(*upstream, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	}
	return sensitiveOpenAIProtocolError(fmt.Errorf("unsuccessful Responses result"), http.StatusOK)
}

func OaiResponsesToChatHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	var responsesResp dto.OpenAIResponsesResponse
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}

	if common.SensitiveRequestDiagnostics(c) {
		if responseError := sensitiveOpenAIResponseError(body, resp.StatusCode); responseError != nil {
			return nil, responseError
		}
	}

	normalizedBody, observedUsage, err := normalizeResponsesChatUsage(body, false)
	if err == nil {
		err = common.Unmarshal(normalizedBody, &responsesResp)
	}
	if err != nil {
		if common.SensitiveRequestDiagnostics(c) {
			return nil, sensitiveOpenAIProtocolError(err, resp.StatusCode)
		}
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	if failure := responsesFailure(c, info, "", &responsesResp, body); failure != nil {
		return nil, service.RelayErrorWithoutContent(c, failure)
	}
	common.ObserveResponseModel(c, responsesResp.Model, "")
	sanitizeResponsesChatAccounting(responsesResp.Usage)

	chatResult, err := relayconvert.ConvertResponse(c, info, types.RelayFormatOpenAI, &responsesResp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	chatResp, ok := chatResult.Value.(*dto.OpenAITextResponse)
	if !ok {
		return nil, types.NewOpenAIError(fmt.Errorf("expected OpenAI chat response, got %T", chatResult.Value), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if chatID := helper.GetResponseID(c); chatID != "" {
		chatResp.Id = chatID
	}
	usage := chatResult.Usage

	upstreamUsage := usage != nil && observedUsage.present
	if !upstreamUsage {
		text := service.ExtractOutputTextFromResponses(&responsesResp)
		usage = service.ResponseText2Usage(c, text, info.UpstreamModelName, info.GetEstimatePromptTokens())
		chatResp.Usage = *usage
	}

	responseValue := any(chatResp)
	if info.RelayFormat != types.RelayFormatOpenAI {
		targetResult, err := relayconvert.ConvertResponse(c, info, info.RelayFormat, chatResp)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		responseValue = targetResult.Value
	}
	responseBody, err := observedUsage.clientBody(responseValue, info.RelayFormat == types.RelayFormatOpenAI)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}

	// Cache-field presence is recorded only after the client body is marshalled:
	// chatResp shares this usage envelope and internal evidence must not be sent.
	if upstreamUsage {
		observedUsage.captureEvidence(usage)
	}

	// The body has been converted from a Responses payload into Chat
	// Completions JSON, so do not leak an absent or stale upstream content type.
	resp.Header.Set("Content-Type", "application/json; charset=utf-8")
	service.IOCopyBytesGracefully(c, resp, responseBody)
	return usage, nil
}

func OaiResponsesToChatBufferedStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	defer service.CloseResponseBodyGracefully(resp)

	accumulator := relayconvert.NewResponsesBufferedAccumulator()
	var finalResponse *dto.OpenAIResponsesResponse
	var observedUsage responsesChatUsage
	var streamErr *types.NewAPIError

	scanner := helper.NewStreamScanner(resp.Body)
	scanner.Split(bufio.ScanLines)
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 6 || line[:5] != "data:" {
			continue
		}
		data := line[5:]
		data = strings.TrimSpace(data)
		if data == "" || data == "[DONE]" {
			if data == "[DONE]" {
				break
			}
			continue
		}

		if common.SensitiveRequestDiagnostics(c) {
			if streamErr = sensitiveOpenAIResponseError(common.StringToByteSlice(data), resp.StatusCode); streamErr != nil {
				break
			}
		}

		var streamResp dto.ResponsesStreamResponse
		normalized, observed, decodeErr := normalizeResponsesChatUsage(common.StringToByteSlice(data), true)
		if decodeErr == nil {
			decodeErr = common.Unmarshal(normalized, &streamResp)
		}
		if err := decodeErr; err != nil {
			logger.LogError(c, "failed to unmarshal buffered responses stream event: "+err.Error())
			if common.SensitiveRequestDiagnostics(c) {
				streamErr = sensitiveOpenAIProtocolError(err, resp.StatusCode)
			} else {
				streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
			break
		}
		if failure := responsesFailure(c, info, streamResp.Type, streamResp.Response, common.StringToByteSlice(data)); failure != nil {
			return nil, service.RelayErrorWithoutContent(c, failure)
		}
		if streamResp.Response != nil {
			common.ObserveResponseModel(c, streamResp.Response.Model, streamResp.Type)
			sanitizeResponsesChatAccounting(streamResp.Response.Usage)
			if streamResp.Type != "response.completed" && streamResp.Type != "response.done" && streamResp.Type != "response.incomplete" {
				streamResp.Response.Usage = nil
			}
		}
		accumulator.ProcessEvent(&streamResp)
		switch streamResp.Type {
		case "response.completed", "response.done", "response.incomplete":
			var previousUsage *dto.Usage
			previousResponse := finalResponse
			if finalResponse != nil {
				previousUsage = finalResponse.Usage
			}
			if streamResp.Response != nil {
				finalResponse = streamResp.Response
				if previousResponse != nil {
					if finalResponse.ID == "" {
						finalResponse.ID = previousResponse.ID
					}
					if finalResponse.Model == "" {
						finalResponse.Model = previousResponse.Model
					}
					if finalResponse.CreatedAt == 0 {
						finalResponse.CreatedAt = previousResponse.CreatedAt
					}
				}
			}
			if observed.present {
				observedUsage = observed
			}
			if finalResponse != nil && finalResponse.Usage == nil {
				finalResponse.Usage = previousUsage
			}
			if streamResp.Type == "response.incomplete" {
				if finalResponse == nil {
					finalResponse = &dto.OpenAIResponsesResponse{}
				}
				if len(finalResponse.Status) == 0 {
					finalResponse.Status = []byte(`"incomplete"`)
				}
			}
		}
	}
	if streamErr != nil {
		return nil, streamErr
	}
	if err := scanner.Err(); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	if finalResponse == nil {
		return nil, sensitiveOpenAIProtocolError(fmt.Errorf("missing Responses terminal event"), resp.StatusCode)
	}
	accumulator.SupplementResponseOutput(finalResponse)

	chatResult, err := relayconvert.ConvertResponse(c, info, types.RelayFormatOpenAI, finalResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	chatResp, ok := chatResult.Value.(*dto.OpenAITextResponse)
	if !ok {
		return nil, types.NewOpenAIError(fmt.Errorf("expected OpenAI chat response, got %T", chatResult.Value), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if chatID := helper.GetResponseID(c); chatID != "" {
		chatResp.Id = chatID
	}
	usage := chatResult.Usage
	upstreamUsage := usage != nil && observedUsage.present
	if !upstreamUsage {
		text := service.ExtractOutputTextFromResponses(finalResponse)
		usage = service.ResponseText2Usage(c, text, info.UpstreamModelName, info.GetEstimatePromptTokens())
		chatResp.Usage = *usage
	}

	responseValue := any(chatResp)
	if info.RelayFormat != types.RelayFormatOpenAI {
		targetResult, err := relayconvert.ConvertResponse(c, info, info.RelayFormat, chatResp)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		responseValue = targetResult.Value
	}
	responseBody, err := observedUsage.clientBody(responseValue, info.RelayFormat == types.RelayFormatOpenAI)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}

	// Recorded only after the client body is marshalled: chatResp shares this
	// usage envelope and internal evidence must not be sent.
	if upstreamUsage {
		observedUsage.captureEvidence(usage)
	}

	// Buffered SSE is emitted to the client as one Chat Completions JSON body.
	resp.Header.Set("Content-Type", "application/json; charset=utf-8")
	service.IOCopyBytesGracefully(c, resp, responseBody)
	return usage, nil
}

func OaiResponsesToChatStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	responseId := helper.GetResponseID(c)
	createAt := time.Now().Unix()
	state, err := relayconvert.NewResponseStreamState(types.RelayFormatOpenAIResponses, info.RelayFormat, relayconvert.ResponseStreamOptions{
		ID:      responseId,
		Model:   info.UpstreamModelName,
		Created: createAt,
	})
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	streamErr := (*types.NewAPIError)(nil)
	var terminal bool
	observedUsage := responsesChatUsage{}

	if info.RelayFormat == types.RelayFormatClaude && info.ClaudeConvertInfo == nil {
		info.ClaudeConvertInfo = &relaycommon.ClaudeConvertInfo{LastMessagesType: relaycommon.LastMessageTypeNone}
	}

	sendGeminiResponse := func(geminiResponse *dto.GeminiChatResponse) bool {
		if geminiResponse == nil {
			return true
		}
		geminiResponseStr, err := common.Marshal(geminiResponse)
		if err != nil {
			streamErr = types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
			return false
		}
		c.Render(-1, common.CustomEvent{Data: "data: " + string(geminiResponseStr)})
		_ = helper.FlushWriter(c)
		return true
	}

	sendStreamResult := func(result relayconvert.ResponseResult) bool {
		switch value := result.Value.(type) {
		case dto.ChatCompletionsStreamResponse:
			if len(value.Choices) == 0 && value.Usage == nil {
				return true
			}
			body, err := observedUsage.clientBody(&value, true)
			if err == nil {
				err = helper.StringData(c, string(body))
			}
			if err != nil {
				streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			return true
		case *dto.ChatCompletionsStreamResponse:
			if value == nil || (len(value.Choices) == 0 && value.Usage == nil) {
				return true
			}
			body, err := observedUsage.clientBody(value, true)
			if err == nil {
				err = helper.StringData(c, string(body))
			}
			if err != nil {
				streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			return true
		case dto.ClaudeResponse:
			if err := helper.ClaudeData(c, value); err != nil {
				streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			return true
		case *dto.ClaudeResponse:
			if value == nil {
				return true
			}
			if err := helper.ClaudeData(c, *value); err != nil {
				streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			return true
		case dto.GeminiChatResponse:
			return sendGeminiResponse(&value)
		case *dto.GeminiChatResponse:
			return sendGeminiResponse(value)
		default:
			streamErr = types.NewOpenAIError(fmt.Errorf("unsupported converted stream response type %T", result.Value), types.ErrorCodeBadResponse, http.StatusInternalServerError)
			return false
		}
	}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		if streamErr != nil {
			sr.Stop(service.SafeRelayError(c, streamErr))
			return
		}

		if common.SensitiveRequestDiagnostics(c) {
			if streamErr = sensitiveOpenAIResponseError(common.StringToByteSlice(data), resp.StatusCode); streamErr != nil {
				sr.Stop(service.SafeRelayError(c, streamErr))
				return
			}
		}

		var streamResp dto.ResponsesStreamResponse
		normalized, observed, decodeErr := normalizeResponsesChatUsage(common.StringToByteSlice(data), true)
		if decodeErr == nil {
			decodeErr = common.Unmarshal(normalized, &streamResp)
		}
		if err := decodeErr; err != nil {
			logger.LogError(c, "failed to unmarshal responses stream event: "+err.Error())
			if common.SensitiveRequestDiagnostics(c) {
				streamErr = sensitiveOpenAIProtocolError(err, resp.StatusCode)
				sr.Stop(service.SafeRelayError(c, streamErr))
				return
			}
			sr.Error(err)
			return
		}

		if streamErr = responsesFailure(c, info, streamResp.Type, streamResp.Response, common.StringToByteSlice(data)); streamErr != nil {
			streamErr = service.RelayErrorWithoutContent(c, streamErr)
			sr.Stop(streamErr)
			return
		}
		if streamResp.Response != nil {
			common.ObserveResponseModel(c, streamResp.Response.Model, streamResp.Type)
			sanitizeResponsesChatAccounting(streamResp.Response.Usage)
			if streamResp.Type != "response.completed" && streamResp.Type != "response.done" && streamResp.Type != "response.incomplete" {
				streamResp.Response.Usage = nil
			}
		}

		// Mirrors the converter, which keeps the usage of the latest terminal
		// event that carries one.
		switch streamResp.Type {
		case "response.completed", "response.done", "response.incomplete":
			terminal = true
			if streamResp.Response != nil && streamResp.Response.Usage != nil {
				observedUsage = observed
			}
		}

		results, err := relayconvert.ConvertStreamResponseChunk(c, info, state, &streamResp)
		if err != nil {
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(service.SafeRelayError(c, streamErr))
			return
		}
		for _, result := range results {
			if !sendStreamResult(result) {
				sr.Stop(service.SafeRelayError(c, streamErr))
				return
			}
		}
	})

	if streamErr != nil {
		return nil, streamErr
	}

	if !terminal || info.StreamStatus == nil || !info.StreamStatus.IsNormalEnd() || info.StreamStatus.HasErrors() {
		return nil, sensitiveOpenAIProtocolError(fmt.Errorf("incomplete Responses stream"), resp.StatusCode)
	}
	usage := state.Usage()
	upstreamUsage := usage != nil && observedUsage.present
	if !upstreamUsage {
		usage = service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		state.SetUsage(usage)
	}

	if info.RelayFormat == types.RelayFormatClaude && info.ClaudeConvertInfo != nil {
		info.ClaudeConvertInfo.Usage = usage
	}
	finalResults, err := relayconvert.FinalizeStreamResponse(c, info, state)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	for _, result := range finalResults {
		if !sendStreamResult(result) {
			return nil, streamErr
		}
	}
	if info.RelayFormat == types.RelayFormatOpenAI && info.ShouldIncludeUsage && usage != nil {
		body, err := observedUsage.clientBody(helper.GenerateFinalUsageResponse(responseId, createAt, info.UpstreamModelName, *usage), true)
		if err == nil {
			err = helper.StringData(c, string(body))
		}
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
	}

	if info.RelayFormat == types.RelayFormatOpenAI {
		helper.Done(c)
	}
	// Recorded only after every client frame is emitted: the final usage frame
	// shares this usage envelope and internal evidence must not be sent.
	if upstreamUsage {
		observedUsage.captureEvidence(usage)
	}
	return usage, nil
}
