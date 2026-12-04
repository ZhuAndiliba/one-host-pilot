import crypto from 'node:crypto';

const MAX_ERROR_BODY_BYTES = 16 * 1024;

export function normalizeOpenAIChatURL(baseUrl) {
  const raw = String(baseUrl ?? '').trim();
  if (!raw) {
    return 'https://api.openai.com/v1/chat/completions';
  }

  let parsed;
  try {
    parsed = new URL(raw);
  } catch {
    throw new Error('invalid upstream base URL');
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error('upstream base URL must use http or https');
  }

  let cleanPath = parsed.pathname.replace(/\/+$/, '');
  if (cleanPath.endsWith('/chat/completions')) {
    // already complete
  } else if (cleanPath.endsWith('/v1/messages')) {
    cleanPath = cleanPath.slice(0, -'/messages'.length) + '/chat/completions';
  } else if (cleanPath.endsWith('/v1') || cleanPath.endsWith('/openai')) {
    cleanPath = `${cleanPath}/chat/completions`;
  } else {
    cleanPath = `${cleanPath}/v1/chat/completions`;
  }

  parsed.pathname = cleanPath;
  parsed.search = '';
  parsed.hash = '';
  return parsed.toString();
}

export function redactBridgeSecret(text, secrets) {
  let out = String(text ?? '');
  for (const s of secrets) {
    if (typeof s === 'string' && s.length >= 6) {
      out = out.split(s).join('[REDACTED]');
    }
  }
  return out;
}

export function sanitizeJsonSchema(schema, isRoot = true) {
  if (!schema || typeof schema !== 'object' || Array.isArray(schema)) {
    return isRoot ? { type: 'object', properties: {} } : schema;
  }

  const out = {};
  for (const [k, v] of Object.entries(schema)) {
    if (k === '$schema') continue;
    if (k === 'properties' && v && typeof v === 'object' && !Array.isArray(v)) {
      const props = {};
      for (const [pk, pv] of Object.entries(v)) {
        props[pk] = sanitizeJsonSchema(pv, false);
      }
      out.properties = props;
    } else if (k === 'items') {
      if (Array.isArray(v)) {
        out.items = v.map((item) => sanitizeJsonSchema(item, false));
      } else if (v && typeof v === 'object') {
        out.items = sanitizeJsonSchema(v, false);
      } else {
        out.items = v;
      }
    } else if ((k === 'anyOf' || k === 'oneOf' || k === 'allOf') && Array.isArray(v)) {
      out[k] = v.map((item) => sanitizeJsonSchema(item, false));
    } else if (v && typeof v === 'object' && !Array.isArray(v)) {
      out[k] = sanitizeJsonSchema(v, false);
    } else {
      out[k] = v;
    }
  }

  if (isRoot) {
    if (!out.type) out.type = 'object';
    if (out.type === 'object' && (!out.properties || typeof out.properties !== 'object')) {
      out.properties = {};
    }
  }
  return out;
}

function stringifyToolResultContent(content) {
  if (typeof content === 'string') return content;
  if (Array.isArray(content)) {
    const parts = [];
    for (const block of content) {
      if (typeof block === 'string') {
        parts.push(block);
      } else if (block && typeof block === 'object') {
        if (block.type === 'text' && typeof block.text === 'string') {
          parts.push(block.text);
        } else {
          parts.push(JSON.stringify(block));
        }
      }
    }
    return parts.join('\n');
  }
  if (content === null || content === undefined) return '';
  return JSON.stringify(content);
}

function extractSystemText(system) {
  if (typeof system === 'string') return system;
  if (Array.isArray(system)) {
    return system
      .map((block) => {
        if (typeof block === 'string') return block;
        if (block && typeof block === 'object' && block.type === 'text' && typeof block.text === 'string') {
          return block.text;
        }
        return '';
      })
      .filter(Boolean)
      .join('\n\n');
  }
  return '';
}

function translateToolChoice(choice) {
  if (!choice) return undefined;
  if (typeof choice === 'string') {
    if (choice === 'any') return 'required';
    if (choice === 'auto' || choice === 'none' || choice === 'required') return choice;
    return undefined;
  }
  if (typeof choice === 'object') {
    if (choice.type === 'auto') return 'auto';
    if (choice.type === 'any') return 'required';
    if (choice.type === 'none') return 'none';
    if (choice.type === 'tool' && typeof choice.name === 'string' && choice.name.trim()) {
      return { type: 'function', function: { name: choice.name.trim() } };
    }
  }
  return undefined;
}

