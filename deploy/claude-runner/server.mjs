import crypto from 'node:crypto';
import fs from 'node:fs';
import fsp from 'node:fs/promises';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { spawn, spawnSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

import {
  handleOpenAIBridgeCountTokens,
  handleOpenAIBridgeMessages,
} from './openai-bridge.mjs';

const RUN_ID_RE = /^[a-zA-Z0-9_-]{1,128}$/;
const CLI_SESSION_ID_RE = /^[a-zA-Z0-9_-]{8,128}$/;
const BRIDGE_ID_RE = /^[a-f0-9]{48}$/;
const VALID_EFFORTS = new Set(['low', 'medium', 'high', 'xhigh', 'max']);
const VALID_API_FORMATS = new Set(['anthropic', 'openai']);
const MAX_BODY_BYTES = 4 * 1024 * 1024;
const MAX_STDERR_BYTES = 16 * 1024;

function isLoopbackRemoteAddress(addr) {
  return addr === '127.0.0.1' || addr === '::1' || addr === '::ffff:127.0.0.1';
}

function sha256(val) {
  return crypto.createHash('sha256').update(String(val), 'utf8').digest();
}

function timingSafeSecretEqual(expected, actual) {
  if (!expected || !actual) return false;
  return crypto.timingSafeEqual(sha256(expected), sha256(actual));
}

function redactSecrets(text, secrets) {
  let out = String(text ?? '');
  for (const s of secrets) {
    if (typeof s === 'string' && s.length >= 6) {
      out = out.split(s).join('[REDACTED]');
    }
  }
  return out;
}

function writeJson(res, status, body) {
  if (res.writableEnded || res.destroyed) return;
  const payload = JSON.stringify(body);
  res.writeHead(status, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(payload),
    'Cache-Control': 'no-store',
  });
  res.end(payload);
}

function readJsonBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let total = 0;
    req.on('data', (chunk) => {
      total += chunk.length;
      if (total > MAX_BODY_BYTES) {
        reject(Object.assign(new Error('request body too large'), { statusCode: 413 }));
        req.destroy();
        return;
      }
      chunks.push(chunk);
    });
    req.on('end', () => {
      const raw = Buffer.concat(chunks).toString('utf8').trim();
      if (!raw) {
        resolve({});
        return;
      }
      try {
        resolve(JSON.parse(raw));
      } catch {
        reject(Object.assign(new Error('invalid json body'), { statusCode: 400 }));
      }
    });
    req.on('error', (err) => reject(err));
  });
}

function detectCliVersion(claudeBin) {
  try {
    const res = spawnSync(claudeBin, ['--version'], {
      encoding: 'utf8',
      timeout: 5000,
    });
    if (res.status === 0 && res.stdout) {
      const firstLine = res.stdout.split(/\r?\n/).map((l) => l.trim()).find(Boolean);
      if (firstLine) return firstLine;
    }
  } catch {
    // ignore; caller sees empty string and may retry next /health
  }
  return '';
}

function buildSanitizedChildEnv({ baseEnv, claudeHome, baseUrl, apiKey, authHeaderMode, thinkingEffort }) {
  const env = { ...baseEnv };
  // Strip control-plane secrets and conflicting Anthropic auth vars before spawning.
  delete env.OHP_CLAUDE_RUNNER_SECRET;
  delete env.OHP_ADMIN_KEY;
  delete env.OHP_SECRET_KEY;
  delete env.OHP_DATABASE_URL;
  delete env.POSTGRES_PASSWORD;
  delete env.ANTHROPIC_API_KEY;
  delete env.ANTHROPIC_AUTH_TOKEN;
  delete env.MAX_THINKING_TOKENS;

  if (claudeHome) {
    env.HOME = claudeHome;
  }
  env.ANTHROPIC_BASE_URL = baseUrl;
  env.CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC = '1';

  if (authHeaderMode === 'bearer') {
    env.ANTHROPIC_AUTH_TOKEN = apiKey;
  } else {
    env.ANTHROPIC_API_KEY = apiKey;
  }

  if (thinkingEffort === 'off') {
    env.MAX_THINKING_TOKENS = '0';
  }
  return env;
}

