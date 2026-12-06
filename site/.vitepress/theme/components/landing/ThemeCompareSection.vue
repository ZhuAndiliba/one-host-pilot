<script setup lang="ts">
import { computed, ref } from 'vue'

withDefaults(
  defineProps<{
    alt?: boolean
  }>(),
  {
    alt: true,
  },
)

interface CompareMeter {
  label: string
  value: number
  warn?: boolean
}

interface CompareHost {
  id: string
  meta: string
  tier: string
  tierKind: 'full' | 'confirm'
  warnCard?: boolean
  meters: CompareMeter[]
  primaryChip: string
  secondaryChip: string
  secondaryAlert?: boolean
  actionLabel: string
}

const compareHosts: CompareHost[] = [
  {
    id: 'hk-edge-01',
    meta: '203.0.113.10 · Ubuntu 24.04 · aarch64',
    tier: 'full_access',
    tierKind: 'full',
    meters: [
      { label: 'CPU', value: 18 },
      { label: '内存', value: 42 },
      { label: '磁盘 /', value: 31 },
    ],
    primaryChip: 'Docker 5/5',
    secondaryChip: 'Nginx 3 站点',
    actionLabel: 'Web SSH',
  },
  {
    id: 'sg-app-01',
    meta: '198.51.100.24 · Debian 12 · x86_64',
    tier: 'confirm_write',
    tierKind: 'confirm',
    warnCard: true,
    meters: [
      { label: 'CPU', value: 34 },
      { label: '内存', value: 61 },
      { label: '/data', value: 88, warn: true },
    ],
    primaryChip: 'Docker 8/9',
    secondaryChip: 'billing-worker 已退出',
    secondaryAlert: true,
    actionLabel: 'AI 排查',
  },
]

const presets = [
  { id: 'geist', label: 'Geist 精密风', pos: 92 },
  { id: 'split', label: '左右对比', pos: 50 },
  { id: 'looseleaf', label: 'Looseleaf 纸墨风', pos: 8 },
] as const

const MIN_POS = 4
const MAX_POS = 96

const splitPos = ref(50)
const isDragging = ref(false)
const rangeFocused = ref(false)
const stageRef = ref<HTMLElement | null>(null)
let activePointerId: number | null = null

const geistPercent = computed(() => Math.round(splitPos.value))
const looseleafPercent = computed(() => 100 - geistPercent.value)
const clipStyle = computed(() => ({
  clipPath: `inset(0 0 0 ${splitPos.value}%)`,
}))
const dividerStyle = computed(() => ({
  left: `${splitPos.value}%`,
}))
const rangeValueText = computed(
  () => `左侧 Vercel Geist 占 ${geistPercent.value}%，右侧 Looseleaf 纸墨手绘占 ${looseleafPercent.value}%`,
)

function clampPos(next: number): number {
  return Math.min(MAX_POS, Math.max(MIN_POS, next))
}

function updateFromClientX(clientX: number): void {
  const el = stageRef.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  if (rect.width <= 0) return
  const ratio = ((clientX - rect.left) / rect.width) * 100
  splitPos.value = clampPos(Math.round(ratio * 10) / 10)
}

function onPointerDown(e: PointerEvent): void {
  if (e.pointerType === 'mouse' && e.button !== 0) return
  if (e.pointerType === 'touch') {
    const rawTarget = e.target as HTMLElement | null
    if (!rawTarget?.closest('.tc-handle-hit')) return
  }
  activePointerId = e.pointerId
  isDragging.value = true
  const target = e.currentTarget as HTMLElement | null
  target?.setPointerCapture?.(e.pointerId)
  updateFromClientX(e.clientX)
}

function onPointerMove(e: PointerEvent): void {
  if (!isDragging.value || activePointerId !== e.pointerId) return
  updateFromClientX(e.clientX)
}

function endDrag(e: PointerEvent): void {
  if (activePointerId !== e.pointerId) return
  const target = e.currentTarget as HTMLElement | null
  if (target?.hasPointerCapture?.(e.pointerId)) {
    target.releasePointerCapture(e.pointerId)
  }
  activePointerId = null
  isDragging.value = false
}

function applyPreset(pos: number): void {
  isDragging.value = false
  splitPos.value = clampPos(pos)
}

function onRangeInput(e: Event): void {
  const input = e.target as HTMLInputElement
  const parsed = Number(input.value)
  if (Number.isFinite(parsed)) {
    isDragging.value = false
    splitPos.value = clampPos(parsed)
  }
}

function isPresetActive(pos: number): boolean {
  return Math.abs(splitPos.value - pos) <= 4
}
</script>

