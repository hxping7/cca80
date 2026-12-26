package app

import (
	"net/http/httptest"
	"testing"
)

func TestRequestBaseURLUsesRequestHost(t *testing.T) {
	cases := []struct {
		name  string
		host  string
		proto string
		want  string
	}{
		{name: "port 80 host", host: "192.168.1.253", want: "http://192.168.1.253"},
		{name: "custom port kept", host: "192.168.1.253:9000", want: "http://192.168.1.253:9000"},
		{name: "forwarded proto", host: "panel.example.com", proto: "https", want: "https://panel.example.com"},
		{name: "missing host falls back to port 80", host: "", want: "http://127.0.0.1"},
		{name: "invalid host falls back", host: "bad host", want: "http://127.0.0.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://example.com/radio/x/stream.m3u", nil)
			req.Host = tc.host
			if tc.proto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			if got := requestBaseURL(req); got != tc.want {
				t.Fatalf("requestBaseURL = %q, want %q", got, tc.want)
			}
		})
	}
}
