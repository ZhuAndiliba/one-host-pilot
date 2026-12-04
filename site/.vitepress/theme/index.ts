import type { Theme } from 'vitepress'
import DefaultTheme from 'vitepress/theme'
import '@fontsource-variable/geist'
import '@fontsource-variable/geist-mono'
import HomeLanding from './components/HomeLanding.vue'
import './custom.css'

const theme: Theme = {
  extends: DefaultTheme,
  enhanceApp({ app, router }) {
    app.component('HomeLanding', HomeLanding)

    if (typeof window === 'undefined') return
    const prev = router.onBeforeRouteChange
    router.onBeforeRouteChange = async (to) => {
      // Ensure any navigation to the sibling static interactive demo app
      // performs a full document load instead of VitePress SPA routing.
      if (/^(\/one-host-pilot)?\/demo(\/|$|\?|#)/.test(to)) {
        window.location.assign(to)
        return false
      }
      if (prev) {
        return await prev(to)
      }
    }
  },
}

export default theme
