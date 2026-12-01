import '@fontsource/ibm-plex-mono/400.css'
import '@fontsource/ibm-plex-mono/500.css'
import '@fontsource/ibm-plex-mono/600.css'
import '@fontsource/shantell-sans/400.css'
import '@fontsource/shantell-sans/500.css'
import '@fontsource/shantell-sans/600.css'
import './styles/looseleaf.css'

import { createApp } from 'vue'
import App from './App.vue'
import router from './router'

createApp(App).use(router).mount('#app')
