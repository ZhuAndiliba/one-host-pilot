import assert from 'node:assert/strict';
import fs from 'node:fs';
import fsp from 'node:fs/promises';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';

import { createRunnerServer } from './server.mjs';

async function setupFixture(t) {
  const root = await fsp.mkdtemp(path.join(os.tmpdir(), 'ohp-claude-runner-test-'));
  const workdir = path.join(root, 'workspace');
  const homeDir = path.join(root, 'home');
  const tmpDir = path.join(root, 'tmp');
  await fsp.mkdir(workdir, { recursive: true });
  await fsp.mkdir(path.join(homeDir, '.claude', 'projects', '-workspace'), { recursive: true });
  await fsp.mkdir(tmpDir, { recursive: true });

  const stubPath = path.join(root, 'fake-claude.mjs');
  const stubSource = `#!/usr/bin/env node
import fs from 'node:fs';

const args = process.argv.slice(2);
if (args.includes('--version')) {
  console.log('2.1.335-fake (Claude Code)');
  process.exit(0);
}

const mcpIdx = args.indexOf('--mcp-config');
const mcpPath = mcpIdx !== -1 ? args[mcpIdx + 1] : '';
let mcpContent = null;
if (mcpPath && fs.existsSync(mcpPath)) {
  mcpContent = JSON.parse(fs.readFileSync(mcpPath, 'utf8'));
}

const dashIdx = args.indexOf('--');
const prompt = dashIdx !== -1 ? args[dashIdx + 1] : '';

if (prompt === 'SLEEP_FOREVER') {
  console.log(JSON.stringify({ type: 'system', subtype: 'init', session_id: 'sess-sleep-0001' }));
  setInterval(() => {}, 1000);
  process.on('SIGTERM', () => process.exit(143));
} else if (prompt === 'FAIL_WITH_SECRET') {
  console.error('upstream error leaking ' + (process.env.ANTHROPIC_API_KEY || '') + ' and ' + (mcpContent?.mcpServers?.ohp?.headers?.['X-OHP-Run-Token'] || ''));
  process.exit(2);
} else if (prompt === 'OPENAI_BRIDGE_E2E') {
  const base = process.env.ANTHROPIC_BASE_URL || '';
  const ctRes = await fetch(base + '/v1/messages/count_tokens', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: 'gpt-4o', messages: [{ role: 'user', content: 'ping' }] }),
  });
  const ctJson = await ctRes.json();
  const msgRes = await fetch(base + '/v1/messages', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      model: 'gpt-4o',
      stream: true,
      max_tokens: 256,
      messages: [{ role: 'user', content: 'say hello' }],
    }),
  });
  const sseText = await msgRes.text();
  console.log(JSON.stringify({
    type: 'system',
    subtype: 'init',
    session_id: 'sess-openai-e2e-1',
    bridgeBaseUrl: base,
    childApiKey: process.env.ANTHROPIC_API_KEY || '',
    hasAuthToken: Boolean(process.env.ANTHROPIC_AUTH_TOKEN),
    countTokensStatus: ctRes.status,
    countTokensValue: ctJson.input_tokens,
    messagesStatus: msgRes.status,
    sseHasMessageStart: sseText.includes('event: message_start'),
    sseHasThinkingDelta: sseText.includes('thinking_delta'),
    sseHasTextDelta: sseText.includes('hello from openai bridge'),
    sseHasMessageStop: sseText.includes('event: message_stop'),
  }));
  console.log(JSON.stringify({
    type: 'result',
    subtype: 'success',
    is_error: false,
    session_id: 'sess-openai-e2e-1',
    result: 'bridge-ok',
  }));
} else {
  console.log(JSON.stringify({
    type: 'system',
    subtype: 'init',
    session_id: 'sess-test-1234',
    args,
    cwd: process.cwd(),
    hasApiKey: Boolean(process.env.ANTHROPIC_API_KEY),
    hasAuthToken: Boolean(process.env.ANTHROPIC_AUTH_TOKEN),
    baseUrl: process.env.ANTHROPIC_BASE_URL || '',
    maxThinkingTokens: process.env.MAX_THINKING_TOKENS ?? null,
    hasRunnerSecretLeak: Boolean(process.env.OHP_CLAUDE_RUNNER_SECRET),
    mcpPath,
    mcpServerUrl: mcpContent?.mcpServers?.ohp?.url || null,
    hasMcpRunToken: Boolean(mcpContent?.mcpServers?.ohp?.headers?.['X-OHP-Run-Token']),
    prompt,
  }));
  console.log(JSON.stringify({
    type: 'result',
    subtype: 'success',
    is_error: false,
    session_id: 'sess-test-1234',
    result: 'ok:' + prompt,
  }));
}
`;
  await fsp.writeFile(stubPath, stubSource, { mode: 0o755 });

  const secret = 'test-runner-secret-0123456789abcdef';
  const runner = createRunnerServer({
    runnerSecret: secret,
    claudeBin: stubPath,
    claudeWorkdir: workdir,
    claudeHome: homeDir,
    tmpDir,
    killGraceMs: 200,
  });

  await new Promise((resolve) => runner.server.listen(0, '127.0.0.1', resolve));
  const addr = runner.server.address();
  const baseUrl = `http://127.0.0.1:${addr.port}`;

  t.after(async () => {
    runner.terminateAll();
    await new Promise((resolve) => runner.server.close(resolve));
    await fsp.rm(root, { recursive: true, force: true });
  });

  return { root, workdir, homeDir, tmpDir, secret, baseUrl, runner };
}

