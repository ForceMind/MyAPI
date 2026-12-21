package service

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/logger"

	"github.com/gin-gonic/gin"
)

func CloseResponseBodyGracefully(httpResponse *http.Response) {
	if httpResponse == nil || httpResponse.Body == nil {
		return
	}
	err := httpResponse.Body.Close()
	if err != nil {
		common.SysError("failed to close response body: " + err.Error())
	}
}

// ShouldCopyUpstreamHeader keeps gateway metadata local. Accept both
// generations for upstream logging, never as the client's request ID.
func ShouldCopyUpstreamHeader(c *gin.Context, k string, v []string) bool {
	name := strings.ToLower(k)
	if strings.EqualFold(k, common.RequestIdKey) || strings.EqualFold(k, common.LegacyRequestIdKey) {
		if c != nil && len(v) > 0 && v[0] != "" &&
			(strings.EqualFold(k, common.RequestIdKey) || c.GetString(common.UpstreamRequestIdKey) == "") {
			c.Set(common.UpstreamRequestIdKey, v[0])
		}
		return false
	}
	return name != "content-length" && !strings.EqualFold(k, common.VersionHeader) &&
		!strings.EqualFold(k, common.OtherRatiosHeader) && !strings.HasPrefix(name, "x-new-api-") &&
		!strings.HasPrefix(name, "x-oneapi-") && !strings.HasPrefix(name, "x-one-api-") && !strings.HasPrefix(name, "x-newapi-")
}

func IOCopyBytesGracefully(c *gin.Context, src *http.Response, data []byte) {
	if c.Writer == nil {
		return
	}

	body := io.NopCloser(bytes.NewBuffer(data))

	// We shouldn't set the header before we parse the response body, because the parse part may fail.
	// And then we will have to send an error response, but in this case, the header has already been set.
	// So the httpClient will be confused by the response.
	// For example, Postman will report error, and we cannot check the response at all.
	if src != nil {
		for k, v := range src.Header {
			if !ShouldCopyUpstreamHeader(c, k, v) {
				continue
			}
			c.Writer.Header().Set(k, v[0])
		}
	}

	// set Content-Length header manually BEFORE calling WriteHeader
	c.Writer.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))

	// Write header with status code (this sends the headers)
	if src != nil {
		c.Writer.WriteHeader(src.StatusCode)
	} else {
		c.Writer.WriteHeader(http.StatusOK)
	}

	_, err := io.Copy(c.Writer, body)
	if err != nil {
		logger.LogError(c, fmt.Sprintf("failed to copy response body: %s", err.Error()))
	}
	c.Writer.Flush()
}
