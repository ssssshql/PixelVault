package photos

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gpix/internal/device"
)

// Endpoints are the Photos RPC targets. They are values, not constants, so an
// offline test can point every call at a loopback server; production never
// overrides them.
type Endpoints struct {
	Exchange    string // oauth2 ac2dm exchange (oauth_token -> master token)
	Refresh     string // oauth2 Photos-scope exchange (master -> bearer)
	Validate    string // HashCheck RPC that proves the bearer belongs to Photos
	Upload      string // resumable initial request, then PUT to ?upload_id=
	Commit      string // commit upload, returns the media key
	CreateAlbum string // create album seeded with media keys
	AddToAlbum  string // append media keys to an existing album
	Trash       string // trash by dedup key
	Download    string // prepare an original-resolution content URL
	LibrarySync string // incremental library & collections sync
}

const rpcBase = "https://photosdata-pa.googleapis.com/6439526531001121323/"
const downloadRPC = "https://photosdata-pa.googleapis.com/$rpc/social.frontend.photos.preparedownloaddata.v1.PhotosPrepareDownloadDataService/PhotosPrepareDownload"

// Production endpoints. The numeric ids are the RPC method identifiers the
// Photos client uses on the photosdata channel.
func DefaultEndpoints() Endpoints {
	return Endpoints{
		Exchange:    "https://android.clients.google.com/auth",
		Refresh:     "https://android.googleapis.com/auth",
		Validate:    rpcBase + "5084965799730810217",
		Upload:      "https://photos.googleapis.com/data/upload/uploadmedia/interactive",
		Commit:      rpcBase + "16538846908252377752",
		CreateAlbum: rpcBase + "8386163679468898444",
		AddToAlbum:  rpcBase + "484917746253879292",
		Trash:       rpcBase + "17490284929287180316",
		Download:    downloadRPC,
		LibrarySync: rpcBase + "18047484249733410717",
	}
}

// Options configures a Client.
type Options struct {
	// Proxy is an optional http:// or socks5:// URL applied to every request.
	Proxy string
	// Endpoints overrides the RPC targets; nil means DefaultEndpoints().
	Endpoints *Endpoints
	// MaxDownloadBytes caps a single downloaded carrier. Zero uses the 9 GB
	// hard limit of an MP4 carrier.
	MaxDownloadBytes int64
}

const maxCarrierBytes int64 = 9_000_000_000

// Client speaks the private Photos protocol. It holds no credentials: every
// call takes a bearer token minted by Auth.
type Client struct {
	http        *http.Client
	ep          Endpoints
	maxDownload int64
}

func New(opts Options) (*Client, error) {
	base := &http.Client{Transport: newTransport()}
	tr := base.Transport.(*http.Transport)
	if p := strings.TrimSpace(opts.Proxy); p != "" {
		u, err := url.Parse(p)
		if err != nil || u.Host == "" {
			return nil, errors.New("photos: invalid proxy URL")
		}
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return nil, errors.New("photos: proxy scheme must be http, https, socks5 or socks5h")
		}
		tr.Proxy = http.ProxyURL(u)
	}
	// Auth exchanges are small and must not hang; content downloads stream and
	// are bounded by the caller's context instead.
	base.Timeout = 2 * time.Minute
	base.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	ep := DefaultEndpoints()
	if opts.Endpoints != nil {
		ep = *opts.Endpoints
	}
	max := opts.MaxDownloadBytes
	if max == 0 {
		max = maxCarrierBytes
	}
	if max < 1 || max > maxCarrierBytes {
		return nil, fmt.Errorf("photos: download bound must be 1..%d", maxCarrierBytes)
	}
	return &Client{http: base, ep: ep, maxDownload: max}, nil
}

// newTransport keeps certificate validation on and TLS at 1.2+, and never keeps
// a jar: this client must be credential-free apart from explicit headers.
func newTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: 3 * time.Minute,
	}
}

// HTTP exposes the underlying client so Auth can share the same transport.
func (c *Client) HTTP() *http.Client { return c.http }

// Error is a non-2xx answer from Google, reduced to machine-readable facts.
// The raw body is deliberately dropped: RPC bodies can contain media keys and
// signed URLs.
type Error struct {
	Op       string
	Status   int
	BodyKind string // "protobuf", "html", "json", "empty", "unknown"
}

func (e *Error) Error() string {
	return fmt.Sprintf("photos: %s failed: HTTP %d (%s)", e.Op, e.Status, e.BodyKind)
}

// rpc issues one protobuf POST with a bearer attached.
func (c *Client) rpc(ctx context.Context, bearer, op, endpoint string, body []byte) ([]byte, error) {
	return c.do(ctx, bearer, op, "POST", endpoint, body, protoHeaders())
}

// authedRPC is rpc bound to a Session. Read-only calls get one transparent
// replay after a 401 with a freshly minted bearer; mutating calls never replay
// because a lost response may already have taken effect upstream.
func (c *Client) authedRPC(ctx context.Context, sess *Session, op, endpoint string, body []byte, safe bool) ([]byte, error) {
	token, err := sess.Token(ctx, c)
	if err != nil {
		return nil, err
	}
	raw, err := c.do(ctx, token, op, "POST", endpoint, body, protoHeaders())
	if err == nil || !safe {
		return raw, err
	}
	var ge *Error
	if errors.As(err, &ge) && ge.Status == 401 {
		sess.Invalidate(token)
		if token, err = sess.Token(ctx, c); err != nil {
			return nil, err
		}
		return c.do(ctx, token, op, "POST", endpoint, body, protoHeaders())
	}
	return nil, err
}

