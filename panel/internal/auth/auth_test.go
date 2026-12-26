package auth

import "testing"

func TestSessionValidate(t *testing.T) {
	m := New()
	token, _ := m.NewSession("admin")
	if _, ok := m.Validate(token); !ok {
		t.Fatal("session validate failed")
	}
	m.Revoke(token)
	if _, ok := m.Validate(token); ok {
		t.Fatal("revoked session still valid")
	}
}

func TestRateLimit(t *testing.T) {
	m := New()
	ip := "1.2.3.4"
	for i := 0; i < maxFailsPerMin; i++ {
		if !m.LoginAllowed(ip) {
			t.Fatalf("should allow at attempt %d", i)
		}
		m.RecordFailure(ip)
	}
	if m.LoginAllowed(ip) {
		t.Fatal("should be rate limited after 8 fails")
	}
	m.ResetFailures(ip)
	if !m.LoginAllowed(ip) {
		t.Fatal("reset should clear limit")
	}
}
