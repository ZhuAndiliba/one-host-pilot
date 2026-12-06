<script setup lang="ts">
import { ref, watch, onMounted, onUnmounted } from 'vue'
import { useData } from 'vitepress'
import { addTicker, observeActive, prefersReducedMotion } from './useTicker'

const { isDark } = useData()

const rootRef = ref<HTMLElement | null>(null)
const canvasRef = ref<HTMLCanvasElement | null>(null)
const webglReady = ref(false)

const VERT_SRC = `
attribute vec2 a_pos;
void main() {
  gl_Position = vec4(a_pos, 0.0, 1.0);
}
`

const FRAG_SRC = `
#ifdef GL_FRAGMENT_PRECISION_HIGH
precision highp float;
#else
precision mediump float;
#endif

uniform vec2 u_res;
uniform float u_time;
uniform float u_dark;

float ign(vec2 p) {
  return fract(52.9829189 * fract(dot(p, vec2(0.06711056, 0.00583715))));
}

void main() {
  vec2 uv = gl_FragCoord.xy / max(u_res, vec2(1.0));
  float aspect = u_res.x / max(u_res.y, 1.0);
  float t = u_time;

  // Aspect-normalized coordinates anchored to top-center
  vec2 p = vec2((uv.x - 0.5) * min(aspect, 2.2), uv.y - 1.0);

  // 1. Soft top aurora dome with slow horizontal drift
  vec2 domeCenter = vec2(0.065 * sin(t * 0.21), 0.06);
  vec2 dDome = (p - domeCenter) * vec2(0.84, 1.48);
  float dome = exp(-dot(dDome, dDome) * 2.45);
  float domeCore = exp(-dot(dDome * vec2(1.38, 1.85), dDome * vec2(1.38, 1.85)) * 3.7);

  // 2. Subtle fanning engineering light beams from above top-center
  vec2 beamOrigin = vec2(0.045 * cos(t * 0.16), 0.24);
  vec2 bd = p - beamOrigin;
  float r = length(bd);
  float theta = atan(bd.x, max(-bd.y, 0.001));

  float wA = max(0.5 + 0.5 * cos(theta * 5.2 - t * 0.22 + 0.34 * sin(r * 2.3 - t * 0.14)), 0.0001);
  float wB = max(0.5 + 0.5 * cos(theta * 8.4 + t * 0.17 - 0.26 * cos(r * 1.9 + t * 0.11)), 0.0001);
  float wC = max(0.5 + 0.5 * cos(theta * 3.1 + t * 0.12 + 0.85), 0.0001);

  float fanPattern = pow(wA, 3.6) * 0.52 + pow(wB, 5.2) * 0.28 + pow(wC, 2.6) * 0.20;
  float radialFade = exp(-r * 1.42) * smoothstep(0.04, 0.22, r);
  float angularMask = exp(-theta * theta * 1.5);
  float vertFade = smoothstep(0.06, 0.88, uv.y);
  float beams = fanPattern * radialFade * angularMask * vertFade;

  // 3. Soft cool-silver aurora ribbon across upper third
  float ribbonY = 0.74
    + 0.052 * sin(uv.x * 3.3 + t * 0.24)
    + 0.026 * cos(uv.x * 6.0 - t * 0.18);
  float dy = uv.y - ribbonY;
  float horizEnv = smoothstep(0.0, 0.28, uv.x) * smoothstep(1.0, 0.72, uv.x);
  float ribbon = exp(-dy * dy * 23.0) * horizEnv * (0.78 + 0.22 * sin(uv.x * 4.4 - t * 0.19));

  // Balanced peripheral slate breath
  vec2 sideL = vec2((uv.x - 0.24) * min(aspect, 2.0), (uv.y - 0.82) * 1.6);
  vec2 sideR = vec2((uv.x - 0.76) * min(aspect, 2.0), (uv.y - 0.78) * 1.6);
  float slateMist = (
    exp(-dot(sideL, sideL) * 3.9) * (0.86 + 0.14 * sin(t * 0.27)) +
    exp(-dot(sideR, sideR) * 3.9) * (0.86 + 0.14 * cos(t * 0.22))
  ) * 0.52;

  // Dark mode (#111113): understated cool-silver / Geist-blue (#52a8ff / #9ecbff) + soft slate
  vec3 darkBase = vec3(0.0667, 0.0667, 0.0745);
  vec3 darkSlate = vec3(0.135, 0.172, 0.238);
  vec3 geistBlue = vec3(0.3216, 0.6588, 1.0);
  vec3 coolSilver = vec3(0.6196, 0.7961, 1.0);

  vec3 darkCol = darkBase;
  darkCol = mix(darkCol, darkSlate, clamp(dome * 0.38 + slateMist * 0.26, 0.0, 0.50));
  darkCol += geistBlue * (domeCore * 0.072 + beams * 0.105 + ribbon * 0.040);
  darkCol += coolSilver * (beams * 0.064 + ribbon * 0.036);

  // Light mode (#ffffff): crisp airy cool-blue / slate tint preserving text contrast
  vec3 lightBase = vec3(1.0, 1.0, 1.0);
  vec3 lightSlate = vec3(0.928, 0.948, 0.980);
  vec3 lightBlue = vec3(0.858, 0.922, 0.996);
  vec3 lightSilver = vec3(0.896, 0.940, 0.992);

  vec3 lightCol = lightBase;
  lightCol = mix(lightCol, lightSlate, clamp(dome * 0.54 + slateMist * 0.34, 0.0, 0.62));
  lightCol = mix(lightCol, lightBlue, clamp(domeCore * 0.30 + beams * 0.42, 0.0, 0.46));
  lightCol = mix(lightCol, lightSilver, clamp(ribbon * 0.34, 0.0, 0.34));

  vec3 col = mix(lightCol, darkCol, u_dark);

  // Screen-space dither to prevent 8-bit banding
  float n = ign(gl_FragCoord.xy);
  col += (n - 0.5) / 255.0;

  gl_FragColor = vec4(clamp(col, 0.0, 1.0), 1.0);
}
`

