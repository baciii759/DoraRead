import { once } from 'node:events';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { makeContent, readInput, RequestError } from './input.js';

const assets = new Map([
  ['/', ['index.html', 'text/html']],
  ['/app.css', ['app.css', 'text/css']],
  ['/app.js', ['app.js', 'text/javascript']],
]);

function json(res, status, data) {
  res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' });
  res.end(JSON.stringify(data));
}

function eventFrame(event, data) {
  return 'event: ' + event + '\ndata: ' + JSON.stringify(data) + '\n\n';
}

function responseUsage(value) {
  if (!value || typeof value !== 'object') return undefined;
  const count = field => Number.isSafeInteger(field) && field >= 0 ? field : undefined;
  const input = count(value.input_tokens ?? value.prompt_tokens);
  const output = count(value.output_tokens ?? value.completion_tokens);
  const total = count(value.total_tokens) ?? (input === undefined || output === undefined ? undefined : input + output);
  const cached = count(value.input_tokens_details?.cached_tokens ?? value.cached_tokens);
  const reasoning = count(value.output_tokens_details?.reasoning_tokens ?? value.reasoning_tokens);
  if ([input, output, total, cached, reasoning].every(item => item === undefined)) return undefined;
  return {
    ...(input === undefined ? {} : { input_tokens: input }),
    ...(output === undefined ? {} : { output_tokens: output }),
    ...(total === undefined ? {} : { total_tokens: total }),
    ...(cached === undefined ? {} : { cached_tokens: cached }),
    ...(reasoning === undefined ? {} : { reasoning_tokens: reasoning }),
  };
}

// Upstream errors may quote credentials or uploaded content. Expose only known messages.
function publicError(error) {
  if (error instanceof RequestError) return error;
  const messages = {
    400: 'OpenAI 无法处理这次输入，请检查附件格式和内容。',
    401: 'OpenAI 未接受服务端的 API Key，请检查密钥。',
    403: '当前项目没有权限执行这次 OpenAI 调用。',
    404: '当前项目无法访问所配置的 OpenAI 模型。',
    413: 'OpenAI 拒绝了过大的输入，请缩小附件。',
    429: 'OpenAI 达到调用限制，请稍后重试。',
  };
  if (error.code === 'insufficient_quota') {
    return new RequestError(429, error.code, 'OpenAI 项目额度不足，请检查 API 账单和额度。');
  }
  if (['TimeoutError', 'APIConnectionTimeoutError'].includes(error.name)) {
    return new RequestError(504, 'upstream_timeout', '等待 OpenAI 超时，请稍后重试。');
  }
  const status = Object.hasOwn(messages, error.status) ? error.status : 502;
  const code = typeof error.code === 'string' && /^[a-z][a-z_]{0,63}$/.test(error.code)
    ? error.code : 'upstream_error';
  return new RequestError(status, code, messages[status] ?? '与 OpenAI 的连接失败，请稍后重试。');
}

async function chat(req, res, { client, model: defaultModel, models, transcriptionModel, transcriptionCache }, signal) {
  const input = await readInput(req);
  const model = input.model === undefined ? defaultModel : input.model;
  if (!models.includes(model)) {
    throw new RequestError(400, 'invalid_model', '请选择模型列表中的回复模型。');
  }
  const content = await makeContent(input, client, transcriptionModel, signal, transcriptionCache);
  const stream = await client.responses.create({
    model, stream: true, store: false,
    ...(input.maxOutputTokens === undefined ? {} : { max_output_tokens: input.maxOutputTokens }),
    ...(input.reasoningEffort === undefined ? {} : { reasoning: { effort: input.reasoningEffort, summary: 'auto' } }),
    ...(input.instructions === undefined ? {} : { instructions: input.instructions }),
    ...(input.format === undefined ? {} : { text: { format: input.format } }),
    input: [{ role: 'user', content }],
  }, { signal });
  res.writeHead(200, {
    'Content-Type': 'text/event-stream; charset=utf-8',
    'Cache-Control': 'no-store, no-transform',
    'X-Accel-Buffering': 'no',
  });
  res.flushHeaders();
  for await (const event of stream) {
    switch (event.type) {
      case 'response.output_text.delta':
      case 'response.refusal.delta':
        if (!res.write(eventFrame('delta', { text: event.delta }))) {
          await once(res, 'drain', { signal });
        }
        break;
      case 'response.completed':
        {
          const usage = responseUsage(event.response?.usage);
          res.end(eventFrame('done', {
            model: event.response?.model ?? model,
            ...(usage ? { usage } : {}),
          }));
        }
        return;
      case 'response.incomplete':
        throw new RequestError(502, 'incomplete_response', 'OpenAI 提前结束了回复，已保留收到的内容。');
      case 'response.failed':
      case 'error':
        throw publicError(event.response?.error ?? event.error ?? event);
    }
  }
  throw new RequestError(502, 'stream_interrupted', '回复流已中断，已保留收到的内容。');
}

export function createApp({ client, model, models = [model], transcriptionModel }) {
  const options = { client, model, models, transcriptionModel, transcriptionCache: new Map() };
  return createServer(async (req, res) => {
    const controller = new AbortController();
    res.once('close', () => controller.abort());
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(360_000)]);
    res.setHeader('X-Content-Type-Options', 'nosniff');
    res.setHeader('Cache-Control', 'no-store');
    try {
      const host = req.headers.host ?? '';
      if (!/^(localhost|127\.0\.0\.1)(:\d+)?$/i.test(host) ||
          (req.headers.origin !== undefined && req.headers.origin !== 'http://' + host)) {
        throw new RequestError(403, 'invalid_origin', '请从本机服务地址发起请求。');
      }
      if (req.method === 'POST' && req.url === '/api/chat') {
        await chat(req, res, options, signal);
        return;
      }
      if (req.method === 'GET' && req.url === '/api/models') {
        json(res, 200, { default_model: model, models });
        return;
      }
      if (req.method === 'GET' && req.url === '/health') {
        json(res, 200, { status: 'ok', model: options.model, transcription_model: options.transcriptionModel });
        return;
      }
      const asset = req.method === 'GET' && assets.get(req.url);
      if (!asset) throw new RequestError(404, 'not_found', '未找到该接口。');
      const [file, type] = asset;
      const body = await readFile(new URL('./public/' + file, import.meta.url));
      res.setHeader('Content-Security-Policy', "default-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'self'; frame-ancestors 'none'");
      res.writeHead(200, { 'Content-Type': type + '; charset=utf-8' });
      res.end(body);
    } catch (cause) {
      if (res.destroyed || res.writableEnded) return;
      req.resume();
      const error = publicError(signal.aborted ? signal.reason : cause);
      const payload = { code: error.code, message: error.message };
      if (res.headersSent) res.end(eventFrame('error', payload));
      else json(res, error.status, { error: payload });
    }
  });
}
