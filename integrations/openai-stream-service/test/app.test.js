import assert from 'node:assert/strict';
import { once } from 'node:events';
import test from 'node:test';
import { createApp } from '../app.js';

async function start(t, client) {
  const server = createApp({
    client, model: 'test-model', models: ['test-model', 'alternate-model'], transcriptionModel: 'test-transcription',
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => new Promise(resolve => {
    server.close(resolve);
    server.closeAllConnections();
  }));
  return 'http://127.0.0.1:' + server.address().port + '/api/chat';
}

const jsonRequest = {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ prompt: 'hello' }),
};

test('passes the context output reserve and reasoning effort to Responses', async t => {
  let captured;
  const url = await start(t, { responses: { create: async function* (input) { captured = input; yield { type: 'response.completed' }; } } });
  const response = await fetch(url, { ...jsonRequest, body: JSON.stringify({ prompt: 'complete history', max_output_tokens: 1024, reasoning_effort: 'low' }) });
  assert.equal(response.status, 200); await response.text();
  assert.equal(captured.max_output_tokens, 1024);
  assert.equal(captured.reasoning.effort, 'low');
  const invalid = await fetch(url, { ...jsonRequest, body: JSON.stringify({ prompt: 'question', max_output_tokens: -1 }) });
  assert.equal(invalid.status, 400);
});

test('sends text before the upstream finishes and combines all input types in order', { timeout: 5000 }, async t => {
  const finish = Promise.withResolvers();
  t.after(() => finish.resolve());
  let captured;
  const url = await start(t, {
    audio: { transcriptions: { create: async ({ file, model }) => {
      assert.equal(model, 'test-transcription');
      assert.equal(file.name, 'speech.wav');
      return { text: 'maple' };
    } } },
    responses: { create: async function* (request) {
      captured = request;
      yield { type: 'response.output_text.delta', delta: '红色' };
      await finish.promise;
      yield { type: 'response.completed' };
    } },
  });
  const form = new FormData();
  form.set('prompt', '比较附件');
  form.set('model', 'alternate-model');
  for (const name of ['a.png', 'b.jpg', 'doc.pdf', 'speech.wav']) {
    form.append('files', new Blob(['fixture']), name);
  }
  const res = await fetch(url, { method: 'POST', body: form });
  assert.match(res.headers.get('content-type'), /text\/event-stream/);
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  assert.match((await reader.read()).value, /event: delta\ndata: {"text":"红色"}/);
  assert.equal(captured.stream, true);
  assert.equal(captured.model, 'alternate-model');
  const parts = captured.input[0].content;
  assert.deepEqual(parts.map(p => p.type), [
    'input_text', 'input_text', 'input_image', 'input_text', 'input_image', 'input_file', 'input_text',
  ]);
  assert.equal(parts[0].text, '比较附件');
  assert.match(parts[2].image_url, /^data:image\/png;base64,/);
  assert.match(parts[4].image_url, /^data:image\/jpeg;base64,/);
  assert.equal(parts[5].filename, 'doc.pdf');
  assert.match(parts[5].file_data, /^data:application\/pdf;base64,/);
  assert.match(parts[6].text, /maple/);
  finish.resolve();
  assert.match((await reader.read()).value, /event: done/);
  assert.equal((await reader.read()).done, true);
});

test('routes parallel JSON requests to their own model and reports the resolved model', async t => {
  const url = await start(t, { responses: { create: async function* (request) {
    yield { type: 'response.completed', response: { model: request.model + '-snapshot' } };
  } } });
  const catalog = await (await fetch(new URL('/api/models', url))).json();
  assert.deepEqual(catalog, { default_model: 'test-model', models: ['test-model', 'alternate-model'] });
  const ids = ['alternate-model', undefined];
  await Promise.all(ids.map(async model => {
    const res = await fetch(url, { ...jsonRequest, body: JSON.stringify({ prompt: 'hello', model }) });
    assert.equal(await res.text(), 'event: done\ndata: ' + JSON.stringify({ model: (model ?? 'test-model') + '-snapshot' }) + '\n\n');
  }));
});

test('relays completed model and exact token usage', async t => {
  const url = await start(t, { responses: { create: async function* () {
    yield { type: 'response.completed', response: {
      model: 'test-model-snapshot',
      usage: {
        input_tokens: 1200,
        output_tokens: 45,
        total_tokens: 1245,
        input_tokens_details: { cached_tokens: 300 },
        output_tokens_details: { reasoning_tokens: 12 },
      },
    } };
  } } });
  const text = await (await fetch(url, jsonRequest)).text();
  const done = text.split('\n\n').find(frame => frame.startsWith('event: done'));
  assert.ok(done);
  assert.deepEqual(JSON.parse(done.split('\n')[1].slice(6)), {
    model: 'test-model-snapshot',
    usage: {
      input_tokens: 1200,
      output_tokens: 45,
      total_tokens: 1245,
      cached_tokens: 300,
      reasoning_tokens: 12,
    },
  });
});

test('rejects unknown, malformed and duplicate model choices before any upstream work', async t => {
  const url = await start(t, {});
  for (const model of ['unknown', '', null, ['alternate-model']]) {
    const res = await fetch(url, { ...jsonRequest, body: JSON.stringify({ prompt: 'hi', model }) });
    assert.equal(res.status, 400);
    assert.equal((await res.json()).error.code, 'invalid_model');
  }
  const form = new FormData();
  form.set('model', 'unknown');
  form.set('files', new Blob(['fixture']), 'speech.wav');
  const res = await fetch(url, { method: 'POST', body: form });
  assert.equal((await res.json()).error.code, 'invalid_model');
  form.append('model', 'test-model');
  const duplicate = await fetch(url, { method: 'POST', body: form });
  assert.equal((await duplicate.json()).error.code, 'invalid_fields');
});

