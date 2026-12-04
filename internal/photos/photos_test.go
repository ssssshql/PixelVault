package photos

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"gpix/internal/wire"
)

// fakeGoogle implements just enough of the four endpoints to exercise the real
// request builders and the real response parsers.
type fakeGoogle struct {
	t        *testing.T
	bearers  atomic.Int64
	uploaded []byte
	sizes    int64
	albumReq []byte
}

func (f *fakeGoogle) endpoints(srv *httptest.Server) Endpoints {
	base := srv.URL
	return Endpoints{
		Exchange:    base + "/exchange",
		Refresh:     base + "/refresh",
		Validate:    base + "/validate",
		Upload:      base + "/upload",
		Commit:      base + "/commit",
		CreateAlbum: base + "/album",
		AddToAlbum:  base + "/add",
		Trash:       base + "/trash",
		Download:    base + "/download",
	}
}

func (f *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/exchange":
		if err := r.ParseForm(); err != nil {
			f.t.Fatal(err)
		}
		if r.Form.Get("Token") != "OATHSECRET" {
			fmt.Fprint(w, "Error=BadAuthentication\n")
			return
		}
		if r.Form.Get("client_sig") != "38918a453d07199354f8b19af05ec6562ced5788" {
			f.t.Error("ac2dm exchange lost the Play signature")
		}
		fmt.Fprint(w, "Email=User@Example.com\nToken=MASTERTOKEN\n")
	case "/refresh":
		if err := r.ParseForm(); err != nil {
			f.t.Fatal(err)
		}
		if r.Form.Get("Token") != "MASTERTOKEN" || r.Form.Get("app") != "com.google.android.apps.photos" {
			f.t.Error("refresh exchange is not the Photos client")
		}
		if r.Header.Get("device") != r.Form.Get("androidId") {
			f.t.Error("refresh exchange device header mismatch")
		}
		f.bearers.Add(1)
		fmt.Fprintf(w, "Auth=BEARER%d\nExpiry=%d\n", f.bearers.Load(), time.Now().Add(time.Hour).Unix())
	case "/validate":
		body, _ := io.ReadAll(r.Body)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer BEARER") {
			f.t.Error("validate called without bearer")
		}
		if got, _ := wire.At(body, 1, 1, 1); len(got) != sha1.Size {
			f.t.Error("validate HashCheck is not a 20-byte zero hash")
		}
		w.Write([]byte{})
	case "/upload":
		if r.URL.Query().Get("upload_id") == "" {
			if !strings.HasPrefix(r.Header.Get("X-Goog-Hash"), "sha1=") {
				f.t.Error("upload is missing X-Goog-Hash")
			}
			if r.Header.Get("X-Upload-Content-Type") == "" {
				f.t.Error("upload is missing the content type")
			}
			body, _ := io.ReadAll(r.Body)
			size, _ := wire.At(body, 7)
			_ = size
			w.Header().Set("X-GUploader-UploadID", "upload-id-1")
			return
		}
		// Carrier PUT: either chunked or ranged; the handler only cares that the
		// bytes arrive intact and that the reply looks like a finalize envelope.
		{
			data, _ := io.ReadAll(r.Body)
			f.uploaded = data
			f.sizes = int64(len(data))
			// status=2 (varint field 1), opaque token (bytes field 2)
			out := append(wire.Varint(1, 2), wire.Bytes(2, []byte("opaque-finalize"))...)
			w.Write(out)
			return
		}
	case "/commit":
		body, _ := io.ReadAll(r.Body)
		blueprint, _ := wire.At(body, 1)
		fs, _ := wire.Fields(blueprint)
		original := false
		var sum []byte
		for _, fl := range fs {
			if fl.Num == 7 && fl.Type == protowire.VarintType && fl.Value == 3 {
				original = true
			}
			if fl.Num == 3 {
				sum = fl.Bytes
			}
		}
		if !original {
			f.t.Error("commit is not original quality")
		}
		if got := fmt.Sprintf("%x", sum); got != fmt.Sprintf("%x", sha1.Sum(f.uploaded[:0])) && len(sum) != sha1.Size {
			f.t.Error("commit sha1 is not a 20-byte digest")
		}
		dev, _ := wire.At(body, 2)
		if model, _ := wire.TextAt(dev, 3); model != "Pixel XL" {
			f.t.Errorf("commit device model %q, want Pixel XL", model)
		}
		if mfr, _ := wire.TextAt(dev, 4); mfr != "Google" {
			f.t.Errorf("commit manufacturer %q", mfr)
		}
		// media key at 1.3.1, dedup at 1.3.2.21
		raw := wire.Bytes(1, wire.Bytes(3, wire.Join(
			wire.String(1, "MEDIAKEY123"),
			wire.Bytes(2, wire.Bytes(21, wire.String(1, "DEDUPKEY456"))),
		)))
		w.Write(raw)
	case "/album":
		body, _ := io.ReadAll(r.Body)
		f.albumReq = body
		if name, _ := wire.TextAt(body, 1); name != "trip" {
			f.t.Errorf("album title %q", name)
		}
		seed, _ := wire.At(body, 4, 1, 1)
		if string(seed) != "MEDIAKEY123" {
			f.t.Errorf("album seed media key %q", seed)
		}
		w.Write(wire.Bytes(1, wire.String(1, "ALBUMKEY789")))
	case "/add":
		body, _ := io.ReadAll(r.Body)
		if k, _ := wire.TextAt(body, 1); k != "MEDIAKEY123" {
			f.t.Errorf("add media key %q", k)
		}
		if k, _ := wire.TextAt(body, 2); k != "ALBUMKEY789" {
			f.t.Errorf("add album key %q", k)
		}
	case "/download":
		w.Write(wire.Bytes(1, wire.Bytes(5, wire.Bytes(2, wire.Join(
			wire.String(5, "http://insecure.example/x"),
			wire.String(6, "https://lh3.googleusercontent.com/original"),
		)))))
	case "/trash":
		w.Write([]byte{})
	default:
		f.t.Errorf("unexpected path %s", r.URL.Path)
	}
}

