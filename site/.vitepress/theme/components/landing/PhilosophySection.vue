<script setup lang="ts">
withDefaults(
  defineProps<{
    alt?: boolean
  }>(),
  {
    alt: false,
  },
)

interface PrincipleSpec {
  key: string
  detail: string
}

interface PrincipleCard {
  index: string
  code: string
  title: string
  summary: string
  specs: PrincipleSpec[]
  tags: string[]
}

const principles: PrincipleCard[] = [
  {
    index: '01',
    code: 'COEXISTENCE',
    title: '与宝塔和原生 Linux 共存，而非强行接管',
    summary:
      '被管机仅运行非 root 只读探针 ohp-probe（0 入站监听端口），并支持按主机按需桥接现有宝塔面板；原有 Docker Compose、Nginx 与 systemd 配置全部留在原地、零厂商锁定。10 个内置插件随时热开关，停用仅隐藏界面入口，不会删除历史数据，也不会触碰服务器上的任何服务。',
    specs: [
      {
        key: '只读探针',
        detail: '非 root ohp-probe 主动出站上报，被管机 0 入站端口',
      },
      {
        key: '原生共存',
        detail: '按主机桥接宝塔面板，Compose / Nginx / systemd 原地保留',
      },
      {
        key: '无损热开关',
        detail: '停用任意插件仅隐藏入口，不删历史数据、不动线上进程',
      },
    ],
    tags: ['0 入站端口', '按机桥接宝塔', '停用不删数据'],
  },
  {
    index: '02',
    code: 'TRANSPARENCY',
    title: '缺测绝不伪装成 0%，AI 写操作全程可审可控',
    summary:
      '采集失败或节点离线时显式标为缺测，绝不用虚假的 0% 掩盖隐患。AI 调用运维工具时通过右下角 PiP 终端逐行直播执行过程，并按主机独立执行 disabled / read_only / confirm_write / full_access 四档权限隔离；所有状态、AES-256-GCM 加密凭据与审计记录留在你自己的 PostgreSQL，零外部遥测。',
    specs: [
      {
        key: '诚实监控',
        detail: '采集异常显式标为缺测 / 陈旧，绝不伪装成 0%',
      },
      {
        key: 'AI 边界',
        detail: 'PiP 实时投屏工具输出 · 4 档主机权限与写操作审批',
      },
      {
        key: '数据主权',
        detail: 'AES-256-GCM 凭据与审计日志全留自有 PostgreSQL，零遥测',
      },
    ],
    tags: ['缺测显式标注', '4 档审批边界', '零外部遥测'],
  },
]
</script>

<template>
  <section class="ph-section" :class="{ 'is-alt': alt }">
    <div class="ph-container">
      <div class="ph-header" data-reveal="up" data-reveal-delay="0">
        <span class="ph-eyebrow">DESIGN PRINCIPLES</span>
        <h2>克制、透明，与你现有运维习惯共存</h2>
        <p>不绑架宿主机原有配置，不粉饰采集故障，也不让 AI 越权执行任何高危写操作。</p>
      </div>

      <div class="ph-frame">
        <span class="ph-crosshair tl" aria-hidden="true" />
        <span class="ph-crosshair tr" aria-hidden="true" />
        <span class="ph-crosshair bl" aria-hidden="true" />
        <span class="ph-crosshair br" aria-hidden="true" />

        <div class="ph-grid">
          <article
            v-for="(item, idx) in principles"
            :key="item.index"
            class="ph-card"
            data-reveal="up"
            :data-reveal-delay="idx === 0 ? 70 : 150"
          >
            <div class="ph-card-top">
              <div class="ph-index-group">
                <span class="ph-index">{{ item.index }}</span>
                <span class="ph-sep" aria-hidden="true">/</span>
                <span class="ph-code">{{ item.code }}</span>
              </div>

              <span class="ph-icon-box" aria-hidden="true">
                <!-- Architectural icon 1: Non-invasive layered coexistence -->
                <svg
                  v-if="idx === 0"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.65"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                >
                  <path d="M12 3 3 7.5 12 12l9-4.5L12 3Z" />
                  <path d="M3 12l9 4.5 9-4.5" />
                  <path d="M3 16.5 12 21l9-4.5" />
                </svg>
                <!-- Architectural icon 2: Verifiable transparency & audit boundary -->
                <svg
                  v-else
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.65"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                >
                  <path d="M12 3 4.5 6.2v5.4c0 5 3.2 8.7 7.5 9.9 4.3-1.2 7.5-4.9 7.5-9.9V6.2L12 3Z" />
                  <path d="m8.8 12.2 2.2 2.2 4.4-4.6" />
                </svg>
              </span>
            </div>

            <h3>{{ item.title }}</h3>
            <p class="ph-summary">{{ item.summary }}</p>

            <dl class="ph-specs">
              <div v-for="spec in item.specs" :key="spec.key" class="ph-spec-row">
                <dt>{{ spec.key }}</dt>
                <dd>{{ spec.detail }}</dd>
              </div>
            </dl>

            <div class="ph-tags">
              <span v-for="tag in item.tags" :key="tag" class="ph-tag">
                <span class="ph-tag-dot" aria-hidden="true" />
                <span>{{ tag }}</span>
              </span>
            </div>
          </article>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
