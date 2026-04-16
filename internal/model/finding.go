package model

type Finding struct {
	RuleID         string         `json:"rule_id"`
	Title          string         `json:"title"`
	Severity       string         `json:"severity"`
	Confidence     float64        `json:"confidence"`
	Summary        string         `json:"summary"`
	Evidence       map[string]any `json:"evidence,omitempty"`
	Recommendation []string       `json:"recommendation,omitempty"`
}

const (
	SeverityInfo   = "INFO"
	SeverityLow    = "LOW"
	SeverityMedium = "MEDIUM"
	SeverityHigh   = "HIGH"
)
