import '@fontsource-variable/geist'
import '@fontsource-variable/geist-mono'
import '@fontsource/shantell-sans/400.css'
import '@fontsource/shantell-sans/500.css'
import '@fontsource/shantell-sans/600.css'
import './styles/looseleaf.css'

import { createApp } from 'vue'
import App from './App.vue'
import router from './router'

createApp(App).use(router).mount('#app')
