package secrets

type VerificationResult struct {
	Result      string `json:"result"`
	Reason      string `json:"reason,omitempty"`
	Message     string `json:"message,omitempty"`
	Source      string `json:"source"`
	Resolution  string `json:"resolution"`
	DurationMs  int64  `json:"durationMs"`
	MaskedValue string `json:"maskedValue,omitempty"`
}

type MappingVerification struct {
	MappingID string `json:"mappingId,omitempty"`
	ID        string `json:"id"`
	Alias     string `json:"alias"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message,omitempty"`
}

type GroupVerification struct {
	Items    []MappingVerification `json:"items"`
	Resolved int                   `json:"resolved"`
	Total    int                   `json:"total"`
}