function mapThinkingToReasoningEffort(anthReq, fallbackEffort = '') {
  if (anthReq?.thinking && typeof anthReq.thinking === 'object' && anthReq.thinking.type === 'disabled') {
    return '';
  }
  const rawEffort = String(anthReq?.output_config?.effort || fallbackEffort || '').trim().toLowerCase();
  if (rawEffort === 'off' || rawEffort === 'none') return '';
  if (rawEffort === 'low') return 'low';
  if (rawEffort === 'medium') return 'medium';
  if (rawEffort === 'high' || rawEffort === 'xhigh' || rawEffort === 'max') return 'high';

  const budget = Number(anthReq?.thinking?.budget_tokens || 0);
  if (Number.isFinite(budget) && budget > 0) {
    if (budget <= 2500) return 'low';
    if (budget <= 10000) return 'medium';
    return 'high';
  }
  return '';
}

function extractReasoningFromObj(obj) {
  if (!obj || typeof obj !== 'object') return '';
  if (typeof obj.reasoning_content === 'string' && obj.reasoning_content.length > 0) {
    return obj.reasoning_content;
  }
  if (typeof obj.reasoning === 'string' && obj.reasoning.length > 0) {
    return obj.reasoning;
  }
  if (typeof obj.thinking === 'string' && obj.thinking.length > 0) {
    return obj.thinking;
  }
  if (Array.isArray(obj.reasoning_details) && obj.reasoning_details.length > 0) {
    let out = '';
    for (const d of obj.reasoning_details) {
      if (!d || typeof d !== 'object') continue;
      if (typeof d.text === 'string' && d.text.length > 0) out += d.text;
      else if (typeof d.summary === 'string' && d.summary.length > 0) out += d.summary;
      else if (typeof d.content === 'string' && d.content.length > 0) out += d.content;
    }
    return out;
  }
  return '';
}

function createThinkTagSplitter(onThinking, onText) {
  const OPEN_TAG = '<think>';
  const CLOSE_TAG = '</think>';
  let inThink = false;
  let pending = '';

  const trailingPartialPrefixLen = (str, tag) => {
    const maxLen = Math.min(str.length, tag.length - 1);
    for (let len = maxLen; len > 0; len--) {
      if (str.slice(str.length - len).toLowerCase() === tag.slice(0, len)) {
        return len;
      }
    }
    return 0;
  };

  return {
    push(chunk) {
      if (!chunk) return;
      pending += chunk;
      while (pending.length > 0) {
        const lower = pending.toLowerCase();
        if (!inThink) {
          const openIdx = lower.indexOf(OPEN_TAG);
          if (openIdx !== -1) {
            if (openIdx > 0) onText(pending.slice(0, openIdx));
            pending = pending.slice(openIdx + OPEN_TAG.length);
            inThink = true;
            continue;
          }
          const keep = trailingPartialPrefixLen(pending, OPEN_TAG);
          const emitLen = pending.length - keep;
          if (emitLen > 0) {
            onText(pending.slice(0, emitLen));
            pending = pending.slice(emitLen);
          }
          break;
        } else {
          const closeIdx = lower.indexOf(CLOSE_TAG);
          if (closeIdx !== -1) {
            if (closeIdx > 0) onThinking(pending.slice(0, closeIdx));
            pending = pending.slice(closeIdx + CLOSE_TAG.length);
            inThink = false;
            continue;
          }
          const keep = trailingPartialPrefixLen(pending, CLOSE_TAG);
          const emitLen = pending.length - keep;
          if (emitLen > 0) {
            onThinking(pending.slice(0, emitLen));
            pending = pending.slice(emitLen);
          }
          break;
        }
      }
    },
    flush() {
      if (!pending) return;
      if (inThink) onThinking(pending);
      else onText(pending);
      pending = '';
    },
  };
}

