package nathub

import (
	"strings"
	"testing"
)

func TestValidateURL(t *testing.T) {
	good := []string{"", "http://192.168.1.10:8080", "https://example.com"}
	for _, g := range good {
		if err := ValidateURL(g); err != nil {
			t.Fatalf("%q rejected: %v", g, err)
		}
	}
	bad := []string{"ftp://example.com", "example.com", "http:// exam.com", "http://" + strings.Repeat("a", 512)}
	for _, b := range bad {
		if err := ValidateURL(b); err == nil {
			t.Fatalf("%q should be rejected", b)
		}
	}
}
