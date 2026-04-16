package parser

import "strings"

// MDUtilResult holds parsed mdutil -s output.
type MDUtilResult struct {
	Enabled  bool
	Indexing bool
}

// ParseMDUtil parses `mdutil -s /` output.
func ParseMDUtil(data []byte) (*MDUtilResult, error) {
	text := strings.ToLower(string(data))
	result := &MDUtilResult{}
	if strings.Contains(text, "indexing enabled") {
		result.Enabled = true
	}
	if strings.Contains(text, "indexing phase") || strings.Contains(text, "scanning phase") {
		result.Indexing = true
	}
	return result, nil
}
