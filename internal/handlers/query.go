package handlers

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/JonMunkholm/WebDbReader/internal/cursor"
	"github.com/JonMunkholm/WebDbReader/internal/errors"
	"github.com/JonMunkholm/WebDbReader/internal/metrics"
	"github.com/JonMunkholm/WebDbReader/internal/query"
	"github.com/JonMunkholm/WebDbReader/internal/response"
)

// QueryData contains the result data for a query response.
type QueryData struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
}

// Query executes a SQL query and returns the results as JSON.
// Supports cursor-based pagination for queries with ORDER BY clauses.
func (h *Handler) Query(w http.ResponseWriter, r *http.Request) {
	var req QueryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Write(w, http.StatusBadRequest, response.Err(response.CodeInvalidJSON, "invalid JSON body"))
		return
	}

	validatedQuery, err := query.Validate(req.Query)
	if err != nil {
		response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, err.Error()))
		return
	}

	// Parse ORDER BY for cursor-based pagination
	orderBy := cursor.ParseOrderBy(validatedQuery)

	// Decode cursor if provided
	var cursorData *cursor.Cursor
	if req.Cursor != "" {
		cursorData, err = cursor.Decode(req.Cursor)
		if err != nil {
			response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, "invalid cursor"))
			return
		}

		// Cursor requires ORDER BY clause
		if orderBy == nil {
			response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, "cursor pagination requires ORDER BY clause"))
			return
		}

		// Validate cursor matches ORDER BY
		if !cursorMatchesOrderBy(cursorData, orderBy) {
			response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, "cursor does not match query ORDER BY"))
			return
		}
	}

	// Inject WHERE clause for cursor pagination
	execQuery := validatedQuery
	var cursorArgs []any
	var cursorDisabledReason string
	if cursorData != nil {
		var cursorErr error
		execQuery, cursorArgs, cursorErr = cursor.InjectWhereClause(validatedQuery, cursorData)
		if cursorErr == cursor.ErrAllNullValues {
			// All cursor values are NULL - cannot paginate further
			// Continue with original query but disable pagination
			cursorDisabledReason = "cursor contains only NULL values; pagination not possible for this result set"
			cursorData = nil // Don't use cursor for this request
			slog.Warn("cursor pagination disabled: all column values are NULL")
		}
	}

	limit := h.cfg.ClampLimit(req.Limit)

	// Inject LIMIT at the database level for security.
	// We fetch limit+1 rows to detect if there are more results (hasMore).
	// This prevents resource exhaustion from queries that return large result sets.
	execQuery = query.InjectLimit(execQuery, limit+1)

	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.Query.Timeout)
	defer cancel()

	start := time.Now()
	result, err := query.ExecuteWithArgs(ctx, h.db, execQuery, cursorArgs)
	if err != nil {
		// Record query failure metrics
		metrics.QueriesTotal.WithLabelValues(metrics.StatusError).Inc()
		metrics.QueryDuration.Observe(time.Since(start).Seconds())

		userErr := errors.SanitizeDBError(err)
		response.Write(w, userErr.StatusCode, response.Err(userErr.Code, userErr.Message))
		return
	}
	defer result.Close()

	data := QueryData{
		Columns: result.Columns(),
	}

	hasMore := false
	var lastRow map[string]any

	for result.Next() {
		if len(data.Rows) >= limit {
			hasMore = true
			break
		}
		values, err := result.ScanRow()
		if err != nil {
			// Record query failure metrics (scan error)
			metrics.QueriesTotal.WithLabelValues(metrics.StatusError).Inc()
			metrics.QueryDuration.Observe(time.Since(start).Seconds())

			userErr := errors.SanitizeDBError(err)
			response.Write(w, userErr.StatusCode, response.Err(userErr.Code, userErr.Message))
			return
		}
		normalizedRow := query.NormalizeRow(values)
		data.Rows = append(data.Rows, normalizedRow)

		// Track last row for cursor creation
		if orderBy != nil {
			rowMap, duplicates := rowToMap(data.Columns, normalizedRow)
			if duplicates != nil {
				// Log warning and disable cursor for this query
				slog.Warn("cursor pagination disabled due to duplicate column names",
					"duplicate_columns", duplicates,
					"hint", "use column aliases (e.g., SELECT a.id AS a_id, b.id AS b_id)")
				orderBy = nil // Disable cursor creation
				cursorDisabledReason = "duplicate column names prevent cursor creation; use column aliases (e.g., SELECT a.id AS a_id, b.id AS b_id)"
			} else {
				lastRow = rowMap
			}
		}
	}
	if err := result.Err(); err != nil {
		// Record query failure metrics (iteration error)
		metrics.QueriesTotal.WithLabelValues(metrics.StatusError).Inc()
		metrics.QueryDuration.Observe(time.Since(start).Seconds())

		userErr := errors.SanitizeDBError(err)
		response.Write(w, userErr.StatusCode, response.Err(userErr.Code, userErr.Message))
		return
	}

	// Record successful query metrics
	queryDuration := time.Since(start).Seconds()
	metrics.QueriesTotal.WithLabelValues(metrics.StatusSuccess).Inc()
	metrics.QueryDuration.Observe(queryDuration)

	meta := &response.Meta{
		RowCount:  len(data.Rows),
		QueryTime: float64(time.Since(start).Microseconds()) / 1000.0,
		HasMore:   hasMore,
	}

	// Create cursor for next page if there are more results and ORDER BY exists
	if hasMore && orderBy != nil && lastRow != nil {
		nextCursor := cursor.CreateFromRow(lastRow, orderBy)
		if nextCursor != nil {
			meta.NextCursor = cursor.Encode(nextCursor)
		}
	}

	// Inform client when pagination is unavailable despite more data existing
	if hasMore && meta.NextCursor == "" {
		meta.PaginationDisabled = true
		if cursorDisabledReason != "" {
			meta.PaginationReason = cursorDisabledReason
		} else if orderBy == nil {
			meta.PaginationReason = "cursor pagination requires ORDER BY clause; add ORDER BY to enable pagination"
		} else {
			meta.PaginationReason = "unable to create cursor for next page"
		}
	}

	response.Write(w, http.StatusOK, response.OKWithMeta(data, meta))
}

// cursorMatchesOrderBy validates that a cursor is compatible with the query's ORDER BY.
func cursorMatchesOrderBy(c *cursor.Cursor, orderBy *cursor.OrderByInfo) bool {
	if len(c.Columns) != len(orderBy.Columns) {
		return false
	}
	for i := range c.Columns {
		if c.Columns[i] != orderBy.Columns[i] {
			return false
		}
		if c.Ascending[i] != orderBy.Ascending[i] {
			return false
		}
	}
	return true
}

// rowToMap converts a row to a column name -> value map.
// Returns nil and a list of duplicates if duplicate column names exist
// (e.g., from JOIN with same column name). Callers should disable cursor
// pagination when duplicates are detected to avoid incorrect pagination.
func rowToMap(columns []string, values []any) (map[string]any, []string) {
	m := make(map[string]any, len(columns))
	var duplicates []string

	for i, col := range columns {
		if i < len(values) {
			if _, exists := m[col]; exists {
				duplicates = append(duplicates, col)
			}
			m[col] = values[i]
		}
	}

	if len(duplicates) > 0 {
		return nil, duplicates
	}
	return m, nil
}