<template>
  <section class="tc-section" :class="{ 'is-alt': alt }">
    <div class="tc-container">
      <div class="tc-header" data-reveal="up" data-reveal-delay="0">
        <span class="tc-eyebrow">DUAL APPEARANCE</span>
        <h2>精密极简与纸墨手绘，一键切换外观</h2>
        <p>
          默认采用高对比 <strong>Vercel Geist</strong> 精密界面，也可在插件中心随时开启内置的
          <strong>Looseleaf 纸墨手绘</strong>主题；日间与夜间模式均完整适配，拖动中轴实时对比同一控制台切片。
        </p>
      </div>

      <!-- Preset Controls & Split Readout -->
      <div class="tc-controls" data-reveal="up" data-reveal-delay="70">
        <div class="tc-presets" role="group" aria-label="外观对比快捷视角">
          <button
            v-for="preset in presets"
            :key="preset.id"
            type="button"
            class="tc-preset-btn"
            :class="{ active: isPresetActive(preset.pos) }"
            :aria-pressed="isPresetActive(preset.pos)"
            @click="applyPreset(preset.pos)"
          >
            {{ preset.label }}
          </button>
        </div>

        <div class="tc-readout" aria-live="polite">
          <span class="tc-readout-item">
            <i class="tc-dot-geist" />
            Geist {{ geistPercent }}%
          </span>
          <span class="tc-readout-sep" aria-hidden="true">/</span>
          <span class="tc-readout-item">
            <i class="tc-dot-ll" />
            Looseleaf {{ looseleafPercent }}%
          </span>
        </div>
      </div>

      <!-- Interactive Split Compare Stage -->
      <div class="tc-stage-wrap" data-reveal="up" data-reveal-delay="130">
        <div
          ref="stageRef"
          class="tc-stage"
          :class="{ 'is-dragging': isDragging }"
          @pointerdown="onPointerDown"
          @pointermove="onPointerMove"
          @pointerup="endDrag"
          @pointercancel="endDrag"
        >
          <!-- LEFT LAYER (Base): Vercel Geist -->
          <div class="tc-layer tc-layer-geist">
            <div class="tc-topbar">
              <div class="tc-brand">
                <span class="tc-logo-mark" aria-hidden="true">
                  <svg viewBox="14 13 100 100" fill="none">
                    <path d="M64 18L99.8 38.7L81.6 49.2L64 39L46.4 49.2L28.2 38.7Z" fill="currentColor" />
                    <path d="M24.2 45.6L42.3 56.1V76.5L60 86.7V107.7L24.2 87Z" fill="currentColor" fill-opacity="0.68" />
                    <path d="M103.8 45.6V87L68 107.7V86.7L85.7 76.5V56.1Z" fill="currentColor" fill-opacity="0.4" />
                    <path d="M64 46.5C64 56.5 71.5 64 81.5 64C71.5 64 64 71.5 64 81.5C64 71.5 56.5 64 46.5 64C56.5 64 64 56.5 64 46.5Z" fill="currentColor" />
                  </svg>
                </span>
                <strong class="tc-brand-name">OH Pilot</strong>
                <span class="tc-skin-pill">Geist 默认</span>
              </div>

              <div class="tc-topbar-meta">
                <span class="tc-sync-pill">
                  <i class="tc-live-dot" />
                  <span>2/2 在线 · 15s 同步</span>
                </span>
                <span class="tc-ai-pill">AI 助手</span>
              </div>
            </div>

            <div class="tc-cards">
              <article
                v-for="host in compareHosts"
                :key="`geist-${host.id}`"
                class="tc-card"
                :class="{ 'is-warn': host.warnCard }"
              >
                <div class="tc-card-head">
                  <div class="tc-host-title">
                    <span class="tc-status-dot" />
                    <strong>{{ host.id }}</strong>
                  </div>
                  <span class="tc-tier" :class="`tier-${host.tierKind}`">{{ host.tier }}</span>
                </div>

                <div class="tc-host-meta">{{ host.meta }}</div>

                <div class="tc-meters">
                  <div v-for="m in host.meters" :key="m.label" class="tc-meter">
                    <span class="tc-meter-label">{{ m.label }}</span>
                    <div class="tc-bar" :class="{ 'is-warn': m.warn }">
                      <i :style="{ width: `${m.value}%` }" />
                    </div>
                    <b class="tc-meter-val" :class="{ 'is-warn': m.warn }">{{ m.value }}%</b>
                  </div>
                </div>

                <div class="tc-card-foot">
                  <div class="tc-chips">
                    <span class="tc-chip tc-chip-ok">{{ host.primaryChip }}</span>
                    <span
                      class="tc-chip"
                      :class="host.secondaryAlert ? 'tc-chip-alert' : 'tc-chip-ok'"
                    >
                      {{ host.secondaryChip }}
                    </span>
                  </div>
                  <span class="tc-action-tag">{{ host.actionLabel }}</span>
                </div>
              </article>
            </div>

            <div class="tc-dash-foot">
              <span class="tc-corner-tag">Vercel Geist · 精密极简</span>
              <span class="tc-foot-note">1px 发丝网格 · 日间 / 柔炭灰夜间</span>
            </div>
          </div>

          <!-- RIGHT LAYER (Clipped Overlay): Looseleaf Paper & Ink -->
          <div
            class="tc-layer tc-layer-ll"
            :style="clipStyle"
            aria-hidden="true"
          >
            <div class="tc-topbar">
              <div class="tc-brand">
                <span class="tc-logo-mark">
                  <svg viewBox="14 13 100 100" fill="none">
                    <path d="M64 18L99.8 38.7L81.6 49.2L64 39L46.4 49.2L28.2 38.7Z" fill="currentColor" />
                    <path d="M24.2 45.6L42.3 56.1V76.5L60 86.7V107.7L24.2 87Z" fill="currentColor" fill-opacity="0.68" />
                    <path d="M103.8 45.6V87L68 107.7V86.7L85.7 76.5V56.1Z" fill="currentColor" fill-opacity="0.4" />
                    <path d="M64 46.5C64 56.5 71.5 64 81.5 64C71.5 64 64 71.5 64 81.5C64 71.5 56.5 64 46.5 64C56.5 64 64 56.5 64 46.5Z" fill="currentColor" />
                  </svg>
                </span>
                <strong class="tc-brand-name">OH Pilot</strong>
                <span class="tc-skin-pill tc-ll-highlight">Looseleaf 纸墨</span>
              </div>

              <div class="tc-topbar-meta">
                <span class="tc-sync-pill">
                  <i class="tc-live-dot" />
                  <span>2/2 在线 · 15s 同步</span>
                </span>
                <span class="tc-ai-pill">AI 助手</span>
              </div>
            </div>

            <div class="tc-cards">
              <article
                v-for="host in compareHosts"
                :key="`ll-${host.id}`"
                class="tc-card"
                :class="{ 'is-warn': host.warnCard }"
              >
                <div class="tc-card-head">
                  <div class="tc-host-title">
                    <span class="tc-status-dot" />
                    <strong>{{ host.id }}</strong>
                  </div>
                  <span class="tc-tier" :class="`tier-${host.tierKind}`">{{ host.tier }}</span>
                </div>

                <div class="tc-host-meta">{{ host.meta }}</div>

                <div class="tc-meters">
                  <div v-for="m in host.meters" :key="m.label" class="tc-meter">
                    <span class="tc-meter-label">{{ m.label }}</span>
                    <div class="tc-bar" :class="{ 'is-warn': m.warn }">
                      <i :style="{ width: `${m.value}%` }" />
                    </div>
                    <b class="tc-meter-val" :class="{ 'is-warn': m.warn }">{{ m.value }}%</b>
                  </div>
                </div>

                <div class="tc-card-foot">
                  <div class="tc-chips">
                    <span class="tc-chip tc-chip-ok">{{ host.primaryChip }}</span>
                    <span
                      class="tc-chip"
                      :class="host.secondaryAlert ? 'tc-chip-alert' : 'tc-chip-ok'"
                    >
                      {{ host.secondaryChip }}
                    </span>
                  </div>
                  <span class="tc-action-tag">{{ host.actionLabel }}</span>
                </div>
              </article>
            </div>

            <div class="tc-dash-foot">
              <span class="tc-foot-note">活页点阵纸 · 手绘钢笔墨线与偏移影</span>
              <span class="tc-corner-tag tc-ll-highlight">Looseleaf · 纸墨手绘</span>
            </div>
          </div>

          <!-- Draggable Split Divider & Handle -->
          <div class="tc-divider" :style="dividerStyle">
            <div class="tc-divider-line" aria-hidden="true" />
            <div
              class="tc-handle-hit"
              :class="{ 'is-focused': rangeFocused }"
            >
              <div class="tc-knob" aria-hidden="true">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M9 7l-5 5 5 5" />
                  <path d="M15 7l5 5-5 5" />
                </svg>
              </div>
            </div>
          </div>

          <!-- Accessible Keyboard / Screen-Reader Range Fallback -->
          <input
            type="range"
            class="tc-range-sr"
            :min="MIN_POS"
            :max="MAX_POS"
            step="1"
            :value="Math.round(splitPos)"
            aria-label="左右拖动或使用方向键对比 Vercel Geist 与 Looseleaf 纸墨主题"
            :aria-valuetext="rangeValueText"
            @input="onRangeInput"
            @focus="rangeFocused = true"
            @blur="rangeFocused = false"
          />
        </div>

        <p class="tc-caption">
          在「插件与设置 → 插件中心」随时热开关 <code>looseleaf-theme</code>；停用后即刻恢复默认 Vercel Geist 外观，不影响历史数据与主机服务。
        </p>
      </div>
    </div>
  </section>
