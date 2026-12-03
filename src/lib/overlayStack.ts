interface OverlayEscapeEntry {
  id: string
  onEscape: () => void
}

const escapeStack: OverlayEscapeEntry[] = []
let listenerAttached = false

function handleWindowKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing) return
  const top = escapeStack[escapeStack.length - 1]
  if (!top) return
  event.preventDefault()
  top.onEscape()
}

function syncListener() {
  if (typeof window === 'undefined') return
  if (escapeStack.length > 0 && !listenerAttached) {
    window.addEventListener('keydown', handleWindowKeydown)
    listenerAttached = true
  } else if (escapeStack.length === 0 && listenerAttached) {
    window.removeEventListener('keydown', handleWindowKeydown)
    listenerAttached = false
  }
}

export function removeOverlayEscape(id: string): void {
  const idx = escapeStack.findIndex((entry) => entry.id === id)
  if (idx !== -1) {
    escapeStack.splice(idx, 1)
    syncListener()
  }
}

export function pushOverlayEscape(id: string, onEscape: () => void): void {
  removeOverlayEscape(id)
  escapeStack.push({ id, onEscape })
  syncListener()
}

/**
 * Registers an overlay onto the LIFO Escape-key stack.
 * Pressing Escape invokes ONLY the top-most registered overlay.
 */
export function registerOverlayEscape(id: string, onEscape: () => void): () => void {
  pushOverlayEscape(id, onEscape)
  let active = true
  return () => {
    if (!active) return
    active = false
    removeOverlayEscape(id)
  }
}
