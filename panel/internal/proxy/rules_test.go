package proxy

import "testing"

func TestValidateRule(t *testing.T) {
	good := []Rule{
		{Type: "domain", Value: "example.com", Action: "direct"},
		{Type: "domain_suffix", Value: "cn", Action: "proxy"},
		{Type: "ip_cidr", Value: "10.0.0.0/8", Action: "block"},
		{Type: "port", Value: "443", Action: "proxy"},
		{Type: "port", Value: "1000-2000", Action: "direct"},
	}
	for _, r := range good {
		if err := ValidateRule(&r); err != nil {
			t.Fatalf("rule %+v rejected: %v", r, err)
		}
	}
}

func TestValidateRuleBad(t *testing.T) {
	bad := []Rule{
		{Type: "domain", Value: "", Action: "direct"},
		{Type: "bogus", Value: "x", Action: "direct"},
		{Type: "domain", Value: "example.com", Action: "bogus"},
		{Type: "ip_cidr", Value: "999.1.1.1/8"},
		{Type: "port", Value: "70000"},
		{Type: "port", Value: "2000-1000"},
		{Type: "domain", Value: "http://example.com"},
	}
	for _, r := range bad {
		if err := ValidateRule(&r); err == nil {
			t.Fatalf("rule %+v should be rejected", r)
		}
	}
}

func TestParsePortRange(t *testing.T) {
	a, b, err := ParsePortRange("1000-2000")
	if err != nil || a != 1000 || b != 2000 {
		t.Fatalf("range parse: %d-%d %v", a, b, err)
	}
	if _, _, err := ParsePortRange("abc"); err == nil {
		t.Fatal("expected error")
	}
}
