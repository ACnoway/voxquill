<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { Copy, KeyRound, RefreshCw, Server, Settings, Users, X } from 'lucide-vue-next'
import { api, message, nameHint, passwordHint, validateName, validatePassword, type Account } from './studio'

type Page = 'key' | 'users' | 'workers'
interface User { username: string; admin: boolean; disabled: boolean }
interface Worker { name: string; online: boolean }
const props = defineProps<{ account: Account }>()
const emit = defineEmits<{ close: []; keyChange: [boolean] }>()
const dialog = ref<HTMLDialogElement>()
const passwordField = ref<HTMLInputElement>()
const secretField = ref<HTMLTextAreaElement>()
const page = ref<Page>('key')
const users = ref<User[]>([])
const workers = ref<Worker[]>([])
const name = ref('')
const password = ref('')
const resetting = ref('')
const secret = ref('')
const copyStatus = ref('')
const error = ref('')
const notice = ref('')
const busy = ref(false)
const usersPath = '/api/admin/users'
const workersPath = '/api/admin/workers'
const userPath = (username: string) => `${usersPath}/${encodeURIComponent(username)}`

onMounted(() => dialog.value?.showModal())
function dismissSecret() {
  secret.value = copyStatus.value = notice.value = ''
}
async function copy() {
  const value = secret.value
  try {
    await navigator.clipboard.writeText(value)
    if (secret.value === value) copyStatus.value = '已复制，请妥善保管。'
  } catch {
    if (secret.value !== value) return
    secretField.value?.focus()
    secretField.value?.select()
    copyStatus.value = '浏览器不允许自动复制，请手动复制上方内容。'
  }
}
async function run(action: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = notice.value = ''
  try { await action() }
  catch (e) { error.value = message(e) }
  finally {
    busy.value = false
    if (dialog.value) dialog.value.scrollTop = 0
  }
}
async function loadList() {
  if (!props.account.admin) return
  if (page.value === 'users') users.value = await api<User[]>(usersPath) ?? []
  if (page.value === 'workers') workers.value = await api<Worker[]>(workersPath) ?? []
}
function navigate(target: Page) {
  if (busy.value || target === page.value) return
  dismissSecret()
  name.value = password.value = resetting.value = error.value = ''
  page.value = target
  if (target !== 'key') void run(loadList)
}
function changeKey(remove: boolean) {
  if (remove && !confirm('撤销个人 API 密钥？使用此密钥的应用将无法继续访问。')) return
  if (!remove && props.account.has_api_key && !confirm('重新生成后，旧密钥将立即失效。确认更换？')) return
  void run(async () => {
    if (remove) {
      await api('/api/key', undefined, 'DELETE')
      notice.value = '个人 API 密钥已撤销。'
    } else {
      secret.value = (await api<{ key: string }>('/api/key', undefined, 'POST')).key
      notice.value = '已生成个人 API 密钥'
    }
    emit('keyChange', !remove)
  })
}
function resetFor(username: string) {
  resetting.value = username
  name.value = password.value = error.value = notice.value = ''
  if (username) void nextTick(() => passwordField.value?.focus())
}
function saveUser() {
  void run(async () => {
    const username = resetting.value || name.value
    validateName(username)
    validatePassword(password.value)
    const fields = { password: password.value }
    password.value = ''
    if (resetting.value) {
      await api(userPath(username), fields, 'PATCH')
      notice.value = `已重置「${username}」的密码。`
    } else {
      await api(usersPath, { username, ...fields })
      notice.value = `已创建普通用户「${username}」。`
    }
    name.value = resetting.value = ''
    await loadList()
  })
}
function toggleUser(user: User) {
  if (user.admin || (!user.disabled && !confirm(`确认停用「${user.username}」的账号？`))) return
  void run(async () => {
    await api(userPath(user.username), { disabled: !user.disabled }, 'PATCH')
    notice.value = `已${user.disabled ? '启用' : '停用'}「${user.username}」。`
    await loadList()
  })
}
function addWorker() {
  void run(async () => {
    validateName(name.value, '节点名')
    secret.value = (await api<{ token: string }>(workersPath, { name: name.value })).token
    notice.value = `已为「${name.value}」生成节点令牌`
    name.value = ''
    await loadList()
  })
}
function removeWorker(worker: Worker) {
  if (!confirm(`确认删除「${worker.name}」的凭据？该节点将无法再用原令牌连接。`)) return
  void run(async () => {
    await api(`${workersPath}/${encodeURIComponent(worker.name)}`, undefined, 'DELETE')
    notice.value = `已删除「${worker.name}」的节点凭据。`
    await loadList()
  })
}
</script>