</template>

<style scoped>
/* ==================== SECTION SHELL ==================== */
.tc-section {
  padding: 84px 0;
  color: var(--lp-text);
  font-family: var(--vp-font-family-base);
}

.tc-section.is-alt {
  background: var(--lp-bg-alt);
  border-top: 1px solid var(--lp-border);
  border-bottom: 1px solid var(--lp-border);
}

.tc-container {
  max-width: 1180px;
  margin: 0 auto;
  padding: 0 24px;
}

.tc-header {
  text-align: center;
  max-width: 680px;
  margin: 0 auto 32px;
}

.tc-eyebrow {
  display: inline-block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 600;
  letter-spacing: 0.08em;
  color: var(--lp-muted);
  margin-bottom: 10px;
}

.tc-header h2 {
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
  font-size: clamp(1.65rem, 3vw, 2.3rem);
  font-weight: 700;
  letter-spacing: -0.035em;
  line-height: 1.2;
  color: var(--lp-text);
}

.tc-header p {
  margin: 12px 0 0;
  font-size: 0.95rem;
  line-height: 1.68;
  color: var(--lp-muted);
}

.tc-header strong {
  color: var(--lp-text);
  font-weight: 600;
}

/* ==================== CONTROLS BAR ==================== */
.tc-controls {
  max-width: 1040px;
  margin: 0 auto 16px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.tc-presets {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 4px;
  padding: 4px;
  border-radius: 9px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
}

.tc-preset-btn {
  padding: 6px 13px;
  border-radius: 6px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--lp-muted);
  font-family: var(--vp-font-family-base);
  font-size: 0.8rem;
  font-weight: 550;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}

