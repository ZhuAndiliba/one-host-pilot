import { onMounted, onUnmounted, type Ref } from 'vue'

/**
 * SSR-safe progressive scroll-reveal composable for OH Pilot landing sections.
 *
 * - Never touches window/document during SSR so server-rendered HTML stays visible
 *   even before hydration or when JS is disabled.
 * - Honors `prefers-reduced-motion: reduce` by immediately revealing all targets.
 * - Arms `[data-reveal-armed]` on the root container on mount, staggers `[data-reveal="hero"]`
 *   targets after one animation frame via `[data-reveal-in]` / `[data-reveal-done]` attributes
 *   (immune to Vue reactive `:class` patching on child component roots), and reveals remaining
 *   `[data-reveal]` targets via IntersectionObserver with a 3.5s above-the-fold failsafe.
 */
export function useScrollReveal(rootRef: Ref<HTMLElement | null>): void {
  let observer: IntersectionObserver | null = null
  let rafId: number | null = null
  const timers = new Set<ReturnType<typeof setTimeout>>()

  function schedule(fn: () => void, ms: number): void {
    const id = setTimeout(() => {
      timers.delete(id)
      fn()
    }, ms)
    timers.add(id)
  }

  function revealElement(el: HTMLElement): void {
    if (el.hasAttribute('data-reveal-in')) return

    const rawDelay = Number(el.getAttribute('data-reveal-delay') ?? '0')
    const delay = Number.isFinite(rawDelay) && rawDelay > 0 ? Math.round(rawDelay) : 0

    el.style.setProperty('--rv-d', `${delay}ms`)
    el.setAttribute('data-reveal-in', '')

    schedule(() => {
      el.setAttribute('data-reveal-done', '')
    }, delay + 1000)
  }

  onMounted(() => {
    if (typeof window === 'undefined') return
    const root = rootRef.value
    if (!root) return

    const targets = Array.from(root.querySelectorAll<HTMLElement>('[data-reveal]'))
    if (targets.length === 0) return

    const reducedMotion =
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches

    if (reducedMotion || typeof IntersectionObserver === 'undefined') {
      for (const el of targets) {
        el.setAttribute('data-reveal-in', '')
        el.setAttribute('data-reveal-done', '')
      }
      return
    }

    root.setAttribute('data-reveal-armed', '')
    // Commit initial armed state before triggering hero entrance transitions.
    void root.offsetHeight

    const heroTargets: HTMLElement[] = []
    const scrollTargets: HTMLElement[] = []

    for (const el of targets) {
      if (el.getAttribute('data-reveal') === 'hero') {
        heroTargets.push(el)
      } else {
        scrollTargets.push(el)
      }
    }

    if (heroTargets.length > 0) {
      rafId = window.requestAnimationFrame(() => {
        rafId = null
        for (const el of heroTargets) {
          revealElement(el)
        }
      })
    }

    if (scrollTargets.length > 0) {
      observer = new IntersectionObserver(
        (entries) => {
          for (const entry of entries) {
            if (!entry.isIntersecting) continue
            const el = entry.target as HTMLElement
            revealElement(el)
            observer?.unobserve(el)
          }
        },
        {
          rootMargin: '0px 0px -2% 0px',
          threshold: 0.01,
        },
      )

      for (const el of scrollTargets) {
        observer.observe(el)
      }
    }

    // Failsafe: ensure any stuck above-the-fold (or already-scrolled-past) target never remains hidden.
    schedule(() => {
      const foldLimit = window.innerHeight * 1.15
      for (const el of targets) {
        if (el.hasAttribute('data-reveal-in')) continue
        const isHero = el.getAttribute('data-reveal') === 'hero'
        const rect = el.getBoundingClientRect()
        if (isHero || rect.top <= foldLimit) {
          revealElement(el)
          observer?.unobserve(el)
        }
      }
    }, 2500)
  })

  onUnmounted(() => {
    if (rafId !== null && typeof window !== 'undefined') {
      window.cancelAnimationFrame(rafId)
      rafId = null
    }
    if (observer) {
      observer.disconnect()
      observer = null
    }
    for (const id of timers) {
      clearTimeout(id)
    }
    timers.clear()
  })
}
