package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/JonMunkholm/WebDbReader/internal/errors"
	"github.com/JonMunkholm/WebDbReader/internal/response"
	"github.com/JonMunkholm/WebDbReader/internal/schema"
)

// SchemaData represents the database schema data.
type SchemaData struct {
	Tables      []schema.Table `json:"tables"`
	TableCount  int            `json:"table_count"`
	LastRefresh string         `json:"last_refresh"`
}

// Schema returns the cached database schema as JSON.
// Column comments are filtered based on configuration to prevent data leakage.
func (h *Handler) Schema(w http.ResponseWriter, r *http.Request) {
	tables := filterSchemaComments(h.schema.GetTables(), h.cfg.SchemaEndpoint.IncludeComments)
	data := SchemaData{
		Tables:      tables,
		TableCount:  h.schema.TableCount(),
		LastRefresh: h.schema.GetLastRefresh().Format(time.RFC3339),
	}
	response.Write(w, http.StatusOK, response.OK(data))
}

// filterSchemaComments removes column comments from tables if includeComments is false.
// This prevents sensitive information in database comments from being exposed.
func filterSchemaComments(tables []schema.Table, includeComments bool) []schema.Table {
	if includeComments {
		return tables
	}

	for i := range tables {
		for j := range tables[i].Columns {
			tables[i].Columns[j].Comment = ""
		}
	}
	return tables
}

// SchemaRefresh reloads the database schema and returns the updated version.
// Column comments are filtered based on configuration to prevent data leakage.
func (h *Handler) SchemaRefresh(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.Timeouts.SchemaLoad)
	defer cancel()

	if err := h.schema.Load(ctx, h.db); err != nil {
		userErr := errors.SanitizeDBError(err)
		response.Write(w, http.StatusInternalServerError, response.Err(response.CodeInternalError, userErr.Message))
		return
	}

	tables := filterSchemaComments(h.schema.GetTables(), h.cfg.SchemaEndpoint.IncludeComments)
	data := SchemaData{
		Tables:      tables,
		TableCount:  h.schema.TableCount(),
		LastRefresh: h.schema.GetLastRefresh().Format(time.RFC3339),
	}
	response.Write(w, http.StatusOK, response.OK(data))
}
