package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/JonMunkholm/WebDbReader/internal/llm"
	"github.com/JonMunkholm/WebDbReader/internal/metrics"
	"github.com/JonMunkholm/WebDbReader/internal/query"
	"github.com/JonMunkholm/WebDbReader/internal/response"
	"github.com/JonMunkholm/WebDbReader/internal/schema"
)

// GenerateSQLData contains the result of SQL generation.
type GenerateSQLData struct {
	SQL     string `json:"sql,omitempty"`
	Missing string `json:"missing,omitempty"`
	Tokens  int    `json:"tokens,omitempty"`
}

// GenerateSQL uses the LLM provider to generate SQL from natural language.
func (h *Handler) GenerateSQL(w http.ResponseWriter, r *http.Request) {
	if h.llm == nil {
		response.Write(w, http.StatusServiceUnavailable, response.Err(response.CodeServiceUnavailable, "LLM not configured. Set LLM_API_KEY environment variable."))
		return
	}

	var req GenerateSQLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Write(w, http.StatusBadRequest, response.Err(response.CodeInvalidJSON, "invalid JSON body"))
		return
	}

	if strings.TrimSpace(req.Prompt) == "" {
		response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, "prompt is required"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.Timeouts.LLMGeneration)
	defer cancel()

	// Build filtered schema for LLM (secure by default)
	filterOpts := schema.FilterOptions{
		IncludeComments:  h.cfg.LLMSchema.IncludeComments,
		IncludeRowCounts: h.cfg.LLMSchema.IncludeRowCounts,
		ExcludeTables:    h.cfg.LLMSchema.ExcludeTables,
	}

	llmReq := llm.GenerateRequest{
		Prompt: req.Prompt,
		Schema: h.schema.ToTextFiltered(filterOpts),
	}

	start := time.Now()
	resp, err := h.llm.GenerateSQL(ctx, llmReq)
	llmDuration := time.Since(start).Seconds()

	if err != nil {
		// Record LLM failure metrics
		metrics.LLMRequestsTotal.WithLabelValues(metrics.StatusError).Inc()
		metrics.LLMDuration.Observe(llmDuration)

		response.Write(w, http.StatusInternalServerError, response.Err(response.CodeLLMError, err.Error()))
		return
	}

	// Record LLM success metrics
	metrics.LLMRequestsTotal.WithLabelValues(metrics.StatusSuccess).Inc()
	metrics.LLMDuration.Observe(llmDuration)

	if resp.IsMissing() {
		data := GenerateSQLData{Missing: resp.Missing, Tokens: resp.Tokens}
		response.Write(w, http.StatusOK, response.OK(data))
		return
	}

	// Validate the generated SQL
	if _, err := query.ValidateWithOptions(resp.SQL, h.cfg.Query.ValidationOptions()); err != nil {
		response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, "LLM generated invalid query: "+err.Error()))
		return
	}

	data := GenerateSQLData{SQL: resp.SQL, Tokens: resp.Tokens}
	response.Write(w, http.StatusOK, response.OK(data))
}
