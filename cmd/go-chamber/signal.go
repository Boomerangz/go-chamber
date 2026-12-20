package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/rtcsignal"
)

func runSignalCommand(ctx context.Context, args []string, out, errOut io.Writer) int {
	fl := flag.NewFlagSet("go-chamber signal", flag.ContinueOnError)
	fl.SetOutput(errOut)
	addr := fl.String("addr", ":8787", "listen address for the zero-trust WebRTC rendezvous relay")
	offerTimeout := fl.Duration("offer-timeout", 15*time.Second, "max time to wait for a host SDP answer")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "go-chamber signal:", err)
		return 1
	}
	relay := rtcsignal.NewRelay(rtcsignal.RelayConfig{OfferTimeout: *offerTimeout})
	srv := &http.Server{
		Handler:           relay.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	_, _ = fmt.Fprintf(out, "go-chamber signal listening on %s\n", ln.Addr().String())
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			_, _ = fmt.Fprintln(errOut, "go-chamber signal:", err)
			return 1
		}
		return 0
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return 0
	}
}
