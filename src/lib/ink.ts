/**
 * Deterministic Seeded SVG Ink Path Engine (Looseleaf Hand-Drawn Paper & Ink)
 *
 * Principle:
 * - Same seed + same geometry ALWAYS produces the exact same SVG path string.
 * - Zero Math.random(): deterministic FNV-1a hash + Mulberry32 PRNG.
 * - Expressive hand-drawn wobble, fountain-pen corner overshoot, double-pass
 *   ink strokes, highlighter sweeps, and cross-hatch fills — while keeping
 *   safe insets so high-density data regions stay aligned and unclipped.
 */

export type InkSeed = string | number

export type InkDensity = 'subtle' | 'crisp' | 'sketch'

export interface InkPresetConfig {
  /** Perpendicular jitter amplitude in px */
  jitter: number
  /** Corner / pen-lift overshoot in px */
  overshoot: number
  /** Base stroke width in px */
  strokeWidth: number
  /** Subdivision spacing in px along straight edges */
  segmentLength: number
}

export const INK_PRESETS: Record<InkDensity, InkPresetConfig> = {
  /** Dense cards, list rows, and compact metric panels */
  subtle: {
    jitter: 1.15,
    overshoot: 1.8,
    strokeWidth: 1.5,
    segmentLength: 34,
  },
  /** Primary focal cards, buttons, dialogs, drawers, and active containers */
  crisp: {
    jitter: 1.55,
    overshoot: 2.5,
    strokeWidth: 1.75,
    segmentLength: 26,
  },
  /** Sketch highlights, callouts, underlines, and expressive annotations */
  sketch: {
    jitter: 2.1,
    overshoot: 3.2,
    strokeWidth: 1.95,
    segmentLength: 22,
  },
}

/**
 * Fast deterministic FNV-1a 32-bit hash for string or numeric seeds.
 */
export function hashSeed(seed: InkSeed): number {
  const str = String(seed)
  let h = 0x811c9dc5
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return h >>> 0
}

/**
 * Deterministic Mulberry32 PRNG returning values in [0, 1).
 */
