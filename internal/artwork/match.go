package artwork

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Steam store search returns many adjacent products (soundtracks, demos,
// artbooks, upgrades) for a game query. Those are never the game's cover.
func isSteamExtra(name string) bool {
	tokens := tokenText(name)
	for _, bad := range []string{
		" soundtrack ", " demo ", " artbook ", " art book ", " comic ",
		" upgrade ", " starter pack ", " season pass ", " dlc ",
		" wallpaper ", " expansion ",
	} {
		if strings.Contains(" "+tokens+" ", bad) {
			return true
		}
	}
	return strings.HasPrefix(tokens, "the art of ")
}

// tokenText folds a title to space-separated lowercase alphanumeric words.
func tokenText(s string) string {
	s = foldText(strings.ToLower(strings.TrimSpace(s)))
	var b strings.Builder
	space := false
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

func titleTokens(s string) []string {
	return strings.Fields(tokenText(s))
}

var editionModifiers = map[string]bool{
	"deluxe": true, "definitive": true, "ultimate": true, "complete": true,
	"gold": true, "anniversary": true, "enhanced": true, "premium": true,
	"special": true, "digital": true, "collector": true, "collectors": true,
	"standard": true, "launch": true, "remastered": true, "remake": true,
}

// trimEditionTokens drops trailing edition phrasing so "Age of Empires IV" and
// "Age of Empires IV: Anniversary Edition" compare equal.
func trimEditionTokens(tokens []string) []string {
	for len(tokens) > 0 {
		last := tokens[len(tokens)-1]
		switch last {
		case "edition":
			tokens = tokens[:len(tokens)-1]
			n := len(tokens)
			if n >= 4 && tokens[n-4] == "game" && tokens[n-3] == "of" &&
				tokens[n-2] == "the" && tokens[n-1] == "year" {
				tokens = tokens[:n-4]
			} else if n > 0 && editionModifiers[tokens[n-1]] {
				tokens = tokens[:n-1]
			}
		case "remastered", "remake", "goty":
			tokens = tokens[:len(tokens)-1]
		default:
			return tokens
		}
	}
	return tokens
}

func sameTokens(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func prefixTokens(all, prefix []string) bool {
	if len(prefix) > len(all) {
		return false
	}
	for i := range prefix {
		if all[i] != prefix[i] {
			return false
		}
	}
	return true
}

func isSequelToken(tok string) bool {
	switch tok {
	case "i", "ii", "iii", "iv", "v", "vi", "vii", "viii", "ix", "x",
		"xi", "xii", "part", "chapter", "episode", "vol", "volume":
		return true
	}
	if tok == "" {
		return false
	}
	for _, r := range tok {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// separatedAfterPrefix reports whether the candidate has a subtitle separator
// (":", " - ", " – ", " — ") right after the query's words. "Hades II" has a
// space after "Hades", not a separator, so it is not accepted for "Hades".
func separatedAfterPrefix(candidate string, queryTokens []string) bool {
	cand := foldText(strings.ToLower(strings.TrimSpace(candidate)))
	want := strings.Join(queryTokens, "")
	if want == "" {
		return false
	}
	have := strings.Builder{}
	for i, r := range cand {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			have.WriteRune(r)
			if have.String() == want {
				// Trademark marks often sit right after the title before the dash.
				rest := strings.TrimLeft(cand[i+utf8.RuneLen(r):], " ®™©\t")
				if rest == "" {
					return false
				}
				for _, sep := range []string{":", "–", "—", "- "} {
					if strings.HasPrefix(rest, sep) {
						return true
					}
				}
				return false
			}
		}
	}
	return false
}

// matchSteamItem picks the result that actually names the catalogue game.
func matchSteamItem(items []steamItem, title string) (steamItem, bool) {
	wantNorm := normalizeTitle(title)
	// Exact normalized match wins over everything.
	for _, item := range items {
		if isSteamExtra(item.Name) {
			continue
		}
		if normalizeTitle(item.Name) == wantNorm {
			return item, true
		}
	}
	wantTokens := trimEditionTokens(titleTokens(title))
	// Next prefer results that differ only by edition wording; a bare prefix
	// match must not win over an exact edition match.
	for _, item := range items {
		if isSteamExtra(item.Name) {
			continue
		}
		if sameTokens(trimEditionTokens(titleTokens(item.Name)), wantTokens) {
			return item, true
		}
	}
	for _, item := range items {
		if isSteamExtra(item.Name) {
			continue
		}
		candTokens := trimEditionTokens(titleTokens(item.Name))
		if len(wantTokens) >= 2 && len(candTokens) > len(wantTokens) && prefixTokens(candTokens, wantTokens) {
			rest := candTokens[len(wantTokens):]
			if !isSequelToken(rest[0]) && separatedAfterPrefix(item.Name, wantTokens) {
				return item, true
			}
		}
	}
	return steamItem{}, false
}

var editionSuffixRe = regexp.MustCompile(`(?i)(?:\s*[-–—:]\s*|\s+)(?:(?:deluxe|definitive|ultimate|complete|gold|anniversary|enhanced|premium|special|digital|collector'?s?|standard|launch)\s+)?edition\s*$`)
var editionTailRe = regexp.MustCompile(`(?i)\s*[-–—:]\s*(?:remastered|remake|goty|game of the year)(?:\s+edition)?\s*$`)
var spacedDashRe = regexp.MustCompile(`\s+[-–—]\s+`)

func stripEditionSuffix(title string) string {
	s := strings.TrimSpace(title)
	for {
		next := editionSuffixRe.ReplaceAllString(s, "")
		next = strings.TrimSpace(editionTailRe.ReplaceAllString(next, ""))
		next = strings.TrimSpace(next)
		if next == s || next == "" {
			return s
		}
		s = next
	}
}

// queryTitles lists Steam search terms from most useful to fallback: a base
// title without edition suffix or long subtitle first, then the full title.
func queryTitles(title string) []string {
	var out []string
	add := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		for _, existing := range out {
			if strings.EqualFold(existing, q) {
				return
			}
		}
		out = append(out, q)
	}
	trimmed := stripEditionSuffix(title)
	primary := trimmed
	if parts := spacedDashRe.Split(trimmed, 2); len(parts) == 2 && len(normalizeTitle(parts[0])) >= 5 {
		primary = parts[0]
	}
	if idx := strings.Index(trimmed, ":"); idx > 0 && len(normalizeTitle(trimmed[:idx])) >= 5 {
		primary = trimmed[:idx]
	}
	add(primary)
	add(trimmed)
	add(title)
	return out
}
