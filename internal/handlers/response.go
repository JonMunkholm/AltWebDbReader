package handlers

// QueryRequest represents a SQL query request from the client.
type QueryRequest struct {
	Query  string `json:"query"`
	Limit  int    `json:"limit,omitempty"`  // Max rows to return (uses default if not set)
	Cursor string `json:"cursor,omitempty"` // Pagination cursor for fetching next page
}

// ExportRequest represents a CSV export request.
type ExportRequest struct {
	Query string `json:"query"`
}

// GenerateSQLRequest represents an LLM SQL generation request.
type GenerateSQLRequest struct {
	Prompt string `json:"prompt"`
}