let gl: WebGLRenderingContext | null = null
let program: WebGLProgram | null = null
let vertShader: WebGLShader | null = null
let fragShader: WebGLShader | null = null
let vertexBuffer: WebGLBuffer | null = null
let uResLoc: WebGLUniformLocation | null = null
let uTimeLoc: WebGLUniformLocation | null = null
let uDarkLoc: WebGLUniformLocation | null = null

let stopTicker: (() => void) | null = null
let stopActive: (() => void) | null = null
let resizeObserver: ResizeObserver | null = null
let removeWindowResize: (() => void) | null = null
let removeContextLost: (() => void) | null = null
let removeMotionListener: (() => void) | null = null

let isVisible = false
let isReduced = false
let contextLost = false
let elapsedTime = 2.8
let lastFrameMs = 0

function compileShader(
  ctx: WebGLRenderingContext,
  type: number,
  source: string,
): WebGLShader | null {
  const shader = ctx.createShader(type)
  if (!shader) return null
  ctx.shaderSource(shader, source)
  ctx.compileShader(shader)
  if (!ctx.getShaderParameter(shader, ctx.COMPILE_STATUS)) {
    ctx.deleteShader(shader)
    return null
  }
  return shader
}

function resizeCanvas(): boolean {
  const canvas = canvasRef.value
  const root = rootRef.value
  if (!canvas || !root || !gl || contextLost) return false

  const rect = root.getBoundingClientRect()
  if (rect.width <= 0 || rect.height <= 0) return false

  // 0.5x canvas resolution scaled to 100% for smooth, ultra-low GPU cost
  const maxDim = 1280
  let w = Math.max(1, Math.round(rect.width * 0.5))
  let h = Math.max(1, Math.round(rect.height * 0.5))
  if (w > maxDim) {
    const scale = maxDim / w
    w = maxDim
    h = Math.max(1, Math.round(h * scale))
  }

  if (canvas.width !== w || canvas.height !== h) {
    canvas.width = w
    canvas.height = h
    gl.viewport(0, 0, w, h)
    return true
  }
  return false
}

