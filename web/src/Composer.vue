<script setup lang="ts">
import { computed, nextTick, onUnmounted, reactive, ref, watch } from 'vue'
import { AudioLines, BookOpen, FileUp, Fingerprint, GitCompareArrows, Mic2, Plus, SlidersHorizontal, Trash2, WandSparkles } from 'lucide-vue-next'
import { api, emotions, indexLanguages, languages, message, models, qwenLanguages, speakers, voicePath,
  type Job, type Language, type Model, type Take, type Voice } from './studio'

const props = defineProps<{ voices: Voice[]; draftKey: string; offline: boolean }>()
const emit = defineEmits<{ library: []; submitted: [Job[], boolean]; notify: [string, boolean?] }>()
const text = ref('')
const draft = ref('')
try {
  text.value = sessionStorage.getItem(props.draftKey) || ''
  if (text.value) draft.value = '已恢复本页草稿'
} catch { /* storage is optional */ }
watch(text, value => {
  try {
    sessionStorage.setItem(props.draftKey, value)
    draft.value = value ? '本页草稿已保存' : ''
  } catch { draft.value = '草稿未保存' }
})
const mode = ref<Model>('CustomVoice')
const icons = { CustomVoice: Mic2, VoiceDesign: WandSparkles, Base: Fingerprint, IndexTTS: SlidersHorizontal }
const batch = ref(false)
const pause = ref(180)
const language = ref<Language>('Chinese')
const speaker = ref(speakers[0])
const saved = ref('')
const voice = computed(() => props.voices.find(v => v.id === saved.value))
watch(() => props.voices, options => {
  if (!voice.value) saved.value = options[0]?.id ?? ''
}, { immediate: true })
const method = ref<'ref'|'vector'|'text'>('ref')
const factor = ref(1)
const levels = ref(emotions.map(() => 0))
const prompts = reactive({ CustomVoice: '', VoiceDesign: '', Base: '', IndexTTS: '' })
const samples = {
  CustomVoice: ['轻松自然', '低声讲述', '热情洋溢', '温柔舒缓'],
  VoiceDesign: ['温和沉稳的成年男声，咬字清晰，像纪录片旁白', '明亮有活力的青年女声，轻快自然'],
  Base: [], IndexTTS: ['压抑的愤怒', '喜出望外', '轻微的失落'],
}
const index = computed(() => mode.value === 'IndexTTS')
const usesVoice = computed(() => index.value || mode.value === 'Base')
const available = computed(() => index.value ? indexLanguages : qwenLanguages)
const instructions = computed(() => !usesVoice.value || (index.value && method.value === 'text'))
const rows = computed(() => (batch.value ? text.value.split(/\r\n?|\n/) : [text.value]).map(s => s.trim()).filter(Boolean))
const length = computed(() => Array.from(text.value).length)
const pending = ref(false)
const script = ref<HTMLTextAreaElement>()
const txt = ref<HTMLInputElement>()
const example = '清早的雾散了，河岸边的小店刚刚开门。\n你听，远处的船笛，是不是又响了？'
function replace(value: string, question: string) {
  if (text.value && text.value !== value && !confirm(question)) return false
  text.value = value
  script.value?.focus()
  return true
}
async function importFile() {
  const file = txt.value?.files?.[0]
  if (!file || !txt.value) return
  txt.value.value = ''
  try {
    if (file.size > 100000) throw Error('文件过大，请分批导入')
    const value = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer())
    if (Array.from(value).length > 20000) throw Error('一次最多导入 20,000 字')
    replace(value, '用导入的文本替换当前草稿？')
  } catch (e) { emit('notify', e instanceof TypeError ? '请导入 UTF-8 编码的文本' : message(e), true) }
}
function switchMode(model: Model) {
  mode.value = model
  if (!available.value.includes(language.value)) language.value = 'Chinese'
}
function choose(id: string) {
  saved.value = id
  if (!index.value) switchMode('Base')
}
function restore(job: Job) {
  const q = job.request
  if (!replace(q.input, '用这条记录的文本和参数替换当前草稿？')) return
  switchMode(q.model)
  batch.value = false
  language.value = q.language
  pause.value = q.pause_ms ?? 180
  prompts[q.model] = q.instructions || ''
  if (q.model === 'CustomVoice') speaker.value = q.voice
  if (usesVoice.value) saved.value = q.voice
  if (index.value) {
    method.value = q.emotion?.length ? 'vector' : q.instructions ? 'text' : 'ref'
    levels.value = emotions.map((_, i) => q.emotion?.[i] ?? 0)
    factor.value = q.duration_factor || 1
  }
  nextTick(() => script.value?.scrollIntoView({ block: 'center' }))
  if (usesVoice.value && !voice.value) emit('notify', '参考音色已不可用，请重新选择', true)
  else emit('notify', '已复用台词和声音参数')
}
defineExpose({ choose, restore })

