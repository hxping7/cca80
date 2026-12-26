import { reactive } from 'vue'

// 全局播放器状态：单个 <audio> 实例，播放条在布局底部常驻，切页不中断。
// 曲目流：/api/music/tracks/<id>/stream；旧公网电台流：/api/music/radios/<id>/stream；
// 自建电台流：/radio/<id>/stream（公开、服务端统一时间线，自动续播下一首）。
// 电台流依赖同源 Cookie/公开地址，前端只使用相对路径。

const audio = new Audio()
audio.preload = 'metadata'

let stationWanted = false
let reconnectTimer = null

function clearReconnect() {
  if (reconnectTimer) {
    clearTimeout(reconnectTimer)
    reconnectTimer = null
  }
}

function scheduleStationReconnect() {
  if (stationWanted && playerState.source && playerState.source.kind === 'station' && !reconnectTimer) {
    const src = playerState.source
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null
      if (!stationWanted || !playerState.source || playerState.source.kind !== 'station' || playerState.source.id !== src.id) return
      audio.src = src.url + (src.url.includes('?') ? '&' : '?') + 'r=' + Date.now()
      audio.load()
      audio.play().catch(() => {})
    }, 1500)
  }
}

export const playerState = reactive({
  source: null,          // {kind:'track'|'radio'|'station', id, title, artist, name, url}
  queue: [],             // 曲目队列 [{id,title,artist,url}]
  index: -1,
  playing: false,
  currentTime: 0,
  duration: 0,
  volume: 0.8,
  isRadio: false
})

audio.volume = playerState.volume

audio.addEventListener('play', () => { playerState.playing = true })
audio.addEventListener('pause', () => { playerState.playing = false })
audio.addEventListener('timeupdate', () => {
  playerState.currentTime = audio.currentTime
})
audio.addEventListener('loadedmetadata', () => {
  playerState.duration = audio.duration || 0
})
audio.addEventListener('ended', () => {
  if (playerState.isRadio) {
    // 自建电台：服务端重启/电台更新/临时断连导致流结束 → 自动重连，保持“长期收听”
    if (playerState.source && playerState.source.kind === 'station') scheduleStationReconnect()
    return
  }
  next()
})
audio.addEventListener('error', () => {
  playerState.playing = false
  if (playerState.source && playerState.source.kind === 'station') scheduleStationReconnect()
})

export function playTrack(track, queue) {
  clearReconnect()
  stationWanted = false
  if (Array.isArray(queue) && queue.length) playerState.queue = queue
  const list = playerState.queue
  const idx = list.findIndex(t => t.id === track.id)
  playerState.index = idx >= 0 ? idx : 0
  const item = idx >= 0 ? list[idx] : track
  playerState.isRadio = false
  playerState.source = {
    kind: 'track',
    id: item.id,
    title: item.title,
    artist: item.artist,
    url: item.url || ('/api/music/tracks/' + item.id + '/stream')
  }
  audio.src = playerState.source.url
  audio.play().catch(() => {})
}

export function playRadio(radio) {
  clearReconnect()
  stationWanted = false
  playerState.isRadio = true
  playerState.queue = []
  playerState.index = -1
  playerState.source = {
    kind: 'radio',
    id: radio.id,
    name: radio.name,
    url: radio.url || ('/api/music/radios/' + radio.id + '/stream')
  }
  audio.src = playerState.source.url
  audio.play().catch(() => {})
}

// 播放自建电台：服务端统一时间线，切歌/循环由服务端完成；断流自动重连。
export function playStation(station) {
  clearReconnect()
  stationWanted = true
  playerState.isRadio = true
  playerState.queue = []
  playerState.index = -1
  playerState.currentTime = 0
  playerState.duration = 0
  playerState.source = {
    kind: 'station',
    id: station.id,
    name: station.name,
    url: station.stream_url || ('/radio/' + station.id + '/stream')
  }
  audio.src = playerState.source.url
  audio.play().catch(() => {})
}

export function stopAll() {
  clearReconnect()
  stationWanted = false
  audio.pause()
  audio.removeAttribute('src')
  audio.load()
  playerState.source = null
  playerState.playing = false
  playerState.currentTime = 0
  playerState.duration = 0
  playerState.isRadio = false
  playerState.index = -1
}

export function toggle() {
  if (!playerState.source) return
  if (audio.paused) {
    if (playerState.source.kind === 'station') stationWanted = true
    audio.play().catch(() => {})
  } else {
    if (playerState.source.kind === 'station') stationWanted = false
    audio.pause()
  }
}

export function next() {
  if (playerState.isRadio || !playerState.queue.length) return
  if (playerState.index < playerState.queue.length - 1) {
    playerState.index += 1
    const item = playerState.queue[playerState.index]
    playerState.source = { kind: 'track', id: item.id, title: item.title, artist: item.artist, url: item.url }
    audio.src = item.url
    audio.play().catch(() => {})
  }
}

export function prev() {
  if (playerState.isRadio || !playerState.queue.length) return
  if (playerState.currentTime > 3) {
    audio.currentTime = 0
    return
  }
  if (playerState.index > 0) {
    playerState.index -= 1
    const item = playerState.queue[playerState.index]
    playerState.source = { kind: 'track', id: item.id, title: item.title, artist: item.artist, url: item.url }
    audio.src = item.url
    audio.play().catch(() => {})
  }
}

export function seekTo(seconds) {
  if (!isFinite(audio.duration)) return
  audio.currentTime = seconds
  playerState.currentTime = seconds
}

export function setVolume(v) {
  playerState.volume = v
  audio.volume = v
}

export function formatTime(sec) {
  if (!isFinite(sec) || sec == null) return '--:--'
  const m = Math.floor(sec / 60)
  const s = Math.floor(sec % 60)
  return m + ':' + String(s).padStart(2, '0')
}
