<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { ArrowRight, KeyRound, ShieldCheck, UserRound } from 'lucide-vue-next'
import Studio from './Studio.vue'
import { api, message, nameHint, passwordHint, validateName, validatePassword, type Account } from './studio'

const account = ref<Account>()
const username = ref('')
const password = ref('')
const confirmation = ref('')
const code = ref('')
const setup = ref<boolean>()
const initialized = ref(false)
const checking = ref(true)
const busy = ref(false)
const error = ref('')
function expire() {
  account.value = undefined
  password.value = ''
  error.value = '会话已过期，请重新登录'
}
window.addEventListener('session-expired', expire)
onUnmounted(() => window.removeEventListener('session-expired', expire))

async function check() {
  checking.value = true
  error.value = ''
  try {
    setup.value = (await api<{ required: boolean }>('/api/setup')).required
    if (setup.value) return
    const r = await fetch('/api/me', { cache: 'no-store', signal: AbortSignal.timeout(12000) })
    if (r.status === 401) return
    if (!r.ok) throw Error('未能获取登录状态，请重新登录')
    account.value = await r.json()
  } catch (e) { error.value = setup.value === undefined ? message(e) : '未能获取登录状态，请检查网络或重新登录' }
  finally { checking.value = false }
}
async function submit() {
  if (busy.value || setup.value === undefined) return
  error.value = ''
  try {
    validateName(username.value)
    validatePassword(password.value)
    const credentials = { username: username.value, password: password.value }
    if (setup.value) {
      if (password.value !== confirmation.value) throw Error('两次输入的密码不一致')
      if (!code.value.trim()) throw Error('请输入一次性初始化码')
      busy.value = true
      await api('/api/setup', { ...credentials, code: code.value.trim() })
      setup.value = false
      initialized.value = true
    } else {
      busy.value = true
      account.value = await api<Account>('/api/login', credentials)
      initialized.value = false
    }
  } catch (e) { error.value = message(e) }
  finally {
    if (busy.value) password.value = confirmation.value = code.value = ''
    busy.value = false
  }
}
void check()
</script>

<template>
  <Studio v-if="account" :account="account" @key-change="account.has_api_key = $event" @logout="account = undefined" />
  <main v-else class="entrance">
    <div v-if="checking" class="brand"><img src="/mark.svg" alt="" /> 声笺 <span>正在进入工作台…</span></div>
    <section class="gate" v-else>
      <div class="cover">
        <div class="brand"><img src="/mark.svg" alt="" />声笺 <span>VoxQuill</span></div>
        <div class="cover-lines" aria-hidden="true"><i v-for="n in 49" :key="n" :style="{height: 6 + Math.abs(Math.cos(n * .16) * Math.sin(n * .58)) * 94 + '%'}"></i></div>
        <div><small>VOXQUILL &nbsp; / &nbsp; VOICE STUDIO</small><h1>落笔成声。</h1></div>
      </div>
      <form v-if="setup === undefined" @submit.prevent="check">
        <h2>无法检查初始化状态</h2>
        <div class="error" role="alert">{{ error }}</div>
        <button type="submit" class="primary">重新连接</button>
      </form>
      <form v-else :id="setup ? 'setup' : 'login'" :key="String(setup)" @submit.prevent="submit">
        <h2>{{ setup ? '初始化声笺' : '登录声笺' }}</h2>
        <p role="status">{{ setup ? '首次使用，请创建管理员账号' : initialized ? '管理员已创建，请使用新密码登录' : '进入你的配音工作台' }}</p>
        <label>用户名 <span class="inside"><UserRound/><input id="username" name="username" autocomplete="username" required placeholder="请输入用户名" v-model="username" :disabled="busy" autocapitalize="none" spellcheck="false" /></span><small v-if="setup">{{ nameHint }}</small></label>
        <label>密码 <span class="inside"><KeyRound/><input id="password" name="password" type="password" :autocomplete="setup ? 'new-password' : 'current-password'" required placeholder="请输入密码" v-model="password" :disabled="busy" /></span><small v-if="setup">{{ passwordHint }}</small></label>
        <template v-if="setup">
          <label>确认密码 <span class="inside"><KeyRound/><input id="confirm-password" type="password" autocomplete="new-password" required placeholder="请再次输入密码" v-model="confirmation" :disabled="busy" /></span></label>
          <label>一次性初始化码 <span class="inside"><ShieldCheck/><input id="setup-code" type="password" autocomplete="off" required placeholder="请输入初始化码" v-model="code" :disabled="busy" /></span></label>
          <small class="setup-help">请在服务器上执行以下命令获取初始化码：<code>docker compose exec server cat /data/setup-token</code></small>
        </template>
        <div class="error" role="alert" v-if="error">{{ error }}</div>
        <button type="submit" class="primary" :disabled="busy || !username || !password || (setup && (!confirmation || !code))">{{ setup ? (busy ? '创建中…' : '创建管理员') : (busy ? '登录中…' : '登录') }} <ArrowRight /></button>
      </form>
    </section>
  </main>
</template>
