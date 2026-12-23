import { createApp } from 'vue'
import App from './App.vue'
import './style.css'

// Only one preview or take should play, even while the library dialog is open.
document.addEventListener('play', event => {
  if (event.target instanceof HTMLAudioElement) {
    document.querySelectorAll('audio').forEach(a => { if (a !== event.target) a.pause() })
  }
}, true)
createApp(App).mount('#app')
