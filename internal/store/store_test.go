package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDocumentRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if doc, err := s.LoadDocument(); err != nil || doc != nil {
		t.Fatalf("empty store returned %v, %v", doc, err)
	}
	want := Document{Email: "u@example.com", AndroidID: "0011223344556677", MasterToken: "MASTER"}
	if err := s.SaveDocument(want); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadDocument()
	if err != nil {
		t.Fatal(err)
	}
	if got.Email != want.Email || got.MasterToken != want.MasterToken {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	info, err := os.Stat(filepath.Join(dir, "account.json"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&permBits != 0 {
		t.Fatalf("account.json is readable by others: %o", perm)
	}
}

func TestLoadDocumentRejectsMissingCredentials(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir(), "account.json"), []byte(`{"email":"u@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadDocument(); err == nil {
		t.Fatal("a credential-less account.json was accepted")
	}
}

func TestIndexPutAndList(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	recs := []Record{
		{Path: "/b.jpg", Size: 2, Parts: []string{"k2"}, ModTime: now},
		{Path: "/a.jpg", Size: 1, Parts: []string{"k1"}, ModTime: now},
	}
	for _, r := range recs {
		if err := s.Put(r); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.List(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Path != "/a.jpg" || all[1].Path != "/b.jpg" {
		t.Fatalf("list is not path-sorted: %v", all)
	}
	one, err := s.List([]string{"/b.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	if len(one) != 1 || one[0].Parts[0] != "k2" {
		t.Fatalf("filtered list %v", one)
	}
	if one[0].Uploaded.IsZero() {
		t.Fatal("Put did not stamp Uploaded")
	}
}

func TestAtomicWriteLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveIndex(&Index{Version: 1, Records: map[string]Record{}}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func TestAlbumTitle(t *testing.T) {
	cases := map[string]string{
		"/home/me/Pictures/trip": "trip",
		"/":                      "gpix",
		".":                      "gpix",
	}
	for in, want := range cases {
		if got := AlbumTitle(in); got != want {
			t.Errorf("AlbumTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
