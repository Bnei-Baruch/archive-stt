package cmd

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/viper"
)

// serverFlags: how a batch command reaches the service that writes (clips, excerpts)
type serverFlags struct {
	ssh, url string
	noSSH    bool
	port     int
}

func (f *serverFlags) base() string {
	if base := strings.TrimRight(f.url, "/"); base != "" {
		return base
	}
	return fmt.Sprintf("http://127.0.0.1:%d", f.port)
}

// session is a batch command's run: the service's base URL, a tunnel to close, Ctrl+C handling
type session struct {
	Base   string
	HTTP   *http.Client
	Ctx    context.Context
	Stop   chan struct{} // the first Ctrl+C: no next unit of work
	tunnel *exec.Cmd
}

// startSession opens the tunnel (unless --no-ssh; a dry run that only reads -- the public proxy) and handles
// Ctrl+C: the first closes Stop (what: what is finished before stopping), the second leaves at once
func startSession(f *serverFlags, dryRun bool, what string) *session {
	s := &session{Base: f.base(), HTTP: &http.Client{Timeout: 60 * time.Second}, Stop: make(chan struct{})}
	switch {
	case dryRun && !f.noSSH:
		s.Base = publicURL
	case !f.noSSH:
		server := f.ssh
		if server == "" {
			server = viper.GetString("markup.ssh")
		}
		if server == "" {
			fatal("the server for the tunnel: --ssh user@host, markup.ssh in config.toml or ARCHIVE_STT_MARKUP_SSH " +
				"(or --no-ssh --url ...)")
		}
		s.tunnel = openTunnel(server, f.port, s.Base, s.HTTP)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.Ctx = ctx
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		fmt.Printf("stopping: %s (Ctrl+C again: leave now)\n", what)
		close(s.Stop)
		<-signals
		cancel()
		s.Exit(130)
	}()
	return s
}

// Exit closes the tunnel and exits
func (s *session) Exit(code int) {
	if s.tunnel != nil {
		s.tunnel.Process.Kill()
	}
	os.Exit(code)
}

func (f *serverFlags) add(flags interface {
	StringVar(*string, string, string, string)
	IntVar(*int, string, int, string)
	BoolVar(*bool, string, bool, string)
}, port int) {
	flags.StringVar(&f.ssh, "ssh", "", "the server for the tunnel, user@host (default: markup.ssh)")
	flags.IntVar(&f.port, "port", port, "the local end of the tunnel")
	flags.BoolVar(&f.noSSH, "no-ssh", false, "no tunnel: call --url directly")
	flags.StringVar(&f.url, "url", "", "the service (default: the tunnel, http://127.0.0.1:PORT)")
}
