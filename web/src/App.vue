<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { ArrowRight, KeyRound, UserRound } from 'lucide-vue-next'
import Studio from './Studio.vue'
import { api, message, type Account } from './studio'

const account = ref<Account>()
const username = ref('')
const password = ref('')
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
  try {
    const r = await fetch('/api/me', { cache: 'no-store', signal: AbortSignal.timeout(12000) })
    if (r.status === 401) return
    if (!r.ok) throw Error()
    account.value = await r.json()
  } catch { error.value = '未能获取登录状态，请检查网络或重新登录' }
  finally { checking.value = false }
}
async function login() {
  if (busy.value) return
  error.value = ''
  busy.value = true
  try {
    account.value = await api<Account>('/api/login', { username: username.value.trim(), password: password.value })
  } catch (e) { error.value = message(e) }
  finally { busy.value = false; password.value = '' }
}
void check()
</script>

<template>
  <Studio v-if="account" :username="account.username" @logout="account = undefined" />
  <main v-else class="entrance">
    <div v-if="checking" class="brand"><img src="/mark.svg" alt="" /> 声笺 <span>正在进入工作台…</span></div>
    <section class="gate" v-else>
      <div class="cover">
        <div class="brand"><img src="/mark.svg" alt="" />声笺 <span>VoxQuill</span></div>
        <div class="cover-lines" aria-hidden="true"><i v-for="n in 49" :key="n" :style="{height: 6 + Math.abs(Math.cos(n * .16) * Math.sin(n * .58)) * 94 + '%'}"></i></div>
        <div><small>VOXQUILL &nbsp; / &nbsp; VOICE STUDIO</small><h1>落笔成声。</h1></div>
      </div>
      <form id="login" @submit.prevent="login">
        <h2>登录声笺</h2>
        <p>进入你的配音工作台</p>
        <label>用户名 <span class="inside"><UserRound/><input id="username" name="username" autocomplete="username" required placeholder="请输入用户名" v-model="username" /></span></label>
        <label>密码 <span class="inside"><KeyRound/><input id="password" name="password" type="password" autocomplete="current-password" required placeholder="请输入密码" v-model="password" /></span></label>
        <div class="error" role="alert" v-if="error">{{ error }}</div>
        <button type="submit" class="primary" :disabled="busy || !username.trim() || !password">{{ busy ? '登录中…' : '登录' }} <ArrowRight /></button>
      </form>
    </section>
  </main>
</template>
