package i18n

// Words this app means differently from the shared catalog's plain entry. The
// part after the \u0004 names the sense; it is never shown.
var senses = map[string]string{
	"Clear":  "Clear\u0004status",
	"Commit": "Commit\u0004hash",
	"Play":   "Play\u0004game",
}
