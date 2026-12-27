package forms

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Server serves the endpoint's routes. Create one with [New].
type Server struct {
	settings Settings
	// Now is the clock that stamps each submission.
	Now func() time.Time
	// Client sends the email notice.
	Client *http.Client
	// NotifyURL is where the email notice is posted: PostShiba's emails endpoint.
	NotifyURL string
	// Log is where a failed email notice is reported.
	Log io.Writer

	mu sync.Mutex // serializes access to the data file
}

// New returns a Server for settings with the wall clock, logging to stderr and sending any
// email notice to PostShiba.
func New(settings Settings) *Server {
	return &Server{
		settings:  settings,
		Now:       time.Now,
		Client:    noticeClient(),
		NotifyURL: PostShibaEmailsURL,
		Log:       os.Stderr,
	}
}

// routes maps each path to whether it takes POST (else GET and HEAD).
var routes = map[string]bool{
	"/submit":           true,
	"/submissions":      false,
	"/submissions.json": false,
	"/submissions.csv":  false,
	"/":                 false,
}

// ServeHTTP routes POST /submit, GET /submissions, GET /submissions.json, GET /submissions.csv
// and GET /. Every response carries
// X-Content-Type-Options: nosniff.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	post, known := routes[r.URL.Path]
	if !known {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if post && r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !post && r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	switch r.URL.Path {
	case "/submit":
		s.submit(w, r)
	case "/submissions":
		s.list(w, r, "")
	case "/submissions.json":
		s.list(w, r, "json")
	case "/submissions.csv":
		s.list(w, r, "csv")
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "go-forms ok\n")
	}
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	tooLarge := fmt.Sprintf("body is larger than %d bytes", s.settings.MaxBody)
	if r.ContentLength > s.settings.MaxBody {
		writeError(w, http.StatusRequestEntityTooLarge, tooLarge)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.settings.MaxBody))
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeError(w, http.StatusRequestEntityTooLarge, tooLarge)
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read the body")
		return
	}
	sub, err := ParseFields(r.Header.Get("Content-Type"), body)
	if err != nil {
		var refused *Refused
		errors.As(err, &refused)
		writeError(w, refused.Status, refused.Message)
		return
	}
	at := s.Now()
	// A filled-in honeypot gets the same answer as a real submission, so a bot can't tell it
	// was caught.
	if !sub.Trapped {
		if err := s.appendLine(RecordLine(at, sub.Kind, sub.Fields) + "\n"); err != nil {
			writeError(w, http.StatusInternalServerError, "could not store the submission")
			return
		}
		s.sendNotice(at, sub.Kind, sub.Fields)
	}
	if sub.Kind == Form && s.settings.RedirectURL != "" {
		w.Header().Set("Location", s.settings.RedirectURL)
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	var out bytes.Buffer
	out.WriteString(`{"ok":true,"received_at":`)
	writeString(&out, formatTime(at))
	out.WriteString("}")
	writeJSON(w, http.StatusCreated, out.Bytes())
}

// list answers the stored submissions to the owner: a JSON array when export is empty, else a
// download of them as "json" or "csv".
func (s *Server) list(w http.ResponseWriter, r *http.Request, export string) {
	if s.settings.Token == "" {
		writeError(w, http.StatusForbidden, "listing is off; set FORMS_TOKEN to turn it on")
		return
	}
	if !TokenMatches(s.settings.Token, bearer(r)) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, "missing or wrong bearer token")
		return
	}
	text, err := s.readAll()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read submissions")
		return
	}
	if export != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="submissions.`+export+`"`)
	}
	if export == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, ListCSV(text))
		return
	}
	writeJSON(w, http.StatusOK, []byte(ListJSON(text)))
}

func (s *Server) appendLine(line string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.settings.DataPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// readAll is the data file's text, or "" when nothing has been stored yet.
func (s *Server) readAll() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.settings.DataPath)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", errors.New("data file is not UTF-8")
	}
	return string(data), nil
}

// bearer is the token in an "Authorization: Bearer <token>" header, or "".
func bearer(r *http.Request) string {
	const prefix = "bearer "
	h := r.Header.Get("Authorization")
	if len(h) < len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(h[len(prefix):])
}

func writeJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	var out bytes.Buffer
	out.WriteString(`{"ok":false,"error":`)
	writeString(&out, message)
	out.WriteString("}")
	writeJSON(w, status, out.Bytes())
}
