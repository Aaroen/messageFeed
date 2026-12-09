import { createPinia } from 'pinia'
import { createApp } from 'vue'

import AppRoot from './AppRoot.vue'
import router from './router'
import './styles/app.css'
import './styles/management.css'

const app = createApp(AppRoot)

app.config.errorHandler = (error) => {
  console.error('[messagefeed] uncaught vue error', error)
}

app.use(createPinia())
app.use(router)

app.mount('#app')
