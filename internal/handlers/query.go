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
// Supports dual-mode pagination:
//   - Keyset mode: Efficient cursor-based pagination using ORDER BY column values.
//   - Offset mode: Universal fallback for complex queries (CTEs, subqueries).
func (h *Handler) Query(w http.ResponseWriter, r *http.Request) {
	var req QueryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Write(w, http.StatusBadRequest, response.Err(response.CodeInvalidJSON, "invalid JSON body"))
		return
	}

	validatedQuery, err := query.ValidateWithOptions(req.Query, h.cfg.Query.ValidationOptions())
	if err != nil {
		response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, err.Error()))
		return
	}

	// Parse ORDER BY for keyset pagination
	orderBy := cursor.ParseOrderBy(validatedQuery)

	// Decode cursor if provided
	var cursorData *cursor.Cursor
	if req.Cursor != "" {
		cursorData, err = cursor.Decode(req.Cursor)
		if err != nil {
			response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, "invalid cursor"))
			return
		}
	}

	// Determine pagination mode:
	// - If cursor provided: use cursor's mode
	// - If no cursor and ORDER BY parseable: keyset mode
	// - If no cursor and ORDER BY not parseable: offset mode
	var paginationMode string
	var currentOffset int
	var cursorDisabledReason string

	if cursorData != nil {
		if cursorData.IsOffsetMode() {
			paginationMode = cursor.ModeOffset
			currentOffset = cursorData.Offset
		} else {
			// Keyset mode cursor - validate ORDER BY exists and matches
			if orderBy == nil {
				response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, "keyset cursor requires parseable ORDER BY clause"))
				return
			}
			if !cursorMatchesOrderBy(cursorData, orderBy) {
				response.Write(w, http.StatusBadRequest, response.Err(response.CodeValidationError, "cursor does not match query ORDER BY"))
				return
			}
			paginationMode = cursor.ModeKeyset
		}
	} else {
		// No cursor - determine mode based on query complexity
		if orderBy != nil {
			paginationMode = cursor.ModeKeyset
		} else {
			paginationMode = cursor.ModeOffset
			slog.Debug("using offset pagination: ORDER BY not parseable",
				"reason", "complex query (CTE, subquery, or unsupported ORDER BY)")
		}
	}

	limit := h.cfg.ClampLimit(req.Limit)
	execQuery := validatedQuery
	var cursorArgs []any

	// Apply pagination based on mode
	switch paginationMode {
	case cursor.ModeKeyset:
		// Keyset mode: inject WHERE clause for cursor pagination
		if cursorData != nil && cursorData.IsKeysetMode() {
			var cursorErr error
			execQuery, cursorArgs, cursorErr = cursor.InjectWhereClause(validatedQuery, cursorData)
			if cursorErr == cursor.ErrAllNullValues {
				// All cursor values are NULL - fall back to offset mode
				paginationMode = cursor.ModeOffset
				currentOffset = 0 // Can't determine offset from NULL keyset cursor
				cursorDisabledReason = "keyset cursor contains only NULL values; falling back to offset mode"
				slog.Warn("keyset pagination failed: all column values are NULL, falling back to offset mode")
				// Apply offset wrapping
				execQuery = cursor.WrapForOffsetPagination(validatedQuery, limit+1, currentOffset)
			} else {
				// Keyset mode succeeded - inject LIMIT
				execQuery = query.InjectLimit(execQuery, limit+1)
			}
		} else {
			// No cursor, keyset mode - just inject LIMIT
			execQuery = query.InjectLimit(execQuery, limit+1)
		}

	case cursor.ModeOffset:
		// Offset mode: wrap query for offset-based pagination
		execQuery = cursor.WrapForOffsetPagination(validatedQuery, limit+1, currentOffset)
	}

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

		// Track last row for keyset cursor creation
		if paginationMode == cursor.ModeKeyset && orderBy != nil {
			rowMap, duplicates := rowToMap(data.Columns, normalizedRow)
			if duplicates != nil {
				// Log warning and fall back to offset mode for this query
				slog.Warn("keyset pagination disabled due to duplicate column names, falling back to offset mode",
					"duplicate_columns", duplicates,
					"hint", "use column aliases (e.g., SELECT a.id AS a_id, b.id AS b_id)")
				paginationMode = cursor.ModeOffset
				currentOffset = 0 // Reset since we don't know the offset
				cursorDisabledReason = "duplicate column names prevent keyset pagination; using offset mode"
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
		RowCount:       len(data.Rows),
		QueryTime:      float64(time.Since(start).Microseconds()) / 1000.0,
		HasMore:        hasMore,
		PaginationMode: paginationMode,
	}

	// Create cursor for next page if there are more results
	if hasMore {
		switch paginationMode {
		case cursor.ModeKeyset:
			if orderBy != nil && lastRow != nil {
				nextCursor := cursor.CreateFromRow(lastRow, orderBy)
				if nextCursor != nil {
					meta.NextCursor = cursor.Encode(nextCursor)
				} else {
					// Failed to create keyset cursor - inform client
					meta.PaginationDisabled = true
					meta.PaginationReason = "unable to create keyset cursor from last row"
				}
			} else {
				meta.PaginationDisabled = true
				if cursorDisabledReason != "" {
					meta.PaginationReason = cursorDisabledReason
				} else {
					meta.PaginationReason = "keyset pagination unavailable"
				}
			}
		case cursor.ModeOffset:
			// Create offset cursor for next page
			nextOffset := currentOffset + len(data.Rows)
			nextCursor := cursor.CreateOffsetCursor(nextOffset)
			meta.NextCursor = cursor.Encode(nextCursor)
			// If we fell back to offset mode, explain why
			if cursorDisabledReason != "" {
				meta.PaginationReason = cursorDisabledReason
			}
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
