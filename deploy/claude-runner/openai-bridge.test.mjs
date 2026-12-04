import assert from 'node:assert/strict';
import http from 'node:http';
import test from 'node:test';

import {
  estimateAnthropicInputTokens,
  handleOpenAIBridgeCountTokens,
  handleOpenAIBridgeMessages,
  normalizeOpenAIChatURL,
  sanitizeJsonSchema,
  translateAnthropicToOpenAI,
  translateOpenAIToAnthropicResponse,
} from './openai-bridge.mjs';

function parseAnthropicSSE(raw) {
  const events = [];
  const blocks = raw.split('\n\n').filter((b) => b.trim().length > 0);
  for (const block of blocks) {
    let event = '';
    let data = '';
    for (const line of block.split('\n')) {
      if (line.startsWith('event:')) event = line.slice(6).trim();
      if (line.startsWith('data:')) data = line.slice(5).trim();
    }
    if (event || data) {
      events.push({ event, data: data ? JSON.parse(data) : null });
    }
  }
  return events;
}

async function startMockServer(t, handler) {
  const server = http.createServer(handler);
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const addr = server.address();
  t.after(() => new Promise((resolve) => server.close(resolve)));
  return `http://127.0.0.1:${addr.port}`;
}

test('normalizeOpenAIChatURL handles bare host, /v1, /v1/chat/completions, /v1/messages, and Ollama', () => {
  assert.equal(normalizeOpenAIChatURL(''), 'https://api.openai.com/v1/chat/completions');
  assert.equal(normalizeOpenAIChatURL('https://api.openai.com'), 'https://api.openai.com/v1/chat/completions');
  assert.equal(normalizeOpenAIChatURL('https://api.openai.com/v1/'), 'https://api.openai.com/v1/chat/completions');
  assert.equal(
    normalizeOpenAIChatURL('https://relay.example.com/v1/chat/completions'),
    'https://relay.example.com/v1/chat/completions'
  );
  assert.equal(normalizeOpenAIChatURL('http://127.0.0.1:11434/v1'), 'http://127.0.0.1:11434/v1/chat/completions');
  assert.equal(
    normalizeOpenAIChatURL('https://generativelanguage.googleapis.com/v1beta/openai'),
    'https://generativelanguage.googleapis.com/v1beta/openai/chat/completions'
  );
  assert.equal(
    normalizeOpenAIChatURL('https://relay.example.com/v1/messages'),
    'https://relay.example.com/v1/chat/completions'
  );
  assert.throws(() => normalizeOpenAIChatURL('ftp://bad.example.com'));
});

test('sanitizeJsonSchema strips $schema and guarantees object/properties at root', () => {
  const cleaned = sanitizeJsonSchema({
    $schema: 'http://json-schema.org/draft-07/schema#',
    properties: {
      hostId: { type: 'string', $schema: 'nested-strip' },
    },
  });
  assert.equal(cleaned.$schema, undefined);
  assert.equal(cleaned.type, 'object');
  assert.equal(cleaned.properties.hostId.$schema, undefined);

  const emptyRoot = sanitizeJsonSchema(undefined);
  assert.deepEqual(emptyRoot, { type: 'object', properties: {} });
});

test('translateAnthropicToOpenAI splits tool_result first, drops thinking blocks, converts tools and tool_choice', () => {
  const openaiReq = translateAnthropicToOpenAI({
    model: 'deepseek-reasoner',
    system: [{ type: 'text', text: 'You are OH Pilot.' }],
    max_tokens: 4096,
    temperature: 0.2,
    top_p: 0.9,
    stop_sequences: ['STOP'],
    stream: true,
    tools: [
      {
        name: 'mcp__ohp__list_hosts',
        description: 'List managed hosts',
        input_schema: { $schema: 'http://json-schema.org/draft-07/schema#', type: 'object' },
      },
    ],
    tool_choice: { type: 'any' },
    messages: [
      {
        role: 'assistant',
        content: [
          { type: 'thinking', thinking: 'internal thoughts', signature: 'sig123' },
          { type: 'tool_use', id: 'toolu_1', name: 'mcp__ohp__list_hosts', input: {} },
        ],
      },
      {
        role: 'user',
        content: [
          { type: 'text', text: 'Now summarize.' },
          { type: 'tool_result', tool_use_id: 'toolu_1', content: [{ type: 'text', text: '[{"id":"h1"}]' }] },
        ],
      },
    ],
  });

  assert.equal(openaiReq.model, 'deepseek-reasoner');
  assert.equal(openaiReq.stream, true);
  assert.deepEqual(openaiReq.stream_options, { include_usage: true });
  assert.deepEqual(openaiReq.stop, ['STOP']);
  assert.equal(openaiReq.tool_choice, 'required');
  assert.deepEqual(openaiReq.tools[0].function.parameters, { type: 'object', properties: {} });

  // Message order: system -> assistant(tool_calls, no thinking) -> tool(tool_call_id) -> user(text)
  assert.equal(openaiReq.messages.length, 4);
  assert.deepEqual(openaiReq.messages[0], { role: 'system', content: 'You are OH Pilot.' });
  assert.equal(openaiReq.messages[1].role, 'assistant');
  assert.equal(openaiReq.messages[1].content, null);
  assert.equal(openaiReq.messages[1].tool_calls[0].id, 'toolu_1');
  assert.equal(openaiReq.messages[1].tool_calls[0].function.name, 'mcp__ohp__list_hosts');
  assert.deepEqual(openaiReq.messages[2], { role: 'tool', tool_call_id: 'toolu_1', content: '[{"id":"h1"}]' });
  assert.deepEqual(openaiReq.messages[3], { role: 'user', content: 'Now summarize.' });
});

