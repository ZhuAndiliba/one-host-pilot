import { onBeforeUnmount, shallowRef } from 'vue'
import { ONE_PANEL_BINDING_CHANGED_MESSAGE, ONE_PANEL_PAGE_SIZE, isOnePanelBindingChanged, onePanelErrorMessage, type OnePanelPage } from './api'

type InventoryData<Item> = OnePanelPage<Item> & { openRestyNotDetected?: boolean }

export interface OnePanelInventoryState<Item> {
  page: number
  total: number
  data: InventoryData<Item> | null
  syncedAt: string | null
  loading: boolean
  error: string
}

export function useOnePanelInventory<Item extends { id: number | string }>(
  fetchPage: (hostId: string, page: number, signal: AbortSignal) => Promise<InventoryData<Item>>,
  fallbackError: string,
  onBindingChanged?: () => void,
) {
  const initial: OnePanelInventoryState<Item> = { page: 1, total: 0, data: null, syncedAt: null, loading: false, error: '' }
  const state = shallowRef(initial)
  let controller: AbortController | null = null

  function reset(error = '') {
    controller?.abort()
    controller = null
    state.value = error ? { ...initial, error } : initial
  }

  function invalidateBinding() {
    reset(ONE_PANEL_BINDING_CHANGED_MESSAGE)
    onBindingChanged?.()
  }

  async function load(hostId: string, page: number, append = false) {
    controller?.abort()
    const pending = new AbortController()
    controller = pending
    const previous = state.value
    const loadingState = append
      ? { ...previous, loading: true, error: '' }
      : { ...previous, page, data: null, syncedAt: null, loading: true, error: '' }
    state.value = loadingState
    try {
      const data = await fetchPage(hostId, page, pending.signal)
      if (pending.signal.aborted) return
      if (!Array.isArray(data?.items) || !Number.isSafeInteger(data.total) || data.total < 0) {
        throw new Error('Invalid page result')
      }
      let merged = data
      if (append && previous.data) {
        if (data.bindingRevision !== previous.data.bindingRevision) {
          invalidateBinding()
          return
        }
        const existing = new Set(previous.data.items.map((item) => item.id))
        const expected = Math.min(ONE_PANEL_PAGE_SIZE, previous.total - previous.data.items.length)
        if (data.openRestyNotDetected || data.total !== previous.total || data.items.length !== expected ||
          data.items.some((item) => existing.has(item.id))) {
          // 分页期间面板清单可能变化；保留已读记录，提示从第一页刷新。
          state.value = { ...previous, loading: false, error: '1Panel 站点清单已变化，请刷新后重新读取。' }
          return
        }
        merged = { ...data, items: [...previous.data.items, ...data.items] }
      } else {
        const lastPage = Math.max(1, Math.ceil(data.total / ONE_PANEL_PAGE_SIZE))
        if (page > lastPage) {
          await load(hostId, lastPage)
          return
        }
      }
      state.value = { page, total: merged.total, data: merged, syncedAt: new Date().toISOString(), loading: false, error: '' }
    } catch (error) {
      if (pending.signal.aborted) return
      if (isOnePanelBindingChanged(error)) {
        invalidateBinding()
      } else {
        state.value = { ...loadingState, loading: false, error: onePanelErrorMessage(error, fallbackError) }
      }
    } finally {
      if (controller === pending) controller = null
    }
  }

  onBeforeUnmount(reset)
  return { state, load, reset }
}