function build(model: Model, input: string): Take {
  const isIndex = model === 'IndexTTS'
  if (!(isIndex ? indexLanguages : qwenLanguages).includes(language.value)) throw Error('双模型对比仅支持中文、英语、日语和西班牙语')
  const q: Take = {
    model, input, language: language.value, pause_ms: pause.value,
    voice: model === 'CustomVoice' ? speaker.value : model === 'VoiceDesign' ? '' : saved.value,
    instructions: model === 'Base' || isIndex ? '' : prompts[model].trim(), duration_factor: 1,
  }
  if (model === 'VoiceDesign' && !q.instructions) throw Error('请填写理想声音描述')
  if (isIndex && index.value) {
    q.duration_factor = factor.value
    if (method.value === 'vector') {
      if (!levels.value.some(Boolean)) throw Error('请至少调高一种情绪强度')
      q.emotion = levels.value.slice()
    } else if (method.value === 'text') {
      q.instructions = prompts.IndexTTS.trim()
      if (!q.instructions) throw Error('请填写情绪描述')
    }
  }
  return q
}
async function submit(compare = false) {
  if (pending.value) return
  try {
    if (!rows.value.length) { script.value?.focus(); throw Error('请先输入配音脚本') }
    if (compare && batch.value) throw Error('双模型对比请关闭逐行生成')
    if (rows.value.length > 100) throw Error('每次最多可提交 100 条非空行')
    if (length.value * (compare ? 2 : 1) > 20000) throw Error(compare ? '双模型对比的台词最多 10,000 字' : '每次最多可提交 20,000 字')
    if (usesVoice.value && !voice.value) throw Error('请先从音色库选择参考音色')
    const requests = compare ? [build('Base', rows.value[0]), build('IndexTTS', rows.value[0])] : rows.value.map(line => build(mode.value, line))
    pending.value = true
    const result = await api<Job[]>('/api/jobs', requests)
    emit('submitted', result, compare)
  } catch (e) { emit('notify', message(e), true) }
  finally { pending.value = false }
}
function shortcut(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && !e.isComposing && !document.querySelector('dialog[open]')) {
    e.preventDefault()
    if (!e.repeat) void submit()
  }
}
window.addEventListener('keydown', shortcut)
onUnmounted(() => window.removeEventListener('keydown', shortcut))
</script>

