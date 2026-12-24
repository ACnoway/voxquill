<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef } from 'vue'
import { AudioLines, LogOut, Settings, X } from 'lucide-vue-next'
import Composer from './Composer.vue'
import Library from './Library.vue'
import Ledger from './Ledger.vue'
import Monitor from './Monitor.vue'
import AccountSettings from './AccountSettings.vue'
import { api, active, message, type Account, type Job, type Voice, type Status } from './studio'

const props = defineProps<{ account: Account }>()
const emit = defineEmits<{ logout: []; keyChange: [boolean] }>()
const settingsOpen = ref(false)
const composer = ref<InstanceType<typeof Composer>>()
const library = ref<InstanceType<typeof Library>>()
const monitor = ref<InstanceType<typeof Monitor>>()
const ledger = ref<InstanceType<typeof Ledger>>()
const status = ref<Status>()
const jobs = shallowRef<Job[]>([])
const voices = shallowRef<Voice[]>([])
const selected = shallowRef<Job>()
const pinned = shallowRef<Job>()
const toast = ref('')
const failed = ref(false)
const syncError = ref('')
const polling = ref(false)
const exiting = ref(false)
const draftKey = `voxquill:draft:${props.account.username}`
const nodeLabel = computed(() => !status.value ? '连接中' : status.value.online ? `${status.value.nodes} 个节点在线` : '节点离线 · 可排队')
let toastTimer: number
function notify(text: string, error = false) {
  clearTimeout(toastTimer)
  failed.value = error
  toast.value = text
  toastTimer = window.setTimeout(() => { toast.value = '' }, error ? 6500 : 3300)
}
async function logout() {
  exiting.value = true
  try {
    await api('/api/logout', undefined, 'POST')
    try { sessionStorage.removeItem(draftKey) } catch { /* storage disabled */ }
    emit('logout')
  } catch (e) { notify(message(e), true) }
  finally { exiting.value = false }
}

let pair: string[] = []
const mine = new Set<string>()
function submitted(created: Job[], compare: boolean) {
  if (compare) pair = created.map(j => j.id)
  created.forEach(j => mine.add(j.id))
  const ids = new Set(created.map(j => j.id))
  jobs.value = [...created.slice().reverse(), ...jobs.value.filter(j => !ids.has(j.id))]
  ledger.value?.showQueue()
  notify(`已加入 ${created.length} 条任务${status.value?.online === false ? '，节点上线后自动开始' : compare ? '，完成后自动对比' : ''}`)
  void refresh()
}
function updateJobs(rows: Job[]) {
  jobs.value = rows
  const finished = rows.filter(j => !active(j) && mine.has(j.id))
  finished.forEach(j => mine.delete(j.id))
  const latest = finished.find(j => j.state === 'done')
  if (!selected.value || (latest && !pair.length && !pinned.value && !monitor.value?.playing)) {
    selected.value = latest || rows.find(j => j.state === 'done')
  }
  if (pair.length) {
    const [a, b] = pair.map(id => rows.find(j => j.id === id))
    if (a && b && !active(a) && !active(b)) {
      pair = []
      if (a.state === 'done' && b.state === 'done') {
        pinned.value = a
        selected.value = b
        notify('双模型对比已就绪，请在试听台切换 A / B')
      } else notify('双模型对比未完成，请查看任务详情', true)
    }
  }
  if (latest && !rows.some(active)) ledger.value?.showHistory()
}
function saved(v: Voice) {
  voices.value = [v, ...voices.value.filter(item => item.id !== v.id)]
  composer.value?.choose(v.id)
  notify(`已选用音色「${v.name}」`)
  void refresh(true)
}
function select(j: Job) {
  selected.value = j
  void monitor.value?.play()
  document.getElementById('listen')?.scrollIntoView({ block: 'nearest' })
}
let timer: number
let disposed = false
let again = false
let loadVoices = true
let lastLibrary = 0
async function refresh(includeVoices = false) {
  loadVoices ||= includeVoices || Date.now() - lastLibrary > 30000
  if (polling.value) { again = true; return }
  clearTimeout(timer)
  polling.value = true
  const withLibrary = loadVoices
  loadVoices = false
  const [queue, nodes, libraryResult] = await Promise.allSettled([
    api<Job[]>('/api/jobs'), api<Status>('/api/status'), withLibrary ? api<Voice[]>('/api/voices') : undefined,
  ])
  if (disposed) return
  polling.value = false
  if (again) { again = false; return void refresh(withLibrary) }
  const errors: string[] = []
  if (queue.status === 'fulfilled') updateJobs(queue.value ?? [])
  else errors.push('任务：' + message(queue.reason))
  if (nodes.status === 'fulfilled') status.value = nodes.value
  else { status.value = undefined; errors.push('节点：' + message(nodes.reason)) }
  if (libraryResult.status === 'fulfilled') {
    if (withLibrary) { voices.value = libraryResult.value ?? []; lastLibrary = Date.now() }
  } else { loadVoices = true; errors.push('音色：' + message(libraryResult.reason)) }
  syncError.value = errors.join('；')
  timer = window.setTimeout(refresh, document.hidden ? 12000 : jobs.value.some(active) ? 2200 : 6500)
}
function visible() { if (!document.hidden) void refresh(true) }
document.addEventListener('visibilitychange', visible)
onUnmounted(() => {
  disposed = true
  document.removeEventListener('visibilitychange', visible)
  clearTimeout(timer)
  clearTimeout(toastTimer)
})
void refresh()
</script>

<template>
  <header><div class="wrap bar">
    <div class="brand"><img src="/mark.svg" alt="" />声笺 <span>VoxQuill</span></div>
    <span class="studio-name">配音工作台</span>
    <span id="status" :class="{ online: status?.online }" role="status"><i/>{{ nodeLabel }}</span>
    <button id="openlib" class="outline" @click="library?.open()"><AudioLines/> 音色库</button>
    <button id="open-settings" class="plain" title="账号设置" aria-label="账号设置" aria-haspopup="dialog" :disabled="exiting" @click="settingsOpen = true"><Settings/><span>{{ account.username }}</span></button>
    <button id="logout" class="plain" title="退出登录" aria-label="退出登录" :disabled="exiting" @click="logout"><LogOut/></button>
  </div></header>
  <AccountSettings v-if="settingsOpen" :account="account" @key-change="emit('keyChange', $event)" @close="settingsOpen = false" />
  <div class="wrap">
    <p class="sync" role="alert" v-if="syncError">{{ syncError }} · 将自动重试</p>
    <main class="desk">
      <Composer ref="composer" :voices="voices" :draft-key="draftKey" :offline="status?.online === false" @library="library?.open()" @submitted="submitted" @notify="notify" />
      <div class="rack">
        <Monitor ref="monitor" :job="selected" :pinned="pinned" :voices="voices" @pin="pinned = $event" @restore="composer?.restore($event)" @capture="library?.open($event)" @notify="notify" />
        <Ledger ref="ledger" :jobs="jobs" :voices="voices" :current="selected?.id" :polling="polling" @refresh="refresh(true)" @select="select" @capture="library?.open($event)" @restore="composer?.restore($event)" @notify="notify" />
      </div>
    </main>
    <footer>VOXQUILL &nbsp; / &nbsp; 声笺 <span>请仅使用自有或已获授权的声音和文本</span></footer>
  </div>
  <Library ref="library" :jobs="jobs" :voices="voices" @preview="monitor?.pause()" @saved="saved" />
  <div id="toast" v-if="toast" role="status" :class="{ failed }">{{ toast }} <button class="plain" aria-label="关闭消息" @click="toast = ''"><X/></button></div>
</template>