func newTestClient(t *testing.T) (*Client, *fakeGoogle, *httptest.Server) {
	t.Helper()
	fg := &fakeGoogle{t: t}
	srv := httptest.NewServer(fg)
	t.Cleanup(srv.Close)
	ep := fg.endpoints(srv)
	c, err := New(Options{Endpoints: &ep, MaxDownloadBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return c, fg, srv
}

func bmpCarrier(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "carrier.bmp")
	header := make([]byte, 54)
	copy(header, "BM")
	header[28], header[29] = 24, 0
	payload := bytes.Repeat([]byte{0xAB}, 3000)
	if err := os.WriteFile(p, append(header, payload...), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoginRefreshValidate(t *testing.T) {
	c, fg, _ := newTestClient(t)
	auth := NewAuth(c)
	acct, err := auth.Login(context.Background(), "  oauth_token=OATHSECRET\n")
	if err != nil {
		t.Fatal(err)
	}
	if acct.Email != "user@example.com" || acct.MasterToken != "MASTERTOKEN" {
		t.Fatalf("login produced %+v", acct)
	}
	if len(acct.AndroidID) != 16 {
		t.Fatalf("android id %q is not 16 hex chars", acct.AndroidID)
	}
	sess, err := auth.Open(context.Background(), acct)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := sess.Token(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok, "BEARER") {
		t.Fatalf("token %q", tok)
	}
	// A cached bearer must not trigger a second exchange.
	before := fg.bearers.Load()
	if _, err := sess.Token(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if fg.bearers.Load() != before {
		t.Fatal("token was re-exchanged while still valid")
	}
}

func TestLoginRejectsBadSecret(t *testing.T) {
	c, _, _ := newTestClient(t)
	_, err := NewAuth(c).Login(context.Background(), "WRONG")
	var authErr *AuthError
	if err == nil || !asAuthError(err, &authErr) || authErr.Reason != "BadAuthentication" {
		t.Fatalf("expected BadAuthentication, got %v", err)
	}
}

func asAuthError(err error, out **AuthError) bool {
	e, ok := err.(*AuthError)
	if ok {
		*out = e
	}
	return ok
}

func TestUploadCommitAlbumFlow(t *testing.T) {
	c, fg, _ := newTestClient(t)
	auth := NewAuth(c)
	acct, err := auth.Login(context.Background(), "OATHSECRET")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := auth.Open(context.Background(), acct)
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Upload(context.Background(), sess, bmpCarrier(t), "photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if res.MediaKey != "MEDIAKEY123" || res.DedupKey != "DEDUPKEY456" {
		t.Fatalf("upload result %+v", res)
	}
	if !strings.HasSuffix(res.Filename, ".bmp") {
		t.Fatalf("carrier was not given a BMP suffix: %q", res.Filename)
	}
	if fg.sizes == 0 {
		t.Fatal("no carrier bytes reached the server")
	}
	album, err := c.CreateAlbum(context.Background(), sess, "trip", res.MediaKey)
	if err != nil || album.Key != "ALBUMKEY789" {
		t.Fatalf("create album: %v %+v", err, album)
	}
	if err := c.AddToAlbum(context.Background(), sess, album, []string{res.MediaKey, res.MediaKey}); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadURLUsesOriginalAndAllowlist(t *testing.T) {
	c, _, _ := newTestClient(t)
	auth := NewAuth(c)
	acct, err := auth.Login(context.Background(), "OATHSECRET")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := auth.Open(context.Background(), acct)
	if err != nil {
		t.Fatal(err)
	}
	u, err := c.DownloadURL(context.Background(), sess, "MEDIAKEY123", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if u != "https://lh3.googleusercontent.com/original" {
		t.Fatalf("picked %q instead of the original", u)
	}
	if allowedContentHost(mustParse(t, "http://lh3.googleusercontent.com/x")) {
		t.Fatal("plaintext content host was accepted")
	}
	if allowedContentHost(mustParse(t, "https://evil.example/x")) {
		t.Fatal("foreign content host was accepted")
	}
}

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUploadRejectsForeignCarrier(t *testing.T) {
	c, _, _ := newTestClient(t)
	auth := NewAuth(c)
	acct, _ := auth.Login(context.Background(), "OATHSECRET")
	sess, _ := auth.Open(context.Background(), acct)
	p := filepath.Join(t.TempDir(), "x.bmp")
	if err := os.WriteFile(p, bytes.Repeat([]byte{0}, 64), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Upload(context.Background(), sess, p, "x.jpg"); err == nil {
		t.Fatal("a non-media blob named .bmp was accepted")
	}
	_ = base64.StdEncoding
}