<template>
  <dialog id="settings" ref="dialog" aria-labelledby="settings-title" @close="emit('close')" @cancel="busy && $event.preventDefault()">
    <div class="between">
      <h2 id="settings-title"><Settings/> 账号设置</h2>
      <button class="plain" aria-label="关闭设置" :disabled="busy" @click="dialog?.close()"><X/></button>
    </div>
    <small class="identity">{{ account.username }} · {{ account.admin ? '管理员' : '普通用户' }}</small>
    <div v-if="account.admin" class="row tabs" aria-label="设置分类" role="group">
      <button id="key-tab" :disabled="busy" :aria-pressed="page === 'key'" @click="navigate('key')"><KeyRound/>个人密钥</button>
      <button id="users-tab" :disabled="busy" :aria-pressed="page === 'users'" @click="navigate('users')"><Users/>用户管理</button>
      <button id="workers-tab" :disabled="busy" :aria-pressed="page === 'workers'" @click="navigate('workers')"><Server/>节点管理</button>
    </div>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <div class="secret" v-if="secret">
      <label><strong role="status">{{ notice }}</strong>
        <small>仅显示这一次。请在关闭或切换页面前复制并安全保存。</small>
        <textarea id="secret" ref="secretField" :value="secret" readonly autocomplete="off" spellcheck="false" rows="3" @focus="secretField?.select()" />
      </label>
      <div class="row">
        <button id="copy-secret" class="outline" @click="copy"><Copy/>复制</button>
        <button class="plain" :disabled="busy" @click="dismissSecret">已保存，隐藏</button>
      </div>
      <small v-if="copyStatus" role="status">{{ copyStatus }}</small>
    </div>
    <p v-else-if="notice" class="notice" role="status">{{ notice }}</p>
    <small v-if="busy" class="progress" role="status">正在处理…</small>
    <fieldset :disabled="busy || !!secret">
      <template v-if="page === 'key'">
        <div class="between"><strong>个人 API 密钥</strong><span class="badge" :class="{ live: account.has_api_key }">{{ account.has_api_key ? '已启用' : '未生成' }}</span></div>
        <p>供应用以你的身份调用声笺 API，请勿分享。重新生成或撤销后，旧密钥将立即失效。</p>
        <div class="row">
          <button id="generate-key" class="primary" @click="changeKey(false)"><KeyRound/>{{ account.has_api_key ? '重新生成' : '生成密钥' }}</button>
          <button v-if="account.has_api_key" id="revoke-key" class="outline danger" @click="changeKey(true)">撤销密钥</button>
        </div>
      </template>
      <template v-else-if="account.admin">
        <form v-if="page === 'users'" id="user-form" class="paper" autocomplete="off" @submit.prevent="saveUser">
          <strong v-if="resetting">重置「{{ resetting }}」的密码</strong>
          <label v-else>新用户名称<input id="new-username" v-model="name" required spellcheck="false" autocapitalize="none" placeholder="请输入用户名"/><small>{{ nameHint }}</small></label>
          <label>{{ resetting ? '新密码' : '初始密码' }}<input id="user-password" ref="passwordField" v-model="password" type="password" required autocomplete="new-password" placeholder="请输入密码"/><small>{{ passwordHint }}</small></label>
          <div class="row">
            <button type="submit" class="primary">{{ resetting ? '确认重置' : '创建普通用户' }}</button>
            <button v-if="resetting" type="button" class="plain" @click="resetFor('')">取消</button>
          </div>
        </form>
        <form v-else id="worker-form" class="paper" autocomplete="off" @submit.prevent="addWorker">
          <label>节点名（NodeName）<input id="worker-name" v-model="name" required autocapitalize="none" spellcheck="false" placeholder="例如：gpu-01"/><small>{{ nameHint }}</small></label>
          <p>NodeName 必须与节点的 <code>VQ_NODE</code> 完全一致，区分大小写。每个节点使用独立令牌，不可共用。</p>
          <button type="submit" class="primary">生成节点令牌</button>
        </form>
        <div class="between">
          <strong>{{ page === 'users' ? `用户 · ${users.length}` : `节点 · ${workers.length}` }}</strong>
          <button class="plain" @click="run(loadList)"><RefreshCw :class="{ spinning: busy }"/>刷新</button>
        </div>
        <div v-if="page === 'users'" id="user-list">
          <article class="between" v-for="user in users" :key="user.username">
            <div class="info"><strong>{{ user.username }}</strong><small>{{ user.admin ? '管理员 · 只读' : '普通用户' }} · {{ user.disabled ? '已停用' : '已启用' }}</small></div>
            <template v-if="!user.admin">
              <button class="plain" @click="resetFor(user.username)">重置密码</button>
              <button class="outline" :class="{ danger: !user.disabled }" @click="toggleUser(user)">{{ user.disabled ? '启用' : '停用' }}</button>
            </template>
          </article>
          <p class="empty" v-if="!busy && !error && !users.length">暂无用户</p>
        </div>
        <div v-else id="worker-list">
          <article class="between" v-for="worker in workers" :key="worker.name">
            <strong>{{ worker.name }}</strong>
            <span class="badge" :class="{ live: worker.online }">{{ worker.online ? '在线' : '离线' }}</span>
            <button class="plain danger" @click="removeWorker(worker)">删除凭据</button>
          </article>
          <p class="empty" v-if="!busy && !error && !workers.length">暂无节点</p>
        </div>
      </template>
    </fieldset>
  </dialog>