.tc-preset-btn:hover {
  color: var(--lp-text);
  background: var(--lp-surface-hover);
}

.tc-preset-btn:focus-visible {
  outline: none;
  box-shadow: var(--lp-focus-ring);
}

.tc-preset-btn.active {
  background: var(--lp-btn-primary-bg);
  color: var(--lp-btn-primary-fg);
  border-color: var(--lp-btn-primary-bg);
}

.tc-readout {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 6px 12px;
  border-radius: 999px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  font-variant-numeric: tabular-nums;
  color: var(--lp-muted);
}

.tc-readout-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.tc-readout-sep {
  color: var(--lp-dim);
}

.tc-dot-geist,
.tc-dot-ll {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  display: inline-block;
}

.tc-dot-geist {
  background: var(--lp-text);
}

.tc-dot-ll {
  background: #c47a14;
}

/* ==================== COMPARE STAGE TOKENS (LIGHT DEFAULT) ==================== */
.tc-stage-wrap {
  max-width: 1040px;
  margin: 0 auto;
}

.tc-stage {
  /* Geist Light Tokens */
  --g-canvas: #fafafa;
  --g-bar: #ffffff;
  --g-card: #ffffff;
  --g-card-warn: #ffffff;
  --g-border: #eaeaea;
  --g-border-warn: rgba(163, 82, 0, 0.3);
  --g-text: #171717;
  --g-muted: #666666;
  --g-dim: #8f8f8f;
  --g-track: #ebebeb;
  --g-fill: #171717;
  --g-fill-warn: #e58e00;
  --g-pill-bg: #f2f2f2;
  --g-pill-fg: #525252;
  --g-pill-border: rgba(0, 0, 0, 0.08);
  --g-ok-bg: #effbef;
  --g-ok-fg: #297a3a;
  --g-ok-border: rgba(41, 122, 58, 0.22);
  --g-warn-bg: #fff6e0;
  --g-warn-fg: #a35200;
  --g-warn-border: rgba(163, 82, 0, 0.24);
  --g-alert-bg: #fff0f0;
  --g-alert-fg: #cb2a2f;
  --g-alert-border: rgba(203, 42, 47, 0.24);
  --g-blue-bg: #edf6ff;
  --g-blue-fg: #0068d6;
  --g-blue-border: rgba(0, 104, 214, 0.22);
  --g-dot: #45a557;
  --g-shadow: 0 1px 2px rgba(0, 0, 0, 0.04);

  /* Looseleaf Light Tokens (#faf6ee warm paper dot-grid + ink craft) */
  --l-paper: #faf6ee;
  --l-bar: #fdfaf2;
  --l-card: #fdfaf2;
  --l-dot: rgba(28, 25, 21, 0.145);
  --l-margin: rgba(182, 74, 70, 0.28);
  --l-hole: rgba(28, 25, 21, 0.16);
  --l-ink: #1c1915;
  --l-muted: #696156;
  --l-dim: #8b8173;
  --l-border: rgba(28, 25, 21, 0.72);
  --l-border-subtle: rgba(28, 25, 21, 0.28);
  --l-shadow: rgba(28, 25, 21, 0.78);
  --l-hi: #f3dc7a;
  --l-hi-soft: rgba(243, 220, 122, 0.52);
  --l-marker: #245a4f;
  --l-marker-fg: #fdfaf2;
  --l-track: #ebe2ce;
  --l-fill: #257a53;
  --l-fill-warn: #c47a14;
  --l-ok-bg: rgba(27, 101, 67, 0.13);
  --l-ok-fg: #1b6543;
  --l-ok-border: rgba(27, 101, 67, 0.72);
  --l-warn-bg: rgba(184, 114, 18, 0.16);
  --l-warn-fg: #945508;
  --l-warn-border: rgba(148, 85, 8, 0.74);
  --l-alert-bg: rgba(176, 42, 41, 0.13);
  --l-alert-fg: #a42726;
  --l-alert-border: rgba(164, 39, 38, 0.76);
  --l-pill-bg: #efe6d4;
  --l-pill-fg: #3f3931;
  --l-tooth: 0.04;

  /* Divider Handle Tokens */
  --hd-rail: #171717;
  --hd-rail-halo: rgba(255, 255, 255, 0.85);
  --hd-knob-bg: #171717;
  --hd-knob-fg: #ffffff;
  --hd-knob-border: #ffffff;

  position: relative;
  border-radius: 12px;
  border: 1px solid var(--lp-border);
  box-shadow: var(--lp-shadow-xl);
  overflow: hidden;
  user-select: none;
  -webkit-user-select: none;
  cursor: ew-resize;
  touch-action: pan-y;
}

