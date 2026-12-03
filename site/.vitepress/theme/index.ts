import type { Theme } from 'vitepress'
import DefaultTheme from 'vitepress/theme'
import './custom.css'

const theme: Theme = {
  extends: DefaultTheme,
  enhanceApp({ router }) {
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
