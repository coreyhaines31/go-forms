// Command go-forms reads FORMS_* settings from the environment and serves the form endpoint
// until Ctrl-C or SIGTERM.
//
// It exits 0 after a clean shutdown, 1 when it cannot serve, and 2 for a bad setting.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	forms "github.com/coreyhaines31/go-forms"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.LookupEnv, os.Stderr, net.Listen)
	stop()
	os.Exit(code)
}

// run serves until ctx is done and returns the exit code. listen opens the listening socket,
// such as net.Listen.
func run(ctx context.Context, lookup func(string) (string, bool), stderr io.Writer, listen func(network, address string) (net.Listener, error)) int {
	settings, where, err := forms.SettingsFrom(lookup)
	if err != nil {
		fmt.Fprintf(stderr, "go-forms: %v\n", err)
		return 2
	}
	ln, err := listen("tcp", where.Addr())
	if err != nil {
		fmt.Fprintf(stderr, "go-forms: could not serve on %s\n", where.Addr())
		return 1
	}
	srv := &http.Server{
		Handler:           forms.New(settings),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	fmt.Fprintf(stderr, "go-forms: listening on http://%s (data: %s, listing: %s, email: %s)\n",
		ln.Addr(), settings.DataPath, onOff(settings.Token != ""), onOff(forms.NoticeOn(settings)))
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		fmt.Fprintf(stderr, "go-forms: %v\n", err)
		return 1
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(stderr, "go-forms: %v\n", err)
		return 1
	}
	return 0
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
