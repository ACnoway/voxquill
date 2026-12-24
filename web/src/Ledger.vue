<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Archive, AudioLines, BookmarkPlus, Download, History, ListMusic, Play, RefreshCw, RotateCcw, Search } from 'lucide-vue-next'
import { active, api, canCapture, describe, jobDate, jobPath, matchesJob, message, models, states, type Job, type Voice } from './studio'

const props = defineProps<{ jobs: Job[]; current?: string; voices: Voice[]; polling: boolean }>()
const emit = defineEmits<{ refresh: []; select: [Job]; capture: [Job]; restore: [Job]; notify: [string, boolean?] }>()
const tab = ref<'queue'|'history'>('history')
const search = ref('')
const filter = ref('')
const selected = ref(new Set<string>())
const cancelling = ref(new Set<string>())
const packing = ref(false)
const running = computed(() => props.jobs.filter(active).reverse())
const queue = computed(() => [...running.value, ...props.jobs.filter(j => !active(j)).slice(0, 10)])
const title = (j: Job) => describe(j, props.voices)
const history = computed(() => props.jobs.filter(j => {
  if (j.state !== 'done' || (filter.value && filter.value !== j.request.model)) return false
  const term = search.value.trim().toLowerCase()
  return matchesJob(j, props.voices, term)
}))
const items = computed(() => tab.value === 'queue' ? queue.value : history.value)
const visible = computed(() => history.value.slice(0, 100).map(j => j.id))
const all = computed(() => visible.value.length > 0 && visible.value.every(id => selected.value.has(id)))
watch([search, filter], () => selected.value.clear())
watch(() => props.jobs, jobs => {
  const available = new Set(jobs.filter(j => j.state === 'done').map(j => j.id))
  for (const id of selected.value) if (!available.has(id)) selected.value.delete(id)
})
function showQueue() { tab.value = 'queue' }
function showHistory() { tab.value = 'history' }
defineExpose({ showQueue, showHistory })
function toggle(id: string, event: Event) {
  const box = event.target as HTMLInputElement
  if (!box.checked) selected.value.delete(id)
  else if (selected.value.size < 100) selected.value.add(id)
  else { box.checked = false; emit('notify', '每次最多打包 100 条音频', true) }
}
async function cancel(j: Job) {
  cancelling.value.add(j.id)
  try { await api(jobPath(j.id) + '/cancel', undefined, 'POST'); emit('refresh') }
  catch (e) { emit('notify', message(e), true) }
  finally { cancelling.value.delete(j.id) }
}
async function pack() {
  packing.value = true
  try {
    const ids = history.value.filter(j => selected.value.has(j.id)).map(j => j.id).reverse()
    const blob = await api<Blob>('/api/bundle', { ids })
    const link = document.createElement('a')
    link.href = URL.createObjectURL(blob)
    link.download = `VoxQuill-${Date.now()}.zip`
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(link.href), 60000)
  } catch (e) { emit('notify', message(e), true) }
  finally { packing.value = false }
}
</script>

<template>
  <section class="sheet ledger">
    <div class="row tabs">
      <button id="historyTab" :aria-pressed="tab === 'history'" @click="showHistory"><History/>生成历史</button>
      <button id="queueTab" :aria-pressed="tab === 'queue'" @click="showQueue"><ListMusic/>任务队列<span :class="{ live: running.length }">{{ running.length }}</span></button>
      <button id="refresh" class="plain" title="刷新" aria-label="刷新" @click="emit('refresh')"><RefreshCw :class="{ spinning: polling }"/></button>
    </div>
    <template v-if="tab === 'history'">
      <div class="row search"><span class="inside"><Search/><input id="search" type="search" v-model="search" placeholder="搜索台词、音色或日期" aria-label="搜索历史" /></span>
        <select id="filter" aria-label="筛选模型" v-model="filter"><option value="">全部模式</option><option v-for="(value,key) in models" :key="key" :value="key">{{ value }}</option></select>
      </div>
      <div class="between bulk">
        <label class="row"><input id="selectAll" type="checkbox" :disabled="!visible.length" :checked="all" :indeterminate="!all && selected.size > 0" @change="selected = new Set(all ? [] : visible)"/>{{ history.length > 100 ? '选前 100 条' : '全选' }} · {{ history.length }} 条</label>
        <button id="pack" class="plain" :disabled="!selected.size || packing" @click="pack"><Archive/>{{ packing ? '正在打包…' : '打包下载' }}{{ selected.size ? ` (${selected.size})` : '' }}</button>
      </div>
    </template>
    <small v-else class="queue-note">全部进行中任务与最近 10 条结果</small>
    <div :id="tab === 'history' ? 'list' : 'jobs'" class="entries">
      <div v-if="!items.length" class="empty"><AudioLines/><b>{{ tab === 'queue' ? '队列为空' : filter || search ? '暂无匹配结果' : '还没有生成记录' }}</b><small>{{ tab === 'queue' ? '提交后可在这里查看进度' : filter || search ? '试试其他关键词或模式' : '完成的配音会出现在这里' }}</small></div>
      <article v-for="j in items" :key="j.id" :class="[j.state, { current: current === j.id }]" :data-id="j.id">
        <input v-if="tab === 'history'" type="checkbox" :checked="selected.has(j.id)" :aria-label="'选择 ' + j.request.input.slice(0, 20)" @change="toggle(j.id, $event)"/>
        <button v-if="j.state === 'done'" class="listen-row" :title="'在试听台打开：' + j.request.input.slice(0, 100)" @click="emit('select', j)">
          <span class="disc"><Play/></span><span class="info"><b>{{ j.request.input }}</b><small>{{ jobDate(j) }} · {{ title(j) }} · {{ j.seconds.toFixed(1) }}s</small></span>
        </button>
        <div v-else class="info"><b>{{ j.request.input }}</b><small>{{ title(j) }} · <strong>{{ states[j.state] }}</strong>{{ active(j) && j.stage ? ' · ' + j.stage : '' }}</small><small v-if="j.error" class="error">{{ j.error }}</small></div>
        <button v-if="active(j)" class="plain cancel" :disabled="cancelling.has(j.id)" @click="cancel(j)">取消</button>
        <template v-else>
          <button class="plain reuse" title="复用参数" aria-label="复用参数" @click="emit('restore', j)"><RotateCcw/></button>
          <button v-if="j.state === 'done'" class="plain capture" :disabled="!canCapture(j)" :title="canCapture(j) ? '存为音色' : '仅支持 1–30 秒音频'" aria-label="存为音色" @click="emit('capture', j)"><BookmarkPlus/></button>
          <a v-if="j.state === 'done'" class="plain" title="下载 WAV" aria-label="下载 WAV" :href="jobPath(j.id) + '/audio'" :download="j.id + '.wav'"><Download/></a>
        </template>
      </article>
    </div>
  </section>
</template>
