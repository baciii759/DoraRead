const byId = id => document.getElementById(id);
const form = byId('request');
const prompt = byId('prompt');
const picker = byId('picker');
const list = byId('files');
const model = byId('model');
const send = byId('send');
const stop = byId('stop');
const status = byId('status');
const answer = byId('answer');
const conversation = byId('conversation');
const newRequest = byId('new-request');
const sidebar = byId('sidebar');
const sidebarToggle = byId('sidebar-toggle');
const mobile = matchMedia('(max-width: 720px)');
const preferenceKey = 'openai-stream-service.model';
const records = [];
let files = [];
let current;
let active;

function modelLabel(id) {
  return id.replace(/^gpt-/, 'GPT-').replace(/-(astra|sol|luna|terra)$/, (_, name) => ' ' + name[0].toUpperCase() + name.slice(1))
    .replace(/-(mini|nano|pro)$/, ' $1');
}

function showError(message = '', element = byId('error')) {
  element.textContent = message;
  element.hidden = !message;
}

function updateForm() {
  prompt.disabled = picker.disabled = newRequest.disabled = Boolean(active);
  model.disabled = Boolean(active) || !model.value;
  send.disabled = Boolean(active) || !model.value || (!prompt.value.trim() && !files.length);
  send.hidden = Boolean(active);
  stop.hidden = !active;
  for (const button of document.querySelectorAll('#files button, #history button')) button.disabled = Boolean(active);
}

async function loadModels() {
  const retry = byId('retry-models');
  retry.hidden = true;
  showError();
  byId('connection').textContent = '正在连接';
  try {
    const res = await fetch('/api/models');
    if (!res.ok) throw new Error();
    const { models, default_model: defaultModel } = await res.json();
    if (!models.includes(defaultModel)) throw new Error();
    let saved;
    try { saved = localStorage.getItem(preferenceKey); } catch { /* Private storage can be unavailable. */ }
    model.replaceChildren(...models.map(id => new Option(modelLabel(id), id)));
    model.value = models.includes(saved) ? saved : defaultModel;
    byId('connection').textContent = '本地服务已连接';
    byId('connection-dot').classList.add('online');
  } catch {
    model.replaceChildren(new Option('模型列表不可用', ''));
    byId('connection').textContent = '连接失败';
    byId('connection-dot').classList.remove('online');
    showError('未能获取回复模型，请确认本地服务已启动。');
    retry.hidden = false;
  }
  updateForm();
}

function setSidebar(open) {
  byId('shell').classList.toggle('drawer-open', open && mobile.matches);
  sidebar.hidden = !open;
  sidebarToggle.setAttribute('aria-expanded', String(open));
  byId('backdrop').hidden = !open || !mobile.matches;
  document.querySelector('main').inert = open && mobile.matches;
  if (mobile.matches) {
    if (open) byId('close-sidebar').focus();
    else if (sidebar.contains(document.activeElement)) sidebarToggle.focus();
  }
}

function sizePrompt() {
  prompt.rows = 2;
  const style = getComputedStyle(prompt);
  const height = prompt.scrollHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom);
  prompt.rows = Math.max(2, Math.min(6, Math.round(height / parseFloat(style.lineHeight))));
}

function renderFiles() {
  list.replaceChildren();
  files.forEach((file, index) => {
    const li = document.createElement('li');
    const name = document.createElement('span');
    name.textContent = name.title = file.name;
    const remove = document.createElement('button');
    remove.type = 'button';
    remove.textContent = '×';
    remove.title = '移除 ' + file.name;
    remove.setAttribute('aria-label', remove.title);
    remove.addEventListener('click', () => {
      files.splice(index, 1);
      showError();
      renderFiles();
    });
    li.append(name, remove);
    list.append(li);
  });
  updateForm();
}

function renderHistory() {
  const history = byId('history');
  history.replaceChildren();
  byId('history-empty').hidden = records.length > 0;
  for (const entry of records) {
    const item = document.createElement('li');
    const button = document.createElement('button');
    button.type = 'button';
    button.textContent = entry.title;
    button.title = entry.title + ' · ' + modelLabel(entry.model);
    button.setAttribute('aria-current', String(entry === current));
    button.addEventListener('click', () => openEntry(entry));
    item.append(button);
    history.append(item);
  }
}