test('health endpoint is public and reports cliVersion', async (t) => {
  const { baseUrl } = await setupFixture(t);
  const res = await fetch(`${baseUrl}/health`);
  assert.equal(res.status, 200);
  const body = await res.json();
  assert.equal(body.ok, true);
  assert.equal(body.cliVersion, '2.1.335-fake (Claude Code)');
});

test('non-health routes enforce X-OHP-Runner-Secret and fail closed when unset', async (t) => {
  const { baseUrl } = await setupFixture(t);

  const r1 = await fetch(`${baseUrl}/v1/runs`, { method: 'POST', body: '{}' });
  assert.equal(r1.status, 401);

  const r2 = await fetch(`${baseUrl}/v1/runs`, {
    method: 'POST',
    headers: { 'X-OHP-Runner-Secret': 'wrong-secret' },
    body: '{}',
  });
  assert.equal(r2.status, 401);

  const r3 = await fetch(`${baseUrl}/v1/sessions/sess-12345678`, { method: 'DELETE' });
  assert.equal(r3.status, 401);

  // Empty configured secret must fail closed
  const emptyRunner = createRunnerServer({ runnerSecret: '' });
  await new Promise((resolve) => emptyRunner.server.listen(0, '127.0.0.1', resolve));
  const emptyAddr = emptyRunner.server.address();
  t.after(() => new Promise((resolve) => emptyRunner.server.close(resolve)));

  const r4 = await fetch(`http://127.0.0.1:${emptyAddr.port}/v1/runs/abc/cancel`, {
    method: 'POST',
    headers: { 'X-OHP-Runner-Secret': '' },
  });
  assert.equal(r4.status, 401);
});

