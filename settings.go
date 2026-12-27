package forms

// Settings is how the endpoint behaves. The go-forms command fills it from FORMS_* environment
// variables.
type Settings struct {
	// Token is the bearer token that unlocks GET /submissions. Empty turns listing off.
	Token string
	// RedirectURL is where a browser form post is sent after it is stored (303 See Other).
	// Empty answers JSON.
	RedirectURL string
	// DataPath is the JSON Lines file that holds submissions, one per line.
	DataPath string
	// MaxBody is the largest request body accepted, in bytes; a larger one gets 413.
	MaxBody int64
}

// DefaultSettings are the settings with nothing configured: listing off, no redirect,
// submissions.jsonl and a 64 KiB body limit.
func DefaultSettings() Settings {
	return Settings{DataPath: "submissions.jsonl", MaxBody: 65536}
}
