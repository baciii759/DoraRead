import { basename, extname } from 'node:path';
import { createHash } from 'node:crypto';

const maxBytes = 20 * 1024 * 1024;
const maxFiles = 8;
const formats = new Map(Object.entries({
  '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg', '.png': 'image/png', '.webp': 'image/webp',
  '.pdf': 'application/pdf',
  '.mp3': 'audio/mpeg', '.wav': 'audio/wav', '.m4a': 'audio/mp4',
  '.ogg': 'audio/ogg', '.flac': 'audio/flac', '.webm': 'audio/webm',
}));

export class RequestError extends Error {
  constructor(status, code, message) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

async function readBody(request) {
  const tooLarge = () => new RequestError(413, 'body_too_large', '请求超过 20 MiB，请压缩附件或分次发送。');
  if (Number(request.headers['content-length']) > maxBytes) throw tooLarge();
  const chunks = [];
  let size = 0;
  for await (const chunk of request.iterator({ destroyOnReturn: false })) {
    size += chunk.length;
    if (size > maxBytes) throw tooLarge();
    chunks.push(chunk);
  }
  return Buffer.concat(chunks, size);
}

function checkFile(file) {
  if (!(file instanceof File) || !file.size) {
    throw new RequestError(400, 'empty_file', '请选择有内容的附件。');
  }
  const name = basename(file.name.replaceAll('\\', '/'));
  const mime = formats.get(extname(name).toLowerCase());
  if (!mime) {
    throw new RequestError(415, 'unsupported_file', '附件格式不受支持，请选择图片、PDF 或语音文件。');
  }
  return { file, name, mime };
}

export async function readInput(request) {
  const header = request.headers['content-type'] ?? '';
  const type = header.split(';')[0].trim().toLowerCase();
  if (!['application/json', 'multipart/form-data'].includes(type)) {
    throw new RequestError(415, 'unsupported_media_type', '请使用 JSON 或 multipart/form-data 发送请求。');
  }
  const body = await readBody(request);
  let prompt;
  let model;
  let instructions;
  let format;
  let maxOutputTokens;
  let reasoningEffort;
  let files = [];
  if (type === 'application/json') {
    let json;
    try {
      json = JSON.parse(body.toString('utf8'));
    } catch {
      throw new RequestError(400, 'invalid_json', '请求中的 JSON 格式有误。');
    }
    if (!json || typeof json !== 'object' || Array.isArray(json) || Object.keys(json).some(k => !['prompt', 'model', 'instructions', 'format', 'max_output_tokens', 'reasoning_effort'].includes(k))) {
      throw new RequestError(400, 'invalid_fields', 'JSON 请求接受 prompt、model、instructions 和 format 字段。带附件时请使用 multipart/form-data。');
    }
    prompt = json.prompt;
    model = json.model;
    instructions = json.instructions;
    format = json.format;
    maxOutputTokens = json.max_output_tokens;
    reasoningEffort = json.reasoning_effort;

  } else {
    let form;
    try {
      form = await new Response(body, { headers: { 'Content-Type': header } }).formData();
    } catch {
      throw new RequestError(400, 'invalid_form', '附件表单格式有误，请重新选择文件并发送。');
    }
    if ([...form.keys()].some(k => !['prompt', 'model', 'files', 'instructions', 'format', 'max_output_tokens', 'reasoning_effort'].includes(k)) ||
        ['prompt', 'model', 'instructions', 'format', 'max_output_tokens', 'reasoning_effort'].some(key => form.getAll(key).length > 1)) {
      throw new RequestError(400, 'invalid_fields', '表单可包含 prompt、model、instructions、format 和多个 files 字段。');
    }
    prompt = form.get('prompt') ?? '';
    model = form.get('model') ?? undefined;
    instructions = form.get('instructions') ?? undefined;
    if (form.has('max_output_tokens')) maxOutputTokens = Number(form.get('max_output_tokens'));
    reasoningEffort = form.get('reasoning_effort') ?? undefined;
    if (form.has('format')) { try { format = JSON.parse(form.get('format')); } catch { throw new RequestError(400, 'invalid_format', 'format 必须是有效的 JSON Schema。'); } }
    const attachments = form.getAll('files');
    if (attachments.length > maxFiles) {
      throw new RequestError(400, 'too_many_files', '每次最多发送 8 个附件。');
    }
    files = attachments.map(checkFile);
  }
    if (instructions !== undefined && (typeof instructions !== 'string' || Buffer.byteLength(instructions) > 80000)) {
      throw new RequestError(400, 'invalid_instructions', '规则内容超过请求大小限制。');
    }
    if (format !== undefined && (!format || typeof format !== 'object' || Array.isArray(format) ||
        Object.keys(format).some(key => !['type', 'name', 'strict', 'schema'].includes(key)) ||
        format.type !== 'json_schema' || format.strict !== true || !/^[a-zA-Z0-9_-]{1,64}$/.test(format.name) ||
        !format.schema || format.schema.type !== 'object' || format.schema.additionalProperties !== false ||
        Buffer.byteLength(JSON.stringify(format)) > 64000)) {
      throw new RequestError(400, 'invalid_format', 'format 必须是有效的严格 JSON Schema 对象。');
    }
  if (prompt !== undefined && typeof prompt !== 'string') {
    throw new RequestError(400, 'invalid_prompt', 'prompt 必须是文本。');
  }
  prompt = (prompt ?? '').trim();
  if (!prompt && !files.length) {
    throw new RequestError(400, 'empty_input', '请输入问题或添加附件。');
  }
  if (maxOutputTokens !== undefined && (!Number.isInteger(maxOutputTokens) || maxOutputTokens < 1 || maxOutputTokens > 1048576)) throw new RequestError(400, 'invalid_limit', '输出预算无效。');
  if (reasoningEffort !== undefined && !['none', 'minimal', 'low', 'medium', 'high', 'xhigh'].includes(reasoningEffort)) throw new RequestError(400, 'invalid_reasoning', '思考强度无效。');
  return { prompt, files, model, instructions, format, maxOutputTokens, reasoningEffort };
}

export async function makeContent({ prompt, files }, client, transcriptionModel, signal, transcriptionCache) {
  const content = [];
  if (prompt) content.push({ type: 'input_text', text: prompt });
  for (const { file, name, mime } of files) {
    signal.throwIfAborted();
    if (mime.startsWith('audio/')) {
      const cacheKey = transcriptionModel + ':' + createHash('sha256').update(Buffer.from(await file.arrayBuffer())).digest('hex');
      let text = transcriptionCache?.get(cacheKey);
      if (!text) {
      const transcription = await client.audio.transcriptions.create({
        model: transcriptionModel,
        file: new File([file], name, { type: mime }),
        response_format: 'json',
      }, { signal });
      text = transcription.text?.trim();
      if (!text) {
        throw new RequestError(422, 'empty_transcript', '未识别到语音，请检查录音内容后重试。');
      }
      if (!signal.aborted && transcriptionCache) { transcriptionCache.set(cacheKey, text); while (transcriptionCache.size > 32) transcriptionCache.delete(transcriptionCache.keys().next().value); }
      }
      content.push({ type: 'input_text', text: '语音附件「' + name + '」的转写\n' + text });
      continue;
    }
    const encoded = Buffer.from(await file.arrayBuffer()).toString('base64');
    const url = 'data:' + mime + ';base64,' + encoded;
    if (mime === 'application/pdf') {
      content.push({ type: 'input_file', filename: name, file_data: url });
    } else {
      content.push({ type: 'input_text', text: '图片附件「' + name + '」' });
      content.push({ type: 'input_image', image_url: url, detail: 'auto' });
    }
  }
  return content;
}
