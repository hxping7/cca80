<template>
  <footer class="player-bar">
    <div class="pb-info">
      <template v-if="playerState.source">
        <div class="pb-title">{{ titleText }}</div>
        <div class="pb-sub">{{ subText }}</div>
      </template>
      <template v-else>
        <div class="pb-title">未在播放</div>
        <div class="pb-sub">从「音乐」页面选择曲目或电台</div>
      </template>
    </div>

    <div class="pb-controls">
      <button class="pb-btn" :disabled="!canPrev" @click="prev" aria-label="上一首">⏮</button>
      <button class="pb-btn pb-play" :disabled="!playerState.source" @click="toggle" aria-label="播放/暂停">
        {{ playerState.playing ? '⏸' : '▶' }}
      </button>
      <button class="pb-btn" :disabled="!canNext" @click="next" aria-label="下一首">⏭</button>
    </div>

    <div class="pb-progress">
      <span class="pb-time">{{ formatTime(playerState.currentTime) }}</span>
      <input
        type="range" min="0" :max="duration || 0" step="0.1"
        :value="playerState.currentTime" :disabled="!playerState.source || playerState.isRadio"
        @input="onSeek"
      />
      <span class="pb-time">{{ formatTime(duration) }}</span>
    </div>

    <div class="pb-volume">
      <input
        type="range" min="0" max="1" step="0.01" :value="playerState.volume"
        @input="onVolume" aria-label="音量"
      />
    </div>
  </footer>
</template>

<script setup>
import { computed } from 'vue'
import {
  playerState, toggle, next, prev, seekTo, setVolume, formatTime
} from '../state/player.js'

const duration = computed(() => (playerState.isRadio ? Infinity : playerState.duration))

const titleText = computed(() => {
  if (!playerState.source) return ''
  if (playerState.source.kind === 'radio' || playerState.source.kind === 'station') return playerState.source.name
  return playerState.source.title
})
const subText = computed(() => {
  if (!playerState.source) return ''
  if (playerState.source.kind === 'station') return '自建电台 · 正在广播'
  if (playerState.source.kind === 'radio') return '网络电台'
  return playerState.source.artist || '本地曲目'
})

const canPrev = computed(() => !playerState.isRadio && playerState.queue.length > 1)
const canNext = computed(() => !playerState.isRadio && playerState.index < playerState.queue.length - 1)

function onSeek(e) { seekTo(Number(e.target.value)) }
function onVolume(e) { setVolume(Number(e.target.value)) }
</script>

<style scoped>
.player-bar {
  position: fixed; left: 0; right: 0; bottom: 0;
  height: var(--player-h);
  background: var(--bg-2);
  border-top: 1px solid var(--border);
  display: grid;
  grid-template-columns: 1.2fr auto 2fr auto;
  align-items: center;
  gap: 18px;
  padding: 0 22px;
  z-index: 40;
}
.pb-info { min-width: 0; }
.pb-title { font-weight: 600; font-size: 13.5px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pb-sub { color: var(--text-dim); font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pb-controls { display: flex; align-items: center; gap: 10px; }
.pb-btn {
  background: transparent; border: none; color: var(--text);
  font-size: 16px; cursor: pointer; padding: 6px 8px; border-radius: 8px;
}
.pb-btn:disabled { opacity: .3; cursor: not-allowed; }
.pb-play {
  width: 38px; height: 38px; border-radius: 50%;
  background: var(--accent-2); color: #04211d; font-size: 15px;
}
.pb-progress { display: flex; align-items: center; gap: 10px; }
.pb-time { font-size: 11.5px; color: var(--text-dim); font-variant-numeric: tabular-nums; width: 40px; }
.pb-progress input[type="range"] { flex: 1; }
.pb-volume input[type="range"] { width: 90px; }
input[type="range"] { accent-color: var(--accent); }
@media (max-width: 700px) {
  .player-bar { grid-template-columns: 1fr auto; gap: 10px; padding: 0 14px; }
  .pb-progress { display: none; }
  .pb-volume { display: none; }
}
</style>
