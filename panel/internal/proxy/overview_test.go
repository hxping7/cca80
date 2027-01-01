package proxy

import (
	"encoding/json"
	"testing"

	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/store"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return New(st, helperclient.New(helperclient.Config{}), t.TempDir())
}

func TestOverviewEmptyCollectionsAreArrays(t *testing.T) {
	svc := newTestService(t)
	ov := svc.Overview()
	raw, err := json.Marshal(ov)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"subscriptions", "nodes", "rules"} {
		got, ok := fields[key]
		if !ok {
			t.Fatalf("overview 缺少字段 %s: %s", key, raw)
		}
		if string(got) != "[]" {
			t.Fatalf("空库 overview.%s = %s，应为 []（不能是 null）", key, got)
		}
	}
}

func TestListMethodsReturnEmptyArrays(t *testing.T) {
	svc := newTestService(t)
	if svc.SubList() == nil {
		t.Fatal("空库 SubList 不应返回 nil")
	}
	if svc.NodeList() == nil {
		t.Fatal("空库 NodeList 不应返回 nil")
	}
	if svc.RuleList() == nil {
		t.Fatal("空库 RuleList 不应返回 nil")
	}
	for name, v := range map[string]any{
		"subscriptions": svc.SubList(),
		"nodes":         svc.NodeList(),
		"rules":         svc.RuleList(),
	} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != "[]" {
			t.Fatalf("空库 %s JSON = %s，应为 []", name, raw)
		}
	}
}