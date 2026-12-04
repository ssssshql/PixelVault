// Package photos implements the Google Photos Android protocol: the oauth2
// exchanges that turn a browser cookie into a usable bearer, and the photo
// library RPCs that create, list, trash and download media.
package photos

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"gpix/internal/device"
	"gpix/internal/wire"
)

// Account is the persisted identity of one Google login. MasterToken and
// AndroidID are credentials: they can mint new bearers indefinitely.
type Account struct {
	Email       string    `json:"email"`
	AndroidID   string    `json:"android_id"`
	MasterToken string    `json:"master_token"`
	CreatedAt   time.Time `json:"created_at"`
}

// Session is a live bearer for one Account.
type Session struct {
	Account Account
	mu      sync.Mutex
	bearer  string
	expiry  time.Time
}

// Auth performs the oauth2 exchanges. It shares the Client's transport so proxy
// settings apply uniformly.
type Auth struct{ c *Client }

func NewAuth(c *Client) *Auth { return &Auth{c: c} }

// Login turns an EmbeddedSetup oauth_token cookie value into an Account. The
// account is not persisted here; the caller decides where credentials live.
func (a *Auth) Login(ctx context.Context, oauthToken string) (Account, error) {
	token := normalizeOAuthToken(oauthToken)
	if token == "" {
		return Account{}, errors.New("photos: oauth_token is empty or malformed")
	}
	androidID, err := device.NewAndroidID()
	if err != nil {
		return Account{}, err
	}
	form := url.Values{
		"accountType":                  {"HOSTED_OR_GOOGLE"},
		"Email":                        {"oauth-token@example.com"},
		"has_permission":               {"1"},
		"add_account":                  {"1"},
		"ACCESS_TOKEN":                 {"1"},
		"Token":                        {token},
		"service":                      {"ac2dm"},
		"source":                       {"android"},
		"androidId":                    {androidID},
		"device_country":               {device.Country},
		"operatorCountry":              {device.Country},
		"lang":                         {"en"},
		"sdk_version":                  {device.SDKLegacy},
		"google_play_services_version": {device.PlayServices},
		"client_sig":                   {device.PlaySig},
		"callerSig":                    {device.PlaySig},
		"droidguard_results":           {"dummy123"},
	}
	values, err := a.c.exchange(ctx, "login", a.c.ep.Exchange, form, nil)
	if err != nil {
		return Account{}, err
	}
	email := strings.ToLower(strings.TrimSpace(values["Email"]))
	master := values["Token"]
	if email == "" || master == "" {
		return Account{}, errors.New("photos: login response missing Email or Token")
	}
	return Account{Email: email, AndroidID: androidID, MasterToken: master, CreatedAt: time.Now().UTC()}, nil
}

// Refresh mints a Photos-scoped bearer from the stored master token.
func (a *Auth) Refresh(ctx context.Context, acct Account) (string, time.Time, error) {
	form := url.Values{
		"androidId":                    {acct.AndroidID},
		"app":                          {device.PhotosPackage},
		"callerPkg":                    {device.PhotosPackage},
		"callerSig":                    {device.PhotosSig},
		"client_sig":                   {device.PhotosSig},
		"device_country":               {device.Country},
		"Email":                        {acct.Email},
		"google_play_services_version": {device.PlayServices},
		"lang":                         {device.Locale},
		"oauth2_foreground":            {"1"},
		"operatorCountry":              {device.Country},
		"sdk_version":                  {device.SDK},
		"service":                      {device.PhotosScopes},
		"source":                       {"android"},
		"Token":                        {acct.MasterToken},
	}
	values, err := a.c.exchange(ctx, "refresh", a.c.ep.Refresh, form, map[string]string{
		"app":    device.PhotosPackage,
		"device": acct.AndroidID,
	})
	if err != nil {
		return "", time.Time{}, err
	}
	if values["TokenEncrypted"] == "1" {
		return "", time.Time{}, errors.New("photos: Google returned an encrypted token; this account requires a fresh oauth_token")
	}
	bearer := values["Auth"]
	expiry, err := parseExpiry(values["Expiry"])
	if err != nil {
		return "", time.Time{}, err
	}
	if bearer == "" {
		return "", time.Time{}, errors.New("photos: refresh response missing Auth")
	}
	if err := a.Validate(ctx, bearer); err != nil {
		return "", time.Time{}, err
	}
	return bearer, expiry, nil
}

// Validate proves the bearer can reach the Photos backend by sending a
// HashCheck with a 20-byte zero hash, which must not match any media. This
// avoids a minted-but-unusable token being stored as a working session.
func (a *Auth) Validate(ctx context.Context, bearer string) error {
	body := wire.Bytes(1, wire.Join(
		wire.Bytes(1, wire.Bytes(1, make([]byte, sha1.Size))),
		wire.Bytes(2, nil),
	))
	raw, err := a.c.rpc(ctx, bearer, "validate", a.c.ep.Validate, body)
	if err != nil {
		return err
	}
	match, err := wire.At(raw, 1, 2, 2, 1)
	if err != nil {
		return err
	}
	if len(match) != 0 {
		return errors.New("photos: validation returned an unexpected match")
	}
	return nil
}

// Open returns a Session bound to acct, refreshing immediately so failures
// surface before any work starts.
func (a *Auth) Open(ctx context.Context, acct Account) (*Session, error) {
	s := &Session{Account: acct}
	if _, err := s.Token(ctx, a.c); err != nil {
		return nil, err
	}
	return s, nil
}

// Token returns a valid bearer, refreshing when within 60 seconds of expiry.
// Refreshes are serialized so a batch of uploads triggers at most one exchange.
func (s *Session) Token(ctx context.Context, c *Client) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bearer != "" && time.Now().Add(time.Minute).Before(s.expiry) {
		return s.bearer, nil
	}
	tok, exp, err := NewAuth(c).Refresh(ctx, s.Account)
	if err != nil {
		return "", err
	}
	s.bearer, s.expiry = tok, exp
	return tok, nil
}

// Invalidate drops a bearer the backend just rejected, so the next call
// re-exchanges instead of replaying a dead token.
func (s *Session) Invalidate(rejected string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bearer == rejected {
		s.bearer = ""
	}
}

// normalizeOAuthToken accepts whatever the browser copy button produced:
// a bare cookie value, an "oauth_token=..." pair, or surrounding whitespace.
func normalizeOAuthToken(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "oauth_token=")
	s = strings.Trim(s, "\"'")
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 4096 {
		return ""
	}
	for _, r := range s {
		if r < 33 || r > 126 || r == ';' {
			return ""
		}
	}
	return s
}

// AccountID is a stable, non-secret identifier derived from the email, used for
// on-disk filenames so one directory serves several logged-in accounts.
func AccountID(email string) string {
	sum := sha1.Sum([]byte("gpix-account-v1:" + strings.ToLower(email)))
	return hex.EncodeToString(sum[:8])
}

// FetchAvatarURL queries Google's OIDC userinfo endpoint using an active Photos
// bearer (which includes the openid scope) and returns the profile picture URL.
func (a *Auth) FetchAvatarURL(ctx context.Context, bearer string) (string, error) {
	if bearer == "" {
		return "", errors.New("photos: empty bearer")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://www.googleapis.com/oauth2/v3/userinfo", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := a.c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("photos: userinfo request failed")
	}
	var payload struct {
		Picture string `json:"picture"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	return strings.TrimSpace(payload.Picture), nil
}

var errNoSession = errors.New("photos: no active session")