test('POST /v1/runs streams NDJSON, handles effort/auth modes, leading-dash prompt, and cleans up temp MCP file', async (t) => {
  const { baseUrl, secret, tmpDir, workdir } = await setupFixture(t);

  // Case 1: thinkingEffort=off + x-api-key + leading dash prompt
  const res1 = await fetch(`${baseUrl}/v1/runs`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-OHP-Runner-Secret': secret,
    },
    body: JSON.stringify({
      runId: 'run-off-1',
      prompt: '--leading-dash-prompt',
      model: 'claude-sonnet-5-5',
      thinkingEffort: 'off',
      baseUrl: 'https://relay.example.test',
      apiKey: 'sk-ant-secret-key-1234567890',
      authHeaderMode: 'x-api-key',
      appendSystemPrompt: 'Extra system context',
      maxTurns: 7,
      mcpUrl: 'http://ohp-api:18090/api/v1/mcp',
      mcpRunToken: 'runtok-abcdef123456',
    }),
  });
  assert.equal(res1.status, 200);
  const lines1 = (await res1.text()).trim().split('\n').map((l) => JSON.parse(l));
  assert.equal(lines1.length, 2);
  const init1 = lines1[0];
  assert.equal(init1.cwd, workdir);
  assert.equal(init1.hasApiKey, true);
  assert.equal(init1.hasAuthToken, false);
  assert.equal(init1.maxThinkingTokens, '0');
  assert.equal(init1.hasRunnerSecretLeak, false);
  assert.equal(init1.mcpServerUrl, 'http://ohp-api:18090/api/v1/mcp');
  assert.equal(init1.hasMcpRunToken, true);
  assert.equal(init1.prompt, '--leading-dash-prompt');
  assert.equal(init1.args.includes('--effort'), false);
  assert.equal(init1.args.includes('--thinking-display'), false);
  assert.equal(init1.args.includes('--tools'), true);
  assert.equal(init1.args[init1.args.indexOf('--tools') + 1], '');
  assert.equal(init1.args[init1.args.indexOf('--max-turns') + 1], '7');
  // Temp MCP config file MUST be cleaned up in finally
  assert.equal(fs.existsSync(path.join(tmpDir, 'mcp-run-off-1.json')), false);

  // Case 2: thinkingEffort=high + bearer + --resume
  const res2 = await fetch(`${baseUrl}/v1/runs`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-OHP-Runner-Secret': secret,
    },
    body: JSON.stringify({
      runId: 'run-high-2',
      prompt: '/compact',
      cliSessionId: '003fa773-d8e8-4eea-8c58-8fa0809fe17d',
      model: 'claude-sonnet-5-5',
      thinkingEffort: 'high',
      baseUrl: 'https://relay.example.test',
      apiKey: 'sk-bearer-secret-987654321',
      authHeaderMode: 'bearer',
      mcpUrl: 'http://ohp-api:18090/api/v1/mcp',
      mcpRunToken: 'runtok-999999999',
    }),
  });
  assert.equal(res2.status, 200);
  const lines2 = (await res2.text()).trim().split('\n').map((l) => JSON.parse(l));
  const init2 = lines2[0];
  assert.equal(init2.hasApiKey, false);
  assert.equal(init2.hasAuthToken, true);
  assert.equal(init2.maxThinkingTokens, null);
  assert.equal(init2.args[init2.args.indexOf('--effort') + 1], 'high');
  assert.equal(init2.args[init2.args.indexOf('--thinking-display') + 1], 'summarized');
  assert.equal(init2.args[init2.args.indexOf('--resume') + 1], '003fa773-d8e8-4eea-8c58-8fa0809fe17d');
  assert.equal(init2.prompt, '/compact');
  assert.equal(fs.existsSync(path.join(tmpDir, 'mcp-run-high-2.json')), false);
});

test('non-zero exit without result emits redacted runner_error NDJSON line', async (t) => {
  const { baseUrl, secret } = await setupFixture(t);
  const apiKey = 'sk-super-secret-do-not-leak-12345';
  const runToken = 'mcp-token-secret-67890';

  const res = await fetch(`${baseUrl}/v1/runs`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-OHP-Runner-Secret': secret,
    },
    body: JSON.stringify({
      runId: 'run-fail-1',
      prompt: 'FAIL_WITH_SECRET',
      baseUrl: 'https://relay.example.test',
      apiKey,
      authHeaderMode: 'x-api-key',
      mcpUrl: 'http://ohp-api:18090/api/v1/mcp',
      mcpRunToken: runToken,
    }),
  });
  assert.equal(res.status, 200);
  const raw = await res.text();
  assert.equal(raw.includes(apiKey), false);
  assert.equal(raw.includes(runToken), false);
  const parsed = JSON.parse(raw.trim());
  assert.equal(parsed.type, 'runner_error');
  assert.ok(parsed.message.includes('[REDACTED]'));
});

