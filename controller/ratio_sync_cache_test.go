package controller

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelsDevGPTPrefersOneCompleteOpenAIQuote(t *testing.T) {
	const quotes = `{
		"aigrow": {"models": {
			"gpt-6.2-sol": {"cost": {"input":0.5,"output":2.5}},
			"gpt-6.2-astra": {"cost": {"input":2,"output":10}},
			"gpt-zero": {"cost": {"input":1,"output":3,"cache_read":0.1}}
		}},
		"openai": {"models": {
			"gpt-6.2-sol": {"cost": {"input":2,"output":10,"cache_read":0.1}},
			"gpt-6.2-astra": {"cost": {"input":8,"output":40,"cache_read":0.4}},
			"gpt-zero": {"cost": {"input":2,"output":0,"cache_read":0}},
			"other": {"cost": {"input":4,"output":40,"cache_read":2}}
		}},
		"z-discount": {"models": {
			"gpt-6.2-sol": {"cost": {"input":1,"output":3,"cache_read":0.2}},
			"other": {"cost": {"input":1,"output":3,"cache_read":0.2}}
		}}
	}`
	data, err := convertModelsDevToRatioData(strings.NewReader(quotes))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"model_ratio":      map[string]any{"gpt-6.2-sol": 1.0, "gpt-6.2-astra": 4.0, "gpt-zero": 1.0, "other": 0.5},
		"completion_ratio": map[string]any{"gpt-6.2-sol": 5.0, "gpt-6.2-astra": 5.0, "gpt-zero": 0.0, "other": 3.0},
		"cache_ratio":      map[string]any{"gpt-6.2-sol": 0.05, "gpt-6.2-astra": 0.05, "gpt-zero": 0.0, "other": 0.2},
	}, data)

	local := map[string]any{
		"model_ratio":      map[string]float64{"gpt-6.2-sol": 0.25},
		"completion_ratio": map[string]float64{"gpt-6.2-sol": 5},
	}
	diffs := buildDifferences(local, []upstreamResult{{Name: "catalog", Data: data, modelsDev: true}})
	sol := diffs["gpt-6.2-sol"]
	require.Len(t, sol, 2)
	assert.Equal(t, 1.0, sol["model_ratio"].Upstreams["catalog"])
	assert.Equal(t, 0.05, sol["cache_ratio"].Upstreams["catalog"])
	assert.NotContains(t, sol, "completion_ratio")
}

func TestModelsDevIncompleteOpenAIQuoteKeepsFallbackIntact(t *testing.T) {
	const quotes = `{
		"openai": {"models": {
			"gpt-no-read": {"cost": {"input":4,"output":40}},
			"gpt-no-output": {"cost": {"input":4,"cache_read":2}},
			"gpt-free": {"cost": {"input":0,"output":0,"cache_read":0}}
		}},
		"other": {"models": {
			"gpt-no-read": {"cost": {"input":2,"cache_read":0.2}},
			"gpt-no-output": {"cost": {"input":2,"output":10}},
			"gpt-free": {"cost": {"input":2,"output":10,"cache_read":0.1}}
		}}
	}`
	data, err := convertModelsDevToRatioData(strings.NewReader(quotes))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"model_ratio":      map[string]any{"gpt-no-read": 1.0, "gpt-no-output": 1.0, "gpt-free": 1.0},
		"completion_ratio": map[string]any{"gpt-no-output": 5.0, "gpt-free": 5.0},
		"cache_ratio":      map[string]any{"gpt-no-read": 0.1, "gpt-free": 0.05},
	}, data)
}

func TestModelsDevMissingCacheReadIsNotSameOrZero(t *testing.T) {
	const quote = `{
		"catalog": {"models": {
			"gpt-6.2-sol": {"cost": {"input":0.5,"output":2.5}},
			"gpt-6.2-astra": {"cost": {"input":2,"output":10}},
			"gpt-explicit-zero": {"cost": {"input":2,"output":10,"cache_read":0}},
			"gpt-no-output": {"cost": {"input":2,"cache_read":0.1}},
			"gpt-free": {"cost": {"input":0,"output":0}},
			"other-model": {"cost": {"input":2,"output":4}}
		}}
	}`
	data, err := convertModelsDevToRatioData(strings.NewReader(quote))
	require.NoError(t, err)
	local := map[string]any{
		"model_ratio":      map[string]float64{"gpt-6.2-sol": 0.25, "gpt-6.2-astra": 1},
		"completion_ratio": map[string]float64{"gpt-6.2-sol": 5, "gpt-6.2-astra": 5},
		"cache_ratio":      map[string]float64{"gpt-6.2-astra": 0.12},
	}
	diffs := buildDifferences(local, []upstreamResult{{Name: "catalog", Data: data, modelsDev: true}})
	for _, name := range []string{"gpt-6.2-sol", "gpt-6.2-astra"} {
		require.Len(t, diffs[name], 1)
		item := diffs[name]["cache_ratio"]
		require.Contains(t, item.Upstreams, "catalog")
		assert.Nil(t, item.Upstreams["catalog"])
	}
	assert.Nil(t, diffs["gpt-6.2-sol"]["cache_ratio"].Current)
	assert.Equal(t, 0.12, diffs["gpt-6.2-astra"]["cache_ratio"].Current)
	assert.Equal(t, 0.0, diffs["gpt-explicit-zero"]["cache_ratio"].Upstreams["catalog"])
	assert.Contains(t, diffs["gpt-no-output"], "completion_ratio")
	assert.Equal(t, 0.05, diffs["gpt-no-output"]["cache_ratio"].Upstreams["catalog"])
	assert.NotContains(t, diffs["gpt-free"], "cache_ratio")
	assert.NotContains(t, diffs["other-model"], "cache_ratio")
}

func TestModelsDevMissingPriceWithoutOtherDifferences(t *testing.T) {
	data := map[string]any{
		"model_ratio":      map[string]any{"gpt-6.2-sol": 0.25},
		"completion_ratio": map[string]any{"gpt-6.2-sol": 5.0},
	}
	source := upstreamResult{Name: "catalog", Data: data, modelsDev: true}
	diffs := buildDifferences(data, []upstreamResult{source})
	require.Contains(t, diffs["gpt-6.2-sol"]["cache_ratio"].Upstreams, "catalog")
	assert.Nil(t, diffs["gpt-6.2-sol"]["cache_ratio"].Upstreams["catalog"])

	source.modelsDev = false
	assert.Empty(t, buildDifferences(data, []upstreamResult{source}))
}
