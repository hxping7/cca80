package proxy

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func sampleNode() *Node {
	return &Node{
		Protocol: "vmess", Server: "1.2.3.4", Port: 443, UUID: "uuid-1",
		AlterID: 0, Security: "auto", Network: "ws", TLS: true,
		SNI: "example.com", Host: "example.com", Path: "/ws",
	}
}

func sampleRules() []Rule {
	return []Rule{
		{Type: "domain_suffix", Value: "cn", Action: "direct"},
		{Type: "ip_cidr", Value: "10.0.0.0/8", Action: "block"},
		{Type: "port", Value: "443", Action: "proxy"},
	}
}

func TestBuildSingBox(t *testing.T) {
	cfg, err := buildSingBox(sampleNode(), sampleRules(), "rule", 1080, 1081)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	inbounds := m["inbounds"].([]any)
	if len(inbounds) != 2 {
		t.Fatalf("inbounds count: %d", len(inbounds))
	}
	outbounds := m["outbounds"].([]any)
	if len(outbounds) != 3 {
		t.Fatalf("outbounds count: %d", len(outbounds))
	}
	route := m["route"].(map[string]any)
	if route["final"] != "proxy" {
		t.Fatalf("final = %v", route["final"])
	}
	rules := route["rules"].([]any)
	if len(rules) != 3 {
		t.Fatalf("rules count: %d", len(rules))
	}

	// direct 模式 final = direct
	cfgDirect, _ := buildSingBox(sampleNode(), sampleRules(), "direct", 1080, 1081)
	if cfgDirect["route"].(map[string]any)["final"] != "direct" {
		t.Fatal("direct mode final wrong")
	}
}

func TestBuildXray(t *testing.T) {
	cfg, err := buildXray(sampleNode(), sampleRules(), "rule", 1080, 1081)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	routing := m["routing"].(map[string]any)
	if routing["domainStrategy"] != "AsIs" {
		t.Fatalf("domainStrategy = %v", routing["domainStrategy"])
	}
	rules := routing["rules"].([]any)
	if len(rules) != 4 {
		t.Fatalf("xray rules count: %d", len(rules))
	}
	last := rules[3].(map[string]any)
	if last["outboundTag"] != "proxy" {
		t.Fatalf("catch-all outboundTag = %v", last["outboundTag"])
	}
	if last["network"] != "tcp,udp" {
		t.Fatalf("catch-all network = %v", last["network"])
	}

	// direct 模式 catch-all 走 direct
	cfgDirect, _ := buildXray(sampleNode(), sampleRules(), "direct", 1080, 1081)
	rawDirect, _ := json.Marshal(cfgDirect)
	var mDirect map[string]any
	_ = json.Unmarshal(rawDirect, &mDirect)
	rulesDirect := mDirect["routing"].(map[string]any)["rules"].([]any)
	lastDirect := rulesDirect[len(rulesDirect)-1].(map[string]any)
	if lastDirect["outboundTag"] != "direct" {
		t.Fatalf("direct catch-all outboundTag = %v", lastDirect["outboundTag"])
	}
}

func TestBuildXrayVlessVnext(t *testing.T) {
	n := &Node{Protocol: "vless", Server: "2.2.2.2", Port: 443, UUID: "u1",
		Flow: "xtls-rprx-vision", TLS: true, SNI: "x.com"}
	cfg, err := buildXray(n, nil, "rule", 1080, 1081)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	ob := m["outbounds"].([]any)[0].(map[string]any)
	settings := ob["settings"].(map[string]any)
	vnext := settings["vnext"].([]any)[0].(map[string]any)
	users := vnext["users"].([]any)[0].(map[string]any)
	if users["id"] != "u1" || users["encryption"] != "none" {
		t.Errorf("vless users = %v", users)
	}
	if users["flow"] != "xtls-rprx-vision" {
		t.Errorf("vless flow = %v", users["flow"])
	}
	if _, ok := settings["clients"]; ok {
		t.Error("vless 不应使用 clients（入站字段）")
	}
}

func TestBuildSingBoxTuic(t *testing.T) {
	n := &Node{Protocol: "tuic", Server: "3.3.3.3", Port: 443, UUID: "u", Password: "pw"}
	cfg, err := buildSingBox(n, nil, "rule", 1080, 1081)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	ob := m["outbounds"].([]any)[0].(map[string]any)
	if ob["password"] != "pw" {
		t.Errorf("tuic password = %v", ob["password"])
	}
	tls := ob["tls"].(map[string]any)
	if tls["enabled"] != true {
		t.Errorf("tuic 应强制 TLS enabled: %v", tls)
	}
}

func TestBuildXrayUnsupported(t *testing.T) {
	hy := &Node{Protocol: "hysteria2", Server: "1.2.3.4", Port: 443, Password: "p"}
	if _, err := buildXray(hy, nil, "rule", 1080, 1081); err != ErrXrayUnsupported {
		t.Fatalf("expected ErrXrayUnsupported, got %v", err)
	}
	tuic := &Node{Protocol: "tuic", Server: "1.2.3.4", Port: 443, UUID: "u"}
	if _, err := buildXray(tuic, nil, "rule", 1080, 1081); err != ErrXrayUnsupported {
		t.Fatalf("expected ErrXrayUnsupported, got %v", err)
	}
}

func TestParseLinksBatch(t *testing.T) {
	text := `vmess://` + base64Of(`{"add":"1.2.3.4","port":"443","id":"u1","ps":"a"}`) + `
# comment
garbage-line
ss://` + base64Of(`aes-256-gcm:pass12345`) + `@1.2.3.5:443`
	nodes := ParseLinks(text)
	if len(nodes) != 2 {
		t.Fatalf("parsed %d nodes, want 2", len(nodes))
	}
}

func base64Of(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}
