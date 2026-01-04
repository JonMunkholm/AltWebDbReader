package handlers

import (
	"net/http"
)

// IndexData contains template data for the index page.
type IndexData struct {
	DefaultQuery string
	DefaultLimit int
}

// Index serves the main application page.
func (h *Handler) Index(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	data := IndexData{
		DefaultQuery: h.cfg.Query.DefaultExampleQuery,
		DefaultLimit: h.cfg.Query.DefaultLimit,
	}
	if err := h.tmpl.Execute(w, data); err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
	}
}
