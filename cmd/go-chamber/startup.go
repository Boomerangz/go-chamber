package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
)

// tokenFile loads the access token, creating it on first use; fresh says
// it was just created.
func tokenFile(path string) (token string, fresh bool, err error) {
	if b, err := os.ReadFile(path); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, false, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", false, err
	}
	t := hex.EncodeToString(buf)
	return t, true, os.WriteFile(path, []byte(t+"\n"), 0o600)
}

// announce says where go-chamber listens. The URL carries the token only
// when the token was just made or the output is a terminal: under launchd
// stdout is a log file anyone with the account can read, kept with no
// particular mode, and the token is the master key.
func announce(out io.Writer, addr, token, tokenPath string, fresh, terminal bool) {
	if fresh || terminal {
		_, _ = fmt.Fprintf(out, "go-chamber listening on http://%s/?token=%s\n", addr, token)
		return
	}
	_, _ = fmt.Fprintf(out, "go-chamber listening on http://%s/ (log in with the token in %s)\n", addr, tokenPath)
}

// isTerminal reports whether out is an interactive terminal.
func isTerminal(out io.Writer) bool {
	f, ok := out.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0 && f.Name() != os.DevNull
}

// exposedWithoutTLS reports whether addr listens beyond this machine. The
// server speaks plain HTTP, so the token and the cookie then cross the
// network in clear unless a TLS proxy stands in front.
func exposedWithoutTLS(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return true
	}
	if host == "localhost" {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}
