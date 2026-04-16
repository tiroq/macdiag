package analyzer

import (
	"github.com/tiroq/macdiag/internal/model"
)

// Rule is a single diagnostic rule.
type Rule interface {
	Evaluate(s *model.Sample) *model.Finding
}

// Analyzer runs all rules against a sample.
type Analyzer struct {
	rules []Rule
}

// New creates an Analyzer with all built-in rules.
func New() *Analyzer {
	return &Analyzer{
		rules: []Rule{
			&RuleRAMPressure{},
			&RuleDiskFree{},
			&RuleSpotlight{},
			&RuleHeavyProcess{},
			&RuleThermal{},
			&RuleDiskIO{},
			&RulePower{},
		},
	}
}

// Analyze runs all rules and returns the non-nil findings.
func (a *Analyzer) Analyze(s *model.Sample) []model.Finding {
	var findings []model.Finding
	for _, r := range a.rules {
		if f := r.Evaluate(s); f != nil {
			findings = append(findings, *f)
		}
	}
	return findings
}
