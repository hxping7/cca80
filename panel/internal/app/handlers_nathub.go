package app

import "net/http"

func (a *App) handleNathubGet(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, a.nathub.Get())
}

type nathubReq struct {
	WebURL string `json:"web_url"`
	APIURL string `json:"api_url"`
}

func (a *App) handleNathubPut(w http.ResponseWriter, r *http.Request) {
	var req nathubReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	out, err := a.nathub.Put(req.WebURL, req.APIURL)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (a *App) handleNathubStatus(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, a.nathub.Status(r.Context()))
}