test('reports an interrupted stream after a partial reply', async t => {
  const url = await start(t, { responses: { create: async function* () {
    yield { type: 'response.output_text.delta', delta: 'partial' };
  } } });
  const text = await (await fetch(url, jsonRequest)).text();
  assert.match(text, /event: delta[\s\S]*partial[\s\S]*event: error[\s\S]*stream_interrupted/);
  assert.doesNotMatch(text, /event: done/);
});

test('propagates client cancellation to the active OpenAI request', { timeout: 5000 }, async t => {
  const aborted = Promise.withResolvers();
  const url = await start(t, { responses: { create: async function* (_request, { signal }) {
    const closed = once(signal, 'abort');
    yield { type: 'response.output_text.delta', delta: 'partial' };
    await closed;
    aborted.resolve(signal.aborted);
  } } });
  const controller = new AbortController();
  const res = await fetch(url, { ...jsonRequest, signal: controller.signal });
  await res.body.getReader().read();
  controller.abort();
  assert.equal(await aborted.promise, true);
});

test('rejects invalid attachments before transcribing and blocks foreign browser origins', async t => {
  let calls = 0;
  const url = await start(t, { audio: { transcriptions: { create: () => { calls++; } } } });
  const form = new FormData();
  form.append('files', new Blob(['audio']), 'first.wav');
  form.append('files', new Blob(['unsupported']), 'last.zip');
  const res = await fetch(url, { method: 'POST', body: form });
  assert.equal(res.status, 415);
  assert.equal((await res.json()).error.code, 'unsupported_file');
  assert.equal(calls, 0);
  const crossOrigin = await fetch(url, { ...jsonRequest, headers: { ...jsonRequest.headers, Origin: 'https://example.org' } });
  assert.equal(crossOrigin.status, 403);
});

test('returns billing errors as HTTP failures without echoing upstream error text', async t => {
  const url = await start(t, { responses: { create: async () => {
    throw Object.assign(new Error('private upstream details'), { status: 429, code: 'insufficient_quota' });
  } } });
  const res = await fetch(url, jsonRequest);
  assert.equal(res.status, 429);
  const body = await res.json();
  assert.equal(body.error.code, 'insufficient_quota');
  assert.doesNotMatch(body.error.message, /private upstream details/);
});

test('passes Skill instructions and a strict structured format to Responses independently from reference text', async t => {
  let captured;
  const url = await start(t, { responses: { create: async function* (request) {
    captured = request;
    yield { type: 'response.output_text.delta', delta: '{"answer":"ok"}' };
    yield { type: 'response.completed' };
  } } });
  const format = { type: 'json_schema', name: 'supplement', strict: true, schema: { type: 'object', additionalProperties: false, properties: { answer: { type: 'string' } }, required: ['answer'] } };
  const response = await fetch(url, { ...jsonRequest, body: JSON.stringify({ prompt: 'Reference document', instructions: 'Use configured Skill rules', format }) });
  assert.equal(response.status, 200);
  assert.match(await response.text(), /event: done/);
  assert.equal(captured.instructions, 'Use configured Skill rules');
  assert.deepEqual(captured.text, { format });
  assert.equal(captured.input[0].content[0].text, 'Reference document');
  assert.equal(captured.store, false);
});

test('rejects malformed instructions and output schemas before invoking Responses', async t => {
  const url = await start(t, {});
  for (const fields of [{ instructions: [] }, { instructions: 'a'.repeat(80001) }, { format: null }, { format: { type: 'text' } }, { format: { type: 'json_schema', name: 'bad name', strict: true, schema: {} } }]) {
    const response = await fetch(url, { ...jsonRequest, body: JSON.stringify({ prompt: 'hi', ...fields }) });
    assert.equal(response.status, 400);
    assert.match((await response.json()).error.code, /^invalid_(instructions|format)$/);
  }
});

test('keeps Skill instructions and structured output when files use multipart input', async t => {
 let captured;
 const url=await start(t,{responses:{create:async function*(request){captured=request;yield {type:'response.completed'};}}});
 const form=new FormData();form.set('prompt','Read the document');form.set('model','test-model');form.set('instructions','Use the configured writing rules');form.set('format',JSON.stringify({type:'json_schema',name:'media_check',strict:true,schema:{type:'object',additionalProperties:false,properties:{answer:{type:'string'}},required:['answer']}}));form.set('files',new Blob(['%PDF-1.4\nfixture']), 'note.pdf');
 const response=await fetch(url,{method:'POST',body:form});assert.equal(response.status,200);assert.match(await response.text(),/event: done/);assert.equal(captured.instructions,'Use the configured writing rules');assert.equal(captured.text.format.name,'media_check');assert(captured.input[0].content.some(item=>item.type==='input_file'));
 form.set('instructions',new Blob(['not text']),'rules.txt');const invalid=await fetch(url,{method:'POST',body:form});assert.equal(invalid.status,400);assert.equal((await invalid.json()).error.code,'invalid_instructions');
});

test('reuses a completed transcript for repeated audio in one service instance', async t => {
 let transcriptions=0;const seen=[];
 const url=await start(t,{audio:{transcriptions:{create:async()=>{transcriptions++;return {text:'reusable spoken context'};}}},responses:{create:async function*(input){seen.push(input.input[0].content);yield {type:'response.completed'};}}});
 for(let i=0;i<2;i++){const form=new FormData();form.set('prompt','Follow up '+i);form.set('files',new Blob(['same audio bytes']),'recording.wav');const response=await fetch(url,{method:'POST',body:form});assert.equal(response.status,200);await response.text();}
 assert.equal(transcriptions,1);assert(seen.every(parts=>parts.some(part=>part.text?.includes('reusable spoken context'))));
});