/* ==================== DARK MODE TOKENS ==================== */
:root.dark .tc-stage {
  /* Geist Dark Soft Charcoal Tokens */
  --g-canvas: #111113;
  --g-bar: #18181b;
  --g-card: #18181b;
  --g-card-warn: #18181b;
  --g-border: rgba(255, 255, 255, 0.1);
  --g-border-warn: rgba(245, 185, 66, 0.32);
  --g-text: #e6e6e8;
  --g-muted: #9e9ea7;
  --g-dim: #7c7c85;
  --g-track: #27272b;
  --g-fill: #e4e4e7;
  --g-fill-warn: #f5b942;
  --g-pill-bg: rgba(255, 255, 255, 0.06);
  --g-pill-fg: #a1a1aa;
  --g-pill-border: rgba(255, 255, 255, 0.11);
  --g-ok-bg: rgba(69, 165, 87, 0.14);
  --g-ok-fg: #68c77a;
  --g-ok-border: rgba(104, 199, 122, 0.28);
  --g-warn-bg: rgba(245, 185, 66, 0.14);
  --g-warn-fg: #f5b942;
  --g-warn-border: rgba(245, 185, 66, 0.28);
  --g-alert-bg: rgba(255, 107, 112, 0.14);
  --g-alert-fg: #ff6b70;
  --g-alert-border: rgba(255, 107, 112, 0.28);
  --g-blue-bg: rgba(94, 174, 255, 0.14);
  --g-blue-fg: #5eaeff;
  --g-blue-border: rgba(94, 174, 255, 0.28);
  --g-dot: #68c77a;
  --g-shadow: 0 1px 2px rgba(0, 0, 0, 0.35);

  /* Looseleaf Dark Warm Ink-Slate Tokens (#1c1917 dot-grid + chalk ink) */
  --l-paper: #1c1917;
  --l-bar: #231f1c;
  --l-card: #26221e;
  --l-dot: rgba(236, 229, 213, 0.13);
  --l-margin: rgba(229, 124, 122, 0.24);
  --l-hole: rgba(236, 229, 213, 0.18);
  --l-ink: #ece5d5;
  --l-muted: #b0a798;
  --l-dim: #867d70;
  --l-border: rgba(236, 229, 213, 0.56);
  --l-border-subtle: rgba(236, 229, 213, 0.24);
  --l-shadow: rgba(6, 5, 4, 0.92);
  --l-hi: rgba(234, 204, 108, 0.34);
  --l-hi-soft: rgba(234, 204, 108, 0.2);
  --l-marker: #6cb7a4;
  --l-marker-fg: #121715;
  --l-track: #151311;
  --l-fill: #5eb88c;
  --l-fill-warn: #daa246;
  --l-ok-bg: rgba(116, 202, 159, 0.15);
  --l-ok-fg: #74ca9f;
  --l-ok-border: rgba(116, 202, 159, 0.66);
  --l-warn-bg: rgba(229, 178, 91, 0.16);
  --l-warn-fg: #e5b25b;
  --l-warn-border: rgba(229, 178, 91, 0.68);
  --l-alert-bg: rgba(232, 129, 127, 0.16);
  --l-alert-fg: #e8817f;
  --l-alert-border: rgba(232, 129, 127, 0.7);
  --l-pill-bg: #171412;
  --l-pill-fg: #c5beb0;
  --l-tooth: 0.03;

  --hd-rail: #ece5d5;
  --hd-rail-halo: rgba(17, 17, 19, 0.82);
  --hd-knob-bg: #e4e4e7;
  --hd-knob-fg: #141417;
  --hd-knob-border: #18181b;
}

/* ==================== SHARED LAYER GEOMETRY (EXACT PIXEL ALIGNMENT) ==================== */
.tc-layer {
  width: 100%;
  box-sizing: border-box;
}

.tc-layer-ll {
  position: absolute;
  inset: 0;
  pointer-events: none;
  will-change: clip-path;
  transition: clip-path 0.36s cubic-bezier(0.22, 1, 0.36, 1);
}

.tc-stage.is-dragging .tc-layer-ll,
.tc-stage.is-dragging .tc-divider {
  transition: none;
}

.tc-topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 13px 22px;
  min-height: 52px;
  border-bottom: 1px solid transparent;
}

.tc-brand {
  display: flex;
  align-items: center;
  gap: 9px;
  min-width: 0;
}

.tc-logo-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 5px;
  flex-shrink: 0;
}

