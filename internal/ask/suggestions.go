package ask

import (
	"regexp"
	"strings"
)

var suggestionPrefixRe = regexp.MustCompile(`^\s*(?:[-*•]+|\d+[.)])\s*`)

// ExtractSuggestions parses an optional trailing <suggestions>...</suggestions>
// block emitted by the agent at the end of a completed reply, returning the
// clean reply text (with the tag block removed) and up to 3 concise next-step
// suggestions. Only inspects the LAST <suggestions> tag (and ignores tags
// inside fenced code blocks) so earlier mentions in prose never truncate text.
func ExtractSuggestions(text string) (string, []string) {
	if text == "" {
		return "", nil
	}
	lower := strings.ToLower(text)
	openIdx := strings.LastIndex(lower, "<suggestions>")
	if openIdx < 0 {
		return text, nil
	}
	// If the prefix has an odd number of triple-backtick fences, the tag sits
	// inside a fenced code block (documentation/example) — leave it untouched.
	if strings.Count(text[:openIdx], "```")%2 == 1 {
		return text, nil
	}
	afterOpen := text[openIdx+len("<suggestions>"):]
	afterOpenLower := lower[openIdx+len("<suggestions>"):]
	closeRel := strings.Index(afterOpenLower, "</suggestions>")
	var body string
	if closeRel >= 0 {
		// Only treat as a trailing suggestion block if nothing meaningful follows </suggestions>.
		trailing := strings.TrimSpace(afterOpen[closeRel+len("</suggestions>"):])
		if trailing != "" {
			return text, nil
		}
		body = afterOpen[:closeRel]
	} else {
		// Unclosed trailing tag (e.g. truncated stream).
		body = afterOpen
	}
	clean := strings.TrimRight(text[:openIdx], " \t\r\n")
	return clean, parseSuggestionLines(body)
}

func parseSuggestionLines(body string) []string {
	var out []string
	seen := map[string]bool{}
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		line = suggestionPrefixRe.ReplaceAllString(line, "")
		line = strings.TrimSpace(line)
		line = strings.Trim(line, `"'`+"`")
		line = strings.TrimSpace(line)
		if len([]rune(line)) < 3 {
			continue
		}
		if len([]rune(line)) > 72 {
			line = Fit(line, 72)
		}
		key := strings.ToLower(line)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, line)
		if len(out) == 3 {
			break
		}
	}
	return out
}