export function createRunnerServer(options = {}) {
  const runnerSecret = String(options.runnerSecret ?? process.env.OHP_CLAUDE_RUNNER_SECRET ?? '').trim();
  const claudeBin = String(options.claudeBin ?? process.env.CLAUDE_BIN ?? 'claude').trim() || 'claude';
  const claudeWorkdir = String(options.claudeWorkdir ?? process.env.CLAUDE_WORKDIR ?? '/workspace').trim() || '/workspace';
  const claudeHome = String(options.claudeHome ?? process.env.HOME ?? '/home/claude').trim() || '/home/claude';
  const tmpDir = String(options.tmpDir ?? os.tmpdir()).trim() || os.tmpdir();
  const killGraceMs = Number.isFinite(options.killGraceMs) ? options.killGraceMs : 2000;

  let cachedCliVersion = '';
  const activeRuns = new Map();
  const activeBridges = new Map();

  function terminateRun(runId) {
    const entry = activeRuns.get(runId);
    if (!entry) return false;
    entry.cancelled = true;
    const child = entry.child;
    if (!child || child.exitCode !== null || child.signalCode !== null) {
      return true;
    }
    try {
      child.kill('SIGTERM');
    } catch {
      // ignore ESRCH
    }
    if (!entry.killTimer) {
      entry.killTimer = setTimeout(() => {
        if (child.exitCode === null && child.signalCode === null) {
          try {
            child.kill('SIGKILL');
          } catch {
            // ignore
          }
        }
      }, killGraceMs);
      if (typeof entry.killTimer.unref === 'function') {
        entry.killTimer.unref();
      }
    }
    return true;
  }

  async function handleStartRun(req, res, { defaultPrompt = '' } = {}) {
    let body;
    try {
      body = await readJsonBody(req);
    } catch (err) {
      writeJson(res, err.statusCode || 400, { ok: false, error: err.message || 'bad request' });
      return;
    }

    const runId = typeof body.runId === 'string' ? body.runId.trim() : '';
    const rawPrompt = typeof body.prompt === 'string' ? body.prompt : '';
    const prompt = rawPrompt.trim() ? rawPrompt : defaultPrompt;
    const cliSessionId = typeof body.cliSessionId === 'string' ? body.cliSessionId.trim() : '';
    const model = typeof body.model === 'string' ? body.model.trim() : '';
    const thinkingEffort = typeof body.thinkingEffort === 'string' ? body.thinkingEffort.trim().toLowerCase() : 'medium';
    const baseUrl = typeof body.baseUrl === 'string' ? body.baseUrl.trim() : '';
    const apiKey = typeof body.apiKey === 'string' ? body.apiKey.trim() : '';
    const authHeaderMode = body.authHeaderMode === 'bearer' ? 'bearer' : 'x-api-key';
    const apiFormat = typeof body.apiFormat === 'string' && body.apiFormat.trim()
      ? body.apiFormat.trim().toLowerCase()
      : 'anthropic';
    const appendSystemPrompt = typeof body.appendSystemPrompt === 'string' ? body.appendSystemPrompt : '';
    const maxTurns = Number.isInteger(body.maxTurns) && body.maxTurns > 0 ? body.maxTurns : 0;
    const mcpUrl = typeof body.mcpUrl === 'string' ? body.mcpUrl.trim() : '';
    const mcpRunToken = typeof body.mcpRunToken === 'string' ? body.mcpRunToken.trim() : '';

    if (!RUN_ID_RE.test(runId)) {
      writeJson(res, 400, { ok: false, error: 'invalid_run_id' });
      return;
    }
    if (!prompt.trim()) {
      writeJson(res, 400, { ok: false, error: 'prompt_required' });
      return;
    }
    if (!baseUrl || !apiKey) {
      writeJson(res, 400, { ok: false, error: 'base_url_and_api_key_required' });
      return;
    }
    if (!VALID_API_FORMATS.has(apiFormat)) {
      writeJson(res, 400, { ok: false, error: 'invalid_api_format' });
      return;
    }
    if (cliSessionId && !CLI_SESSION_ID_RE.test(cliSessionId)) {
      writeJson(res, 400, { ok: false, error: 'invalid_cli_session_id' });
      return;
    }
    if (activeRuns.has(runId)) {
      writeJson(res, 409, { ok: false, error: 'run_already_active' });
      return;
    }

    const secretsToRedact = [apiKey, mcpRunToken, runnerSecret].filter(Boolean);
    let mcpFilePath = '';
    let bridgeId = '';

    try {
      await fsp.mkdir(claudeWorkdir, { recursive: true });
      await fsp.mkdir(path.join(claudeHome, '.claude'), { recursive: true });

      const args = [
        '-p',
        '--output-format', 'stream-json',
        '--verbose',
        '--include-partial-messages',
        '--strict-mcp-config',
        '--tools', '',
        '--permission-mode', 'dontAsk',
      ];

      if (mcpUrl) {
        mcpFilePath = path.join(tmpDir, `mcp-${runId}.json`);
        const serverDef = {
          type: 'http',
          url: mcpUrl,
        };
        if (mcpRunToken) {
          serverDef.headers = { 'X-OHP-Run-Token': mcpRunToken };
        }
        await fsp.writeFile(
          mcpFilePath,
          JSON.stringify({ mcpServers: { ohp: serverDef } }),
          { mode: 0o600 }
        );
        args.push('--mcp-config', mcpFilePath, '--allowedTools', 'mcp__ohp__*');
      }

      if (cliSessionId) {
        args.push('--resume', cliSessionId);
      }
      if (model) {
        args.push('--model', model);
      }
      if (thinkingEffort !== 'off' && VALID_EFFORTS.has(thinkingEffort)) {
        // Explicit summarized display ensures Claude Code CLI 2.1.x streams visible
        // thinking_delta summaries in non-interactive -p stream-json mode instead of empty updates/omitted blocks.
        args.push('--effort', thinkingEffort, '--thinking-display', 'summarized');
      }
      if (appendSystemPrompt.trim()) {
        args.push('--append-system-prompt', appendSystemPrompt);
      }
      if (maxTurns > 0) {
        args.push('--max-turns', String(maxTurns));
      }

      // Terminate CLI option parsing so prompts starting with '-' or '/compact' are never misparsed as flags.
      args.push('--', prompt);

      let effectiveBaseUrl = baseUrl;
      let effectiveApiKey = apiKey;
      let effectiveAuthMode = authHeaderMode;

      if (apiFormat === 'openai') {
        bridgeId = crypto.randomBytes(24).toString('hex');
        activeBridges.set(bridgeId, {
          upstreamBaseUrl: baseUrl,
          apiKey,
          authHeaderMode,
          thinkingEffort,
        });
        const addr = server.address();
        const boundPort = (addr && typeof addr === 'object' && addr.port)
          ? addr.port
          : Number(process.env.PORT || 18095);
        effectiveBaseUrl = `http://127.0.0.1:${boundPort}/internal/openai-bridge/${bridgeId}`;
        effectiveApiKey = 'ohp-local-openai-bridge';
        effectiveAuthMode = 'x-api-key';
      }

      const childEnv = buildSanitizedChildEnv({
        baseEnv: process.env,
        claudeHome,
        baseUrl: effectiveBaseUrl,
        apiKey: effectiveApiKey,
        authHeaderMode: effectiveAuthMode,
        thinkingEffort,
      });

      res.writeHead(200, {
        'Content-Type': 'application/x-ndjson; charset=utf-8',
        'Cache-Control': 'no-cache, no-transform',
        'X-Accel-Buffering': 'no',
      });
      res.flushHeaders();

      const child = spawn(claudeBin, args, {
        cwd: claudeWorkdir,
        env: childEnv,
        stdio: ['ignore', 'pipe', 'pipe'],
      });

      const entry = { child, cancelled: false, killTimer: null };
      activeRuns.set(runId, entry);

      let stdoutBuf = '';
      let stderrBuf = '';
      let sawResultLine = false;
      let finished = false;

      const cleanup = async () => {
        if (finished) return;
        finished = true;
        if (entry.killTimer) {
          clearTimeout(entry.killTimer);
          entry.killTimer = null;
        }
        activeRuns.delete(runId);
        if (bridgeId) {
          activeBridges.delete(bridgeId);
          bridgeId = '';
        }
        if (mcpFilePath) {
          try {
            await fsp.unlink(mcpFilePath);
          } catch {
            // ignore ENOENT
          }
        }
      };

      const emitLine = (rawLine) => {
        const trimmed = rawLine.trim();
        if (!trimmed) return true;
        const safeLine = redactSecrets(trimmed, secretsToRedact);
        try {
          const parsed = JSON.parse(safeLine);
          if (parsed && parsed.type === 'result') {
            sawResultLine = true;
          }
        } catch {
          // forward non-JSON stdout line safely if any
        }
        if (res.writableEnded || res.destroyed) return false;
        return res.write(safeLine + '\n');
      };

      res.on('close', () => {
        if (!res.writableEnded) {
          terminateRun(runId);
        }
      });

      child.stdout.setEncoding('utf8');
      child.stdout.on('data', (chunk) => {
        stdoutBuf += chunk;
        let idx;
        while ((idx = stdoutBuf.indexOf('\n')) !== -1) {
          const line = stdoutBuf.slice(0, idx);
          stdoutBuf = stdoutBuf.slice(idx + 1);
          const ok = emitLine(line);
          if (!ok && !res.writableEnded && !res.destroyed) {
            child.stdout.pause();
            res.once('drain', () => {
              if (!child.stdout.destroyed) child.stdout.resume();
            });
            break;
          }
        }
      });

      child.stderr.setEncoding('utf8');
      child.stderr.on('data', (chunk) => {
        if (stderrBuf.length < MAX_STDERR_BYTES) {
          stderrBuf += chunk.slice(0, MAX_STDERR_BYTES - stderrBuf.length);
        }
      });

      await new Promise((resolve) => {
        child.on('error', async (err) => {
          const msg = redactSecrets(err?.message || 'failed to spawn claude process', secretsToRedact);
          if (!sawResultLine && !entry.cancelled && !res.writableEnded && !res.destroyed) {
            res.write(JSON.stringify({ type: 'runner_error', message: msg }) + '\n');
          }
          await cleanup();
          if (!res.writableEnded && !res.destroyed) res.end();
          resolve();
        });

        child.on('close', async (code, signal) => {
          if (stdoutBuf.trim()) {
            emitLine(stdoutBuf);
            stdoutBuf = '';
          }
          if (!sawResultLine && !entry.cancelled && (code !== 0 || signal) && !res.writableEnded && !res.destroyed) {
            const safeStderr = redactSecrets(stderrBuf.trim(), secretsToRedact);
            const fallbackMsg = safeStderr || `claude process exited with code=${code ?? 'null'} signal=${signal ?? 'none'}`;
            res.write(JSON.stringify({ type: 'runner_error', message: fallbackMsg }) + '\n');
          }
          await cleanup();
          if (!res.writableEnded && !res.destroyed) res.end();
          resolve();
        });
      });
    } catch (err) {
      if (bridgeId) {
        activeBridges.delete(bridgeId);
        bridgeId = '';
      }
      if (mcpFilePath) {
        try {
          await fsp.unlink(mcpFilePath);
        } catch {
          // ignore
        }
      }
      const msg = redactSecrets(err?.message || 'internal runner error', secretsToRedact);
      if (!res.headersSent) {
        writeJson(res, 500, { ok: false, error: msg });
      } else if (!res.writableEnded && !res.destroyed) {
        res.write(JSON.stringify({ type: 'runner_error', message: msg }) + '\n');
        res.end();
      }
    }
  }

  async function handleDeleteSession(cliSessionId, res) {
    if (!CLI_SESSION_ID_RE.test(cliSessionId)) {
      writeJson(res, 400, { ok: false, error: 'invalid_session_id' });
      return;
    }
    const projectsRoot = path.resolve(claudeHome, '.claude', 'projects');
    let removed = 0;
    try {
      const entries = await fsp.readdir(projectsRoot, { withFileTypes: true });
      for (const entry of entries) {
        if (!entry.isDirectory()) continue;
        const candidate = path.resolve(projectsRoot, entry.name, `${cliSessionId}.jsonl`);
        if (!candidate.startsWith(projectsRoot + path.sep)) continue;
        try {
          const stat = await fsp.lstat(candidate);
          if (stat.isFile()) {
            await fsp.unlink(candidate);
            removed++;
          }
        } catch {
          // ignore missing file
        }
      }
    } catch (err) {
      if (err?.code !== 'ENOENT') {
        writeJson(res, 500, { ok: false, error: 'session_cleanup_failed' });
        return;
      }
    }
    writeJson(res, 200, { ok: true, removed });
  }

  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url || '/', 'http://127.0.0.1');
    const pathname = url.pathname;
    const method = (req.method || 'GET').toUpperCase();

    if (method === 'GET' && pathname === '/health') {
      if (!cachedCliVersion) {
        cachedCliVersion = detectCliVersion(claudeBin);
      }
      writeJson(res, 200, { ok: true, cliVersion: cachedCliVersion });
      return;
    }

    // Internal loopback-only Anthropic <-> OpenAI protocol bridge for active openai-mode runs.
    const bridgeMatch = pathname.match(/^\/internal\/openai-bridge\/([^/]+)\/v1\/messages(\/count_tokens)?$/);
    if (method === 'POST' && bridgeMatch) {
      if (!isLoopbackRemoteAddress(req.socket?.remoteAddress)) {
        writeJson(res, 403, { ok: false, error: 'forbidden' });
        return;
      }
      const reqBridgeId = bridgeMatch[1];
      const isCountTokens = Boolean(bridgeMatch[2]);
      const bridgeCfg = BRIDGE_ID_RE.test(reqBridgeId) ? activeBridges.get(reqBridgeId) : null;
      if (!bridgeCfg) {
        writeJson(res, 404, {
          type: 'error',
          error: { type: 'not_found_error', message: 'bridge session not found' },
        });
        return;
      }
      let anthReq;
      try {
        anthReq = await readJsonBody(req);
      } catch (err) {
        writeJson(res, err.statusCode || 400, {
          type: 'error',
          error: { type: 'invalid_request_error', message: err.message || 'invalid json body' },
        });
        return;
      }
      if (isCountTokens) {
        await handleOpenAIBridgeCountTokens(anthReq, res);
      } else {
        await handleOpenAIBridgeMessages(anthReq, bridgeCfg, req, res);
      }
      return;
    }

    // All non-/health routes require a configured secret and timing-safe header match.
    const providedSecret = String(req.headers['x-ohp-runner-secret'] || '').trim();
    if (!runnerSecret || !timingSafeSecretEqual(runnerSecret, providedSecret)) {
      writeJson(res, 401, { ok: false, error: 'unauthorized' });
      return;
    }

    if (method === 'POST' && pathname === '/v1/runs') {
      await handleStartRun(req, res);
      return;
    }

    if (method === 'POST' && pathname === '/v1/compact') {
      await handleStartRun(req, res, { defaultPrompt: '/compact' });
      return;
    }

    const cancelMatch = pathname.match(/^\/v1\/runs\/([^/]+)\/cancel$/);
    if (method === 'POST' && cancelMatch) {
      const runId = decodeURIComponent(cancelMatch[1]);
      if (!RUN_ID_RE.test(runId)) {
        writeJson(res, 400, { ok: false, error: 'invalid_run_id' });
        return;
      }
      const cancelled = terminateRun(runId);
      writeJson(res, 200, { ok: true, cancelled });
      return;
    }

    const sessionMatch = pathname.match(/^\/v1\/sessions\/([^/]+)$/);
    if (method === 'DELETE' && sessionMatch) {
      let cliSessionId = '';
      try {
        cliSessionId = decodeURIComponent(sessionMatch[1]);
      } catch {
        writeJson(res, 400, { ok: false, error: 'invalid_session_id' });
        return;
      }
      await handleDeleteSession(cliSessionId, res);
      return;
    }

    writeJson(res, 404, { ok: false, error: 'not_found' });
  });

  // Disable default 5-minute request timeout for long-running streaming & approval pauses.
  server.requestTimeout = 0;
  server.headersTimeout = 60_000;
  server.keepAliveTimeout = 65_000;

  return {
    server,
    activeRuns,
    activeBridges,
    terminateAll() {
      for (const runId of Array.from(activeRuns.keys())) {
        terminateRun(runId);
      }
      activeBridges.clear();
    },
  };
}

function isDirectMain() {
  if (!process.argv[1]) return false;
  try {
    return import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href;
  } catch {
    return false;
  }
}

if (isDirectMain()) {
  const port = Number(process.env.PORT || 18095);
  const host = process.env.HOST || '0.0.0.0';
  const runner = createRunnerServer();

  runner.server.listen(port, host, () => {
    console.log(`[ohp-claude] runner listening on http://${host}:${port}`);
  });

  const shutdown = (sig) => {
    console.log(`[ohp-claude] received ${sig}, shutting down`);
    runner.terminateAll();
    runner.server.close(() => process.exit(0));
    setTimeout(() => process.exit(0), 3000).unref();
  };
  process.on('SIGTERM', () => shutdown('SIGTERM'));
  process.on('SIGINT', () => shutdown('SIGINT'));
}