test('streaming bridge translates reasoning_content, text, fragmented tool_calls, usage, and forces stop_reason=tool_use', async (t) => {
  let receivedHeaders = null;
  let receivedBody = null;
  const upstreamUrl = await startMockServer(t, async (req, res) => {
    receivedHeaders = req.headers;
    const chunks = [];
    for await (const c of req) chunks.push(c);
    receivedBody = JSON.parse(Buffer.concat(chunks).toString('utf8'));

    res.writeHead(200, { 'Content-Type': 'text/event-stream' });
    const sseChunks = [
      { id: 'chatcmpl-1', model: 'deepseek-r1', choices: [{ index: 0, delta: { reasoning_content: 'Let me ' } }] },
      { id: 'chatcmpl-1', model: 'deepseek-r1', choices: [{ index: 0, delta: { reasoning: 'check hosts.' } }] },
      { id: 'chatcmpl-1', model: 'deepseek-r1', choices: [{ index: 0, delta: { content: 'Checking now.' } }] },
      {
        id: 'chatcmpl-1',
        model: 'deepseek-r1',
        choices: [{
          index: 0,
          delta: {
            tool_calls: [{ index: 0, id: 'call_abc', type: 'function', function: { name: 'mcp__ohp__list_hosts', arguments: '{"fil' } }],
          },
        }],
      },
      {
        id: 'chatcmpl-1',
        model: 'deepseek-r1',
        choices: [{
          index: 0,
          delta: {
            tool_calls: [{ index: 0, function: { arguments: 'ter":"all"}' } }],
          },
          // Intentionally send "stop" to verify bridge forces "tool_use" when tool_use block was emitted
          finish_reason: 'stop',
        }],
      },
      {
        id: 'chatcmpl-1',
        model: 'deepseek-r1',
        choices: [],
        usage: { prompt_tokens: 123, completion_tokens: 45 },
      },
    ];
    for (const c of sseChunks) {
      res.write(`data: ${JSON.stringify(c)}\n\n`);
    }
    res.write('data: [DONE]\n\n');
    res.end();
  });

  const bridgeUrl = await startMockServer(t, async (req, res) => {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const body = JSON.parse(Buffer.concat(chunks).toString('utf8'));
    if (req.url === '/v1/messages/count_tokens') {
      await handleOpenAIBridgeCountTokens(body, res);
      return;
    }
    await handleOpenAIBridgeMessages(
      body,
      { upstreamBaseUrl: upstreamUrl, apiKey: 'sk-openai-live-secret', authHeaderMode: 'bearer' },
      req,
      res
    );
  });

  // 1. Test count_tokens
  const ctRes = await fetch(`${bridgeUrl}/v1/messages/count_tokens`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: 'deepseek-r1', messages: [{ role: 'user', content: 'hello world' }] }),
  });
  assert.equal(ctRes.status, 200);
  const ctJson = await ctRes.json();
  assert.ok(ctJson.input_tokens > 0);
  assert.equal(ctJson.input_tokens, estimateAnthropicInputTokens({ messages: [{ role: 'user', content: 'hello world' }] }));

  // 2. Test streaming /v1/messages
  const res = await fetch(`${bridgeUrl}/v1/messages`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      model: 'deepseek-r1',
      stream: true,
      max_tokens: 1024,
      messages: [{ role: 'user', content: 'list hosts' }],
    }),
  });
  assert.equal(res.status, 200);
  assert.equal(receivedHeaders.authorization, 'Bearer sk-openai-live-secret');
  assert.deepEqual(receivedBody.stream_options, { include_usage: true });

  const events = parseAnthropicSSE(await res.text());
  const eventNames = events.map((e) => e.event);
  assert.equal(eventNames[0], 'message_start');
  assert.equal(eventNames[eventNames.length - 1], 'message_stop');

  const thinkingText = events
    .filter((e) => e.event === 'content_block_delta' && e.data?.delta?.type === 'thinking_delta')
    .map((e) => e.data.delta.thinking)
    .join('');
  assert.equal(thinkingText, 'Let me check hosts.');

  const bodyText = events
    .filter((e) => e.event === 'content_block_delta' && e.data?.delta?.type === 'text_delta')
    .map((e) => e.data.delta.text)
    .join('');
  assert.equal(bodyText, 'Checking now.');

  const toolStart = events.find((e) => e.event === 'content_block_start' && e.data?.content_block?.type === 'tool_use');
  assert.ok(toolStart);
  assert.equal(toolStart.data.content_block.id, 'call_abc');
  assert.equal(toolStart.data.content_block.name, 'mcp__ohp__list_hosts');

  const toolJson = events
    .filter((e) => e.event === 'content_block_delta' && e.data?.delta?.type === 'input_json_delta')
    .map((e) => e.data.delta.partial_json)
    .join('');
  assert.equal(toolJson, '{"filter":"all"}');

  const msgDelta = events.find((e) => e.event === 'message_delta');
  assert.equal(msgDelta.data.delta.stop_reason, 'tool_use');
  assert.deepEqual(msgDelta.data.usage, { input_tokens: 123, output_tokens: 45 });
});

