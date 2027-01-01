package site

import (
	"strings"
	"testing"

	"firerouter-panel/internal/store"
)

func newTestService(t *testing.T) *Service {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return New(st, st.Dir())
}

func TestValidatePage(t *testing.T) {
	good := &store.Page{Slug: "hello-world", Title: "Hello", ContentHTML: "<p>x</p>"}
	if err := ValidatePage(good, ""); err != nil {
		t.Fatal(err)
	}
	bad := []*store.Page{
		{Slug: "Hello_World", Title: "x"},
		{Slug: "a", Title: ""},
		{Slug: "a", Title: strings.Repeat("x", 121)},
	}
	for _, b := range bad {
		if err := ValidatePage(b, ""); err == nil {
			t.Fatalf("expected error for %+v", b)
		}
	}
}

func TestSlugConflict(t *testing.T) {
	s := newTestService(t)
	p := &store.Page{Slug: "welcome", Title: "T", ContentHTML: "x"}
	if _, err := s.CreatePage(p); err == nil {
		t.Fatal("expected slug_exists")
	} else if _, ok := err.(*ErrSlugExists); !ok {
		t.Fatalf("expected ErrSlugExists, got %v", err)
	}
	p2 := &store.Page{Slug: "second", Title: "T", ContentHTML: "x"}
	if _, err := s.CreatePage(p2); err != nil {
		t.Fatal(err)
	}
}

func TestValidateFileName(t *testing.T) {
	good := []string{"a.html", "logo.png", "report.pdf", "my-file_1.txt"}
	for _, g := range good {
		if err := ValidateFileName(g); err != nil {
			t.Fatalf("%s rejected: %v", g, err)
		}
	}
	bad := []string{"../etc/passwd", "a.exe", "x.svgx", "", "a" + strings.Repeat("b", 100)}
	for _, b := range bad {
		if err := ValidateFileName(b); err == nil {
			t.Fatalf("%s should be rejected", b)
		}
	}
}

func TestUploadAndFile(t *testing.T) {
	s := newTestService(t)
	f, err := s.UploadFile("note.txt", []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Size != 5 {
		t.Fatalf("size = %d", f.Size)
	}
	if _, err := s.FilePath("note.txt"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFile("note.txt"); err != nil {
		t.Fatal(err)
	}
}