.tc-logo-mark svg {
  width: 15px;
  height: 15px;
}

.tc-brand-name {
  font-size: 0.88rem;
  font-weight: 650;
  letter-spacing: -0.02em;
  white-space: nowrap;
}

.tc-skin-pill {
  font-family: var(--vp-font-family-mono);
  font-size: 0.69rem;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid transparent;
  white-space: nowrap;
}

.tc-topbar-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.tc-sync-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  font-variant-numeric: tabular-nums;
  padding: 3px 9px;
  border-radius: 999px;
  border: 1px solid transparent;
  white-space: nowrap;
}

.tc-live-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  display: inline-block;
  flex-shrink: 0;
}

.tc-ai-pill {
  font-size: 0.72rem;
  font-weight: 600;
  padding: 3px 10px;
  border-radius: 6px;
  border: 1px solid transparent;
  white-space: nowrap;
}

/* Dashboard Cards Grid */
.tc-cards {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
  padding: 20px 22px;
}

.tc-card {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 18px;
  border: 1px solid transparent;
  border-radius: 8px;
  box-sizing: border-box;
}

.tc-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.tc-host-title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.tc-host-title strong {
  font-family: var(--vp-font-family-mono);
  font-size: 0.9rem;
  font-weight: 650;
  letter-spacing: -0.015em;
  white-space: nowrap;
}

.tc-status-dot {
  width: 8px;
  height: 8px;
  border-radius: 999px;
  flex-shrink: 0;
}

.tc-tier {
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid transparent;
  white-space: nowrap;
}

