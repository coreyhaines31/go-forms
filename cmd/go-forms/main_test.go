package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// lockedBuffer is a bytes.Buffer that run's goroutine and the test can share.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func envOf(pairs map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := pairs[name]
		return v, ok
	}
}

func noListen(t *testing.T) func(string, string) (net.Listener, error) {
	return func(string, string) (net.Listener, error) {
		t.Fatal("run listened despite a bad setting")
		return nil, nil
	}
}

func TestABadSettingExits2WithoutListening(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), envOf(map[string]string{"FORMS_PORT": "0"}), &stderr, noListen(t))
	if code != 2 {
		t.Fatalf("got exit %d, want 2", code)
	}
	if got := stderr.String(); got != "go-forms: FORMS_PORT must be 1 to 65535\n" {
		t.Fatalf("got stderr %q", got)
	}
}

func TestAPortThatCannotBeOpenedExits1(t *testing.T) {
	var stderr bytes.Buffer
	listen := func(string, string) (net.Listener, error) { return nil, errors.New("address in use") }
	code := run(context.Background(), envOf(map[string]string{"FORMS_PORT": "9123"}), &stderr, listen)
	if code != 1 {
		t.Fatalf("got exit %d, want 1", code)
	}
	if got := stderr.String(); got != "go-forms: could not serve on 127.0.0.1:9123\n" {
		t.Fatalf("got stderr %q", got)
	}
}

func TestRunServesOnTheConfiguredAddressUntilCanceled(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"FORMS_TOKEN": "tok", "FORMS_DATA": filepath.Join(dir, "s.jsonl"), "FORMS_PORT": "9124"}
	asked := make(chan string, 1)
	addrs := make(chan string, 1)
	listen := func(network, address string) (net.Listener, error) {
		asked <- address
		ln, err := net.Listen(network, "127.0.0.1:0")
		if err == nil {
			addrs <- ln.Addr().String()
		}
		return ln, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	var stderr lockedBuffer
	done := make(chan int, 1)
	go func() { done <- run(ctx, envOf(env), &stderr, listen) }()
	if got := <-asked; got != "127.0.0.1:9124" {
		t.Fatalf("listened on %s, want 127.0.0.1:9124", got)
	}
	base := "http://" + <-addrs
	res, err := http.Post(base+"/submit", "application/x-www-form-urlencoded", strings.NewReader("a=1"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatalf("got %d", res.StatusCode)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("got exit %d, want 0", code)
	}
	if got := stderr.String(); !strings.HasPrefix(got, "go-forms: listening on "+base+" (data: "+env["FORMS_DATA"]+", listing: on") {
		t.Fatalf("got stderr %q", got)
	}
}

// TestTheBinaryServesAndStopsOnSIGTERM builds go-forms and runs it end to end on a loopback
// port: it stores a submission, lists it with the token, and exits 0 on SIGTERM.
func TestTheBinaryServesAndStopsOnSIGTERM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGTERM is not available on Windows")
	}
	bin := buildBinary(t)
	dir := t.TempDir()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	data := filepath.Join(dir, "subs.jsonl")
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "FORMS_TOKEN=e2e-token", "FORMS_DATA="+data, "FORMS_PORT="+strconv.Itoa(port), "FORMS_HOST=127.0.0.1")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill() })
	lines := bufio.NewReader(stderr)
	first, err := lines.ReadString('\n')
	if err != nil {
		t.Fatalf("reading the startup line: %v", err)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	if want := "go-forms: listening on " + base + " (data: " + data + ", listing: on"; !strings.HasPrefix(first, want) {
		t.Fatalf("got startup line %q, want it to start with %q", first, want)
	}
	go io.Copy(io.Discard, lines)

	res, err := http.Post(base+"/submit", "application/json", strings.NewReader(`{"email":"ada@example.com"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatalf("submit: got %d", res.StatusCode)
	}
	req, _ := http.NewRequest("GET", base+"/submissions", nil)
	req.Header.Set("Authorization", "Bearer e2e-token")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(body), `"kind":"json","fields":{"email":"ada@example.com"}`) {
		t.Fatalf("listing: got %s", body)
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("go-forms did not exit cleanly on SIGTERM: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("go-forms did not stop within 20s of SIGTERM")
	}
}

func TestTheBinaryExits2ForABadSetting(t *testing.T) {
	cmd := exec.Command(buildBinary(t))
	cmd.Env = append(os.Environ(), "FORMS_HOST=10.0.0.1")
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("got %v, want exit status 2", err)
	}
	if got := string(out); got != "go-forms: FORMS_HOST must be 127.0.0.1 or 0.0.0.0\n" {
		t.Fatalf("got output %q", got)
	}
}

// buildBinary builds go-forms into a temporary directory and returns its path.
func buildBinary(t *testing.T) string {
	t.Helper()
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go tool is not on PATH")
	}
	bin := filepath.Join(t.TempDir(), "go-forms")
	if out, err := exec.Command(goTool, "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}
