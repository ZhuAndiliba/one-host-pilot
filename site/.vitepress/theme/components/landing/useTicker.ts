/**
 * SSR-safe shared ~30fps ticker & visibility/intersection lifecycle helpers.
 * Zero external dependencies.
 */

export type TickerCallback = (now: number) => boolean | void

const TICK_INTERVAL_MS = 26 // ~30fps (26ms timeout + next rAF)

const subscribers = new Set<TickerCallback>()
let timerId: number | null = null
let rafId: number | null = null
let running = false

export function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false
  }
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

function stopLoop(): void {
  running = false
  if (timerId !== null && typeof window !== 'undefined') {
    window.clearTimeout(timerId)
    timerId = null
  }
  if (rafId !== null && typeof window !== 'undefined') {
    window.cancelAnimationFrame(rafId)
    rafId = null
  }
}

function scheduleNext(): void {
  if (typeof window === 'undefined' || subscribers.size === 0) {
    stopLoop()
    return
  }
  running = true
  timerId = window.setTimeout(() => {
    timerId = null
    if (subscribers.size === 0) {
      running = false
      return
    }
    rafId = window.requestAnimationFrame(runTick)
  }, TICK_INTERVAL_MS)
}

function runTick(now: number): void {
  rafId = null
  if (subscribers.size === 0) {
    running = false
    return
  }

  // Snapshot subscribers so callbacks may safely unsubscribe themselves or others
  for (const fn of Array.from(subscribers)) {
    if (!subscribers.has(fn)) continue
    try {
      const keep = fn(now)
      if (keep === false) {
        subscribers.delete(fn)
      }
    } catch {
      subscribers.delete(fn)
    }
  }

  if (subscribers.size > 0) {
    scheduleNext()
  } else {
    running = false
  }
}

/**
 * Subscribe a callback to the shared ~30fps animation beat.
 * Returning `false` from the callback automatically unsubscribes it.
 * Stops completely when no subscribers remain.
 */
export function addTicker(fn: TickerCallback): () => void {
  if (typeof window === 'undefined') {
    return () => {}
  }

  subscribers.add(fn)
  if (!running) {
    running = true
    rafId = window.requestAnimationFrame(runTick)
  }

  let removed = false
  return () => {
    if (removed) return
    removed = true
    subscribers.delete(fn)
    if (subscribers.size === 0) {
      stopLoop()
    }
  }
}

/**
 * Track whether an element is currently visible (`isIntersecting && !document.hidden`).
 * Combines IntersectionObserver with document visibilitychange.
 */
export function observeActive(
  el: Element,
  onChange: (active: boolean) => void,
  options?: IntersectionObserverInit,
): () => void {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return () => {}
  }

  let isIntersecting = false
  let lastEmitted: boolean | null = null
  let disposed = false

  const emit = () => {
    if (disposed) return
    const active = isIntersecting && !document.hidden
    if (active !== lastEmitted) {
      lastEmitted = active
      onChange(active)
    }
  }

  const handleVisibilityChange = () => {
    emit()
  }
  document.addEventListener('visibilitychange', handleVisibilityChange)

  let observer: IntersectionObserver | null = null
  if (typeof IntersectionObserver !== 'undefined') {
    observer = new IntersectionObserver(
      (entries) => {
        const entry = entries[entries.length - 1]
        if (!entry) return
        isIntersecting = entry.isIntersecting
        emit()
      },
      options ?? { rootMargin: '80px 0px', threshold: 0.01 },
    )
    observer.observe(el)
  } else {
    isIntersecting = true
    emit()
  }

  return () => {
    if (disposed) return
    disposed = true
    document.removeEventListener('visibilitychange', handleVisibilityChange)
    if (observer) {
      observer.disconnect()
      observer = null
    }
  }
}
