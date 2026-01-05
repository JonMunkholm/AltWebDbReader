package handlers

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/JonMunkholm/WebDbReader/internal/errors"
	"github.com/JonMunkholm/WebDbReader/internal/export"
	"github.com/JonMunkholm/WebDbReader/internal/metrics"
	"github.com/JonMunkholm/WebDbReader/internal/query"
	"github.com/JonMunkholm/WebDbReader/internal/response"
)

// ExportCSV exports query results as a CSV file download.
// Results are limited to MaxExportRows for security (prevents resource exhaustion).
func (h *Handler) ExportCSV(w http.ResponseWriter, r *http.Request) {
	var req ExportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		metrics.ExportsTotal.WithLabelValues(metrics.StatusError).Inc()
		response.Write(w, http.StatusBadRequest, response.Err(response.CodeInvalidJSON, "invalid JSON body"))
		return
	}

	validatedQuery, err := query.ValidateWithOptions(req.Query, h.cfg.Query.ValidationOptions())
	if err != nil {
		metrics.ExportsTotal.WithLabelValues(metrics.StatusError).Inc()
		response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, err.Error()))
		return
	}

	maxRows := h.cfg.Query.MaxExportRows

	// Inject LIMIT at the database level for security.
	// We fetch maxRows+1 to detect if results were truncated.
	limitedQuery := query.InjectLimit(validatedQuery, maxRows+1)

	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.Query.Timeout)
	defer cancel()

	result, err := query.Execute(ctx, h.db, limitedQuery)
	if err != nil {
		metrics.ExportsTotal.WithLabelValues(metrics.StatusError).Inc()
		userErr := errors.SanitizeDBError(err)
		response.Write(w, userErr.StatusCode, response.Err(userErr.Code, userErr.Message))
		return
	}
	defer result.Close()

	// Pre-flight validation: ensure we have columns before committing to CSV response.
	// This allows returning a JSON error envelope if something is fundamentally wrong.
	columns := result.Columns()
	if len(columns) == 0 {
		metrics.ExportsTotal.WithLabelValues(metrics.StatusError).Inc()
		response.Write(w, http.StatusInternalServerError, response.Err(response.CodeInternalError, "query returned no columns"))
		return
	}

	// Commit to CSV format - after this point, errors cannot return JSON
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=export.csv")

	csvWriter := csv.NewWriter(w)
	defer csvWriter.Flush()

	// Write column headers
	if err := csvWriter.Write(columns); err != nil {
		metrics.ExportsTotal.WithLabelValues(metrics.StatusError).Inc()
		slog.Error("CSV export error writing headers", "error", err)
		return
	}

	// Write data rows, enforcing the row limit
	rowCount := 0
	truncated := false
	for result.Next() {
		// Stop at maxRows, mark as truncated if there are more
		if rowCount >= maxRows {
			truncated = true
			break
		}

		values, err := result.ScanRow()
		if err != nil {
			metrics.ExportsTotal.WithLabelValues(metrics.StatusError).Inc()
			slog.Error("CSV export error scanning row", "error", err)
			return
		}
		record := make([]string, len(result.Columns()))
		for i, v := range values {
			record[i] = export.FormatValue(v)
		}
		if err := csvWriter.Write(record); err != nil {
			metrics.ExportsTotal.WithLabelValues(metrics.StatusError).Inc()
			slog.Error("CSV export error writing row", "error", err)
			return
		}
		rowCount++
	}

	// Check for errors that occurred during iteration
	// This is critical: result.Next() can return false due to error OR normal completion
	if err := result.Err(); err != nil {
		metrics.ExportsTotal.WithLabelValues(metrics.StatusError).Inc()
		slog.Error("CSV export error during iteration", "error", err)
		return
	}

	// Log warning if results were truncated
	if truncated {
		slog.Warn("CSV export truncated due to row limit",
			"max_rows", maxRows,
			"query", validatedQuery[:min(100, len(validatedQuery))],
		)
		// Add a trailer row to indicate truncation (since headers are already sent)
		truncationNote := make([]string, len(result.Columns()))
		truncationNote[0] = fmt.Sprintf("# TRUNCATED: Results limited to %d rows", maxRows)
		_ = csvWriter.Write(truncationNote) // Best effort, ignore error
	}

	// Record successful export
	metrics.ExportsTotal.WithLabelValues(metrics.StatusSuccess).Inc()
}