</template>

<style scoped>
#settings { width: min(94%, 580px); overflow-wrap: anywhere; overscroll-behavior: contain }
.identity, .progress { display: block; margin-top: 6px }
.notice, .secret, .error { margin-top: 16px; padding: 12px 15px; border-radius: 12px }
.notice, .secret { background: var(--mint); color: var(--green) }
.error { background: #fff0de }
.secret, .paper { display: grid; gap: 12px; padding-bottom: 15px }
#secret { font: 14px/1.55 ui-monospace, monospace; resize: vertical }
fieldset { grid-template-columns: minmax(0, 1fr) }
fieldset p { font-size: 13px; color: var(--muted) }
.paper button { justify-self: start }
.primary { min-height: 40px; font-size: 14px; padding: 8px 14px }
.row:not(.tabs) { flex-wrap: wrap }
article { border-top: 1px solid var(--line); padding-block: 11px; gap: 5px }
article button, .badge { flex: none }
article > strong { flex: 1; min-width: 0 }
.badge { font-size: 12px; padding: 4px 10px; border-radius: 20px; background: #f1f2ec; color: var(--muted) }
.live { background: var(--mint); color: var(--green) }
.empty { padding: 20px 0 }
.danger { color: #ad402c }
.danger:not(:disabled):hover { background: #fff0de; color: #913824 }
@media (max-width: 510px) {
  .tabs { justify-content: space-between; gap: 6px }
  .tabs button { gap: 4px; font-size: 13px; height: 46px }
  .paper { padding: 12px }
  .plain, .outline { min-height: 38px; padding-inline: 8px }
  #settings input { font-size: 16px }
}
@media (max-width: 390px) { .tabs svg { display: none } }
</style>