export function translateAnthropicToOpenAI(
  anthReq,
  { includeStreamOptions = true, includeReasoningEffort = true, fallbackThinkingEffort = '' } = {},
) {
  const messages = [];

  const systemText = extractSystemText(anthReq?.system);
  if (systemText) {
    messages.push({ role: 'system', content: systemText });
  }

  const inputMessages = Array.isArray(anthReq?.messages) ? anthReq.messages : [];
  for (const msg of inputMessages) {
    if (!msg || typeof msg !== 'object') continue;
    const role = msg.role;

    if (role === 'user') {
      if (typeof msg.content === 'string') {
        messages.push({ role: 'user', content: msg.content });
        continue;
      }
      if (!Array.isArray(msg.content)) continue;

      const userParts = [];
      let hasNonText = false;

      // Split tool_result blocks FIRST into role:"tool" messages so OpenAI tool_call_id pairing stays valid.
      for (const block of msg.content) {
        if (!block || typeof block !== 'object') continue;
        if (block.type === 'tool_result') {
          messages.push({
            role: 'tool',
            tool_call_id: String(block.tool_use_id || ''),
            content: stringifyToolResultContent(block.content),
          });
        } else if (block.type === 'text' && typeof block.text === 'string') {
          if (block.text.length > 0) {
            userParts.push({ type: 'text', text: block.text });
          }
        } else if (block.type === 'image' && block.source && typeof block.source === 'object') {
          let url = '';
          if (block.source.type === 'base64' && block.source.data) {
            const mediaType = block.source.media_type || 'image/png';
            url = `data:${mediaType};base64,${block.source.data}`;
          } else if (block.source.type === 'url' && block.source.url) {
            url = block.source.url;
          }
          if (url) {
            hasNonText = true;
            userParts.push({ type: 'image_url', image_url: { url } });
          }
        }
      }

      if (userParts.length > 0) {
        if (!hasNonText) {
          messages.push({
            role: 'user',
            content: userParts.map((p) => p.text).join('\n'),
          });
        } else {
          messages.push({
            role: 'user',
            content: userParts,
          });
        }
      }
    } else if (role === 'assistant') {
      if (typeof msg.content === 'string') {
        messages.push({ role: 'assistant', content: msg.content });
        continue;
      }
      if (!Array.isArray(msg.content)) continue;

      const textParts = [];
      const toolCalls = [];

      // Drop Anthropic-only thinking/redacted_thinking/signature blocks cleanly.
      for (const block of msg.content) {
        if (!block || typeof block !== 'object') continue;
        if (block.type === 'text' && typeof block.text === 'string') {
          if (block.text.length > 0) textParts.push(block.text);
        } else if (block.type === 'tool_use') {
          const argsStr = typeof block.input === 'string'
            ? block.input
            : JSON.stringify(block.input ?? {});
          toolCalls.push({
            id: String(block.id || `call_${crypto.randomBytes(6).toString('hex')}`),
            type: 'function',
            function: {
              name: String(block.name || ''),
              arguments: argsStr,
            },
          });
        }
      }

      const joinedText = textParts.join('');
      if (toolCalls.length > 0) {
        messages.push({
          role: 'assistant',
          content: joinedText.length > 0 ? joinedText : null,
          tool_calls: toolCalls,
        });
      } else if (joinedText.length > 0) {
        messages.push({
          role: 'assistant',
          content: joinedText,
        });
      }
    }
  }

  const out = {
    model: String(anthReq?.model || ''),
    messages,
    stream: Boolean(anthReq?.stream),
  };

  if (out.stream && includeStreamOptions) {
    out.stream_options = { include_usage: true };
  }

  if (includeReasoningEffort) {
    const effort = mapThinkingToReasoningEffort(anthReq, fallbackThinkingEffort);
    if (effort) {
      out.reasoning_effort = effort;
    }
  }

  if (Number.isInteger(anthReq?.max_tokens) && anthReq.max_tokens > 0) {
    out.max_tokens = anthReq.max_tokens;
  }
  if (typeof anthReq?.temperature === 'number' && Number.isFinite(anthReq.temperature)) {
    out.temperature = anthReq.temperature;
  }
  if (typeof anthReq?.top_p === 'number' && Number.isFinite(anthReq.top_p)) {
    out.top_p = anthReq.top_p;
  }
  if (Array.isArray(anthReq?.stop_sequences) && anthReq.stop_sequences.length > 0) {
    out.stop = anthReq.stop_sequences;
  }

  if (Array.isArray(anthReq?.tools) && anthReq.tools.length > 0) {
    const tools = [];
    for (const t of anthReq.tools) {
      if (!t || typeof t !== 'object' || !t.name) continue;
      tools.push({
        type: 'function',
        function: {
          name: String(t.name),
          description: typeof t.description === 'string' ? t.description : '',
          parameters: sanitizeJsonSchema(t.input_schema, true),
        },
      });
    }
    if (tools.length > 0) {
      out.tools = tools;
      const mappedChoice = translateToolChoice(anthReq.tool_choice);
      if (mappedChoice !== undefined) {
        out.tool_choice = mappedChoice;
      }
    }
  }

  return out;
}

