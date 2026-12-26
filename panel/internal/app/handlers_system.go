package app

import (
	"net/http"
	"time"
)

func (a *App) handleHealthz(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok": true, "version": a.version, "time": time.Now().UTC().Format(time.RFC3339),
	})
}

func (a *App) handleSystemStatus(w http.ResponseWriter, r *http.Request) {
	proxyState := "inactive"
	if st := a.proxy.Status(r.Context()); st.Running {
		proxyState = "active"
	} else if st.LastError != "" {
		proxyState = "unknown"
	}
	WriteJSON(w, http.StatusOK, a.sys.Status(proxyState))
}