test('POST /v1/runs/:runId/cancel kills running child process and cleans temp file', async (t) => {
  const { baseUrl, secret, tmpDir, runner } = await setupFixture(t);

  const runPromise = fetch(`${baseUrl}/v1/runs`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-OHP-Runner-Secret': secret,
    },
    body: JSON.stringify({
      runId: 'run-cancel-1',
      prompt: 'SLEEP_FOREVER',
      baseUrl: 'https://relay.example.test',
      apiKey: 'sk-cancel-secret-123456',
      authHeaderMode: 'x-api-key',
      mcpUrl: 'http://ohp-api:18090/api/v1/mcp',
      mcpRunToken: 'runtok-cancel-123456',
    }),
  });

  const res = await runPromise;
  assert.equal(res.status, 200);
  const reader = res.body.getReader();
  const firstChunk = await reader.read();
  assert.equal(firstChunk.done, false);
  assert.ok(new TextDecoder().decode(firstChunk.value).includes('sess-sleep-0001'));

  const cancelRes = await fetch(`${baseUrl}/v1/runs/run-cancel-1/cancel`, {
    method: 'POST',
    headers: { 'X-OHP-Runner-Secret': secret },
  });
  assert.equal(cancelRes.status, 200);
  const cancelBody = await cancelRes.json();
  assert.equal(cancelBody.ok, true);
  assert.equal(cancelBody.cancelled, true);

  // Drain remainder until stream closes
  while (!(await reader.read()).done) {
    // drain
  }

  assert.equal(runner.activeRuns.size, 0);
  assert.equal(fs.existsSync(path.join(tmpDir, 'mcp-run-cancel-1.json')), false);
});

test('DELETE /v1/sessions/:id rejects traversal and removes matching .jsonl file', async (t) => {
  const { baseUrl, secret, homeDir } = await setupFixture(t);

  // Traversal / invalid IDs rejected with 400
  for (const badId of ['..%2Fetc%2Fpasswd', 'short', 'bad.name.jsonl']) {
    const badRes = await fetch(`${baseUrl}/v1/sessions/${badId}`, {
      method: 'DELETE',
      headers: { 'X-OHP-Runner-Secret': secret },
    });
    assert.equal(badRes.status, 400, `expected 400 for ${badId}`);
  }

  const sessId = '003fa773-d8e8-4eea-8c58-8fa0809fe17d';
  const targetFile = path.join(homeDir, '.claude', 'projects', '-workspace', `${sessId}.jsonl`);
  const keepFile = path.join(homeDir, '.claude', 'projects', '-workspace', 'other-session-1234.jsonl');
  await fsp.writeFile(targetFile, '{"type":"test"}\n');
  await fsp.writeFile(keepFile, '{"type":"keep"}\n');

  const delRes = await fetch(`${baseUrl}/v1/sessions/${sessId}`, {
    method: 'DELETE',
    headers: { 'X-OHP-Runner-Secret': secret },
  });
  assert.equal(delRes.status, 200);
  const delBody = await delRes.json();
  assert.equal(delBody.ok, true);
  assert.equal(delBody.removed, 1);
  assert.equal(fs.existsSync(targetFile), false);
  assert.equal(fs.existsSync(keepFile), true);
});