func protoHeaders() http.Header {
	h := http.Header{}
	h.Set("Content-Type", "application/x-protobuf")
	h.Set("Accept-Encoding", "gzip")
	h.Set("Accept-Language", device.Locale)
	h.Set("User-Agent", device.UserAgent())
	// Two opaque client extensions the Photos app attaches to every RPC.
	h.Set("X-Goog-Ext-173412678-Bin", "CgcIAhClARgC")
	h.Set("X-Goog-Ext-174067345-Bin", "CgIIAg==")
	return h
}

// httpNewRequest builds a buffered POST, used by the small protobuf handshakes.
func httpNewRequest(ctx context.Context, endpoint string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("photos: build request: %w", err)
	}
	req.ContentLength = int64(len(body))
	return req, nil
}

// httpNewRequestStream builds a POST with an unknown length, which makes the
// transport use chunked encoding as the Photos client does for carriers.
func httpNewRequestStream(ctx context.Context, endpoint string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("photos: build request: %w", err)
	}
	req.ContentLength = -1
	return req, nil
}

func (c *Client) do(ctx context.Context, bearer, op, method, endpoint string, body []byte, h http.Header) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("photos: %s: build request: %w", op, err)
	}
	req.ContentLength = int64(len(body))
	for k, vs := range h {
		req.Header[k] = vs
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("photos: %s: transport: %w", op, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("photos: %s: read body: %w", op, err)
	}
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		zr, zerr := gzip.NewReader(bytes.NewReader(raw))
		if zerr == nil {
			if decoded, derr := io.ReadAll(io.LimitReader(zr, 8<<20)); derr == nil {
				raw = decoded
			}
			zr.Close()
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &Error{Op: op, Status: resp.StatusCode, BodyKind: bodyKind(raw, resp.Header.Get("Content-Type"))}
	}
	return raw, nil
}

func bodyKind(raw []byte, contentType string) string {
	if len(raw) == 0 {
		return "empty"
	}
	kind, _, _ := mime.ParseMediaType(contentType)
	switch kind {
	case "application/x-protobuf", "application/protobuf":
		return "protobuf"
	case "text/html", "application/xhtml+xml":
		return "html"
	case "application/json":
		return "json"
	}
	if strings.HasPrefix(http.DetectContentType(raw), "text/html") {
		return "html"
	}
	return "unknown"
}

// exchange performs a form-encoded oauth2 token exchange and returns the
// key=value response as a map.
func (c *Client) exchange(ctx context.Context, op, endpoint string, form url.Values, headers map[string]string) (map[string]string, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("photos: %s: build request: %w", op, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", device.AuthUserAgent())
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("photos: %s: transport: %w", op, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, fmt.Errorf("photos: %s: read body: %w", op, err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(strings.TrimRight(line, "\r"), "=")
		if !ok || k == "" {
			continue
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("photos: %s: duplicate %q in response", op, k)
		}
		out[k] = v
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || out["Error"] != "" {
		reason := out["Error"]
		switch reason {
		case "BadAuthentication", "NeedsBrowser", "ServiceUnavailable":
		default:
			reason = "unknown"
		}
		return nil, &AuthError{Op: op, Status: resp.StatusCode, Reason: reason}
	}
	return out, nil
}

// AuthError is a credential rejection, never a transport failure.
type AuthError struct {
	Op     string
	Status int
	Reason string // allowlisted: BadAuthentication, NeedsBrowser, ServiceUnavailable, unknown
}

func (e *AuthError) Error() string {
	switch e.Reason {
	case "BadAuthentication":
		// The single most common cause is a stale or wrong cookie, so the message
		// names both possibilities instead of echoing the bare Google code.
		return fmt.Sprintf(
			"photos: %s rejected (HTTP %d, BadAuthentication) — oauth_token 无效或已过期。"+
				"请重新打开授权页，点「我同意」后 30 秒内复制 Cookie 里的 oauth_token（不是 oauth_token_4）再试",
			e.Op, e.Status)
	case "NeedsBrowser":
		return fmt.Sprintf("photos: %s rejected (HTTP %d, NeedsBrowser) — 该账号需要浏览器内完成验证，请先在浏览器登录一次", e.Op, e.Status)
	case "ServiceUnavailable":
		return fmt.Sprintf("photos: %s rejected (HTTP %d, ServiceUnavailable) — Google 服务暂时不可用，稍后重试", e.Op, e.Status)
	}
	return fmt.Sprintf("photos: %s rejected (HTTP %d, %s)", e.Op, e.Status, e.Reason)
}

// parseExpiry reads the oauth2 "Expiry" second timestamp.
func parseExpiry(s string) (time.Time, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}, errors.New("photos: invalid token expiry")
	}
	return time.Unix(n, 0), nil
}
