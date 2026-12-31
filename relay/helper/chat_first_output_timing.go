package helper

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/logger"
	"github.com/ForceMind/MyAPI/relaykit/dto"
	"github.com/gin-gonic/gin"
)

const chatFirstOutputTimingKey = "myapi_chat_first_output_timing"

type chatFirstOutputTiming struct {
	ingressAt   time.Time
	outputAt    time.Time
	outputKind  string
	writeFailed bool
}

// Reuse the request clock for access logs. Inspect SSE only when the existing
// opt-in Chat first-output diagnostic is enabled.
func ChatFirstOutputTiming(c *gin.Context) {
	if c.Request.Method != http.MethodPost {
		c.Next()
		return
	}
	switch c.FullPath() {
	case "/v1/chat/completions", "/v1/responses", "/v1/responses/compact", "/v1/completions", "/v1/messages":
	default:
		c.Next()
		return
	}
	ingress := time.Now()
	dispatchTiming := common.StartChatDispatchTiming(c, ingress)
	if c.FullPath() != "/v1/chat/completions" {
		c.Next()
		return
	}
	enabled, _ := strconv.ParseBool(os.Getenv("MYAPI_CHAT_FIRST_OUTPUT_TIMING_ENABLED"))
	if !enabled || c.GetString(common.RequestIdKey) == "" {
		c.Next()
		return
	}

	timing := &chatFirstOutputTiming{ingressAt: ingress}
	c.Set(chatFirstOutputTimingKey, timing)
	c.Next()

	isStream := common.GetContextKeyBool(c, constant.ContextKeyIsStream)
	_, streamKnown := common.GetContextKey(c, constant.ContextKeyIsStream)
	streamState := ""
	if isStream || timing.outputKind != "" {
		streamState = "true"
	} else if !streamKnown && (c.IsAborted() || c.Writer.Status() >= http.StatusBadRequest || c.Request.Context().Err() != nil) {
		streamState = "unknown"
	}
	if streamState != "" {
		logger.LogInfo(c, fmt.Sprintf("chat_pre_dispatch_timing route=%s ingress_at_unix_ms=%d stream=%s%s",
			c.FullPath(), timing.ingressAt.UnixMilli(), streamState, dispatchTiming.LogFields(time.Now())))
	}

	if timing.outputKind == "" && !isStream {
		return
	}
	message := fmt.Sprintf("chat_first_output_timing route=%s ingress_at_unix_ms=%d", c.FullPath(), timing.ingressAt.UnixMilli())
	if timing.outputKind != "" {
		message += fmt.Sprintf(" first_output_at_unix_ms=%d first_output_event=%s", timing.outputAt.UnixMilli(), timing.outputKind)
	}
	logger.LogInfo(c, message)
}

func chatOutputKind(data string) string {
	var chunk struct {
		Choices []struct {
			Delta dto.ChatCompletionsStreamResponseChoiceDelta `json:"delta"`
		} `json:"choices"`
	}
	if common.UnmarshalJsonStr(data, &chunk) != nil {
		return ""
	}

	kinds := 0
	kind := ""
	var text, reasoning, toolCall bool
	for _, choice := range chunk.Choices {
		delta := choice.Delta
		text = text || delta.GetContentString() != ""
		reasoning = reasoning || delta.GetReasoningContent() != ""
		for _, tool := range delta.ToolCalls {
			toolCall = toolCall || tool.Function.Name != "" || tool.Function.Arguments != ""
		}
	}
	if text {
		kinds++
		kind = "text"
	}
	if reasoning {
		kinds++
		kind = "reasoning"
	}
	if toolCall {
		kinds++
		kind = "tool_call"
	}
	if kinds > 1 {
		return "mixed"
	}
	return kind
}

// The SSE renderer ignores write errors. Observe writes without changing the
// wire format, flush behavior, or errors returned to the existing relay path.
type observedChatFrame struct {
	common.CustomEvent
	failed bool
}

func (f *observedChatFrame) Render(w http.ResponseWriter) error {
	return f.CustomEvent.Render(&observedChatWriter{ResponseWriter: w, frame: f})
}

type observedChatWriter struct {
	http.ResponseWriter
	frame *observedChatFrame
}

func (w *observedChatWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if err != nil || n != len(p) {
		w.frame.failed = true
	}
	return n, err
}
