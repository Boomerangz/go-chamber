package rtcsignal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client exchanges an encrypted WebRTC SDP offer/answer with a go-chamber host
// via the external zero-trust rendezvous relay.
type Client struct {
	offerURL   string
	secret     string
	roomID     string
	httpClient *http.Client
	now        func() time.Time
}

func NewClient(baseURL, secret string, hc *http.Client) (*Client, error) {
	if secret == "" {
		return nil, ErrEmptySecret
	}
	roomID := DeriveRoomID(secret)
	offerURL, err := buildOfferHTTPURL(baseURL, roomID)
	if err != nil {
		return nil, err
	}
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{
		offerURL:   offerURL,
		secret:     secret,
		roomID:     roomID,
		httpClient: hc,
		now:        time.Now,
	}, nil
}

func buildOfferHTTPURL(base, roomID string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid signaling URL %q", base)
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	case "http", "https":
	default:
		return "", fmt.Errorf("unsupported signaling URL scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/rooms/" + roomID + "/offer"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// ExchangeOffer encrypts offer, posts it to the rendezvous relay, and decrypts
// the authenticated answer from the remote host.
func (c *Client) ExchangeOffer(ctx context.Context, offer SDPMessage) (SDPMessage, error) {
	offerID, err := RandomOfferID()
	if err != nil {
		return SDPMessage{}, err
	}
	if offer.TS == 0 {
		offer.TS = c.now().Unix()
	}
	env, err := Seal(c.secret, c.roomID, RoleOffer, offerID, offer)
	if err != nil {
		return SDPMessage{}, err
	}
	body, err := json.Marshal(env)
	if err != nil {
		return SDPMessage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.offerURL, bytes.NewReader(body))
	if err != nil {
		return SDPMessage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return SDPMessage{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRelayBodyBytes))
	if err != nil {
		return SDPMessage{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return SDPMessage{}, fmt.Errorf("rendezvous signaling HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var ansEnv Envelope
	if err := json.Unmarshal(raw, &ansEnv); err != nil {
		return SDPMessage{}, fmt.Errorf("invalid rendezvous answer: %w", err)
	}
	if ansEnv.Error != "" {
		return SDPMessage{}, fmt.Errorf("rendezvous host error: %s", ansEnv.Error)
	}
	return Open(c.secret, c.roomID, RoleAnswer, offerID, ansEnv, c.now())
}
