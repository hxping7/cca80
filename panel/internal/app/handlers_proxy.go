package app

import (
	"errors"
	"net/http"

	"firerouter-panel/internal/proxy"
	"firerouter-panel/internal/store"
)

func (a *App) handleProxyOverview(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, a.proxy.Overview())
}

type subReq struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Content string `json:"content"`
}

func (a *App) handleProxySubAdd(w http.ResponseWriter, r *http.Request) {
	var req subReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if req.URL == "" {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "url 不能为空")
		return
	}
	sub, nodes, err := a.proxy.ImportURL(r.Context(), req.Name, req.URL)
	if err != nil {
		var he *proxy.CoreNotInstalledError
		if errors.As(err, &he) {
			WriteError(w, http.StatusConflict, "core_not_installed", err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, "import_failed", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"subscription": sub, "nodes": nodes})
}

func (a *App) handleProxySubImport(w http.ResponseWriter, r *http.Request) {
	var req subReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	sub, nodes, err := a.proxy.ImportContent(req.Name, req.Content)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "no_nodes", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"subscription": sub, "nodes": nodes})
}

func (a *App) handleProxySubRefresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sub, nodes, err := a.proxy.Refresh(r.Context(), id)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "refresh_failed", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"subscription": sub, "nodes": nodes})
}

func (a *App) handleProxySubDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.proxy.DeleteSubscription(r.PathValue("id")); err != nil {
		WriteError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleProxyNodes(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"nodes": a.proxy.NodeList()})
}

type nodeReq struct {
	Link string `json:"link"`
	store.Node
}

func (a *App) handleProxyNodeAdd(w http.ResponseWriter, r *http.Request) {
	var req nodeReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	req.Node.RawLink = req.Link
	n, err := a.proxy.AddNode(&req.Node)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_node", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"node": n})
}

func (a *App) handleProxyNodeUpdate(w http.ResponseWriter, r *http.Request) {
	var req nodeReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	n, err := a.proxy.UpdateNode(r.PathValue("id"), &req.Node)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_node", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"node": n})
}

func (a *App) handleProxyNodeDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.proxy.DeleteNode(r.PathValue("id")); err != nil {
		WriteError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleProxyActivate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := a.proxy.Activate(id); err != nil {
		WriteError(w, http.StatusNotFound, "node_not_found", err.Error())
		return
	}
	st := a.proxy.Status(r.Context())
	if st.Running {
		if _, err := a.proxy.Restart(r.Context()); err != nil {
			WriteError(w, http.StatusInternalServerError, "restart_failed", err.Error())
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "active_node_id": id})
}

type speedtestReq struct {
	NodeIDs   []string `json:"node_ids"`
	TimeoutMS int      `json:"timeout_ms"`
}

func (a *App) handleProxySpeedtest(w http.ResponseWriter, r *http.Request) {
	var req speedtestReq
	_ = DecodeJSON(r, 8<<20, &req)
	results := a.proxy.Speedtest(req.NodeIDs, req.TimeoutMS)
	WriteJSON(w, http.StatusOK, map[string]any{"results": results})
}

type settingsReq struct {
	RoutingMode string `json:"routing_mode"`
	Core        string `json:"core"`
	SocksPort   int    `json:"socks_port"`
	HTTPPort    int    `json:"http_port"`
}

func (a *App) handleProxySettings(w http.ResponseWriter, r *http.Request) {
	var req settingsReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if err := a.proxy.Settings(req.RoutingMode, req.Core, req.SocksPort, req.HTTPPort); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, a.proxy.Overview())
}

func (a *App) handleProxyRules(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"rules": a.proxy.RuleList()})
}

type ruleReq struct {
	Type   string `json:"type"`
	Value  string `json:"value"`
	Action string `json:"action"`
}

func (a *App) handleProxyRuleAdd(w http.ResponseWriter, r *http.Request) {
	var req ruleReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	rule, err := a.proxy.AddRule(&proxy.Rule{Type: req.Type, Value: req.Value, Action: req.Action})
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_rule", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (a *App) handleProxyRuleUpdate(w http.ResponseWriter, r *http.Request) {
	var req ruleReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	rule, err := a.proxy.UpdateRule(r.PathValue("id"), &proxy.Rule{Type: req.Type, Value: req.Value, Action: req.Action})
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_rule", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (a *App) handleProxyRuleDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.proxy.DeleteRule(r.PathValue("id")); err != nil {
		WriteError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleProxyGenerate(w http.ResponseWriter, r *http.Request) {
	preview, err := a.proxy.Generate()
	if err != nil {
		if err.Error() == "no_active_node" {
			WriteError(w, http.StatusBadRequest, "no_active_node", "请先激活一个节点")
			return
		}
		WriteError(w, http.StatusInternalServerError, "generate_failed", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, preview)
}

func (a *App) handleProxyStart(w http.ResponseWriter, r *http.Request) {
	st, err := a.proxy.Start(r.Context())
	if err != nil {
		var cnf *proxy.CoreNotInstalledError
		switch {
		case errors.As(err, &cnf):
			WriteError(w, http.StatusConflict, "core_not_installed", "未检测到 sing-box/xray 核心，请先安装")
		case errors.Is(err, proxy.ErrXrayUnsupported):
			WriteError(w, http.StatusBadRequest, "xray_unsupported_protocol", err.Error())
		case err.Error() == "no_active_node":
			WriteError(w, http.StatusBadRequest, "no_active_node", "请先激活一个节点")
		default:
			writeHelperError(w, err)
		}
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
}

func (a *App) handleProxyStop(w http.ResponseWriter, r *http.Request) {
	st, err := a.proxy.Stop(r.Context())
	if err != nil {
		writeHelperError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
}

func (a *App) handleProxyRestart(w http.ResponseWriter, r *http.Request) {
	st, err := a.proxy.Restart(r.Context())
	if err != nil {
		writeHelperError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
}
