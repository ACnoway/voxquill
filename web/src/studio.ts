export const models = {
  CustomVoice: '预设音色', VoiceDesign: '声音设计', Base: '声音克隆', IndexTTS: '情绪配音',
}
export type Model = keyof typeof models
export const languages = {
  Auto: '自动', Chinese: '中文', English: '英语', Japanese: '日语', Korean: '韩语', German: '德语',
  French: '法语', Russian: '俄语', Portuguese: '葡萄牙语', Spanish: '西班牙语', Italian: '意大利语', Arabic: '阿拉伯语',
}
export type Language = keyof typeof languages
export const qwenLanguages = (Object.keys(languages) as Language[]).filter(k => k !== 'Arabic')
export const indexLanguages: Language[] = ['Chinese', 'English', 'Japanese', 'Spanish', 'Arabic']
export const speakers = ['Vivian', 'Serena', 'Uncle_Fu', 'Dylan', 'Eric', 'Ryan', 'Aiden', 'Ono_Anna', 'Sohee']
export const emotions = ['高兴', '愤怒', '悲伤', '恐惧', '反感', '低落', '惊讶', '自然']
export const states = { queued: '排队中', running: '生成中', done: '已完成', cancelled: '已取消', failed: '生成失败' }
export interface Take {
  model: Model
  input: string
  voice: string
  language: Language
  instructions: string
  emotion?: number[]
  duration_factor: number
  pause_ms: number
}
export interface Job {
  id: string
  state: keyof typeof states
  request: Take
  stage: string
  error: string
  created_at: string
  seconds: number
}
export interface Voice { id: string; name: string; transcript: string }
export interface Status { online: boolean; nodes: number }
export interface Account { username: string; admin: boolean; has_api_key: boolean }
export const nameHint = '1–64 个字符，仅限英文字母、数字、下划线、点和短横线'
export const passwordHint = '12–72 字节（UTF-8），一个常用汉字占 3 字节'
export function validateName(name: string, label = '用户名') {
  if (!/^[A-Za-z0-9_.-]{1,64}$/.test(name)) throw Error(`${label}需为 ${nameHint}`)
}
export function validatePassword(password: string) {
  const bytes = new TextEncoder().encode(password).length
  if (bytes < 12 || bytes > 72) throw Error(`密码需为 ${passwordHint}，当前 ${bytes} 字节`)
}
export const canCapture = (j: Job) => j.state === 'done' && j.seconds >= 1 && j.seconds <= 30
const dateFormat = new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false })
export const jobDate = (j: Job) => dateFormat.format(new Date(j.created_at))
export function matchesJob(j: Job, voices: Voice[], term: string) {
  return !term || [j.request.input, describe(j, voices), jobDate(j), j.created_at, j.id].join(' ').toLowerCase().includes(term)
}
export const active = (j: Job) => j.state === 'queued' || j.state === 'running'
export const jobPath = (id: string) => `/api/jobs/${encodeURIComponent(id)}`
export const voicePath = (id: string) => `/api/voices/${encodeURIComponent(id)}`
export function describe(job: Job, voices: Voice[]) {
  const { voice, model } = job.request
  if (model === 'VoiceDesign') return 'Qwen3 · 声音设计'
  if (model === 'CustomVoice') return `Qwen3 · ${voice}`
  return `${model === 'Base' ? 'Qwen3' : 'IndexTTS'} · ${voices.find(v => v.id === voice)?.name || '参考音色'}`
}
export const message = (error: unknown) => error instanceof Error ? error.message : '请求失败，请稍后重试'

export async function api<T>(path: string, body?: unknown, method = body === undefined ? 'GET' : 'POST'): Promise<T> {
  const multipart = body instanceof FormData
  let response: Response
  try {
    response = await fetch(path, {
      credentials: 'same-origin', method, cache: 'no-store',
      signal: AbortSignal.timeout(method === 'GET' ? 15000 : 120000),
      headers: body === undefined || multipart ? {} : { 'Content-Type': 'application/json' },
      body: multipart ? body : JSON.stringify(body),
    })
  } catch {
    throw Error('无法连接服务，请检查网络后重试')
  }
  if (!response.ok) {
    if (response.status === 401 && !['/api/login', '/api/me', '/api/setup'].includes(path)) {
      window.dispatchEvent(new Event('session-expired'))
    }
    const payload = await response.json().catch(() => ({}))
    throw Error(payload?.error || `请求失败 (${response.status})`)
  }
  if (response.status === 204) return undefined as T
  if (path === '/api/bundle') return await response.blob() as T
  return response.json()
}