function renderFrame(): void {
  const canvas = canvasRef.value
  if (!gl || !program || !canvas || contextLost) return
  if (canvas.width === 0 || canvas.height === 0) return

  gl.useProgram(program)
  if (uResLoc) gl.uniform2f(uResLoc, canvas.width, canvas.height)
  if (uTimeLoc) gl.uniform1f(uTimeLoc, elapsedTime)
  if (uDarkLoc) gl.uniform1f(uDarkLoc, isDark.value ? 1.0 : 0.0)
  gl.drawArrays(gl.TRIANGLES, 0, 3)
}

function syncLoop(): void {
  if (!gl || contextLost) {
    if (stopTicker) {
      stopTicker()
      stopTicker = null
    }
    return
  }

  if (isReduced || !isVisible) {
    if (stopTicker) {
      stopTicker()
      stopTicker = null
    }
    lastFrameMs = 0
    return
  }

  if (!stopTicker) {
    lastFrameMs = 0
    stopTicker = addTicker((now) => {
      if (!gl || contextLost || !isVisible || isReduced) {
        stopTicker = null
        return false
      }
      if (lastFrameMs > 0) {
        const dt = Math.min((now - lastFrameMs) * 0.001, 0.1)
        elapsedTime += dt
      }
      lastFrameMs = now
      renderFrame()
      return true
    })
  }
}

function initWebGL(): boolean {
  const canvas = canvasRef.value
  if (!canvas) return false

  const ctx =
    (canvas.getContext('webgl', {
      alpha: false,
      antialias: false,
      depth: false,
      stencil: false,
      preserveDrawingBuffer: false,
      powerPreference: 'low-power',
    }) as WebGLRenderingContext | null) ||
    (canvas.getContext('experimental-webgl', {
      alpha: false,
      antialias: false,
      depth: false,
      stencil: false,
    }) as WebGLRenderingContext | null)

  if (!ctx) return false

  const vs = compileShader(ctx, ctx.VERTEX_SHADER, VERT_SRC)
  const fs = compileShader(ctx, ctx.FRAGMENT_SHADER, FRAG_SRC)
  if (!vs || !fs) {
    if (vs) ctx.deleteShader(vs)
    if (fs) ctx.deleteShader(fs)
    return false
  }

  const prog = ctx.createProgram()
  if (!prog) {
    ctx.deleteShader(vs)
    ctx.deleteShader(fs)
    return false
  }

  ctx.attachShader(prog, vs)
  ctx.attachShader(prog, fs)
  ctx.linkProgram(prog)
  if (!ctx.getProgramParameter(prog, ctx.LINK_STATUS)) {
    ctx.deleteProgram(prog)
    ctx.deleteShader(vs)
    ctx.deleteShader(fs)
    return false
  }

  const buf = ctx.createBuffer()
  if (!buf) {
    ctx.deleteProgram(prog)
    ctx.deleteShader(vs)
    ctx.deleteShader(fs)
    return false
  }

  // Single full-screen triangle covering clip space [-1, 1]
  ctx.bindBuffer(ctx.ARRAY_BUFFER, buf)
  ctx.bufferData(ctx.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), ctx.STATIC_DRAW)

  const posLoc = ctx.getAttribLocation(prog, 'a_pos')
  if (posLoc < 0) {
    ctx.deleteBuffer(buf)
    ctx.deleteProgram(prog)
    ctx.deleteShader(vs)
    ctx.deleteShader(fs)
    return false
  }

  ctx.enableVertexAttribArray(posLoc)
  ctx.vertexAttribPointer(posLoc, 2, ctx.FLOAT, false, 0, 0)

  gl = ctx
  program = prog
  vertShader = vs
  fragShader = fs
  vertexBuffer = buf
  uResLoc = ctx.getUniformLocation(prog, 'u_res')
  uTimeLoc = ctx.getUniformLocation(prog, 'u_time')
  uDarkLoc = ctx.getUniformLocation(prog, 'u_dark')

  const onContextLost = (ev: Event) => {
    ev.preventDefault()
    contextLost = true
    webglReady.value = false
    syncLoop()
  }
  canvas.addEventListener('webglcontextlost', onContextLost, false)
  removeContextLost = () => {
    canvas.removeEventListener('webglcontextlost', onContextLost, false)
  }

  return true
}

