package store

import (
	"testing"
)

func TestStoreDefaultData(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var pages []Page
	s.View(func(d *Data) { pages = d.Site.Pages })
	if len(pages) != 1 || pages[0].Slug != "welcome" || !pages[0].Published {
		t.Fatalf("default welcome page missing: %+v", pages)
	}
	if s.data.Proxy.SocksPort != 1080 || s.data.Proxy.HTTPPort != 1081 {
		t.Fatalf("default ports wrong: %+v", s.data.Proxy)
	}
}

func TestStoreSaveReload(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Update(func(d *Data) {
		d.Nathub.WebURL = "https://example.com"
	})
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	s2.View(func(d *Data) { got = d.Nathub.WebURL })
	if got != "https://example.com" {
		t.Fatalf("reload failed: %s", got)
	}
}

func TestHashVerify(t *testing.T) {
	salt := NewSalt()
	h := HashPassword("secret123", salt)
	if !VerifyPassword("secret123", salt, h) {
		t.Fatal("verify ok password failed")
	}
	if VerifyPassword("wrong", salt, h) {
		t.Fatal("verify wrong password passed")
	}
}
