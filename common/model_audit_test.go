package common

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpstreamModelDeclarations(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	sent := OutboundModel([]byte(`{"nested":{"model":"other"},"model":"mapped"}`))
	require.Equal(t, "mapped", sent)
	assert.Empty(t, OutboundModel([]byte(`{"model":42}`)))
	for _, tc := range []struct{ name, status string }{
		{"mapped", "match"}, {"MAPPED", "match"}, {"mapped-2026-05-01", "variant"},
		{"mapped-latest", "variant"}, {"mapped-20261001", "variant"},
		{"public", "mismatch"}, {"mapped-mini", "mismatch"}, {"", "missing"},
		{strings.Repeat("x", 257), "missing"},
	} {
		RecordModelDispatch(c, "public", sent, nil)
		ObserveResponseModel(c, tc.name, "")
		require.Equal(t, tc.status, ModelAuditSnapshot(c).Status, tc.name)
	}
	RecordModelDispatch(c, "public", sent, nil)
	ObserveResponseModel(c, "early", "response.created")
	first := ModelAuditSnapshot(c)
	ObserveResponseModel(c, "mapped", "response.completed")
	assert.Equal(t, "early", first.Returned)
	assert.Equal(t, &ModelAudit{Requested: "public", Sent: sent, Returned: "mapped", Status: "conflict"}, ModelAuditSnapshot(c))
	ResetModelAudit(c)
	ObserveResponseModel(c, "stale", "")
	assert.Nil(t, ModelAuditSnapshot(c))
}
