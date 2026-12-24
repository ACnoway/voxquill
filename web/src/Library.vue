<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { AudioLines, History, Search, Upload, X } from 'lucide-vue-next'
import { api, canCapture, describe, jobDate, jobPath, matchesJob, message, voicePath, type Job, type Voice } from './studio'

const props = defineProps<{ voices: Voice[]; jobs: Job[] }>()
const emit = defineEmits<{ saved: [Voice]; preview: [] }>()
const dialog = ref<HTMLDialogElement>()
const edit = ref('')
const history = ref(false)
const source = ref<Job>()
const search = ref('')
const matches = computed(() => {
  const term = search.value.trim().toLowerCase()
  return props.jobs.filter(j => canCapture(j) && matchesJob(j, props.voices, term))
})
const name = ref('')
const transcript = ref('')
const upload = ref<HTMLInputElement>()
const file = ref<File>()
const preview = ref('')
const sample = ref<HTMLAudioElement>()
const error = ref('')
const busy = ref(false)
const audio = computed(() => source.value ? jobPath(source.value.id) + '/audio' : edit.value ? voicePath(edit.value) + '/audio' : preview.value)
function release() {
  sample.value?.pause()
  if (preview.value) URL.revokeObjectURL(preview.value)
  preview.value = ''
  file.value = undefined
  if (upload.value) upload.value.value = ''
}
onUnmounted(release)
// Retain the chosen job itself, not a position in the polling history.
function choose(fromHistory: boolean, job?: Job) {
  if (file.value && name.value === fileName(file.value)) name.value = ''
  release()
  history.value = fromHistory
  source.value = job
  transcript.value = job?.request.input.slice(0, 2000) || ''
  error.value = ''
}
function change() {
  choose(false)
  search.value = ''
  const v = props.voices.find(v => v.id === edit.value)
  name.value = v?.name || ''
  transcript.value = v?.transcript || ''
}
function open(job?: Job) {
  edit.value = ''
  name.value = search.value = ''
  choose(!!job, job)
  dialog.value?.showModal()
}
defineExpose({ open })
const fileName = (f: File) => f.name.replace(/\.wav$/i, '').slice(0, 60)
function pick() {
  const chosen = upload.value?.files?.[0]
  if (!chosen) return
  if (preview.value) URL.revokeObjectURL(preview.value)
  preview.value = ''
  file.value = undefined
  error.value = ''
  if (chosen.size > 16 * 1024 * 1024 || !chosen.size || !/\.wav$/i.test(chosen.name)) {
    error.value = '请选择不超过 16 MiB 的 PCM16 WAV 文件'
    return
  }
  file.value = chosen
  preview.value = URL.createObjectURL(chosen)
  if (!name.value.trim()) name.value = fileName(chosen)
}
async function save() {
  if (busy.value) return
  error.value = ''
  const fields = { name: name.value.trim(), transcript: transcript.value.trim() }
  if (!fields.name) { error.value = '请填写音色名称'; return }
  busy.value = true
  try {
    let voice: Voice
    if (edit.value) {
      voice = await api<Voice>(voicePath(edit.value), fields, 'PATCH')
    } else {
      const data = new FormData()
      data.set('name', fields.name)
      data.set('transcript', fields.transcript)
      if (history.value) {
        if (!source.value || !canCapture(source.value)) throw Error('请选择 1–30 秒的已完成作品')
        data.set('source', source.value.id)
      } else if (file.value) {
        const duration = sample.value?.duration
        if (duration && (duration < 1 || duration > 30)) throw Error('参考音频需为 1–30 秒')
        data.set('file', file.value)
      } else throw Error('请先导入 WAV 文件')
      voice = await api<Voice>('/api/voices', data)
    }
    dialog.value?.close()
    emit('saved', voice)
  } catch (e) { error.value = message(e) }
  finally { busy.value = false }
}
</script>

<template>
  <dialog id="modal" ref="dialog" aria-labelledby="libtitle" @close="choose(false)" @cancel="busy && $event.preventDefault()">
    <div class="between"><h2 id="libtitle"><AudioLines/> 音色库</h2><button id="close" class="plain" aria-label="关闭" :disabled="busy" @click="dialog?.close()"><X/></button></div>
    <form @submit.prevent="save">
      <fieldset :disabled="busy">
        <label>新建或编辑<select id="editKey" v-model="edit" @change="change"><option value="">＋ 新增参考音色</option><option v-for="v in voices" :value="v.id" :key="v.id">{{ v.name }}</option></select></label>
        <template v-if="!edit">
          <div class="source-tabs" role="group" aria-label="参考音频来源">
            <button type="button" :aria-pressed="!history" @click="history && choose(false)"><Upload/>本地上传</button>
            <button type="button" :aria-pressed="history" @click="!history && choose(true)"><History/>从生成历史选择</button>
          </div>
          <label v-if="!history" class="upload">导入参考音频 · 1–30 秒，PCM16 WAV，最大 16 MiB<input type="file" id="file" ref="upload" accept=".wav,audio/wav,audio/x-wav" @change="pick" /></label>
          <div v-else-if="source" class="between selected-source">
            <span class="info"><b>{{ source.request.input }}</b><small>{{ jobDate(source) }} · {{ describe(source, voices) }} · {{ source.seconds.toFixed(1) }}s</small></span>
            <button type="button" class="plain" @click="choose(true)">重选</button>
          </div>
          <div v-else class="source-picker">
            <span class="inside"><Search/><input type="search" v-model="search" placeholder="搜索台词、音色或日期" aria-label="搜索可用作品" @keydown.enter.prevent /></span>
            <small>仅显示生成历史中 1–30 秒的已完成作品 · {{ matches.length }} 条</small>
            <div class="source-list">
              <button v-for="job in matches" :key="job.id" type="button" :data-id="job.id" @click="choose(true, job)">
                <span class="info"><b>{{ job.request.input }}</b><small>{{ jobDate(job) }} · {{ describe(job, voices) }} · {{ job.seconds.toFixed(1) }}s</small></span>
              </button>
              <p v-if="!matches.length">{{ search.trim() ? '没有匹配的作品，请换个关键词。' : '暂无可用作品，可先生成一段短音频，或改用本地上传。' }}</p>
            </div>
          </div>
        </template>
        <audio v-if="audio" :key="audio" id="sample" ref="sample" controls preload="metadata" :src="audio" @play="emit('preview')" />
        <label>音色名称<input id="name" maxlength="60" v-model="name" placeholder="例如：江畔旁白" required /></label>
        <label>参考音频原文<textarea id="transcript" rows="3" v-model="transcript" maxlength="2000" placeholder="建议逐字填写；留空时 Qwen3 仅提取音色特征。" /></label>
        <small>仅使用已获授权的声音，建议选用干净、无伴奏的单人录音。</small>
        <div class="error" role="alert" v-if="error">{{ error }}</div>
        <button id="save" class="primary" type="submit" :disabled="history && !source">{{ busy ? '正在保存…' : '保存并选用' }}</button>
      </fieldset>
    </form>
  </dialog>
</template>