function cleanupWebGL(): void {
  if (stopTicker) {
    stopTicker()
    stopTicker = null
  }
  if (stopActive) {
    stopActive()
    stopActive = null
  }
  if (resizeObserver) {
    resizeObserver.disconnect()
    resizeObserver = null
  }
  if (removeWindowResize) {
    removeWindowResize()
    removeWindowResize = null
  }
  if (removeContextLost) {
    removeContextLost()
    removeContextLost = null
  }
  if (removeMotionListener) {
    removeMotionListener()
    removeMotionListener = null
  }

  if (gl) {
    if (vertexBuffer) gl.deleteBuffer(vertexBuffer)
    if (program) gl.deleteProgram(program)
    if (vertShader) gl.deleteShader(vertShader)
    if (fragShader) gl.deleteShader(fragShader)
  }

  gl = null
  program = null
  vertShader = null
  fragShader = null
  vertexBuffer = null
  uResLoc = null
  uTimeLoc = null
  uDarkLoc = null
}

watch(isDark, () => {
  if (gl && !contextLost) {
    renderFrame()
  }
})

onMounted(() => {
  isReduced = prefersReducedMotion()

  if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    const onMotionChange = (ev: MediaQueryListEvent) => {
      isReduced = ev.matches
      syncLoop()
      if (isReduced && gl && !contextLost) {
        renderFrame()
      }
    }
    if (typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', onMotionChange)
      removeMotionListener = () => mq.removeEventListener('change', onMotionChange)
    }
  }

  if (!initWebGL()) {
    webglReady.value = false
    return
  }

  resizeCanvas()
  renderFrame()
  webglReady.value = true

  const onResize = () => {
    if (resizeCanvas()) {
      renderFrame()
    }
  }

  if (typeof ResizeObserver !== 'undefined' && rootRef.value) {
    resizeObserver = new ResizeObserver(onResize)
    resizeObserver.observe(rootRef.value)
  } else if (typeof window !== 'undefined') {
    window.addEventListener('resize', onResize, { passive: true })
    removeWindowResize = () => window.removeEventListener('resize', onResize)
  }

  if (rootRef.value) {
    stopActive = observeActive(rootRef.value, (active) => {
      isVisible = active
      if (active && gl && !contextLost) {
        resizeCanvas()
        renderFrame()
      }
      syncLoop()
    })
  }
})

onUnmounted(() => {
  cleanupWebGL()
})
</script>

<template>
  <div ref="rootRef" class="lp-hero-bg" aria-hidden="true">
    <canvas
      ref="canvasRef"
      class="lp-hero-canvas"
      :class="{ ready: webglReady }"
    />
    <div class="lp-hero-grid" />
  </div>
</template>

<style scoped>
.lp-hero-bg {
  position: absolute;
  inset: 0;
  pointer-events: none;
  overflow: hidden;
  z-index: 0;
}

.lp-hero-canvas {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  display: block;
  opacity: 0;
  transition: opacity 0.45s ease;
  mask-image: linear-gradient(to bottom, #000 0%, #000 58%, transparent 100%);
  -webkit-mask-image: linear-gradient(to bottom, #000 0%, #000 58%, transparent 100%);
}

.lp-hero-canvas.ready {
  opacity: 1;
}

.lp-hero-grid {
  position: absolute;
  inset: 0;
  background-image:
    linear-gradient(to right, var(--lp-grid-line) 1px, transparent 1px),
    linear-gradient(to bottom, var(--lp-grid-line) 1px, transparent 1px);
  background-size: 48px 48px;
  mask-image: linear-gradient(to bottom, #000 0%, #000 62%, transparent 100%);
  -webkit-mask-image: linear-gradient(to bottom, #000 0%, #000 62%, transparent 100%);
}

@media (prefers-reduced-motion: reduce) {
  .lp-hero-canvas {
    transition: none;
  }
}
</style>
