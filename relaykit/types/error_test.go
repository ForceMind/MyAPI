package types

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMyAPIErrorResponses(t *testing.T) {
	t.Run("generic error", func(t *testing.T) {
		err := NewError(errors.New("request failed"), ErrorCodeInvalidRequest)
		require.Equal(t, OpenAIError{
			Message: "request failed",
			Type:    "myapi_error",
			Code:    ErrorCodeInvalidRequest,
		}, err.ToOpenAIError())
	})

	t.Run("overloaded", func(t *testing.T) {
		const code ErrorCode = "system_cpu_overloaded"
		err := NewErrorWithStatusCode(errors.New("system cpu overloaded"), code, http.StatusServiceUnavailable)
		require.Equal(t, http.StatusServiceUnavailable, err.StatusCode)
		assert.Equal(t, OpenAIError{
			Message: "system cpu overloaded",
			Type:    "myapi_error",
			Code:    code,
		}, err.ToOpenAIError())
		assert.Equal(t, ClaudeError{Message: "system cpu overloaded", Type: "myapi_error"}, err.ToClaudeError())
	})
}

func TestProviderErrorResponsesPreserveProviderTypes(t *testing.T) {
	openAIError := OpenAIError{Message: "provider overloaded", Type: "new_api_error", Code: "provider_overloaded"}
	openAIResult := WithOpenAIError(openAIError, http.StatusServiceUnavailable)
	require.Equal(t, http.StatusServiceUnavailable, openAIResult.StatusCode)
	assert.Equal(t, openAIError, openAIResult.ToOpenAIError())

	claudeError := ClaudeError{Message: "provider overloaded", Type: "overloaded_error"}
	claudeResult := WithClaudeError(claudeError, http.StatusServiceUnavailable)
	require.Equal(t, http.StatusServiceUnavailable, claudeResult.StatusCode)
	assert.Equal(t, claudeError, claudeResult.ToClaudeError())
}
