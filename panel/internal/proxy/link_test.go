package proxy

import (
	"encoding/base64"
	"testing"
)

func TestParseVmess(t *testing.T) {
	raw := `{"add":"1.2.3.4","port":"443","id":"uuid-1","aid":0,"scy":"auto","net":"ws","tls":"tls","sni":"example.com","host":"example.com","path":"/ws","ps":"vmess节点"}`
	link := "vmess://" + base64.StdEncoding.EncodeToString([]byte(raw))
	n, err := ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if n.Protocol != "vmess" || n.Server != "1.2.3.4" || n.Port != 443 || n.UUID != "uuid-1" {
		t.Fatalf("node mismatch: %+v", n)
	}
	if n.SNI != "example.com" || n.Path != "/ws" || !n.TLS {
		t.Fatalf("fields mismatch: %+v", n)
	}
	if err := ValidateNode(n); err != nil {
		t.Fatal(err)
	}
}

func TestParseVless(t *testing.T) {
	link := "vless://uuid-1@1.2.3.4:443?security=tls&sni=example.com&flow=xtls-rprx-vision&type=ws&path=/ws&host=example.com#vless-node"
	n, err := ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if n.Protocol != "vless" || n.UUID != "uuid-1" || n.Flow != "xtls-rprx-vision" {
		t.Fatalf("node mismatch: %+v", n)
	}
	if err := ValidateNode(n); err != nil {
		t.Fatal(err)
	}
}

func TestParseTrojan(t *testing.T) {
	link := "trojan://pass12345@1.2.3.4:443?security=tls&sni=example.com#trojan-node"
	n, err := ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if n.Password != "pass12345" || n.Server != "1.2.3.4" {
		t.Fatalf("node mismatch: %+v", n)
	}
	if err := ValidateNode(n); err != nil {
		t.Fatal(err)
	}
}

func TestParseSS(t *testing.T) {
	user := base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:pass12345"))
	link := "ss://" + user + "@1.2.3.4:443#ss-node"
	n, err := ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if n.Method != "aes-256-gcm" || n.Password != "pass12345" {
		t.Fatalf("node mismatch: %+v", n)
	}
	if err := ValidateNode(n); err != nil {
		t.Fatal(err)
	}
}

func TestParseHysteria2(t *testing.T) {
	link := "hysteria2://pass12345@1.2.3.4:443?insecure=1#hy2"
	n, err := ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if n.Protocol != "hysteria2" || n.Password != "pass12345" || !n.AllowInsecure {
		t.Fatalf("node mismatch: %+v", n)
	}
	if err := ValidateNode(n); err != nil {
		t.Fatal(err)
	}
}

func TestParseTuic(t *testing.T) {
	link := "tuic://uuid-1@1.2.3.4:443?congestion_control=bbr#tuic-node"
	n, err := ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if n.Protocol != "tuic" || n.UUID != "uuid-1" {
		t.Fatalf("node mismatch: %+v", n)
	}
	if err := ValidateNode(n); err != nil {
		t.Fatal(err)
	}
}

func TestValidateNodeRejects(t *testing.T) {
	cases := []*Node{
		{Protocol: "vmess", Server: "1.2.3.4", Port: 443},           // 缺 uuid
		{Protocol: "shadowsocks", Server: "1.2.3.4", Port: 443},     // 缺 method/password
		{Protocol: "trojan", Server: "1.2.3.4", Port: 443},           // 缺 password
		{Protocol: "vmess", Server: "", Port: 443, UUID: "u"},        // 缺 server
		{Protocol: "vmess", Server: "1.2.3.4", Port: 70000, UUID: "u"}, // 端口越界
	}
	for _, c := range cases {
		if err := ValidateNode(c); err == nil {
			t.Fatalf("expected validation error for %+v", c)
		}
	}
}

func TestParseUnrecognized(t *testing.T) {
	if _, err := ParseLink("ftp://1.2.3.4:443"); err == nil {
		t.Fatal("expected error for ftp")
	}
	if _, err := ParseLink("not-a-link"); err == nil {
		t.Fatal("expected error for garbage")
	}
}
