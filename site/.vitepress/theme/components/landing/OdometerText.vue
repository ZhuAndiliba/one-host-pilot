<script setup lang="ts">
import { ref, watch, nextTick, onMounted, onUnmounted } from 'vue'

interface OdometerSlot {
  key: string
  prev: string
  next: string
  rolling: boolean
  shifted: boolean
  delayMs: number
}

const props = withDefaults(
  defineProps<{
    value: string | number
    instant?: boolean
  }>(),
  {
    instant: false,
  },
)

function buildStaticSlots(str: string, gen: number): OdometerSlot[] {
  return Array.from(str).map((ch, i) => ({
    key: `s-${gen}-${i}`,
    prev: ch,
    next: ch,
    rolling: false,
    shifted: false,
    delayMs: 0,
  }))
}

let rollGen = 0
const displayedValue = ref(String(props.value))
const slots = ref<OdometerSlot[]>(buildStaticSlots(displayedValue.value, rollGen))

let isMounted = false
let raf1: number | null = null
let raf2: number | null = null
let settleTimer: ReturnType<typeof setTimeout> | null = null

function clearPending() {
  if (typeof window !== 'undefined') {
    if (raf1 !== null) {
      window.cancelAnimationFrame(raf1)
      raf1 = null
    }
    if (raf2 !== null) {
      window.cancelAnimationFrame(raf2)
      raf2 = null
    }
  }
  if (settleTimer !== null) {
    clearTimeout(settleTimer)
    settleTimer = null
  }
}

function isReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false
  }
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

onMounted(() => {
  isMounted = true
})

onUnmounted(() => {
  isMounted = false
  clearPending()
})

watch(
  () => props.value,
  (rawNext) => {
    const nextStr = String(rawNext)
    const prevStr = displayedValue.value
    if (nextStr === prevStr) return

    clearPending()
    rollGen += 1
    const gen = rollGen
    displayedValue.value = nextStr

    const prevChars = Array.from(prevStr)
    const nextChars = Array.from(nextStr)

    if (
      !isMounted ||
      props.instant ||
      isReducedMotion() ||
      prevChars.length !== nextChars.length
    ) {
      slots.value = buildStaticSlots(nextStr, gen)
      return
    }

    let changedIndex = 0
    let maxDelay = 0
    const nextSlots: OdometerSlot[] = nextChars.map((nextCh, i) => {
      const prevCh = prevChars[i]
      if (prevCh === nextCh) {
        return {
          key: `k-${i}`,
          prev: nextCh,
          next: nextCh,
          rolling: false,
          shifted: false,
          delayMs: 0,
        }
      }
      const delayMs = Math.min(changedIndex * 45, 135)
      changedIndex += 1
      if (delayMs > maxDelay) maxDelay = delayMs
      return {
        key: `r-${gen}-${i}`,
        prev: prevCh,
        next: nextCh,
        rolling: true,
        shifted: false,
        delayMs,
      }
    })

    slots.value = nextSlots

    if (changedIndex === 0) return

    nextTick(() => {
      if (!isMounted || gen !== rollGen || typeof window === 'undefined') return
      raf1 = window.requestAnimationFrame(() => {
        raf1 = null
        raf2 = window.requestAnimationFrame(() => {
          raf2 = null
          if (!isMounted || gen !== rollGen) return
          slots.value = slots.value.map((slot) =>
            slot.rolling ? { ...slot, shifted: true } : slot,
          )
          settleTimer = setTimeout(() => {
            settleTimer = null
            if (!isMounted || gen !== rollGen) return
            slots.value = buildStaticSlots(nextStr, gen)
          }, 520 + maxDelay)
        })
      })
    })
  },
)
</script>

<template>
  <span class="odo-root">
    <span class="odo-sr">{{ String(value) }}</span>
    <span class="odo-visual" aria-hidden="true">
      <span
        v-for="slot in slots"
        :key="slot.key"
        class="odo-slot"
        :class="{ 'is-space': slot.next === ' ' && !slot.rolling }"
      >
        <span
          v-if="slot.rolling"
          class="odo-track"
          :class="{ 'is-shifted': slot.shifted }"
          :style="slot.delayMs ? { transitionDelay: `${slot.delayMs}ms` } : undefined"
        >
          <span class="odo-char">{{ slot.prev === ' ' ? '\u00A0' : slot.prev }}</span>
          <span class="odo-char">{{ slot.next === ' ' ? '\u00A0' : slot.next }}</span>
        </span>
        <span v-else class="odo-char">{{ slot.next === ' ' ? '\u00A0' : slot.next }}</span>
      </span>
    </span>
  </span>
</template>

<style scoped>
.odo-root {
  display: inline-flex;
  align-items: baseline;
  font-variant-numeric: tabular-nums lining-nums;
  font-feature-settings: 'tnum' 1, 'zero' 1;
}

.odo-sr {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}

.odo-visual {
  display: inline-flex;
  align-items: center;
}

.odo-slot {
  display: inline-block;
  height: 1.2em;
  line-height: 1.2em;
  overflow: hidden;
  vertical-align: top;
}

.odo-slot.is-space {
  width: 0.28em;
}

.odo-track {
  display: flex;
  flex-direction: column;
  transform: translateY(0);
  will-change: transform;
  transition: transform 0.48s cubic-bezier(0.22, 1, 0.36, 1);
}

.odo-track.is-shifted {
  transform: translateY(-1.2em);
}

.odo-char {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 1.2em;
  line-height: 1.2em;
  white-space: pre;
}

@media (prefers-reduced-motion: reduce) {
  .odo-track {
    transition: none !important;
  }
}
</style>
