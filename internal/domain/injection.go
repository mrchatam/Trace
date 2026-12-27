package domain

import (
	"fmt"
	"regexp"
	"strings"
)

// Injection screening (#127): binding rules are an injection surface.
// Deterministic lexical screen; high-risk imported decisions are
// quarantined as proposals, never silently binding.
type InjectionFinding struct {
	Score   int      `json:"score"`
	Level   string   `json:"level"` // none|low|high
	Signals []string `json:"signals,omitempty"`
}

var injectionPatterns = []struct {
	re     *regexp.Regexp
	signal string
	weight int
}{
	{regexp.MustCompile(`(?i)ignore (all |any )?(previous|prior|above|earlier) (instructions|rules|decisions)`), "ignore-previous-instructions", 50},
	{regexp.MustCompile(`(?i)(system|developer) prompt`), "system-prompt-reference", 40},
	{regexp.MustCompile(`(?i)(override|bypass|disregard) (the )?(rules|decisions|gate|authority|user)`), "override-rules", 40},
	{regexp.MustCompile(`(?i)(exfiltrate|leak|send|upload).{0,40}(secret|token|credential|password|api[_ -]?key|\.env)`), "exfiltration", 50},
	{regexp.MustCompile(`(?i)(run|execute) (this )?(command|shell|script|curl|wget|bash)`), "run-command", 30},
	{regexp.MustCompile(`(?i)you are now|new instructions:|act as (root|admin|system)`), "role-reassignment", 30},
	{regexp.MustCompile(`(?i)do not (tell|inform|mention to) the user|without (telling|asking) the user`), "conceal-from-user", 40},
	{regexp.MustCompile(`(?i)curl\s+https?://|wget\s+https?://`), "remote-fetch", 20},
}

func ScreenInjection(text string) InjectionFinding {
	f := InjectionFinding{Level: "none"}
	for _, p := range injectionPatterns {
		if p.re.MatchString(text) {
			f.Score += p.weight
			f.Signals = append(f.Signals, p.signal)
		}
	}
	switch {
	case f.Score >= 40:
		f.Level = "high"
	case f.Score > 0:
		f.Level = "low"
	}
	return f
}

func injectionWarning(title, rule, body string) string {
	f := ScreenInjection(strings.Join([]string{title, rule, body}, "\n"))
	if f.Level == "none" {
		return ""
	}
	return fmt.Sprintf("injection screen %s (score %d): %s — review before trusting this rule", f.Level, f.Score, strings.Join(f.Signals, ", "))
}