function openEntry(entry) {
  current = entry;
  byId('welcome').hidden = Boolean(entry);
  conversation.hidden = !entry;
  byId('stage').classList.toggle('has-turn', Boolean(entry));
  byId('current-title').textContent = entry?.title ?? '新提问';
  prompt.value = entry?.prompt ?? '';
  sizePrompt();
  files = [...(entry?.files ?? [])];
  if (entry) {
    byId('user-prompt').textContent = entry.prompt;
    byId('user-files').replaceChildren(...files.map(file => {
      const tag = document.createElement('span');
      tag.textContent = file.name;
      return tag;
    }));
    byId('reply-model').textContent = modelLabel(entry.model);
    byId('reply-model').title = entry.resolvedModel || entry.model;
    status.textContent = entry.status;
    answer.textContent = entry.text;
    conversation.scrollTop = 0;
  }
  showError(entry?.error, byId('reply-error'));
  showError();
  renderHistory();
  renderFiles();
  if (mobile.matches) setSidebar(false);
}

picker.addEventListener('change', () => {
  const selected = [...files, ...picker.files];
  picker.value = '';
  if (selected.length > 8) return showError('每次最多选择 8 个附件。');
  if (selected.reduce((size, file) => size + file.size, 0) >= 20 * 1024 * 1024) {
    return showError('请求总计最多 20 MiB，请压缩附件或分次发送。');
  }
  files = selected;
  showError();
  renderFiles();
});

async function readReply(body, output) {
  const reader = body.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = '';
  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) throw new Error('连接提前关闭，已保留收到的内容。');
      buffer += value;
      let boundary;
      while ((boundary = buffer.indexOf('\n\n')) !== -1) {
        const frame = buffer.slice(0, boundary);
        buffer = buffer.slice(boundary + 2);
        const lines = frame.split('\n');
        const type = lines.find(line => line.startsWith('event: '))?.slice(7);
        const data = lines.find(line => line.startsWith('data: '))?.slice(6);
        if (!data) continue;
        const payload = JSON.parse(data);
        if (type === 'error') throw new Error(payload.message);
        if (type === 'done') return payload.model;
        if (type === 'delta') {
          status.textContent = '生成中';
          const follow = conversation.scrollHeight - conversation.scrollTop - conversation.clientHeight < 40;
          output.appendData(payload.text);
          if (follow) conversation.scrollTop = conversation.scrollHeight;
        }
      }
    }
  } finally {
    reader.releaseLock();
  }
}

form.addEventListener('submit', async event => {
  event.preventDefault();
  if (send.disabled || active) return;
  const question = prompt.value.trim();
  const entry = {
    title: question || files.map(file => file.name).join('、'),
    prompt: question, files: [...files], model: model.value, text: '', status: '等待模型',
  };
  const data = new FormData();
  data.set('prompt', question);
  data.set('model', entry.model);
  for (const file of entry.files) data.append('files', file);
  active = new AbortController();
  records.unshift(entry);
  if (records.length > 8) records.pop();
  openEntry(entry);
  const output = document.createTextNode('');
  answer.replaceChildren(output);
  try {
    const res = await fetch('/api/chat', { method: 'POST', body: data, signal: active.signal });
    if (!res.ok) throw new Error((await res.json()).error.message);
    entry.resolvedModel = await readReply(res.body, output);
    byId('reply-model').title = entry.resolvedModel || entry.model;
    entry.status = '已完成';
  } catch (error) {
    if (active.signal.aborted) {
      entry.status = '已停止';
    } else {
      entry.status = '请求失败';
      entry.error = error.message || '连接失败，请检查本地服务。';
      showError(entry.error, byId('reply-error'));
    }
  } finally {
    entry.text = output.data;
    status.textContent = entry.status;
    active = undefined;
    updateForm();
  }
});

prompt.addEventListener('keydown', event => {
  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing && event.keyCode !== 229) {
    event.preventDefault();
    if (!send.disabled) form.requestSubmit();
  }
});
prompt.addEventListener('input', () => { sizePrompt(); updateForm(); });
model.addEventListener('change', () => {
  try { localStorage.setItem(preferenceKey, model.value); } catch { /* Selection still applies to this page. */ }
});
newRequest.addEventListener('click', () => { openEntry(null); prompt.focus(); });
stop.addEventListener('click', () => active?.abort());
sidebarToggle.addEventListener('click', () => setSidebar(sidebar.hidden));
byId('close-sidebar').addEventListener('click', () => { setSidebar(false); sidebarToggle.focus(); });
byId('backdrop').addEventListener('click', () => { setSidebar(false); sidebarToggle.focus(); });
document.addEventListener('keydown', event => {
  if (event.key === 'Escape' && mobile.matches && !sidebar.hidden) { setSidebar(false); sidebarToggle.focus(); }
});
mobile.addEventListener('change', () => setSidebar(!mobile.matches));
byId('retry-models').addEventListener('click', loadModels);
byId('address').textContent = location.host;
setSidebar(!mobile.matches);
updateForm();
loadModels();