export function createInkRng(seed: InkSeed): () => number {
  let state = hashSeed(seed) || 0x9e3779b9
  return () => {
    state = (state + 0x6d2b79f5) | 0
    let t = Math.imul(state ^ (state >>> 15), 1 | state)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/**
 * Centered deterministic noise in [-amplitude, +amplitude].
 */
function jitterVal(rng: () => number, amplitude: number): number {
  if (amplitude <= 0) return 0
  return (rng() * 2 - 1) * amplitude
}

/** Format coordinate to 2 decimals for compact, stable SVG path output */
function n(val: number): string {
  return (Math.round(val * 100) / 100).toString()
}

interface Point {
  x: number
  y: number
}

/**
 * Build a smooth quadratic-interpolated hand-drawn segment between two points.
 */
function buildJitteredSegment(
  from: Point,
  to: Point,
  rng: () => number,
  jitter: number,
  segmentLength: number,
  includeMove = false
): string {
  const dx = to.x - from.x
  const dy = to.y - from.y
  const dist = Math.hypot(dx, dy)
  if (dist < 1) {
    return includeMove
      ? `M ${n(from.x)} ${n(from.y)} L ${n(to.x)} ${n(to.y)}`
      : `L ${n(to.x)} ${n(to.y)}`
  }

  // Unit perpendicular normal
  const nx = -dy / dist
  const ny = dx / dist
  const steps = Math.max(1, Math.min(18, Math.round(dist / Math.max(14, segmentLength))))

  const pts: Point[] = [from]
  for (let i = 1; i < steps; i++) {
    const t = i / steps
    // Taper gently at corners while keeping strong mid-span hand wobble
    const envelope = Math.sin(Math.PI * t)
    const offset = jitterVal(rng, jitter * (0.48 + 0.52 * envelope))
    const along = jitterVal(rng, jitter * 0.22)
    pts.push({
      x: from.x + dx * t + nx * offset + (dx / dist) * along,
      y: from.y + dy * t + ny * offset + (dy / dist) * along,
    })
  }
  pts.push(to)

  let d = includeMove ? `M ${n(pts[0].x)} ${n(pts[0].y)}` : ''
  if (pts.length === 2) {
    const midX = (pts[0].x + pts[1].x) / 2 + nx * jitterVal(rng, jitter * 0.72)
    const midY = (pts[0].y + pts[1].y) / 2 + ny * jitterVal(rng, jitter * 0.72)
    d += ` Q ${n(midX)} ${n(midY)} ${n(pts[1].x)} ${n(pts[1].y)}`
    return d
  }

  for (let i = 1; i < pts.length - 1; i++) {
    const curr = pts[i]
    const next = pts[i + 1]
    const midX = (curr.x + next.x) / 2
    const midY = (curr.y + next.y) / 2
    d += ` Q ${n(curr.x)} ${n(curr.y)} ${n(midX)} ${n(midY)}`
  }
  const last = pts[pts.length - 1]
  d += ` L ${n(last.x)} ${n(last.y)}`
  return d
}

export interface InkRectOptions {
  width: number
  height: number
  seed: InkSeed
  radius?: number
  inset?: number
  density?: InkDensity
  jitter?: number
  segmentLength?: number
  /** Fountain-pen start/end overshoot in px */
  overshoot?: number
  /** Return a cleanly closed path (Z) suitable for fill shapes without overshoot */
  closePath?: boolean
}

/**
 * Generates a deterministic hand-drawn rounded rectangle SVG path with
 * organic edge wobble and fountain-pen start/end overshoot.
 */
export function buildInkRectPath(options: InkRectOptions): string {
  const preset = INK_PRESETS[options.density ?? 'subtle']
  const maxSafeInset = Math.max(0.8, Math.min(options.width, options.height) * 0.22)
  const inset = Math.min(options.inset ?? 2.6, maxSafeInset)
  const w = Math.max(6, options.width - inset * 2)
  const h = Math.max(6, options.height - inset * 2)
  const x0 = inset
  const y0 = inset
  const x1 = inset + w
  const y1 = inset + h
  const r = Math.max(1, Math.min(options.radius ?? 6, w / 2 - 0.5, h / 2 - 0.5))

  // Scale jitter down slightly on very small boxes so strokes never collapse
  const sizeScale = Math.min(1, Math.min(w, h) / 26)
  const jitter = (options.jitter ?? preset.jitter) * (0.45 + 0.55 * sizeScale)
  const segLen = options.segmentLength ?? preset.segmentLength
  const overshoot = options.closePath
    ? 0
    : (options.overshoot ?? preset.overshoot) * (0.45 + 0.55 * sizeScale)

  const rng = createInkRng(`${options.seed}:rect`)
  const j = (scale = 0.5) => jitterVal(rng, jitter * scale)

  const horizSpan = w - 2 * r
  const vertSpan = h - 2 * r
  const hasHorizSpan = horizSpan >= 1.5
  const hasVertSpan = vertSpan >= 1.5

  const leadIn =
    !options.closePath && hasHorizSpan
      ? Math.min(overshoot * 0.45, Math.max(0, r * 0.45), horizSpan * 0.2)
      : 0

  const midX = (x0 + x1) / 2
  const midY = (y0 + y1) / 2

  const topStart: Point = hasHorizSpan
    ? { x: x0 + r - leadIn + j(0.28), y: y0 + j(0.34) }
    : { x: midX + j(0.2), y: y0 + j(0.28) }
  const topEnd: Point = hasHorizSpan
    ? { x: x1 - r + j(0.28), y: y0 + j(0.34) }
    : topStart

  const rightStart: Point = hasVertSpan
    ? { x: x1 + j(0.34), y: y0 + r + j(0.26) }
    : { x: x1 + j(0.28), y: midY + j(0.2) }
  const rightEnd: Point = hasVertSpan
    ? { x: x1 + j(0.34), y: y1 - r + j(0.26) }
    : rightStart

  const bottomStart: Point = hasHorizSpan
    ? { x: x1 - r + j(0.28), y: y1 + j(0.34) }
    : { x: midX + j(0.2), y: y1 + j(0.28) }
  const bottomEnd: Point = hasHorizSpan
    ? { x: x0 + r + j(0.28), y: y1 + j(0.34) }
    : bottomStart

  const leftStart: Point = hasVertSpan
    ? { x: x0 + j(0.34), y: y1 - r + j(0.26) }
    : { x: x0 + j(0.28), y: midY + j(0.2) }
  const leftEnd: Point = hasVertSpan
    ? { x: x0 + j(0.34), y: y0 + r + j(0.26) }
    : leftStart

  const parts: string[] = []
  // Top edge (or anchor point if width is near-circular)
  if (hasHorizSpan) {
    parts.push(buildJitteredSegment(topStart, topEnd, rng, jitter, segLen, true))
  } else {
    parts.push(`M ${n(topStart.x)} ${n(topStart.y)}`)
  }
  // Top-right corner
  parts.push(`Q ${n(x1 + j(0.32))} ${n(y0 + j(0.32))} ${n(rightStart.x)} ${n(rightStart.y)}`)
  // Right edge (skip when vertical span < 1.5px to prevent reverse kinks)
  if (hasVertSpan && rightEnd.y - rightStart.y >= 1.5) {
    parts.push(buildJitteredSegment(rightStart, rightEnd, rng, jitter, segLen, false))
  }
  // Bottom-right corner
  parts.push(`Q ${n(x1 + j(0.32))} ${n(y1 + j(0.32))} ${n(bottomStart.x)} ${n(bottomStart.y)}`)
  // Bottom edge
  if (hasHorizSpan && bottomStart.x - bottomEnd.x >= 1.5) {
    parts.push(buildJitteredSegment(bottomStart, bottomEnd, rng, jitter, segLen, false))
  }
  // Bottom-left corner
  parts.push(`Q ${n(x0 + j(0.32))} ${n(y1 + j(0.32))} ${n(leftStart.x)} ${n(leftStart.y)}`)
  // Left edge
  if (hasVertSpan && leftStart.y - leftEnd.y >= 1.5) {
    parts.push(buildJitteredSegment(leftStart, leftEnd, rng, jitter, segLen, false))
  }

  if (options.closePath) {
    parts.push(`Q ${n(x0 + j(0.32))} ${n(y0 + j(0.32))} ${n(topStart.x)} ${n(topStart.y)} Z`)
  } else {
    // Authentic fountain-pen close with subtle overshoot past the starting anchor
    const closeOvershoot = hasHorizSpan
      ? Math.min(overshoot * (0.65 + rng() * 0.5), Math.max(0.6, horizSpan * 0.16))
      : 0
    const closePoint: Point = {
      x: topStart.x + leadIn + closeOvershoot,
      y: topStart.y + j(0.4),
    }
    parts.push(`Q ${n(x0 + j(0.32))} ${n(y0 + j(0.32))} ${n(closePoint.x)} ${n(closePoint.y)}`)
  }

  return parts.join(' ').trim()
}

export interface InkDoubleRectResult {
  /** Primary crisp fountain-pen stroke */
  primary: string
  /** Secondary light over-stroke rendered around opacity 0.28–0.36 */
  secondary: string
}

/**
 * Generates a two-pass hand-drawn rounded rectangle (primary + light secondary
 * offset stroke) for authentic Looseleaf fountain-pen sketch depth.
 */
export function buildInkDoubleRectPath(options: InkRectOptions): InkDoubleRectResult {
  const preset = INK_PRESETS[options.density ?? 'subtle']
  const baseInset = options.inset ?? 2.75
  const baseJitter = options.jitter ?? preset.jitter
  const baseOvershoot = options.overshoot ?? preset.overshoot

  const primary = buildInkRectPath({
    ...options,
    inset: baseInset,
    jitter: baseJitter,
    overshoot: baseOvershoot,
  })

  const secondary = buildInkRectPath({
    ...options,
    seed: `${options.seed}:pass2`,
    inset: Math.max(1.2, baseInset - 0.35),
    jitter: baseJitter * 1.18,
    overshoot: baseOvershoot * 1.15,
    segmentLength: Math.max(16, (options.segmentLength ?? preset.segmentLength) * 0.9),
  })

  return { primary, secondary }
}

export interface InkLineOptions {
  length: number
  seed: InkSeed
  orientation?: 'horizontal' | 'vertical'
  /** Cross-axis center coordinate (default 3) */
  center?: number
  /** Start/end padding along main axis (default 1.5) */
  padding?: number
  density?: InkDensity
  jitter?: number
  segmentLength?: number
}

/**
 * Generates a deterministic hand-drawn horizontal or vertical divider path.
 */
export function buildInkLinePath(options: InkLineOptions): string {
  const preset = INK_PRESETS[options.density ?? 'subtle']
  const orientation = options.orientation ?? 'horizontal'
  const center = options.center ?? 3
  const padding = options.padding ?? 1.5
  const len = Math.max(6, options.length)
  const jitter = options.jitter ?? preset.jitter * 0.95
  const segLen = options.segmentLength ?? preset.segmentLength

  const rng = createInkRng(`${options.seed}:line:${orientation}`)

  const from: Point =
    orientation === 'horizontal'
      ? { x: padding, y: center + jitterVal(rng, jitter * 0.4) }
      : { x: center + jitterVal(rng, jitter * 0.4), y: padding }

  const to: Point =
    orientation === 'horizontal'
      ? { x: Math.max(padding + 2, len - padding), y: center + jitterVal(rng, jitter * 0.4) }
      : { x: center + jitterVal(rng, jitter * 0.4), y: Math.max(padding + 2, len - padding) }

  return buildJitteredSegment(from, to, rng, jitter, segLen, true).trim()
}

export interface InkUnderlineOptions {
  width: number
  height?: number
  seed: InkSeed
  density?: InkDensity
  jitter?: number
  /** Include a second lighter sketch underline pass (default true) */
  double?: boolean
}

export interface InkUnderlineResult {
  primary: string
  secondary: string
}

/**
 * Generates an expressive hand-drawn wavy / double-pass pen underline
 * for active tabs, headings, and focal callouts.
 */
export function buildInkUnderlinePath(options: InkUnderlineOptions): InkUnderlineResult {
  const preset = INK_PRESETS[options.density ?? 'crisp']
  const w = Math.max(12, options.width)
  const h = Math.max(6, options.height ?? 8)
  const jitter = options.jitter ?? preset.jitter * 0.85
  const rng = createInkRng(`${options.seed}:underline`)

  const padX = Math.min(2.5, w * 0.06)
  const baseY = h * 0.46
  const tilt = jitterVal(rng, Math.min(0.9, h * 0.14))

  const primary = buildJitteredSegment(
    { x: padX, y: baseY + tilt },
    { x: w - padX, y: baseY - tilt * 0.6 + jitterVal(rng, 0.5) },
    rng,
    jitter,
    Math.min(24, preset.segmentLength),
    true
  ).trim()

  const shouldDouble = options.double ?? true
  if (!shouldDouble) {
    return { primary, secondary: '' }
  }

  const rng2 = createInkRng(`${options.seed}:underline:2`)
  const y2 = Math.min(h - 1.5, baseY + 2.1)
  const secondary = buildJitteredSegment(
    { x: padX + 2 + rng2() * 2.5, y: y2 + jitterVal(rng2, 0.45) },
    { x: w - padX - 1.5 - rng2() * 3, y: y2 - 0.35 + jitterVal(rng2, 0.45) },
    rng2,
    jitter * 0.8,
    22,
    true
  ).trim()

  return { primary, secondary }
}

export interface InkMarkerSweepOptions {
  width: number
  height: number
  seed: InkSeed
  /** Horizontal padding in px (default 2) */
  paddingX?: number
  /** Vertical padding in px (default 2) */
  paddingY?: number
  /** Chisel-tip slant offset in px (default 3.5) */
  slant?: number
  jitter?: number
}

/**
 * Generates an irregular slanted highlighter / chisel-marker sweep polygon path
 * for active navigation items, tabs, status highlights, and keyword emphasis.
 */
export function buildInkMarkerSweepPath(options: InkMarkerSweepOptions): string {
  const w = Math.max(16, options.width)
  const h = Math.max(8, options.height)
  const padX = Math.min(options.paddingX ?? 2, w * 0.15)
  const padY = Math.min(options.paddingY ?? 2, h * 0.2)
  const slant = Math.min(options.slant ?? 3.5, w * 0.16)
  const jitter = options.jitter ?? 1.05
  const rng = createInkRng(`${options.seed}:marker`)

  const topY = padY + jitterVal(rng, 0.5)
  const botY = h - padY + jitterVal(rng, 0.5)

  const topLeft: Point = { x: padX + slant + jitterVal(rng, 0.8), y: topY }
  const topRight: Point = { x: w - padX + jitterVal(rng, 0.8), y: topY + jitterVal(rng, 0.7) }
  const botRight: Point = { x: w - padX - slant + jitterVal(rng, 0.8), y: botY }
  const botLeft: Point = { x: padX + jitterVal(rng, 0.8), y: botY + jitterVal(rng, 0.7) }

  const topEdge = buildJitteredSegment(topLeft, topRight, rng, jitter * 0.6, 26, true)
  const bottomEdge = buildJitteredSegment(botRight, botLeft, rng, jitter * 0.6, 26, false)

  return `${topEdge} L ${n(botRight.x)} ${n(botRight.y)} ${bottomEdge} Z`.trim()
}

export interface InkHatchOptions {
  width: number
  height: number
  seed: InkSeed
  /** Distance between diagonal hatch strokes in px (default 5.5) */
  spacing?: number
  /** Diagonal angle in degrees from horizontal (default 52) */
  angleDeg?: number
  /** Inset padding in px (default 1) */
  inset?: number
  jitter?: number
}

/**
 * Generates deterministic hand-drawn diagonal pen hatch strokes for
 * progress bar fills, stale sample overlays, and notebook corner accents.
 */
export function buildInkHatchPath(options: InkHatchOptions): string {
  const w = Math.max(4, options.width)
  const h = Math.max(3, options.height)
  const inset = Math.min(options.inset ?? 1, h * 0.25, w * 0.25)
  const spacing = Math.max(3, options.spacing ?? 5.5)
  const jitter = options.jitter ?? 0.65
  const angleRad = ((options.angleDeg ?? 52) * Math.PI) / 180
  const dx = h / Math.max(0.25, Math.tan(angleRad))

  const rng = createInkRng(`${options.seed}:hatch`)
  const segments: string[] = []

  const minX = inset
  const maxX = w - inset
  const minY = inset
  const maxY = h - inset

  for (let startX = minX - dx; startX < maxX + spacing; startX += spacing) {
    const jx1 = jitterVal(rng, jitter * 0.65)
    const jx2 = jitterVal(rng, jitter * 0.65)
    const x1 = startX + jx1
    const y1 = maxY
    const x2 = startX + dx + jx2
    const y2 = minY

    // Clip line segment to [minX, maxX] horizontally
    const clipped = clipHorizontal(x1, y1, x2, y2, minX, maxX)
    if (!clipped) continue

    const mx = (clipped.x1 + clipped.x2) / 2 + jitterVal(rng, jitter * 0.5)
    const my = (clipped.y1 + clipped.y2) / 2 + jitterVal(rng, jitter * 0.35)
    segments.push(
      `M ${n(clipped.x1)} ${n(clipped.y1)} Q ${n(mx)} ${n(my)} ${n(clipped.x2)} ${n(clipped.y2)}`
    )
  }

  return segments.join(' ')
}

function clipHorizontal(
  x1: number,
  y1: number,
  x2: number,
  y2: number,
  minX: number,
  maxX: number
): { x1: number; y1: number; x2: number; y2: number } | null {
  let ax = x1
  let ay = y1
  let bx = x2
  let by = y2

  if (Math.max(ax, bx) < minX || Math.min(ax, bx) > maxX) return null
  const spanX = bx - ax
  if (Math.abs(spanX) < 0.001) {
    if (ax < minX || ax > maxX) return null
    return { x1: ax, y1: ay, x2: bx, y2: by }
  }

  if (ax < minX) {
    const t = (minX - ax) / spanX
    ax = minX
    ay = ay + (by - ay) * t
  } else if (ax > maxX) {
    const t = (maxX - ax) / spanX
    ax = maxX
    ay = ay + (by - ay) * t
  }

  const spanX2 = bx - ax
  if (Math.abs(spanX2) >= 0.001) {
    if (bx > maxX) {
      const t = (maxX - ax) / spanX2
      bx = maxX
      by = ay + (by - ay) * t
    } else if (bx < minX) {
      const t = (minX - ax) / spanX2
      bx = minX
      by = ay + (by - ay) * t
    }
  }

  if (Math.hypot(bx - ax, by - ay) < 1.2) return null
  return { x1: ax, y1: ay, x2: bx, y2: by }
}

export interface InkHighlightOptions {
  width: number
  height?: number
  seed: InkSeed
  variant?: 'underline' | 'bar' | 'bracket-left' | 'bracket-top'
  jitter?: number
}

/**
 * Generates hand-drawn marker underlines, highlight bars, or status accent strokes.
 */
export function buildInkHighlightPath(options: InkHighlightOptions): string {
  const w = Math.max(6, options.width)
  const h = Math.max(4, options.height ?? 6)
  const variant = options.variant ?? 'underline'
  const jitter = options.jitter ?? 1.15
  const rng = createInkRng(`${options.seed}:hl:${variant}`)

  if (variant === 'underline') {
    const yLeft = h * 0.58 + jitterVal(rng, jitter * 0.45)
    const yRight = h * 0.5 + jitterVal(rng, jitter * 0.45)
    return buildJitteredSegment(
      { x: 1.5, y: yLeft },
      { x: w - 1.5, y: yRight },
      rng,
      jitter,
      24,
      true
    ).trim()
  }

  if (variant === 'bracket-left') {
    const x = Math.max(2, w * 0.5)
    return buildJitteredSegment(
      { x: x + jitterVal(rng, jitter * 0.35), y: 2 },
      { x: x + jitterVal(rng, jitter * 0.35), y: Math.max(6, h - 2) },
      rng,
      jitter * 0.65,
      28,
      true
    ).trim()
  }

  if (variant === 'bracket-top') {
    const y = Math.max(2, h * 0.5)
    return buildJitteredSegment(
      { x: 2, y: y + jitterVal(rng, jitter * 0.35) },
      { x: Math.max(6, w - 2), y: y + jitterVal(rng, jitter * 0.35) },
      rng,
      jitter * 0.65,
      32,
      true
    ).trim()
  }

  // Soft highlighter sweep polygon ('bar')
  return buildInkMarkerSweepPath({
    width: w,
    height: h,
    seed: `${options.seed}:hl:bar`,
    paddingX: 1.5,
    paddingY: 1.2,
    slant: Math.min(2.8, w * 0.12),
    jitter,
  })
}

export interface InkPillOptions {
  width: number
  height: number
  seed: InkSeed
  inset?: number
  jitter?: number
}

function resolvePillGeometry(options: InkPillOptions) {
  const inset = options.inset ?? 1.4
  const innerH = Math.max(6, options.height - inset * 2)
  const isCompactTag = options.height <= 26
  const radius = isCompactTag
    ? Math.min(5, Math.max(2.5, innerH * 0.32))
    : Math.max(3, Math.min(innerH * 0.42, 12))
  const jitter = isCompactTag
    ? Math.min(options.jitter ?? 0.5, 0.55)
    : (options.jitter ?? 0.85)
  const overshoot = isCompactTag ? 0.8 : 1.2
  return { inset, radius, jitter, overshoot }
}

/**
 * Generates a compact hand-drawn pill/tag outline for InkBadge, Badge, and Switch tracks.
 */
export function buildInkPillPath(options: InkPillOptions): string {
  const { inset, radius, jitter, overshoot } = resolvePillGeometry(options)
  return buildInkRectPath({
    width: options.width,
    height: options.height,
    seed: `${options.seed}:pill`,
    radius,
    inset,
    density: 'subtle',
    jitter,
    overshoot,
    segmentLength: 20,
  })
}

/**
 * Generates a cleanly closed hand-drawn pill fill path matching buildInkPillPath,
 * so tag background washes stay snugly inside the rounded corners without protruding.
 */
export function buildInkPillFillPath(options: InkPillOptions): string {
  const { inset, radius, jitter } = resolvePillGeometry(options)
  return buildInkRectPath({
    width: options.width,
    height: options.height,
    seed: `${options.seed}:pill`,
    radius,
    inset: Math.min(inset + 0.35, Math.max(1, Math.min(options.width, options.height) * 0.2)),
    density: 'subtle',
    jitter: jitter * 0.85,
    overshoot: 0,
    segmentLength: 20,
    closePath: true,
  })
}