/* ==================== SECTION SHELL ==================== */
.ph-section {
  padding: 84px 0;
  color: var(--lp-text);
  font-family: var(--vp-font-family-base);
}

.ph-section.is-alt {
  background: var(--lp-bg-alt);
  border-top: 1px solid var(--lp-border);
  border-bottom: 1px solid var(--lp-border);
}

.ph-container {
  max-width: 1180px;
  margin: 0 auto;
  padding: 0 24px;
}

.ph-header {
  text-align: center;
  max-width: 660px;
  margin: 0 auto 44px;
}

.ph-eyebrow {
  display: inline-block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 600;
  letter-spacing: 0.08em;
  color: var(--lp-muted);
  margin-bottom: 10px;
}

.ph-header h2 {
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
  font-size: clamp(1.65rem, 3vw, 2.3rem);
  font-weight: 700;
  letter-spacing: -0.035em;
  line-height: 1.2;
  color: var(--lp-text);
}

.ph-header p {
  margin: 12px 0 0;
  font-size: 0.95rem;
  line-height: 1.68;
  color: var(--lp-muted);
}

/* ==================== ARCHITECTURAL HAIRLINE FRAME ==================== */
.ph-frame {
  position: relative;
}

.ph-crosshair {
  position: absolute;
  width: 11px;
  height: 11px;
  pointer-events: none;
  z-index: 2;
}

.ph-crosshair::before,
.ph-crosshair::after {
  content: '';
  position: absolute;
  background: var(--lp-crosshair);
}

.ph-crosshair::before {
  left: 5px;
  top: 0;
  width: 1px;
  height: 11px;
}

.ph-crosshair::after {
  top: 5px;
  left: 0;
  width: 11px;
  height: 1px;
}

.ph-crosshair.tl { top: -6px; left: -6px; }
.ph-crosshair.tr { top: -6px; right: -6px; }
.ph-crosshair.bl { bottom: -6px; left: -6px; }
.ph-crosshair.br { bottom: -6px; right: -6px; }

.ph-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1px;
  background: var(--lp-border);
  border: 1px solid var(--lp-border);
  border-radius: 12px;
  overflow: hidden;
}

.ph-card {
  background: var(--lp-surface);
  padding: 32px;
  display: flex;
  flex-direction: column;
  gap: 16px;
  transition: background 0.16s ease;
}

.ph-card:hover {
  background: var(--lp-surface-hover);
}

.ph-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.ph-index-group {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 600;
  letter-spacing: 0.06em;
  color: var(--lp-muted);
}

.ph-index {
  color: var(--lp-text);
}

.ph-sep {
  color: var(--lp-dim);
}

.ph-icon-box {
  width: 34px;
  height: 34px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  color: var(--lp-text);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.ph-icon-box svg {
  width: 17px;
  height: 17px;
}

.ph-card h3 {
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
  font-size: 1.22rem;
  font-weight: 650;
  letter-spacing: -0.025em;
  line-height: 1.35;
  color: var(--lp-text);
}

.ph-summary {
  margin: 0;
  font-size: 0.88rem;
  line-height: 1.72;
  color: var(--lp-muted);
}

/* Structured Architectural Spec List */
.ph-specs {
  margin: 4px 0 0;
  padding: 0;
  border-top: 1px solid var(--lp-border);
}

.ph-spec-row {
  display: grid;
  grid-template-columns: 78px minmax(0, 1fr);
  align-items: baseline;
  gap: 12px;
  padding: 10px 0;
  border-bottom: 1px solid var(--lp-border);
}

.ph-spec-row dt {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 600;
  color: var(--lp-text);
  white-space: nowrap;
}

.ph-spec-row dd {
  margin: 0;
  font-size: 0.8rem;
  line-height: 1.55;
  color: var(--lp-muted);
}

/* Proof Tags Strip */
.ph-tags {
  margin-top: auto;
  padding-top: 4px;
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.ph-tag {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 6px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 550;
  color: var(--lp-text);
  white-space: nowrap;
}

.ph-tag-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--lp-badge-green-fg);
  flex-shrink: 0;
}

/* ==================== RESPONSIVE ==================== */
@media (max-width: 900px) {
  .ph-grid {
    grid-template-columns: 1fr;
  }

  .ph-card {
    padding: 26px;
  }
}

@media (max-width: 640px) {
  .ph-section {
    padding: 64px 0;
  }

  .ph-card {
    padding: 22px 18px;
  }

  .ph-spec-row {
    grid-template-columns: 1fr;
    gap: 3px;
  }
}
</style>
