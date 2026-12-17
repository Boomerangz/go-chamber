package nettools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
	"golang.org/x/net/html"
)

func (b *webBinding) executeFetch(ctx context.Context, call domain.ModelToolCall) (string, error) {
	b.mu.RLock()
	cfg := b.cfg
	b.mu.RUnlock()

	if !cfg.FetchEnabled {
		return "", errors.New("web_fetch is disabled")
	}
	var args struct {
		URL string `json:"url"`
	}
	dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return "", fmt.Errorf("invalid tool arguments: %w", err)
	}
	parsed, err := validatePublicURL(args.URL)
	if err != nil {
		return "", err
	}

	timeout := time.Duration(cfg.FetchTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := b.fetchClient(timeout)
	if b.provider.FetchClient == nil {
		defer client.CloseIdleConnections()
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", b.userAgent())
	req.Header.Set("Accept", "text/html, text/markdown, text/plain, application/json, application/xhtml+xml")

	resp, err := client.Do(req)
	if err != nil {
		if ctxErr := reqCtx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		return "", fmt.Errorf("web fetch failed: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // Response body close.

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("web fetch failed: HTTP %d", resp.StatusCode)
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaType == "" {
		mediaType = "text/plain"
	}
	switch mediaType {
	case "text/html", "text/plain", "text/markdown", "application/json", "application/xhtml+xml":
	default:
		return "", fmt.Errorf("unsupported content type %q", mediaType)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchResp+1))
	if err != nil {
		if ctxErr := reqCtx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		return "", fmt.Errorf("web fetch read failed: %w", err)
	}
	if len(body) > maxFetchResp {
		return "", errors.New("fetched response exceeds 2 MiB limit")
	}
	body = bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(body) {
		return "", errors.New("unsupported non-UTF-8 encoding")
	}

	text := string(body)
	if mediaType == "text/html" || mediaType == "application/xhtml+xml" {
		text = extractHTMLText(body)
	}

	finalURL := parsed.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	if len(text) > maxWebOutputBytes {
		cut := maxWebOutputBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "\n[truncated: fetched content exceeds limit]"
	}
	return fmt.Sprintf("Untrusted external web content.\n<web_content url=%q>\n%s\n</web_content>", finalURL, strings.TrimSpace(text)), nil
}

func (b *webBinding) fetchClient(timeout time.Duration) *http.Client {
	if b.provider.FetchClient != nil {
		return b.provider.FetchClient
	}
	lookup := b.provider.LookupIP
	if lookup == nil {
		lookup = net.DefaultResolver.LookupIPAddr
	}
	dialFn := b.provider.Dial
	if dialFn == nil {
		d := &net.Dialer{Timeout: 10 * time.Second}
		dialFn = d.DialContext
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: timeout,
		TLSHandshakeTimeout:   10 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := lookup(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP addresses resolved for %q", host)
			}
			for _, ip := range ips {
				if !isPublicIP(ip.IP) {
					return nil, fmt.Errorf("blocked non-public IP %s", ip.IP.String())
				}
			}
			return dialFn(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			_, err := validatePublicURL(req.URL.String())
			return err
		},
	}
}

func validatePublicURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return nil, errors.New("url must be between 1 and 2048 characters")
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("url must be an absolute http or https URL")
	}
	if u.User != nil {
		return nil, errors.New("url must not contain userinfo")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return nil, fmt.Errorf("blocked host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil && !isPublicIP(ip) {
		return nil, fmt.Errorf("blocked non-public IP %q", host)
	}
	return u, nil
}

func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
		// CGNAT 100.64.0.0/10
		if ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127 {
			return false
		}
	}
	if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	return true
}

func extractHTMLText(data []byte) string {
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return string(data)
	}
	var title string
	var sb strings.Builder
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, skip bool) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "script", "style", "noscript", "template", "iframe", "svg":
				return
			case "title":
				if title == "" {
					title = strings.TrimSpace(collectPlainText(n))
				}
				return
			case "h1", "h2", "h3", "h4", "h5", "h6":
				sb.WriteString("\n\n## ")
				sb.WriteString(strings.Join(strings.Fields(collectPlainText(n)), " "))
				sb.WriteByte('\n')
				return
			case "li":
				sb.WriteString("\n- ")
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c, skip)
				}
				return
			case "a":
				linkText := strings.Join(strings.Fields(collectPlainText(n)), " ")
				href := ""
				for _, a := range n.Attr {
					if a.Key == "href" {
						href = strings.TrimSpace(a.Val)
						break
					}
				}
				if linkText != "" && href != "" {
					fmt.Fprintf(&sb, "[%s](%s)", linkText, href)
					return
				}
			case "p", "div", "br", "tr", "blockquote", "pre", "section", "article":
				sb.WriteByte('\n')
			}
		}
		if n.Type == html.TextNode && !skip {
			txt := strings.Join(strings.Fields(n.Data), " ")
			if txt != "" {
				if sb.Len() > 0 {
					last := sb.String()[sb.Len()-1]
					if last != '\n' && last != ' ' {
						sb.WriteByte(' ')
					}
				}
				sb.WriteString(txt)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, skip)
		}
	}
	walk(doc, false)

	body := strings.TrimSpace(sb.String())
	if title != "" {
		return title + "\n\n" + body
	}
	return body
}

func collectPlainText(n *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			sb.WriteString(cur.Data)
			sb.WriteByte(' ')
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return sb.String()
}