export function mapStopReason(finishReason, emittedToolUse) {
  if (emittedToolUse) return 'tool_use';
  if (finishReason === 'tool_calls' || finishReason === 'function_call') return 'tool_use';
  if (finishReason === 'length') return 'max_tokens';
  return 'end_turn';
}

export function translateOpenAIToAnthropicResponse(openaiResp, fallbackModel = '') {
  const choice = Array.isArray(openaiResp?.choices) ? openaiResp.choices[0] : null;
  const msg = choice?.message || {};
  const content = [];

  let reasoning = extractReasoningFromObj(msg);
  let rawText = '';
  if (typeof msg.content === 'string' && msg.content.length > 0) {
    rawText = msg.content;
  } else if (Array.isArray(msg.content)) {
    rawText = msg.content
      .map((part) => (part && typeof part === 'object' && typeof part.text === 'string' ? part.text : ''))
      .join('');
  }
  if (rawText) {
    let inlineThink = '';
    let cleanText = '';
    const splitter = createThinkTagSplitter(
      (t) => { inlineThink += t; },
      (t) => { cleanText += t; },
    );
    splitter.push(rawText);
    splitter.flush();
    if (inlineThink) {
      reasoning = reasoning ? `${reasoning}\n${inlineThink}` : inlineThink;
    }
    rawText = cleanText;
  }
  if (reasoning) {
    content.push({ type: 'thinking', thinking: reasoning });
  }
  if (rawText) {
    content.push({ type: 'text', text: rawText });
  }

  let emittedToolUse = false;
  if (Array.isArray(msg.tool_calls)) {
    for (const tc of msg.tool_calls) {
      if (!tc || typeof tc !== 'object') continue;
      emittedToolUse = true;
      let parsedInput = {};
      const rawArgs = tc.function?.arguments;
      if (typeof rawArgs === 'string' && rawArgs.trim()) {
        try {
          const parsed = JSON.parse(rawArgs);
          if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
            parsedInput = parsed;
          }
        } catch {
          parsedInput = {};
        }
      } else if (rawArgs && typeof rawArgs === 'object') {
        parsedInput = rawArgs;
      }
      content.push({
        type: 'tool_use',
        id: String(tc.id || `toolu_${crypto.randomBytes(8).toString('hex')}`),
        name: String(tc.function?.name || ''),
        input: parsedInput,
      });
    }
  }

  const usage = openaiResp?.usage || {};
  return {
    id: String(openaiResp?.id || `msg_${crypto.randomBytes(12).toString('hex')}`),
    type: 'message',
    role: 'assistant',
    model: String(openaiResp?.model || fallbackModel),
    content,
    stop_reason: mapStopReason(choice?.finish_reason, emittedToolUse),
    stop_sequence: null,
    usage: {
      input_tokens: Number(usage.prompt_tokens || 0),
      output_tokens: Number(usage.completion_tokens || 0),
    },
  };
}

export function estimateAnthropicInputTokens(anthReq) {
  const payload = JSON.stringify({
    system: anthReq?.system ?? null,
    messages: anthReq?.messages ?? [],
    tools: anthReq?.tools ?? [],
  });
  return Math.max(1, Math.ceil(payload.length / 3.5));
}

function mapAnthropicErrorType(status) {
  if (status === 400) return 'invalid_request_error';
  if (status === 401) return 'authentication_error';
  if (status === 403) return 'permission_error';
  if (status === 404) return 'not_found_error';
  if (status === 429) return 'rate_limit_error';
  if (status >= 500) return 'api_error';
  return 'api_error';
}

function writeAnthropicError(res, status, message) {
  if (res.writableEnded || res.destroyed) return;
  const body = JSON.stringify({
    type: 'error',
    error: {
      type: mapAnthropicErrorType(status),
      message: String(message || `upstream error (${status})`),
    },
  });
  res.writeHead(status, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(body),
    'Cache-Control': 'no-store',
  });
  res.end(body);
}