test('streaming bridge auto-retries once without stream_options when upstream returns 400', async (t) => {
  let attempts = 0;
  const upstreamUrl = await startMockServer(t, async (req, res) => {
    attempts++;
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const body = JSON.parse(Buffer.concat(chunks).toString('utf8'));
    if (body.stream_options) {
      res.writeHead(400, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ error: { message: 'Unknown parameter: stream_options' } }));
      return;
    }
    res.writeHead(200, { 'Content-Type': 'text/event-stream' });
    res.write(`data: ${JSON.stringify({ id: 'c2', model: 'ollama-qwen', choices: [{ index: 0, delta: { content: 'OK' }, finish_reason: 'stop' }] })}\n\n`);
    res.write('data: [DONE]\n\n');
    res.end();
  });

  const bridgeUrl = await startMockServer(t, async (req, res) => {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    await handleOpenAIBridgeMessages(
      JSON.parse(Buffer.concat(chunks).toString('utf8')),
      { upstreamBaseUrl: upstreamUrl, apiKey: 'sk-ollama-key', authHeaderMode: 'bearer' },
      req,
      res
    );
  });

  const res = await fetch(`${bridgeUrl}/v1/messages`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: 'ollama-qwen', stream: true, messages: [{ role: 'user', content: 'hi' }] }),
  });
  assert.equal(res.status, 200);
  assert.equal(attempts, 2);
  const events = parseAnthropicSSE(await res.text());
  const text = events
    .filter((e) => e.event === 'content_block_delta' && e.data?.delta?.type === 'text_delta')
    .map((e) => e.data.delta.text)
    .join('');
  assert.equal(text, 'OK');
});

test('non-streaming bridge response translation and secret redaction on upstream errors', async (t) => {
  const secretKey = 'sk-must-never-echo-987654321';
  const upstreamUrl = await startMockServer(t, async (req, res) => {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const body = JSON.parse(Buffer.concat(chunks).toString('utf8'));
    if (body.model === 'trigger-err') {
      res.writeHead(401, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ error: { message: `Invalid key ${secretKey} rejected` } }));
      return;
    }
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({
      id: 'chatcmpl-nonstream',
      model: 'gpt-4o-mini',
      choices: [{
        index: 0,
        message: {
          role: 'assistant',
          content: 'All systems nominal.',
          tool_calls: [{ id: 'call_1', type: 'function', function: { name: 'list_hosts', arguments: '{}' } }],
        },
        finish_reason: 'stop',
      }],
      usage: { prompt_tokens: 10, completion_tokens: 7 },
    }));
  });

  const bridgeUrl = await startMockServer(t, async (req, res) => {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    await handleOpenAIBridgeMessages(
      JSON.parse(Buffer.concat(chunks).toString('utf8')),
      { upstreamBaseUrl: upstreamUrl, apiKey: secretKey, authHeaderMode: 'bearer' },
      req,
      res
    );
  });

  // Non-streaming success
  const okRes = await fetch(`${bridgeUrl}/v1/messages`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: 'gpt-4o-mini', stream: false, messages: [{ role: 'user', content: 'status' }] }),
  });
  assert.equal(okRes.status, 200);
  const okJson = await okRes.json();
  assert.equal(okJson.type, 'message');
  assert.equal(okJson.stop_reason, 'tool_use');
  assert.equal(okJson.content[0].text, 'All systems nominal.');
  assert.equal(okJson.content[1].type, 'tool_use');
  assert.deepEqual(okJson.usage, { input_tokens: 10, output_tokens: 7 });

  // Upstream error redacts apiKey
  const errRes = await fetch(`${bridgeUrl}/v1/messages`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: 'trigger-err', stream: false, messages: [{ role: 'user', content: 'fail' }] }),
  });
  assert.equal(errRes.status, 401);
  const errText = await errRes.text();
  assert.equal(errText.includes(secretKey), false);
  const errJson = JSON.parse(errText);
  assert.equal(errJson.type, 'error');
  assert.equal(errJson.error.type, 'authentication_error');
  assert.ok(errJson.error.message.includes('[REDACTED]'));

  // Direct helper unit check
  const direct = translateOpenAIToAnthropicResponse({
    choices: [{ message: { reasoning_content: 'r', content: 'a' }, finish_reason: 'length' }],
    usage: { prompt_tokens: 3, completion_tokens: 4 },
  }, 'fallback-m');
  assert.equal(direct.stop_reason, 'max_tokens');
  assert.equal(direct.content.length, 2);
  assert.equal(direct.content[0].type, 'thinking');
});