test('POST /v1/runs and POST /v1/compact with apiFormat="openai" route via ephemeral loopback bridge and clean up', async (t) => {
  const { baseUrl, secret, runner } = await setupFixture(t);
  const realUpstreamKey = 'sk-real-openai-key-never-in-cli-env';

  let upstreamAuthHeader = '';
  let upstreamPath = '';
  const mockOpenAI = http.createServer(async (req, res) => {
    upstreamAuthHeader = req.headers.authorization || '';
    upstreamPath = req.url || '';
    for await (const _ of req) {
      // consume body
    }
    res.writeHead(200, { 'Content-Type': 'text/event-stream' });
    res.write(`data: ${JSON.stringify({
      id: 'chatcmpl-e2e',
      model: 'gpt-4o',
      choices: [{ index: 0, delta: { reasoning_content: 'thinking...' } }],
    })}\n\n`);
    res.write(`data: ${JSON.stringify({
      id: 'chatcmpl-e2e',
      model: 'gpt-4o',
      choices: [{ index: 0, delta: { content: 'hello from openai bridge' }, finish_reason: 'stop' }],
    })}\n\n`);
    res.write(`data: ${JSON.stringify({
      id: 'chatcmpl-e2e',
      model: 'gpt-4o',
      choices: [],
      usage: { prompt_tokens: 42, completion_tokens: 13 },
    })}\n\n`);
    res.write('data: [DONE]\n\n');
    res.end();
  });
  await new Promise((resolve) => mockOpenAI.listen(0, '127.0.0.1', resolve));
  const mockAddr = mockOpenAI.address();
  t.after(() => new Promise((resolve) => mockOpenAI.close(resolve)));

  // 1. Invalid apiFormat returns 400
  const badFmt = await fetch(`${baseUrl}/v1/runs`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-OHP-Runner-Secret': secret },
    body: JSON.stringify({
      runId: 'run-bad-fmt',
      prompt: 'hi',
      baseUrl: `http://127.0.0.1:${mockAddr.port}/v1`,
      apiKey: realUpstreamKey,
      apiFormat: 'bogus',
    }),
  });
  assert.equal(badFmt.status, 400);

  // 2. End-to-end POST /v1/runs with apiFormat="openai"
  const runRes = await fetch(`${baseUrl}/v1/runs`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-OHP-Runner-Secret': secret },
    body: JSON.stringify({
      runId: 'run-openai-e2e',
      prompt: 'OPENAI_BRIDGE_E2E',
      model: 'gpt-4o',
      thinkingEffort: 'medium',
      baseUrl: `http://127.0.0.1:${mockAddr.port}/v1`,
      apiKey: realUpstreamKey,
      authHeaderMode: 'bearer',
      apiFormat: 'openai',
    }),
  });
  assert.equal(runRes.status, 200);
  const runLines = (await runRes.text()).trim().split('\n').map((l) => JSON.parse(l));
  const init = runLines[0];
  assert.equal(init.childApiKey, 'ohp-local-openai-bridge');
  assert.equal(init.hasAuthToken, false);
  assert.ok(init.bridgeBaseUrl.includes('/internal/openai-bridge/'));
  assert.equal(init.countTokensStatus, 200);
  assert.ok(init.countTokensValue > 0);
  assert.equal(init.messagesStatus, 200);
  assert.equal(init.sseHasMessageStart, true);
  assert.equal(init.sseHasThinkingDelta, true);
  assert.equal(init.sseHasTextDelta, true);
  assert.equal(init.sseHasMessageStop, true);
  assert.equal(upstreamAuthHeader, `Bearer ${realUpstreamKey}`);
  assert.equal(upstreamPath, '/v1/chat/completions');

  // Bridge entry MUST be deleted after run finishes and return 404
  assert.equal(runner.activeBridges.size, 0);
  const expiredRes = await fetch(`${init.bridgeBaseUrl}/v1/messages`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: 'gpt-4o', messages: [] }),
  });
  assert.equal(expiredRes.status, 404);

  // 3. POST /v1/compact alias supports apiFormat="openai" and defaults prompt to "/compact"
  const compactRes = await fetch(`${baseUrl}/v1/compact`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-OHP-Runner-Secret': secret },
    body: JSON.stringify({
      runId: 'run-compact-openai',
      cliSessionId: '003fa773-d8e8-4eea-8c58-8fa0809fe17d',
      model: 'gpt-4o',
      thinkingEffort: 'off',
      baseUrl: `http://127.0.0.1:${mockAddr.port}/v1`,
      apiKey: realUpstreamKey,
      authHeaderMode: 'bearer',
      apiFormat: 'openai',
    }),
  });
  assert.equal(compactRes.status, 200);
  const compactLines = (await compactRes.text()).trim().split('\n').map((l) => JSON.parse(l));
  assert.equal(compactLines[0].prompt, '/compact');
  assert.ok(compactLines[0].baseUrl.includes('/internal/openai-bridge/'));
  assert.equal(compactLines[0].hasApiKey, true);
  assert.equal(compactLines[0].hasAuthToken, false);
  assert.equal(runner.activeBridges.size, 0);
});
