package app

import (
	"errors"
	"html/template"
	"net/http"

	"firerouter-panel/internal/music"
)

func writeStationError(w http.ResponseWriter, err error) {
	var se *music.StationError
	if errors.As(err, &se) {
		switch se.Code {
		case "station_not_found":
			WriteError(w, http.StatusNotFound, se.Code, se.Message)
		case "station_stopped":
			WriteError(w, http.StatusServiceUnavailable, se.Code, se.Message)
		default:
			WriteError(w, http.StatusBadRequest, se.Code, se.Message)
		}
		return
	}
	WriteError(w, http.StatusBadRequest, "station_error", err.Error())
}

func (a *App) handleStationsList(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"stations": a.music.ListStations()})
}

func (a *App) handleStationCreate(w http.ResponseWriter, r *http.Request) {
	var req music.StationInput
	if err := decodeMusicBody(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	v, warnings, err := a.music.CreateStation(req)
	if err != nil {
		writeStationError(w, err)
		return
	}
	if warnings == nil {
		warnings = []string{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"station": v, "warnings": warnings})
}

func (a *App) handleStationUpdate(w http.ResponseWriter, r *http.Request) {
	var req music.StationInput
	if err := decodeMusicBody(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	v, warnings, err := a.music.UpdateStation(r.PathValue("id"), req)
	if err != nil {
		writeStationError(w, err)
		return
	}
	if warnings == nil {
		warnings = []string{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"station": v, "warnings": warnings})
}

func (a *App) handleStationDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.music.DeleteStation(r.PathValue("id")); err != nil {
		writeStationError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleStationStart(w http.ResponseWriter, r *http.Request) {
	v, warnings, err := a.music.StartStation(r.PathValue("id"))
	if err != nil {
		writeStationError(w, err)
		return
	}
	if warnings == nil {
		warnings = []string{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"station": v, "warnings": warnings})
}

func (a *App) handleStationStop(w http.ResponseWriter, r *http.Request) {
	v, err := a.music.StopStation(r.PathValue("id"))
	if err != nil {
		writeStationError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"station": v})
}

func (a *App) handleStationStatus(w http.ResponseWriter, r *http.Request) {
	st, err := a.music.PublicStationStatus(r.PathValue("id"))
	if err != nil {
		writeStationError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, st)
}

func (a *App) handleStationStream(w http.ResponseWriter, r *http.Request) {
	if err := a.music.OpenStationStream(w, r, r.PathValue("id")); err != nil {
		writeStationError(w, err)
	}
}

func (a *App) handleStationStatusPublic(w http.ResponseWriter, r *http.Request) {
	st, err := a.music.PublicStationStatus(r.PathValue("id"))
	if err != nil {
		writeStationError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	WriteJSON(w, http.StatusOK, st)
}

func (a *App) handleStationM3U(w http.ResponseWriter, r *http.Request) {
	text, _, err := a.music.StationM3U(r.PathValue("id"), requestBaseURL(r))
	if err != nil {
		writeStationError(w, err)
		return
	}
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `inline; filename="station.m3u"`)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(text))
}

type stationPageData struct {
	ID          string
	Name        string
	Description string
	StreamURL   string
	M3UURL      string
	StatusURL   string
}

var stationPageTmpl = template.Must(template.New("station").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Name}} · CC-A80 自建电台</title>
<style>
:root{color-scheme:dark}
*{box-sizing:border-box}
body{margin:0;font-family:system-ui,-apple-system,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;background:#0f1420;color:#e8eefc;min-height:100vh;display:flex;justify-content:center;padding:20px 14px}
.wrap{width:100%;max-width:720px}
.card{background:#182033;border:1px solid #2a3650;border-radius:16px;padding:20px;margin-bottom:14px;box-shadow:0 8px 30px rgba(0,0,0,.25)}
.badge{display:inline-flex;align-items:center;gap:6px;font-size:12px;padding:4px 10px;border-radius:999px;background:#24314d;color:#9fb7e6}
.badge.on{background:#123a2a;color:#7ff0b0}
h1{font-size:22px;margin:10px 0 6px;line-height:1.3;word-break:break-word}
.desc{color:#9fb0cc;font-size:14px;margin:0 0 6px;white-space:pre-wrap;word-break:break-word}
.now{font-size:19px;font-weight:700;margin:10px 0 4px;word-break:break-word}
.artist{color:#9fb0cc;font-size:14px;margin-bottom:12px;word-break:break-word}
.bar{height:8px;background:#24314d;border-radius:999px;overflow:hidden;margin:8px 0 6px}
.bar>i{display:block;height:100%;width:0;background:linear-gradient(90deg,#4f8cff,#7ff0b0);transition:width .5s linear}
.meta{display:flex;justify-content:space-between;font-size:12px;color:#9fb0cc;gap:8px;flex-wrap:wrap}
audio{width:100%;margin-top:14px}
.row{display:flex;gap:10px;flex-wrap:wrap;margin-top:12px}
button,.btn{appearance:none;border:1px solid #38507c;background:#233457;color:#e8eefc;border-radius:10px;padding:10px 14px;font-size:14px;cursor:pointer;text-decoration:none;display:inline-flex;align-items:center;justify-content:center}
button.primary{background:#3b6fe0;border-color:#3b6fe0;font-weight:600;flex:1;min-width:120px}
button:active{transform:translateY(1px)}
.url{font-family:ui-monospace,Menlo,Consolas,monospace;font-size:12px;color:#b9c9e6;background:#101827;border:1px solid #263654;border-radius:8px;padding:8px 10px;word-break:break-all;margin-top:8px}
h2{font-size:14px;color:#9fb7e6;margin:0 0 8px;font-weight:600}
ul{margin:0;padding-left:18px;color:#cbd8ef;font-size:13px;line-height:1.8;word-break:break-word}
.empty{color:#7d8ca6;font-size:13px}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:14px}
.stat{font-size:13px;color:#9fb0cc;margin-top:6px}
#toast{position:fixed;left:50%;bottom:24px;transform:translateX(-50%);background:#24314d;border:1px solid #38507c;color:#e8eefc;padding:8px 14px;border-radius:999px;font-size:13px;opacity:0;transition:opacity .2s;pointer-events:none;max-width:90vw}
#toast.show{opacity:1}
@media(max-width:480px){body{padding:12px 10px}.card{padding:16px;border-radius:14px}h1{font-size:20px}.row button{flex:1 1 100%}}
</style>
</head>
<body>
<div class="wrap">
  <div class="card">
    <div class="row" style="margin-top:0;justify-content:space-between;align-items:center">
      <span id="badge" class="badge">加载中…</span>
      <span class="badge" id="listeners">听众 0</span>
    </div>
    <h1>{{.Name}}</h1>
    {{if .Description}}<p class="desc">{{.Description}}</p>{{end}}
    <div class="stat">CC-A80 自建电台 · 服务端统一时间线 · MP3 连续流</div>
    <div class="now" id="nowTitle">正在连接电台状态…</div>
    <div class="artist" id="nowArtist"></div>
    <div class="bar"><i id="progressBar"></i></div>
    <div class="meta"><span id="progressText">--:-- / --:--</span><span id="nextText"></span></div>
    <audio id="player" controls preload="none" src="{{.StreamURL}}"></audio>
    <div class="row">
      <button class="primary" id="playBtn" type="button">▶ 播放电台</button>
      <button id="copyBtn" type="button">复制流地址</button>
      <a class="btn" href="{{.M3UURL}}">下载 .m3u</a>
    </div>
    <div class="url" id="streamUrl">{{.StreamURL}}</div>
  </div>
  <div class="card">
    <div class="grid">
      <div>
        <h2>待播队列</h2>
        <ul id="upcoming"><li class="empty">加载中…</li></ul>
      </div>
      <div>
        <h2>最近播出</h2>
        <ul id="history"><li class="empty">暂无历史</li></ul>
      </div>
    </div>
  </div>
  <div class="card">
    <h2>外部播放器</h2>
    <div class="stat">把上面的流地址粘贴到 VLC / mpv / 手机播放器，或导入 .m3u 播放列表。浏览器可直接使用本页播放器，切歌由服务端自动推进并循环。</div>
  </div>
</div>
<div id="toast"></div>
<script>
(function(){
  var ID = "{{.ID}}";
  var STATUS_URL = '/radio/' + encodeURIComponent(ID) + '/status';
  var STREAM_URL = '/radio/' + encodeURIComponent(ID) + '/stream';
  var M3U_URL = '/radio/' + encodeURIComponent(ID) + '/stream.m3u';
  var audio = document.getElementById('player');
  var playBtn = document.getElementById('playBtn');
  var wantPlay = false;
  var serverOffset = 0;
  var last = null;
  function fmt(s){ s = Math.max(0, Math.floor(s||0)); var m = Math.floor(s/60), r = s%60; return m + ':' + (r<10?'0':'') + r; }
  function toast(msg){ var t = document.getElementById('toast'); t.textContent = msg; t.classList.add('show'); setTimeout(function(){ t.classList.remove('show'); }, 1800); }
  function copy(text, okMsg){
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(function(){ toast(okMsg); }, function(){ fallbackCopy(text, okMsg); });
    } else { fallbackCopy(text, okMsg); }
  }
  function fallbackCopy(text, okMsg){
    var ta = document.createElement('textarea'); ta.value = text; ta.style.position='fixed'; ta.style.opacity='0';
    document.body.appendChild(ta); ta.select();
    try { document.execCommand('copy'); toast(okMsg); } catch(e) { toast('复制失败，请长按地址手动复制'); }
    document.body.removeChild(ta);
  }
  function render(st){
    last = st;
    var badge = document.getElementById('badge');
    badge.textContent = st.running ? '● 正在广播' : '○ 已停播';
    badge.className = 'badge' + (st.running ? ' on' : '');
    document.getElementById('listeners').textContent = '听众 ' + (st.listeners||0);
    var titleEl = document.getElementById('nowTitle'), artistEl = document.getElementById('nowArtist');
    if (st.current) {
      titleEl.textContent = st.current.title || '未知曲目';
      artistEl.textContent = [st.current.artist, st.current.album].filter(Boolean).join(' · ');
      document.getElementById('nextText').textContent = st.next ? ('下一首：' + (st.next.title||'')) : '';
    } else {
      titleEl.textContent = st.running ? '准备下一首…' : '电台已停播';
      artistEl.textContent = st.last_error || '';
      document.getElementById('nextText').textContent = '';
      document.getElementById('progressBar').style.width = '0%';
      document.getElementById('progressText').textContent = '--:-- / --:--';
    }
    var up = document.getElementById('upcoming');
    if (st.upcoming && st.upcoming.length) {
      up.innerHTML = '';
      st.upcoming.slice(0,5).forEach(function(t, i){
        var li = document.createElement('li'); li.textContent = (t.title||'未知曲目') + (t.artist ? ' - ' + t.artist : ''); up.appendChild(li);
      });
    } else {
      up.innerHTML = '<li class="empty">暂无待播曲目</li>';
    }
    var hi = document.getElementById('history');
    if (st.history && st.history.length) {
      hi.innerHTML = '';
      st.history.slice(0,8).forEach(function(h){
        var li = document.createElement('li'); li.textContent = (h.title||'未知曲目') + (h.artist ? ' - ' + h.artist : ''); hi.appendChild(li);
      });
    } else {
      hi.innerHTML = '<li class="empty">暂无历史</li>';
    }
    if (st.server_time_unix) { serverOffset = st.server_time_unix - Date.now()/1000; }
    if (st.running && !wantPlay && !audio.src) {
      // 保持 src 指向稳定流地址（浏览器会在用户点击后开始读取）
    }
    if (st.running && wantPlay && audio.paused && !audio.ended) {
      audio.play().catch(function(){});
    }
    if (!st.running && wantPlay) { wantPlay = false; playBtn.textContent = '▶ 播放电台'; }
  }
  function tick(){
    if (!last || !last.current) return;
    var c = last.current;
    var nowSec = Date.now()/1000 + serverOffset;
    var prog = nowSec - c.started_at_unix;
    if (prog < 0) prog = 0;
    if (prog > c.duration_sec) prog = c.duration_sec;
    var pct = c.duration_sec > 0 ? (prog / c.duration_sec * 100) : 0;
    document.getElementById('progressBar').style.width = Math.min(100, pct).toFixed(1) + '%';
    document.getElementById('progressText').textContent = fmt(prog) + ' / ' + fmt(c.duration_sec);
  }
  function poll(){
    fetch(STATUS_URL, {cache:'no-store'}).then(function(r){ if(!r.ok) throw new Error('HTTP '+r.status); return r.json(); }).then(function(st){ render(st); tick(); }).catch(function(e){
      var b = document.getElementById('badge'); b.textContent = '状态获取失败，重试中…';
    });
  }
  playBtn.addEventListener('click', function(){
    if (!last || !last.running) { toast('电台尚未开播'); return; }
    if (audio.paused) {
      wantPlay = true;
      if (!audio.src || audio.src.indexOf('/radio/') < 0) audio.src = STREAM_URL;
      playBtn.textContent = '⏸ 暂停';
      audio.play().catch(function(){ toast('浏览器拦截了自动播放，请再点一次播放'); });
    } else {
      wantPlay = false;
      audio.pause();
      playBtn.textContent = '▶ 继续播放';
    }
  });
  audio.addEventListener('play', function(){ playBtn.textContent = '⏸ 暂停'; });
  audio.addEventListener('pause', function(){ if (!audio.ended) playBtn.textContent = '▶ 继续播放'; });
  function reconnect(){
    if (!wantPlay) return;
    setTimeout(function(){
      if (!wantPlay) return;
      audio.src = STREAM_URL + '?r=' + Date.now();
      audio.play().catch(function(){});
    }, 1500);
  }
  audio.addEventListener('error', reconnect);
  audio.addEventListener('ended', reconnect);
  document.getElementById('copyBtn').addEventListener('click', function(){
    var absStream = location.origin + STREAM_URL;
    copy(absStream, '已复制流地址');
  });
  document.getElementById('streamUrl').textContent = location.origin + STREAM_URL;
  document.querySelector('a[href$=".m3u"]').href = M3U_URL;
  poll();
  setInterval(poll, 2000);
  setInterval(tick, 500);
})();
</script>
</body>
</html>`))

func (a *App) handleStationPage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, err := a.music.PublicStationStatus(id)
	if err != nil {
		writeStationError(w, err)
		return
	}
	data := stationPageData{
		ID:          st.StationID,
		Name:        st.Name,
		Description: st.Description,
		StreamURL:   "/radio/" + st.StationID + "/stream",
		M3UURL:      "/radio/" + st.StationID + "/stream.m3u",
		StatusURL:   "/radio/" + st.StationID + "/status",
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; media-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	w.WriteHeader(http.StatusOK)
	_ = stationPageTmpl.Execute(w, data)
}