test('bridge forwards reasoning_effort with 400 fallback and extracts reasoning_details + inline <think> tags', async (t) => {
  const seenBodies = [];
  let attempt = 0;

  const upstream = http.createServer((req, res) => {
    let raw = '';
    req.on('data', (c) => { raw += c; });
    req.on('end', () => {
      const parsed = JSON.parse(raw);
      seenBodies.push(parsed);
      attempt++;
      if (attempt === 1 && parsed.reasoning_effort) {
        res.writeHead(400, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: { message: 'Unsupported parameter: reasoning_effort' } }));
        return;
      }
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      const chunks = [
        { id: 'c1', model: 'deepseek-r1', choices: [{ index: 0, delta: { reasoning_details: [{ type: 'reasoning.summary', summary: 'Step0 ' }] } }] },
        { id: 'c1', model: 'deepseek-r1', choices: [{ index: 0, delta: { content: '<thi' } }] },
        { id: 'c1', model: 'deepseek-r1', choices: [{ index: 0, delta: { content: 'nk>Step1</thi' } }] },
        { id: 'c1', model: 'deepseek-r1', choices: [{ index: 0, delta: { content: 'nk>Final answer' }, finish_reason: 'stop' }] },
      ];
      for (const ch of chunks) {
        res.write(`data: ${JSON.stringify(ch)}\n\n`);
      }
      res.write('data: [DONE]\n\n');
      res.end();
    });
  });
  await new Promise((r) => upstream.listen(0, '127.0.0.1', r));
  t.after(() => upstream.close());

  const bridgeSrv = http.createServer((req, res) => {
    let raw = '';
    req.on('data', (c) => { raw += c; });
    req.on('end', () => {
      handleOpenAIBridgeMessages(
        JSON.parse(raw),
        {
          upstreamBaseUrl: `http://127.0.0.1:${upstream.address().port}/v1`,
          apiKey: 'sk-test-reason-1234',
          authHeaderMode: 'bearer',
          thinkingEffort: 'medium',
        },
        req,
        res,
      );
    });
  });
  await new Promise((r) => bridgeSrv.listen(0, '127.0.0.1', r));
  t.after(() => bridgeSrv.close());

  const res = await fetch(`http://127.0.0.1:${bridgeSrv.address().port}/v1/messages`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      model: 'deepseek-r1',
      stream: true,
      output_config: { effort: 'high' },
      messages: [{ role: 'user', content: 'think test' }],
    }),
  });
  assert.equal(res.status, 200);
  const sseText = await res.text();
  assert.equal(seenBodies.length, 2);
  assert.equal(seenBodies[0].reasoning_effort, 'high');
  assert.equal(seenBodies[1].reasoning_effort, undefined);

  let thinking = '';
  let text = '';
  for (const line of sseText.split('\n')) {
    if (!line.startsWith('data: ')) continue;
    const ev = JSON.parse(line.slice(6));
    if (ev.type === 'content_block_delta' && ev.delta?.type === 'thinking_delta') thinking += ev.delta.thinking;
    if (ev.type === 'content_block_delta' && ev.delta?.type === 'text_delta') text += ev.delta.text;
  }
  assert.equal(thinking, 'Step0 Step1');
  assert.equal(text, 'Final answer');
});
