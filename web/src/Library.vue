<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { AudioLines, X } from 'lucide-vue-next'
import { api, jobPath, message, voicePath, type Job, type Voice } from './studio'

const props = defineProps<{ voices: Voice[] }>()
const emit = defineEmits<{ saved: [Voice] }>()
const dialog = ref<HTMLDialogElement>()
const edit = ref('')
const source = ref<Job>()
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
function change() {
  release()
  const v = props.voices.find(v => v.id === edit.value)
  name.value = v?.name || ''
  transcript.value = source.value?.request.input.slice(0, 2000) || v?.transcript || ''
  error.value = ''
}
function open(job?: Job) {
  source.value = job
  edit.value = ''
  change()
  dialog.value?.showModal()
}
defineExpose({ open })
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
  if (!name.value.trim()) name.value = chosen.name.replace(/\.wav$/i, '').slice(0, 60)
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
      if (source.value) data.set('source', source.value.id)
      else if (file.value) {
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
  <dialog id="modal" ref="dialog" aria-labelledby="libtitle" @close="release" @cancel="busy && $event.preventDefault()">
    <div class="between"><h2 id="libtitle"><AudioLines/> 音色库</h2><button id="close" class="plain" aria-label="关闭" :disabled="busy" @click="dialog?.close()"><X/></button></div>
    <form @submit.prevent="save">
      <fieldset :disabled="busy">
        <label v-if="!source">新建或编辑<select id="editKey" v-model="edit" @change="change"><option value="">＋ 新增参考音色</option><option v-for="v in voices" :value="v.id" :key="v.id">{{ v.name }}</option></select></label>
        <p v-else>将当前生成结果存为参考音色</p>
        <label class="upload" v-if="!source && !edit">导入参考音频 · 1–30 秒，PCM16 WAV，最大 16 MiB<input type="file" id="file" ref="upload" accept=".wav,audio/wav,audio/x-wav" @change="pick" /></label>
        <audio v-if="audio" id="sample" ref="sample" controls preload="metadata" :src="audio" />
        <label>音色名称<input id="name" maxlength="60" v-model="name" placeholder="例如：江畔旁白" required /></label>
        <label>参考音频原文<textarea id="transcript" rows="3" v-model="transcript" maxlength="2000" placeholder="建议逐字填写；留空时 Qwen3 仅提取音色特征。" /></label>
        <small>仅使用已获授权的声音，建议选用干净、无伴奏的单人录音。</small>
        <div class="error" role="alert" v-if="error">{{ error }}</div>
        <button id="save" class="primary" type="submit">{{ busy ? '正在保存…' : '保存并选用' }}</button>
      </fieldset>
    </form>
  </dialog>
</template>
