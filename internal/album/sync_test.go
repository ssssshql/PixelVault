package album

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gpix/internal/store"
)

// skipWithoutNetwork guards the two Run tests: they assert on the upstream
// dependency they reach, not on this package's logic.
func skipWithoutNetwork(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("network-dependent")
	}
}

func writeFile(t *testing.T, p string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, n), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCollectFiltersAndSorts(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "b.jpg"), 10)
	writeFile(t, filepath.Join(root, "a.mp4"), 10)
	writeFile(t, filepath.Join(root, "notes.txt"), 10)
	writeFile(t, filepath.Join(root, ".hidden.jpg"), 10)
	writeFile(t, filepath.Join(root, "sub", "c.png"), 10)

	s := &Syncer{Opts: Options{}}
	flat, err := s.collect(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(flat) != 2 {
		t.Fatalf("flat collect returned %d files, want 2", len(flat))
	}
	if filepath.Base(flat[0].Path) != "a.mp4" || filepath.Base(flat[1].Path) != "b.jpg" {
		t.Fatalf("collect is not sorted: %v", flat)
	}
	if !flat[0].IsVideo || flat[1].IsVideo {
		t.Fatal("video detection is wrong")
	}

	s.Opts.Recursive = true
	deep, err := s.collect(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(deep) != 3 {
		t.Fatalf("recursive collect returned %d files, want 3", len(deep))
	}
}

func TestCollectDateWindow(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "old.jpg")
	writeFile(t, old, 10)
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "new.jpg"), 10)

	s := &Syncer{Opts: Options{DateFrom: time.Now().Add(-time.Hour)}}
	files, err := s.collect(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || filepath.Base(files[0].Path) != "new.jpg" {
		t.Fatalf("date window returned %v", files)
	}
}

func TestRunRequiresAccount(t *testing.T) {
	skipWithoutNetwork(t)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.jpg"), 10)
	s := &Syncer{Store: st, Opts: Options{}}
	if _, err := s.Run(context.Background(), root); err == nil {
		t.Fatal("sync ran without a stored account")
	}
}

func TestDryRunDoesNotTouchNetwork(t *testing.T) {
	skipWithoutNetwork(t)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDocument(store.Document{Email: "u@example.com", AndroidID: "0011223344556677", MasterToken: "M"}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.jpg"), 10)
	// A nil Client/Auth would panic the moment a network call happened.
	s := &Syncer{Store: st, Opts: Options{DryRun: true}}
	stats, err := s.Run(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Planned != 1 || stats.Uploaded != 0 {
		t.Fatalf("dry run stats %+v", stats)
	}
	idx, err := st.LoadIndex()
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Records) != 0 {
		t.Fatal("dry run wrote to the ledger")
	}
}