.tc-host-meta {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  line-height: 1.4;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* Meters */
.tc-meters {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.tc-meter {
  display: grid;
  grid-template-columns: 44px minmax(0, 1fr) 36px;
  align-items: center;
  gap: 10px;
}

.tc-meter-label {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  white-space: nowrap;
}

.tc-bar {
  height: 7px;
  border-radius: 999px;
  overflow: hidden;
  border: 1px solid transparent;
}

.tc-bar i {
  display: block;
  height: 100%;
  border-radius: 999px;
}

.tc-meter-val {
  text-align: right;
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

/* Card Footer */
.tc-card-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-top: 12px;
  border-top: 1px solid transparent;
}

.tc-chips {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.tc-chip {
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  font-weight: 550;
  padding: 2px 8px;
  border-radius: 5px;
  border: 1px solid transparent;
  white-space: nowrap;
}

.tc-action-tag {
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  font-weight: 600;
  padding: 3px 9px;
  border-radius: 6px;
  border: 1px solid transparent;
  white-space: nowrap;
  flex-shrink: 0;
}

/* Dashboard Footer Strip */
.tc-dash-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 22px;
  min-height: 40px;
  border-top: 1px solid transparent;
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
}

.tc-corner-tag {
  font-weight: 650;
  padding: 2px 8px;
  border-radius: 5px;
  white-space: nowrap;
}

.tc-foot-note {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* ==================== LEFT LAYER SKIN: VERCEL GEIST ==================== */
.tc-layer-geist {
  background: var(--g-canvas);
  color: var(--g-text);
}

.tc-layer-geist .tc-topbar {
  background: var(--g-bar);
  border-bottom-color: var(--g-border);
}

.tc-layer-geist .tc-logo-mark {
  background: var(--g-text);
  color: var(--g-bar);
}

.tc-layer-geist .tc-skin-pill {
  background: var(--g-pill-bg);
  color: var(--g-pill-fg);
  border-color: var(--g-pill-border);
}

.tc-layer-geist .tc-sync-pill {
  background: var(--g-pill-bg);
  color: var(--g-muted);
  border-color: var(--g-pill-border);
}

.tc-layer-geist .tc-live-dot,
.tc-layer-geist .tc-status-dot {
  background: var(--g-dot);
}

.tc-layer-geist .tc-ai-pill {
  background: var(--g-text);
  color: var(--g-bar);
  border-color: var(--g-text);
}

.tc-layer-geist .tc-card {
  background: var(--g-card);
  border-color: var(--g-border);
  box-shadow: var(--g-shadow);
}

.tc-layer-geist .tc-card.is-warn {
  border-color: var(--g-border-warn);
}

.tc-layer-geist .tc-host-meta,
.tc-layer-geist .tc-meter-label {
  color: var(--g-muted);
}

.tc-layer-geist .tc-tier.tier-full {
  background: var(--g-ok-bg);
  color: var(--g-ok-fg);
  border-color: var(--g-ok-border);
}

.tc-layer-geist .tc-tier.tier-confirm {
  background: var(--g-warn-bg);
  color: var(--g-warn-fg);
  border-color: var(--g-warn-border);
}

.tc-layer-geist .tc-bar {
  background: var(--g-track);
}

.tc-layer-geist .tc-bar i {
  background: var(--g-fill);
}

.tc-layer-geist .tc-bar.is-warn i {
  background: var(--g-fill-warn);
}

.tc-layer-geist .tc-meter-val {
  color: var(--g-text);
}

.tc-layer-geist .tc-meter-val.is-warn {
  color: var(--g-warn-fg);
}

.tc-layer-geist .tc-card-foot {
  border-top-color: var(--g-border);
}

.tc-layer-geist .tc-chip-ok {
  background: var(--g-pill-bg);
  color: var(--g-pill-fg);
  border-color: var(--g-pill-border);
}

.tc-layer-geist .tc-chip-alert {
  background: var(--g-alert-bg);
  color: var(--g-alert-fg);
  border-color: var(--g-alert-border);
}

.tc-layer-geist .tc-action-tag {
  background: var(--g-blue-bg);
  color: var(--g-blue-fg);
  border-color: var(--g-blue-border);
}

.tc-layer-geist .tc-dash-foot {
  background: var(--g-bar);
  border-top-color: var(--g-border);
  color: var(--g-muted);
}

.tc-layer-geist .tc-corner-tag {
  background: var(--g-pill-bg);
  color: var(--g-text);
}

/* ==================== RIGHT LAYER SKIN: LOOSELEAF PAPER & INK ==================== */
.tc-layer-ll {
  background-color: var(--l-paper);
  background-image:
    radial-gradient(circle, var(--l-dot) 1.05px, transparent 1.15px),
    radial-gradient(circle at 8px 20px, var(--l-hole) 2.2px, transparent 2.8px),
    linear-gradient(
      to right,
      transparent 15px,
      var(--l-margin) 15px,
      var(--l-margin) 16.5px,
      transparent 16.5px,
      transparent 19px,
      var(--l-margin) 19px,
      var(--l-margin) 20px,
      transparent 20px
    );
  background-size: 20px 20px, 24px 44px, 24px 100%;
  background-position: 6px 6px, left top, left top;
  background-repeat: repeat, repeat-y, no-repeat;
  color: var(--l-ink);
}

/* Subtle paper fiber grain overlay */
.tc-layer-ll::before {
  content: '';
  position: absolute;
  inset: 0;
  pointer-events: none;
  opacity: var(--l-tooth);
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='160' height='160' viewBox='0 0 160 160'%3E%3Cfilter id='n'%3E%3CfeTurbulence type='fractalNoise' baseFrequency='0.82' numOctaves='3' stitchTiles='stitch'/%3E%3C/filter%3E%3Crect width='160' height='160' filter='url(%23n)' opacity='1'/%3E%3C/svg%3E");
  background-repeat: repeat;
}

.tc-layer-ll .tc-topbar {
  position: relative;
  background: var(--l-bar);
  border-bottom: 1px dashed var(--l-border);
}

.tc-layer-ll .tc-logo-mark {
  background: var(--l-marker);
  color: var(--l-marker-fg);
  border-radius: 6px 4px 7px 5px;
  box-shadow: 1.5px 1.5px 0 var(--l-shadow);
}

.tc-layer-ll .tc-ll-highlight {
  color: var(--l-ink);
  border-color: var(--l-border-subtle);
  background-image: linear-gradient(
    102deg,
    transparent 0%,
    var(--l-hi-soft) 6%,
    var(--l-hi) 48%,
    var(--l-hi-soft) 94%,
    transparent 100%
  );
  border-radius: 5px 8px 6px 7px;
}

.tc-layer-ll .tc-sync-pill {
  background: var(--l-pill-bg);
  color: var(--l-pill-fg);
  border-color: var(--l-border-subtle);
  border-style: dashed;
}

.tc-layer-ll .tc-live-dot,
.tc-layer-ll .tc-status-dot {
  background: var(--l-ok-fg);
  box-shadow: 0 0 0 1.5px var(--l-ok-bg);
}

.tc-layer-ll .tc-ai-pill {
  background: var(--l-marker);
  color: var(--l-marker-fg);
  border-color: var(--l-border);
  border-radius: 6px 8px 5px 7px;
  box-shadow: 1.5px 1.5px 0 var(--l-shadow);
}

.tc-layer-ll .tc-card {
  position: relative;
  background: var(--l-card);
  border-color: var(--l-border);
  border-radius: 9px 6px 10px 7px / 7px 10px 6px 9px;
  box-shadow: 0 0 0 0.5px var(--l-border), 2.5px 2.5px 0 var(--l-shadow);
}

.tc-layer-ll .tc-card.is-warn {
  border-color: var(--l-warn-border);
  box-shadow: 0 0 0 0.5px var(--l-warn-border), 2.5px 2.5px 0 var(--l-shadow);
}

.tc-layer-ll .tc-host-meta,
.tc-layer-ll .tc-meter-label {
  color: var(--l-muted);
}

.tc-layer-ll .tc-tier {
  border-radius: 6px 9px 7px 8px;
}

.tc-layer-ll .tc-tier.tier-full {
  background: var(--l-ok-bg);
  color: var(--l-ok-fg);
  border-color: var(--l-ok-border);
}

.tc-layer-ll .tc-tier.tier-confirm {
  background: var(--l-warn-bg);
  color: var(--l-warn-fg);
  border-color: var(--l-warn-border);
}

.tc-layer-ll .tc-bar {
  background: var(--l-track);
  border-color: var(--l-border-subtle);
  border-radius: 5px 7px 6px 5px;
}

.tc-layer-ll .tc-bar i {
  background: var(--l-fill);
  border-radius: 4px 6px 5px 4px;
}

.tc-layer-ll .tc-bar.is-warn i {
  background-color: var(--l-fill-warn);
  background-image: repeating-linear-gradient(
    -45deg,
    transparent,
    transparent 4px,
    rgba(255, 255, 255, 0.22) 4px,
    rgba(255, 255, 255, 0.22) 6px
  );
}

.tc-layer-ll .tc-meter-val {
  color: var(--l-ink);
}

.tc-layer-ll .tc-meter-val.is-warn {
  color: var(--l-warn-fg);
}

.tc-layer-ll .tc-card-foot {
  border-top: 1px dashed var(--l-border-subtle);
}

.tc-layer-ll .tc-chip {
  border-radius: 5px 7px 6px 5px;
}

.tc-layer-ll .tc-chip-ok {
  background: var(--l-ok-bg);
  color: var(--l-ok-fg);
  border-color: var(--l-ok-border);
}

.tc-layer-ll .tc-chip-alert {
  background: var(--l-alert-bg);
  color: var(--l-alert-fg);
  border-color: var(--l-alert-border);
}

.tc-layer-ll .tc-action-tag {
  background: var(--l-pill-bg);
  color: var(--l-ink);
  border-color: var(--l-border);
  border-radius: 6px 8px 5px 7px;
  box-shadow: 1.5px 1.5px 0 var(--l-shadow);
}

.tc-layer-ll .tc-dash-foot {
  position: relative;
  background: var(--l-bar);
  border-top: 1px dashed var(--l-border);
  color: var(--l-muted);
}

.tc-layer-ll .tc-corner-tag {
  margin-left: auto;
}

/* ==================== INTERACTIVE SPLIT DIVIDER ==================== */
.tc-divider {
  position: absolute;
  top: 0;
  bottom: 0;
  z-index: 4;
  width: 0;
  pointer-events: none;
  transition: left 0.36s cubic-bezier(0.22, 1, 0.36, 1);
}

.tc-divider-line {
  position: absolute;
  top: 0;
  bottom: 0;
  left: -1px;
  width: 2px;
  background: var(--hd-rail);
  box-shadow: 0 0 0 1px var(--hd-rail-halo);
}

.tc-handle-hit {
  position: absolute;
  top: 50%;
  left: 0;
  transform: translate(-50%, -50%);
  width: 48px;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: auto;
  touch-action: none;
  cursor: ew-resize;
}

.tc-knob {
  width: 36px;
  height: 36px;
  border-radius: 999px;
  background: var(--hd-knob-bg);
  color: var(--hd-knob-fg);
  border: 2px solid var(--hd-knob-border);
  box-shadow: 0 4px 16px rgba(0, 0, 0, 0.24);
  display: flex;
  align-items: center;
  justify-content: center;
  transition: transform 0.14s ease, box-shadow 0.14s ease;
}

.tc-knob svg {
  width: 17px;
  height: 17px;
}

.tc-stage:hover .tc-knob {
  transform: scale(1.06);
}

.tc-stage.is-dragging .tc-knob {
  transform: scale(0.96);
}

.tc-handle-hit.is-focused .tc-knob {
  box-shadow: var(--lp-focus-ring);
}

/* Visually hidden accessible range slider for keyboard & assistive tech */
.tc-range-sr {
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

.tc-caption {
  margin: 14px 0 0;
  text-align: center;
  font-size: 0.8rem;
  line-height: 1.62;
  color: var(--lp-muted);
}

.tc-caption code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.84em;
  padding: 1px 6px;
  border-radius: 5px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface-2);
  color: var(--lp-text);
}

/* ==================== REDUCED MOTION ==================== */
@media (prefers-reduced-motion: reduce) {
  .tc-layer-ll,
  .tc-divider,
  .tc-knob,
  .tc-preset-btn {
    transition: none !important;
  }
}

/* ==================== RESPONSIVE ==================== */
@media (max-width: 760px) {
  .tc-cards {
    grid-template-columns: 1fr;
    gap: 14px;
    padding: 16px;
  }

  .tc-topbar {
    padding: 11px 16px;
  }

  .tc-dash-foot {
    padding: 9px 16px;
  }

  .tc-foot-note {
    display: none;
  }
}

@media (max-width: 640px) {
  .tc-section {
    padding: 64px 0;
  }

  .tc-controls {
    justify-content: center;
  }

  .tc-sync-pill {
    display: none;
  }

  .tc-card {
    padding: 14px;
  }

  .tc-meter {
    grid-template-columns: 40px minmax(0, 1fr) 34px;
    gap: 8px;
  }

  .tc-knob {
    width: 32px;
    height: 32px;
  }
}

@media (max-width: 420px) {
  .tc-skin-pill {
    display: none;
  }
}
</style>