function sendSSE(res, eventName, payload) {
  if (res.writableEnded || res.destroyed) return false;
  return res.write(`event: ${eventName}\ndata: ${JSON.stringify(payload)}\n\n`);
}

function extractUpstreamErrorMessage(rawText, status, secrets) {
  const trimmed = String(rawText || '').trim().slice(0, MAX_ERROR_BODY_BYTES);
  let msg = trimmed;
  try {
    const parsed = JSON.parse(trimmed);
    if (parsed?.error?.message) {
      msg = String(parsed.error.message);
    } else if (typeof parsed?.message === 'string') {
      msg = parsed.message;
    }
  } catch {
    // keep trimmed text
  }
  const safe = redactBridgeSecret(msg || `upstream HTTP ${status}`, secrets);
  return safe || `upstream HTTP ${status}`;
}

export async function handleOpenAIBridgeCountTokens(anthReq, res) {
  const inputTokens = estimateAnthropicInputTokens(anthReq);
  const body = JSON.stringify({ input_tokens: inputTokens });
  res.writeHead(200, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(body),
    'Cache-Control': 'no-store',
  });
  res.end(body);
}

export async function handleOpenAIBridgeMessages(anthReq, bridgeCfg, req, res) {
  const secrets = [bridgeCfg.apiKey].filter(Boolean);
  let targetUrl;
  try {
    targetUrl = normalizeOpenAIChatURL(bridgeCfg.upstreamBaseUrl);
  } catch (err) {
    writeAnthropicError(res, 400, redactBridgeSecret(err?.message || 'invalid upstream URL', secrets));
    return;
  }

  const headers = {
    'Content-Type': 'application/json',
    'Accept': anthReq?.stream ? 'text/event-stream' : 'application/json',
  };
  if (bridgeCfg.authHeaderMode === 'x-api-key') {
    headers['x-api-key'] = bridgeCfg.apiKey;
  } else {
    headers['Authorization'] = `Bearer ${bridgeCfg.apiKey}`;
  }

  const abortController = new AbortController();
  const onClose = () => {
    if (!res.writableEnded) {
      abortController.abort();
    }
  };
  res.on('close', onClose);

  const fetchImpl = bridgeCfg.fetchImpl || globalThis.fetch;

  async function doUpstreamFetch({ includeStreamOptions, includeReasoningEffort }) {
    const openaiBody = translateAnthropicToOpenAI(anthReq, {
      includeStreamOptions,
      includeReasoningEffort,
      fallbackThinkingEffort: bridgeCfg.thinkingEffort || '',
    });
    return fetchImpl(targetUrl, {
      method: 'POST',
      headers,
      body: JSON.stringify(openaiBody),
      signal: abortController.signal,
    });
  }

  try {
    let includeStreamOptions = Boolean(anthReq?.stream);
    let includeReasoningEffort = true;
    let upstreamRes = await doUpstreamFetch({ includeStreamOptions, includeReasoningEffort });

    // Retry cleanly if upstream rejects optional stream_options or reasoning_effort with HTTP 400.
    for (let retry = 0; retry < 2 && upstreamRes.status === 400; retry++) {
      const errText = await upstreamRes.text();
      let changed = false;
      if (includeStreamOptions && /stream_options/i.test(errText)) {
        includeStreamOptions = false;
        changed = true;
      }
      if (includeReasoningEffort && /reasoning_effort|unknown.*parameter|unsupported.*parameter|extra_forbidden|unrecognized/i.test(errText)) {
        includeReasoningEffort = false;
        changed = true;
      }
      if (!changed) {
        writeAnthropicError(res, 400, extractUpstreamErrorMessage(errText, 400, secrets));
        return;
      }
      upstreamRes = await doUpstreamFetch({ includeStreamOptions, includeReasoningEffort });
    }

    if (!upstreamRes.ok) {
      const errText = await upstreamRes.text().catch(() => '');
      writeAnthropicError(
        res,
        upstreamRes.status,
        extractUpstreamErrorMessage(errText, upstreamRes.status, secrets)
      );
      return;
    }

    // Non-streaming JSON response
    if (!anthReq?.stream) {
      const rawJson = await upstreamRes.text();
      let openaiResp;
      try {
        openaiResp = JSON.parse(rawJson);
      } catch {
        writeAnthropicError(res, 502, 'upstream returned invalid JSON');
        return;
      }
      const anthResp = translateOpenAIToAnthropicResponse(openaiResp, anthReq?.model || '');
      const body = JSON.stringify(anthResp);
      res.writeHead(200, {
        'Content-Type': 'application/json; charset=utf-8',
        'Content-Length': Buffer.byteLength(body),
        'Cache-Control': 'no-store',
      });
      res.end(body);
      return;
    }

    // Streaming SSE translation: OpenAI SSE -> Anthropic Messages SSE
    res.writeHead(200, {
      'Content-Type': 'text/event-stream; charset=utf-8',
      'Cache-Control': 'no-cache, no-transform',
      'Connection': 'keep-alive',
      'X-Accel-Buffering': 'no',
    });
    res.flushHeaders();

    let messageStarted = false;
    let responseModel = String(anthReq?.model || '');
    let msgId = `msg_${crypto.randomBytes(12).toString('hex')}`;
    let nextBlockIndex = 0;
    let activeBlock = null; // { type: 'thinking' | 'text', index: number }
    const toolBlocks = new Map(); // openaiTcIndex -> { blockIndex, id, name, closed }
    let emittedToolUse = false;
    let finishReason = null;
    let inputTokens = 0;
    let outputTokens = 0;

    const ensureMessageStart = () => {
      if (messageStarted) return;
      messageStarted = true;
      sendSSE(res, 'message_start', {
        type: 'message_start',
        message: {
          id: msgId,
          type: 'message',
          role: 'assistant',
          model: responseModel,
          content: [],
          stop_reason: null,
          stop_sequence: null,
          usage: {
            input_tokens: inputTokens,
            output_tokens: 0,
          },
        },
      });
    };

    const closeActiveBlock = () => {
      if (!activeBlock) return;
      sendSSE(res, 'content_block_stop', {
        type: 'content_block_stop',
        index: activeBlock.index,
      });
      activeBlock = null;
    };

    const ensureTextOrThinkingBlock = (type) => {
      ensureMessageStart();
      if (activeBlock && activeBlock.type === type) return activeBlock.index;
      closeActiveBlock();
      const idx = nextBlockIndex++;
      const block = type === 'thinking'
        ? { type: 'thinking', thinking: '' }
        : { type: 'text', text: '' };
      sendSSE(res, 'content_block_start', {
        type: 'content_block_start',
        index: idx,
        content_block: block,
      });
      activeBlock = { type, index: idx };
      return idx;
    };

    const emitThinkingChunk = (text) => {
      if (!text) return;
      const idx = ensureTextOrThinkingBlock('thinking');
      sendSSE(res, 'content_block_delta', {
        type: 'content_block_delta',
        index: idx,
        delta: { type: 'thinking_delta', thinking: text },
      });
    };

    const emitTextChunk = (text) => {
      if (!text) return;
      const idx = ensureTextOrThinkingBlock('text');
      sendSSE(res, 'content_block_delta', {
        type: 'content_block_delta',
        index: idx,
        delta: { type: 'text_delta', text },
      });
    };

    const thinkTagSplitter = createThinkTagSplitter(emitThinkingChunk, emitTextChunk);

    const processChunkObj = (chunk) => {
      if (!chunk || typeof chunk !== 'object') return;
      if (typeof chunk.id === 'string' && chunk.id && !messageStarted) {
        msgId = chunk.id.startsWith('msg_') ? chunk.id : `msg_${chunk.id}`;
      }
      if (typeof chunk.model === 'string' && chunk.model && !messageStarted) {
        responseModel = chunk.model;
      }
      if (chunk.usage && typeof chunk.usage === 'object') {
        if (Number.isFinite(chunk.usage.prompt_tokens)) {
          inputTokens = Number(chunk.usage.prompt_tokens);
        }
        if (Number.isFinite(chunk.usage.completion_tokens)) {
          outputTokens = Number(chunk.usage.completion_tokens);
        }
      }

      const choice = Array.isArray(chunk.choices) ? chunk.choices[0] : null;
      if (!choice) return;

      if (choice.finish_reason) {
        finishReason = choice.finish_reason;
      }

      const delta = choice.delta || {};

      const reasoningChunk = extractReasoningFromObj(delta);
      if (reasoningChunk) {
        emitThinkingChunk(reasoningChunk);
      }

      if (typeof delta.content === 'string' && delta.content.length > 0) {
        thinkTagSplitter.push(delta.content);
      }

      if (Array.isArray(delta.tool_calls) && delta.tool_calls.length > 0) {
        thinkTagSplitter.flush();
        ensureMessageStart();
        closeActiveBlock();
        for (const tc of delta.tool_calls) {
          if (!tc || typeof tc !== 'object') continue;
          const tcKey = Number.isInteger(tc.index) ? tc.index : toolBlocks.size;
          let entry = toolBlocks.get(tcKey);
          if (!entry) {
            const blockIndex = nextBlockIndex++;
            const id = typeof tc.id === 'string' && tc.id
              ? tc.id
              : `toolu_${crypto.randomBytes(8).toString('hex')}`;
            const name = typeof tc.function?.name === 'string' ? tc.function.name : '';
            entry = { blockIndex, id, name, closed: false };
            toolBlocks.set(tcKey, entry);
            emittedToolUse = true;
            sendSSE(res, 'content_block_start', {
              type: 'content_block_start',
              index: blockIndex,
              content_block: {
                type: 'tool_use',
                id,
                name,
                input: {},
              },
            });
          }
          const argFrag = tc.function?.arguments;
          if (typeof argFrag === 'string' && argFrag.length > 0) {
            sendSSE(res, 'content_block_delta', {
              type: 'content_block_delta',
              index: entry.blockIndex,
              delta: {
                type: 'input_json_delta',
                partial_json: argFrag,
              },
            });
          }
        }
      }
    };

    const reader = upstreamRes.body?.getReader();
    const decoder = new TextDecoder('utf-8');
    let sseBuf = '';

    if (reader) {
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        sseBuf += decoder.decode(value, { stream: true });

        let nlIdx;
        while ((nlIdx = sseBuf.indexOf('\n')) !== -1) {
          const line = sseBuf.slice(0, nlIdx).replace(/\r$/, '');
          sseBuf = sseBuf.slice(nlIdx + 1);
          if (!line.startsWith('data:')) continue;
          const dataStr = line.slice(5).trim();
          if (!dataStr || dataStr === '[DONE]') continue;
          try {
            processChunkObj(JSON.parse(dataStr));
          } catch {
            // ignore malformed keepalive / comment data lines
          }
        }
      }
      if (sseBuf.trim().startsWith('data:')) {
        const dataStr = sseBuf.trim().slice(5).trim();
        if (dataStr && dataStr !== '[DONE]') {
          try {
            processChunkObj(JSON.parse(dataStr));
          } catch {
            // ignore
          }
        }
      }
    }

    thinkTagSplitter.flush();
    ensureMessageStart();
    closeActiveBlock();
    const openToolsSorted = Array.from(toolBlocks.values()).sort((a, b) => a.blockIndex - b.blockIndex);
    for (const tb of openToolsSorted) {
      if (!tb.closed) {
        tb.closed = true;
        sendSSE(res, 'content_block_stop', {
          type: 'content_block_stop',
          index: tb.blockIndex,
        });
      }
    }

    const stopReason = mapStopReason(finishReason, emittedToolUse);
    sendSSE(res, 'message_delta', {
      type: 'message_delta',
      delta: {
        stop_reason: stopReason,
        stop_sequence: null,
      },
      usage: {
        input_tokens: inputTokens,
        output_tokens: outputTokens,
      },
    });
    sendSSE(res, 'message_stop', { type: 'message_stop' });
    if (!res.writableEnded && !res.destroyed) {
      res.end();
    }
  } catch (err) {
    if (abortController.signal.aborted || res.writableEnded || res.destroyed) {
      if (!res.writableEnded && !res.destroyed) res.end();
      return;
    }
    const safeMsg = redactBridgeSecret(err?.message || 'upstream bridge request failed', secrets);
    if (!res.headersSent) {
      writeAnthropicError(res, 502, safeMsg);
    } else {
      sendSSE(res, 'error', {
        type: 'error',
        error: { type: 'api_error', message: safeMsg },
      });
      res.end();
    }
  } finally {
    res.off('close', onClose);
  }
}
