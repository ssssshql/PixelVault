package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCloudVideoResponses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"sequential", 200, "abcdef"},
		{"seek", 206, "cd"},
		{"expired", 403, "private upstream message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Range") != "bytes=2-3" || r.Header.Get("Accept-Encoding") != "identity" {
					t.Error("expected an uncompressed range request")
				}
				w.Header().Set("Accept-Ranges", "bytes")
				w.Header().Set("Content-Type", "application/octet-stream")
				if tc.status == 206 {
					w.Header().Set("Content-Range", "bytes 2-3/6")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer origin.Close()
			s, err := Open(Config{StateDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			s.urlCache["test"] = cachedDownloadURL{url: origin.URL, expiresAt: time.Now().Add(time.Minute)}
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("Range", "bytes=2-3")
			out := httptest.NewRecorder()
			s.StreamCloudVideo(out, req, "test", 6)
			if tc.status == 403 {
				if _, cached := s.urlCache["test"]; cached || out.Code != 502 || out.Body.String() == tc.body {
					t.Fatal("expected expired URL to be discarded and upstream error suppressed")
				}
				return
			}
			if out.Code != tc.status || out.Body.String() != tc.body || out.Header().Get("Content-Type") != "video/mp4" {
				t.Fatalf("unexpected video response: %d %v", out.Code, out.Header())
			}
			h := out.Header()
			if tc.status == 200 && (h.Get("Accept-Ranges") != "" || h.Get("Content-Range") != "") {
				t.Error("sequential response advertised unsupported seeking")
			}
			if tc.status == 206 && (h.Get("Accept-Ranges") != "bytes" || h.Get("Content-Range") != "bytes 2-3/6") {
				t.Error("did not preserve partial response")
			}
		})
	}
}
