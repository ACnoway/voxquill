<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { AudioLines, BookmarkPlus, Download, Headphones, Pause, Pin, Play, RotateCcw, X } from 'lucide-vue-next'
import { canCapture, describe, jobPath, type Job, type Voice } from './studio'

const props = defineProps<{ job?: Job; pinned?: Job; voices: Voice[] }>()
const emit = defineEmits<{ pin: [Job?]; restore: [Job]; capture: [Job]; notify: [string, boolean?] }>()
const sideA = ref(false)
const comparing = computed(() => props.pinned && props.pinned.id !== props.job?.id)
const current = computed(() => sideA.value && props.pinned ? props.pinned : props.job)
const url = computed(() => current.value && jobPath(current.value.id) + '/audio')
const player = ref<HTMLAudioElement>()
const playing = ref(false)
const elapsed = ref(0)
const duration = ref(0)
const peaks = ref<number[]>([])
const bars = 92
const theme = Array.from({ length: bars }, (_, i) => .07 + .9 * Math.abs(Math.sin(i * 2.5) * Math.cos(i * .17) * Math.sin(i * .037)))
const time = (seconds: number) => [Math.floor(seconds / 60), Math.floor(seconds % 60)].map(n => String(n).padStart(2, '0')).join(':')
watch(() => props.job, () => { sideA.value = false })
watch(() => props.pinned, value => { sideA.value = !!value && value.id === props.job?.id })
watch(url, async (src, _, cleanup) => {
  playing.value = false
  elapsed.value = 0
  duration.value = current.value?.seconds || 0
  peaks.value = []
  if (!src || !duration.value || duration.value > 180) return
  const controller = new AbortController()
  cleanup(() => controller.abort())
  try {
    const response = await fetch(src, { signal: controller.signal })
    if (!response.ok) return
    const bytes = await response.arrayBuffer()
    const decoded = await new OfflineAudioContext(1, 1, 16000).decodeAudioData(bytes)
    if (controller.signal.aborted) return
    const data = decoded.getChannelData(0)
    const step = Math.ceil(data.length / bars)
    const levels = theme.map((_, i) => {
      let amp = 0
      for (let n = i * step; n < Math.min((i + 1) * step, data.length); n++) amp = Math.max(amp, Math.abs(data[n]))
      return amp
    })
    const peak = Math.max(.01, ...levels)
    peaks.value = levels.map(n => Math.max(.06, n / peak))
  } catch { /* Plain progress track for long clips or unavailable Web Audio. */ }
}, { immediate: true })
async function play() {
  sideA.value = false
  await nextTick()
  await start()
}
async function start() {
  try { await player.value?.play() }
  catch (e) { if (!(e instanceof DOMException && e.name === 'AbortError')) emit('notify', '无法播放，请刷新或下载 WAV', true) }
}
function seek(e: Event) {
  if (!player.value) return
  elapsed.value = (e.target as HTMLInputElement).valueAsNumber
  player.value.currentTime = elapsed.value
}
defineExpose({ playing, play, pause: () => player.value?.pause() })
</script>

<template>
  <section id="listen" :class="{ playing }">
    <div class="between">
      <h2><Headphones/>试听台</h2>
      <button v-if="pinned" id="unpin" class="glass" @click="emit('pin')"><X/>取消固定</button>
      <button v-else id="pin" class="glass" :disabled="!job" @click="emit('pin', job)"><Pin/>固定为 A</button>
    </div>
    <div class="take-title">
      <div v-if="pinned" class="ab">
        <button :aria-pressed="sideA || !comparing" @click="sideA = true">A</button>
        <button :aria-pressed="!sideA && !!comparing" :disabled="!comparing" @click="sideA = false">B</button>
      </div>
      <b>{{ current ? describe(current, voices) : '等待你的第一段声音' }}</b>
    </div>
    <div class="transport">
      <button id="play" :disabled="!current" :aria-label="playing ? '暂停' : '播放'" @click="playing ? player?.pause() : start()"><Pause v-if="playing"/><Play v-else/></button>
      <div id="wave" :class="{ flat: current && !peaks.length }">
        <i aria-hidden="true" v-for="(v, i) in (peaks.length ? peaks : theme)" :key="i" :style="{height: v * 100 + '%'}" :class="{ heard: i / bars < elapsed / duration }"/>
        <input v-if="current" aria-label="播放进度" type="range" :min="0" :max="duration" :value="elapsed" step="0.01" @input="seek" />
      </div>
    </div>
    <div class="between clock"><span>{{ time(elapsed) }}</span><span>{{ time(duration) }}</span></div>
    <audio v-if="url" id="player" ref="player" :src="url" preload="metadata" @play="playing = true" @pause="playing = false" @ended="playing = false" @timeupdate="elapsed = player?.currentTime || 0" @loadedmetadata="duration = player?.duration || 0" />
    <p id="words" v-if="current">{{ pinned && !comparing ? 'A 已固定，从生成历史选择另一条作为 B。' : current.request.input }}</p>
    <p v-else class="waiting"><AudioLines/> 生成后在这里试听，或从历史记录选择</p>
    <div v-if="current" class="row exports">
      <a id="download" :href="url" :download="current.id + '.wav'"><Download/>下载 WAV</a>
      <button id="restore" @click="emit('restore', current)"><RotateCcw/>复用参数</button>
      <button id="capture" :disabled="!canCapture(current)" title="可保存 1–30 秒音频" @click="emit('capture', current)"><BookmarkPlus/>存为音色</button>
    </div>
  </section>
</template>