<template>
  <div class="rack compose">
    <section class="sheet writer">
      <div class="between heading">
        <h2><em>01</em> 配音脚本</h2>
        <div class="row tools">
          <input type="file" id="txt" hidden accept=".txt,text/plain" ref="txt" @change="importFile" />
          <button class="plain" @click="txt?.click()"><FileUp/>导入 TXT</button>
          <button class="plain" id="example" @click="replace(example, '用示例替换当前文本？')"><BookOpen/>示例台词</button>
          <button class="plain" id="clear" title="清空草稿" aria-label="清空草稿" :disabled="!text" @click="replace('', '清空本页草稿？不影响已生成的音频。')"><Trash2/></button>
        </div>
      </div>
      <div class="paper">
        <textarea id="text" aria-label="配音脚本" ref="script" v-model="text" rows="5" placeholder="写下第一句台词，或导入 UTF-8 文本…" />
        <div class="between"><small>{{ draft }}</small><small :class="{ error: length > 20000 || rows.length > 100 }">{{ length.toLocaleString() }} / 20,000 字 · {{ rows.length }} 条</small></div>
      </div>
      <div class="between options">
        <label class="row"><input id="batch" type="checkbox" role="switch" v-model="batch" />每行单独生成</label>
        <label class="row">段间停顿<select id="pause" v-model.number="pause"><option v-for="n in [0,180,350,600,1000]" :key="n" :value="n">{{ n ? n + ' ms' : '无' }}</option></select></label>
      </div>
    </section>
    <section class="sheet direction">
      <div class="between heading"><h2><em>02</em> 声音与表演</h2><button class="plain" @click="emit('library')"><AudioLines/>管理音色库</button></div>
      <div id="modes">
        <button v-for="(name, key) in models" :key="key" :data-mode="key" :aria-pressed="mode === key" @click="switchMode(key)">
          <component :is="icons[key]"/><b>{{ name }}</b><small>{{ key === 'IndexTTS' ? 'IndexTTS 2.5' : 'Qwen3' }}</small>
        </button>
      </div>
      <div class="fields">
        <label>语言<select id="lang" v-model="language"><option v-for="key in available" :value="key" :key="key">{{ languages[key] }}</option></select></label>
        <label v-if="mode === 'CustomVoice'">预设说话人<select id="speaker" v-model="speaker"><option v-for="name in speakers" :key="name">{{ name }}</option></select></label>
        <label v-else-if="usesVoice">参考音色<select id="saved" v-model="saved"><option value="" disabled>请选择音色</option><option v-for="v in voices" :key="v.id" :value="v.id">{{ v.name }}</option></select></label>
        <small v-else class="advice">建议先设计一段 5–12 秒的声音，满意后存为音色，再复用到长文。</small>
      </div>
      <div v-if="usesVoice" class="reference">
        <template v-if="voice"><audio id="ref" controls preload="none" :src="voicePath(voice.id) + '/audio'"/><small>{{ voice.transcript || '无参考原文，仅使用音色特征' }}</small></template>
        <button class="outline" v-else @click="emit('library')"><Plus/>导入参考音频</button>
      </div>
      <template v-if="index">
        <div class="fields">
          <label>表演方式<select id="method" v-model="method"><option value="ref">沿用参考音频</option><option value="vector">手动调节情绪</option><option value="text">文字描述情绪</option></select></label>
          <label><span class="between">时长倍率 <output>{{ factor.toFixed(2) }}×</output></span><input id="ratio" v-model.number="factor" type="range" min="0.75" max="1.30" step="0.05" title="倍率越大，语速越慢" /></label>
        </div>
        <div id="emotion" v-if="method === 'vector'">
          <div class="between"><small>建议先调一种情绪，逐步增加强度</small><button id="zero" class="plain" @click="levels.fill(0)">全部归零</button></div>
          <div id="sliders"><label v-for="(name, i) in emotions" :key="name"><span class="between">{{ name }} <output>{{ levels[i].toFixed(2) }}</output></span><input v-model.number="levels[i]" type="range" min="0" max="1" step="0.05" /></label></div>
        </div>
      </template>
      <div v-if="instructions" class="instructions">
        <label>{{ index ? '情绪描述' : mode === 'VoiceDesign' ? '理想声音描述（必填）' : '语气与风格（可选）' }}
          <textarea id="instructions" rows="2" maxlength="2000" v-model="prompts[mode]" :placeholder="'例如：' + samples[mode][0]" />
        </label>
        <div id="chips"><button v-for="s in samples[mode]" :key="s" @click="prompts[mode] = s">{{ s }}</button></div>
      </div>
      <div class="actions">
        <button id="go" class="primary" :disabled="pending" @click="submit()"><AudioLines/>{{ pending ? '正在提交…' : '加入生成队列' }}<span v-if="batch">· {{ rows.length }} 条</span><kbd>Ctrl ↵</kbd></button>
        <button id="duo" class="outline" v-if="usesVoice" :disabled="pending || batch" @click="submit(true)"><GitCompareArrows/>双模型对比</button>
      </div>
      <small class="note" v-if="offline || usesVoice">{{ offline ? '节点上线后自动处理排队任务。' : '' }}{{ usesVoice ? ' 双模型对比：关闭逐行生成，用同一音色分别生成 Qwen3 和 IndexTTS。' : '' }}</small>
    </section>
  </div>
</template>
