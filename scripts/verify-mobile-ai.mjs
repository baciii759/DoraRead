import fs from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import assert from 'node:assert/strict';
import { chromium, devices } from 'playwright';
import { expect } from '@playwright/test';
import { cloudEndpoint } from './cloud-endpoint.mjs';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const endpoint = await cloudEndpoint();
const credentials = JSON.parse(await fs.readFile(path.join(project, 'private/cloud-account.json'), 'utf8'));
const login = await fetch(endpoint+'/api/login', { method:'POST', headers:{'X-DoraRead-Request':'1','Content-Type':'application/json'}, body:JSON.stringify(credentials) });
assert(login.ok, 'Cloud login failed');
const cookie = login.headers.getSetCookie().find(value=>value.startsWith('doraread_session=')).split(';')[0];
async function api(route) { const response = await fetch(endpoint+route,{headers:{Cookie:cookie}}); assert(response.ok, 'Cloud read failed'); return response.json(); }
assert.equal((await fetch(endpoint+'/api/ai/models')).status, 401);
const models = await api('/api/ai/models'); assert(models.available && models.models.includes(models.default_model));
const bootstrap = await api('/api/bootstrap');
const guide = await api('/api/documents/'+bootstrap.welcomePath.slice(6));
const check = await fetch(endpoint+'/api/ai/ask', { method:'POST', signal:AbortSignal.timeout(65000), headers:{Cookie:cookie,'X-DoraRead-Request':'1','Content-Type':'application/json'}, body:JSON.stringify({ path:guide.path, version:guide.version, model:models.default_model, anchor:{quote:'阅读，是与文字的对话',prefix:'',suffix:''}, question:'这是一项连接验证，请只回答：连接成功。', history:[] }) });
assert(check.ok, 'AI connection verification failed');
const stream = await check.text();
let answer='', chunks=0, done=false;
for (const frame of stream.split('\n\n')) {
  const event=frame.split('\n').find(line=>line.startsWith('event:'))?.slice(6).trim();
  const data=frame.split('\n').find(line=>line.startsWith('data:'))?.slice(5).trim(); if(!data)continue;
  const value=JSON.parse(data); if(event==='delta'){answer+=value.text;chunks++;} if(event==='done')done=true;
}
assert(done && answer.includes('连接成功'), 'OpenAI did not complete the connection check');
const browser=await chromium.launch({channel:'chrome',headless:true});
try {
  const context=await browser.newContext({...devices['iPhone 13'],viewport:{width:390,height:844}});
  await context.addCookies([{name:'doraread_session',value:cookie.slice('doraread_session='.length),url:endpoint,httpOnly:true,secure:true,sameSite:'Strict'}]);
  const page=await context.newPage(); const errors=[];page.on('pageerror',error=>errors.push(error.message));
  await page.goto(endpoint);await expect(page.locator('.markdown-body h1')).toBeVisible();await expect(page.locator('.mobile-navigation')).toBeVisible();await expect(page.locator('.sidebar')).toBeHidden();
  await page.evaluate(()=>{const heading=document.querySelector('.markdown-body h1');const range=document.createRange();range.selectNodeContents(heading);const selection=window.getSelection();selection.removeAllRanges();selection.addRange(range);});
  await page.getByRole('button',{name:'AI 提问',exact:true}).tap();await page.getByRole('button',{name:'展开提问窗口',exact:true}).tap();await expect(page.getByRole('combobox',{name:'回答模型'})).toHaveValue(models.default_model);
  await page.screenshot({path:path.join(project,'docs/screenshots/doraread-mobile-ai-cvm.png'),scale:'css',animations:'disabled'});
  await page.locator('.ai-modal').getByRole('button',{name:'关闭',exact:true}).tap();
  await page.locator('.mobile-navigation').getByRole('button',{name:'旁注',exact:true}).tap();await expect(page.locator('.comments-panel')).toBeVisible();
  const comments=await page.locator('.comment-card').count();
  await page.screenshot({path:path.join(project,'docs/screenshots/doraread-mobile-comments-cvm.png'),scale:'css',animations:'disabled'});
  await page.getByRole('button',{name:'关闭评论面板'}).tap();await page.screenshot({path:path.join(project,'docs/screenshots/doraread-mobile-cvm.png'),scale:'css',animations:'disabled'});
  assert.deepEqual(errors,[]);
  const result={endpoint,mobile:true,selectionAI:true,models:models.models,liveOpenAI:true,streamChunks:chunks,comments,authenticated:true};
  await fs.writeFile(path.join(project,'private/mobile-ai-verification.json'),JSON.stringify(result,null,2),{mode:0o600});
  console.log(JSON.stringify(result,null,2));
} finally { await browser.close(); }
