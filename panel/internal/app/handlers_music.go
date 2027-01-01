package app

import (
	"net/http"
	"os"
	"strings"
	"time"

	"firerouter-panel/internal/music"
)

func (a *App) handleMusicLibrary(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	source := r.URL.Query().Get("source")
	refresh := r.URL.Query().Get("refresh") == "1"
	WriteJSON(w, http.StatusOK, a.music.Library(q, source, refresh))
}

func (a *App) handleMusicStream(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t := a.music.TrackByID(id)
	if t == nil {
		http.NotFound(w, r)
		return
	}
	path := a.music.AbsPath(id)
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "audio/"+strings.TrimPrefix(t.Ext, "."))
	http.ServeContent(w, r, t.Rel, time.Time{}, f)
}

func (a *App) handleMusicPlaylists(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"playlists": a.music.ListPlaylists()})
}

type playlistReq struct {
	Name     string   `json:"name"`
	TrackIDs []string `json:"track_ids"`
}

func (a *App) handleMusicPlaylistAdd(w http.ResponseWriter, r *http.Request) {
	var req playlistReq
	if err := decodeMusicBody(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	p, err := a.music.CreatePlaylist(req.Name, req.TrackIDs)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_playlist", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"playlist": p})
}

func (a *App) handleMusicPlaylistUpdate(w http.ResponseWriter, r *http.Request) {
	var req playlistReq
	if err := decodeMusicBody(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	p, err := a.music.UpdatePlaylist(r.PathValue("id"), req.Name, req.TrackIDs)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_playlist", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"playlist": p})
}

func (a *App) handleMusicPlaylistDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.music.DeletePlaylist(r.PathValue("id")); err != nil {
		WriteError(w, http.StatusNotFound, "playlist_not_found", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleMusicRadios(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"radios": a.music.ListRadios()})
}

type radioReq struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

func (a *App) handleMusicRadioAdd(w http.ResponseWriter, r *http.Request) {
	var req radioReq
	if err := decodeMusicBody(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	radio, err := a.music.CreateRadio(req.Name, req.URL, req.Description)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_radio", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"radio": radio})
}

func (a *App) handleMusicRadioUpdate(w http.ResponseWriter, r *http.Request) {
	var req radioReq
	if err := decodeMusicBody(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	radio, err := a.music.UpdateRadio(r.PathValue("id"), req.Name, req.URL, req.Description)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_radio", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"radio": radio})
}

func (a *App) handleMusicRadioDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.music.DeleteRadio(r.PathValue("id")); err != nil {
		WriteError(w, http.StatusNotFound, "radio_not_found", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleMusicRadioStream(w http.ResponseWriter, r *http.Request) {
	radio := a.music.RadioByID(r.PathValue("id"))
	if radio == nil {
		http.NotFound(w, r)
		return
	}
	if err := a.music.ProxyRadio(r.Context(), w, radio); err != nil {
		WriteError(w, http.StatusBadGateway, "upstream_error", err.Error())
	}
}

func (a *App) handleMusicOutputs(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, a.music.Outputs(r.Context()))
}

type outputsReq struct {
	Mode string `json:"mode"`
}

func (a *App) handleMusicOutputsPut(w http.ResponseWriter, r *http.Request) {
	var req outputsReq
	if err := decodeMusicBody(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := a.music.SetMode(req.Mode); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_mode", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, a.music.Outputs(r.Context()))
}

func (a *App) handleMusicLocalPlay(w http.ResponseWriter, r *http.Request) {
	WriteError(w, http.StatusConflict, "local_player_unavailable", "本机未安装 mpv 或 helper 不可用，仅支持浏览器播放")
}

func (a *App) handleMusicLocalStop(w http.ResponseWriter, r *http.Request) {
	WriteError(w, http.StatusConflict, "local_player_unavailable", "本机未安装 mpv 或 helper 不可用")
}

func (a *App) handleMusicLocalStatus(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"running": false, "mode": "browser"})
}

func decodeMusicBody(r *http.Request, v any) error {
	return DecodeJSON(r, 8<<20, v)
}

var _ = music.Service{}
