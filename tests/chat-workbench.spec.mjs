import { test, expect } from '@playwright/test';
import { chromium, webkit, devices } from 'playwright';
import { webkit as compatibleWebkit } from 'playwright-webkit-legacy';
import { createServer } from 'node:http';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir, release } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const project=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'..'),origin='http://127.0.0.1:4396';
const reference='这是用于引用提问的文档原文。';
const markdown=`# 会话验证\n\n${reference}\n\n## 知识\n\n### 1. 已有问题\n\n已有答案。\n`;
for(const engine of ['Chrome desktop','WebKit mobile'])test.describe.serial(`Conversation workbench with ${engine}`,()=>{
 let directory,service,upstream,browser,context,page,peer,doc,png;
 const requests=[],errors=[];let cancelled=0;
 const conversation=target=>target.locator('.chat-document-session:not([hidden]) .chat-conversation-instance:not([hidden]) .ai-chat');
 const openAI=async target=>{await expect(target.locator('.reader-container .markdown-body h1')).toBeVisible();await expect(async()=>{if(!await conversation(target).isVisible())await target.getByRole('button',{name:'AI 对话',exact:true}).click();await expect(conversation(target)).toBeVisible({timeout:1000});}).toPass({timeout:10000});};
 const history=()=>page.getByRole('dialog',{name:'会话历史',exact:true});
 async function api(target,route,method='GET',data){const response=await target.request.fetch(origin+route,{method,data,headers:{'X-DoraRead-Request':'1','X-DoraRead-Device':await target.evaluate(()=>localStorage.getItem('doraread-device'))||'default'}});expect(response.ok()).toBe(true);return response.json();}
 async function ask(question,done=true){const c=conversation(page);await c.getByRole('textbox',{name:'AI 对话内容'}).fill(question);await c.getByRole('button',{name:'发送',exact:true}).click();if(done){await expect(c.locator('.chat-turn-status').last()).toHaveText('回答完成');}}
 async function showHistory(){await openAI(page);await conversation(page).getByRole('button',{name:'会话历史',exact:true}).click();await expect(history()).toBeVisible();}
 async function newSession(){await conversation(page).getByRole('button',{name:'新建会话',exact:true}).click();await expect(conversation(page).locator('.chat-turn')).toHaveCount(0);await expect(conversation(page).getByRole('textbox',{name:'AI 对话内容'})).toHaveValue('');}
 async function chooseHistory(title){await history().getByRole('textbox',{name:'搜索会话历史'}).fill(title);const item=history().locator('.history-item').filter({hasText:title});await expect(item).toHaveCount(1);await item.locator('.history-open').click();await expect(history()).toHaveCount(0);}
 async function readTurns(target,sessionId){return api(target,'/api/ai/conversations?'+new URLSearchParams({path:doc.path,sessionId}));}
 test.beforeAll(async()=>{
  directory=await mkdtemp(path.join(tmpdir(),'doraread-workbench-'));
  upstream=createServer(async(req,res)=>{
   if(req.url==='/api/models'){res.setHeader('Content-Type','application/json');res.end(JSON.stringify({default_model:'test-model',models:['test-model','other-model'],model_details:{'test-model':{context_window:128000},'other-model':{context_window:128000}}}));return;}
   const chunks=[];for await(const chunk of req)chunks.push(chunk);const bytes=Buffer.concat(chunks);let input;
   if(req.headers['content-type']?.includes('multipart/form-data')){const form=await new Response(bytes,{headers:{'Content-Type':req.headers['content-type']}}).formData();input={prompt:form.get('prompt'),model:form.get('model'),instructions:form.get('instructions'),files:await Promise.all(form.getAll('files').map(async file=>({name:file.name,size:file.size,bytes:Buffer.from(await file.arrayBuffer())}))),format:form.has('format')?JSON.parse(form.get('format')):undefined};}
   else input=JSON.parse(bytes.toString());
   const marker='\n\n用户本次提问：\n',split=input.prompt.lastIndexOf(marker);input.question=split<0?'':input.prompt.slice(split+marker.length);if(split>=0)input.data=JSON.parse(input.prompt.slice(input.prompt.indexOf('\n')+1,split).trim());requests.push(input);
   res.writeHead(200,{'Content-Type':'text/event-stream'});
   if(input.question==='后台生成测试'){res.write('event: delta\ndata: {"text":"后台会话正在回答。"}\n\n');const timer=setTimeout(()=>res.end('event: done\ndata: {}\n\n'),30000);res.on('close',()=>{cancelled++;clearTimeout(timer);});return;}
   if(input.question==='统计口径测试'){res.end('event: delta\ndata: '+JSON.stringify({text:'统计测试回答。'})+'\n\nevent: done\ndata: '+JSON.stringify({usage:{input_tokens:7,output_tokens:2}})+'\n\n');return;}
   if(input.format?.name==='agent_route'){res.end('event: delta\ndata: '+JSON.stringify({text:JSON.stringify({action:'answer'})})+'\n\nevent: done\ndata: {}\n\n');return;}
   if(input.format){const plan={action:'existing',targetId:'h2',title:'',markdown:'根据问答整理的补充。',summary:'补充已有问题。'};res.end('event: delta\ndata: '+JSON.stringify({text:JSON.stringify({changes:[plan]})})+'\n\nevent: done\ndata: {}\n\n');return;}
   res.end('event: delta\ndata: '+JSON.stringify({text:'答复：'+input.question+'。\n\n这是本会话中的独立说明。'})+'\n\nevent: done\ndata: {}\n\n');
  });await new Promise(resolve=>upstream.listen(0,'127.0.0.1',resolve));
  const initialized=spawnSync(path.join(project,'deploy/doraread-server-local'),['-data',path.join(directory,'data'),'-init'],{input:JSON.stringify({username:'reader',password:'a-long-test-password-for-doraread'}),encoding:'utf8'});expect(initialized.status).toBe(0);
  service=spawn(path.join(project,'deploy/doraread-server-local'),['-data',path.join(directory,'data'),'-origin',origin,'-listen','127.0.0.1:4396','-static',path.join(project,'dist'),'-examples',path.join(project,'examples')],{env:{...process.env,DORAREAD_AI_BRIDGE:'http://127.0.0.1:'+upstream.address().port},stdio:'ignore'});
  await expect.poll(async()=>{try{return(await fetch(origin+'/api/health')).status;}catch{return 0;}}).toBe(200);
  const frozen=process.platform==='darwin'&&Number(release().split('.')[0])<=23;
  browser=engine.includes('Chrome')?await chromium.launch({channel:'chrome',headless:true}):frozen?await compatibleWebkit.launch({executablePath:webkit.executablePath(),headless:true}):await webkit.launch({headless:true});
  context=await browser.newContext(engine.includes('mobile')?{...devices['iPhone 13'],viewport:{width:390,height:844}}:{viewport:{width:1480,height:950}});
  page=await context.newPage();page.on('pageerror',error=>errors.push(error.message));if(engine.includes('WebKit')&&frozen)Object.defineProperty(Object.getPrototypeOf(page.locator('body')),'_apiName',{value:'Locator'});
  await page.goto(origin);await page.locator('input[name=username]').fill('reader');await page.locator('input[name=password]').fill('a-long-test-password-for-doraread');await page.getByRole('button',{name:'进入阅读空间'}).click();await expect(page.locator('.reader-container .markdown-body h1')).toBeVisible();
  doc=await api(page,'/api/documents/import','POST',{name:'会话验证.md',content:markdown});
  await api(page,'/api/ai/conversations','POST',{path:doc.path,turn:{id:'00000000-0000-0000-0000-000000000001',context:{path:doc.path,version:doc.version,title:doc.name,scope:'selection',anchor:{quote:reference,start:6,prefix:'',suffix:''}},question:'历史基础问题',answer:'原有历史答复。',model:'test-model',skillIds:[],status:'done',createdAt:Date.now()-5000}});
  await page.evaluate(path=>localStorage.setItem('folio-chat:'+path,JSON.stringify({question:'未发送的旧版草稿',scope:'document',model:'other-model',pending:[]})),doc.path);
  await api(page,'/api/session','PUT',{paths:[doc.path],active:doc.path});await api(page,'/api/prefs','PATCH',{theme:'dark'});await page.reload();await expect(page.locator('.reader-container .markdown-body h1')).toHaveText('会话验证');
  png=Buffer.from(await page.evaluate(()=>{const canvas=document.createElement('canvas');canvas.width=32;canvas.height=32;const ctx=canvas.getContext('2d');ctx.fillStyle='#d63832';ctx.fillRect(0,0,32,32);return canvas.toDataURL('image/png').split(',')[1];}),'base64');
  const peerContext=await browser.newContext({viewport:{width:1480,height:950}});await peerContext.addCookies(await context.cookies());peer=await peerContext.newPage();await peer.goto(origin);await expect(peer.locator('.reader-container .markdown-body h1')).toBeVisible();await api(peer,'/api/session','PUT',{paths:[doc.path],active:doc.path});await peer.reload();await expect(peer.locator('.reader-container .markdown-body h1')).toHaveText('会话验证');
 });
 test.afterAll(async()=>{if(browser)await browser.close();if(service?.exitCode===null){const exited=new Promise(resolve=>service.once('exit',resolve));service.kill();await exited;}if(upstream)await new Promise(resolve=>{upstream.close(resolve);upstream.closeAllConnections();});if(directory)await rm(directory,{recursive:true,force:true});});

 test('restores legacy drafts and creates independent named sessions without mixing context',async()=>{
  await openAI(page);const c=conversation(page);await expect(c.locator('.chat-turn')).toHaveCount(1);await expect(c.getByRole('textbox',{name:'AI 对话内容'})).toHaveValue('未发送的旧版草稿');await expect(c.getByRole('button',{name:'回答模型',exact:true})).toContainText('other-model');
  await showHistory();await history().getByRole('button',{name:'重命名 历史基础问题',exact:true}).click();await history().getByRole('textbox',{name:'会话名称'}).fill('基础学习');await history().getByRole('button',{name:'保存会话名称',exact:true}).click();await expect(history().locator('.history-title')).toContainText('基础学习');await chooseHistory('基础学习');
  await newSession();await ask('新话题：只谈量化');expect(requests.at(-1).data.previousQuestions).toHaveLength(0);
  await showHistory();await chooseHistory('基础学习');await expect(c.locator('.chat-turn')).toHaveCount(1);await expect(c.getByRole('textbox',{name:'AI 对话内容'})).toHaveValue('未发送的旧版草稿');await ask('围绕基础继续问');expect(requests.at(-1).prompt).toContain('历史基础问题');expect(requests.at(-1).prompt).not.toContain('新话题：只谈量化');
 });
 test('searches and restores archived sessions across devices without deleting messages',async({},info)=>{
  await openAI(peer);await conversation(peer).getByRole('button',{name:'会话历史',exact:true}).click();const peerHistory=peer.getByRole('dialog',{name:'会话历史',exact:true});await peerHistory.getByRole('textbox',{name:'搜索会话历史'}).fill('量化');await expect(peerHistory.locator('.history-open')).toHaveCount(1);await peerHistory.locator('.history-open').click();await expect(conversation(peer).locator('.chat-turn')).toHaveCount(1);await expect(conversation(peer).locator('.chat-question')).toContainText('只谈量化');
  await page.reload();await openAI(page);await expect(conversation(page).locator('.chat-turn')).toHaveCount(2);
  await showHistory();await history().getByRole('textbox',{name:'搜索会话历史'}).fill('量化');await history().getByRole('button',{name:'归档 新话题：只谈量化',exact:true}).click();await expect(history().locator('.history-item')).toHaveCount(0);await history().getByRole('checkbox',{name:'已归档'}).check();await expect(history().locator('.history-item')).toHaveCount(1);await page.screenshot({path:info.outputPath('session-history.png'),animations:'disabled'});await history().getByRole('button',{name:'恢复 新话题：只谈量化',exact:true}).click();await expect(history().locator('.history-item')).toHaveCount(0);await history().getByRole('checkbox',{name:'已归档'}).uncheck();await chooseHistory('新话题：只谈量化');await expect(conversation(page).locator('.chat-turn')).toHaveCount(1);
 });
 test('keeps background generation isolated while creating and switching sessions',async()=>{
  await showHistory();await chooseHistory('基础学习');await ask('后台生成测试',false);await expect(conversation(page).locator('.chat-turn').last()).toContainText('后台会话正在回答');
  await newSession();await ask('独立会话C');expect(requests.at(-1).data.previousQuestions).toHaveLength(0);expect(cancelled).toBe(0);
  await showHistory();await chooseHistory('基础学习');await conversation(page).getByRole('button',{name:'停止生成',exact:true}).click();await expect.poll(()=>cancelled).toBeGreaterThan(0);await expect(conversation(page).locator('.chat-turn-status').last()).toHaveText('回答未完成');
 });
 test('sends attachments only on their own turn and keeps the original files in history',async({},info)=>{
  await newSession();const c=conversation(page),chooser=page.waitForEvent('filechooser');await c.getByRole('button',{name:/添加附件/}).click();const wav=Buffer.alloc(364);wav.write('RIFF');wav.writeUInt32LE(356,4);wav.write('WAVE',8);wav.write('fmt ',12);wav.writeUInt32LE(16,16);wav.writeUInt16LE(1,20);wav.writeUInt16LE(1,22);wav.writeUInt32LE(16000,24);wav.writeUInt32LE(32000,28);wav.writeUInt16LE(2,32);wav.writeUInt16LE(16,34);wav.write('data',36);wav.writeUInt32LE(320,40);
  await(await chooser).setFiles([{name:'diagram.png',mimeType:'image/png',buffer:png},{name:'paper.pdf',mimeType:'application/pdf',buffer:Buffer.from('%PDF-1.4\nfixture\n%%EOF')},{name:'voice.wav',mimeType:'audio/wav',buffer:wav}]);await expect(c.locator('.chat-file')).toHaveCount(3);await expect(c.locator('.chat-attach-button')).toContainText('添加附件');await expect.poll(()=>c.getByRole('img',{name:'diagram.png'}).evaluate(img=>img.naturalWidth)).toBe(32);
  await ask('比较三个附件');expect(requests.at(-1).files.map(file=>file.name)).toEqual(['diagram.png','paper.pdf','voice.wav']);expect(requests.at(-1).files[0].bytes.equals(png)).toBe(true);expect(requests.at(-1).instructions).toContain('附件');
  const id=await c.locator('..').getAttribute('data-session-id');const stored=await readTurns(page,id);expect(stored.turns[0].attachments).toHaveLength(3);await ask('这张图还说明什么');expect(requests.at(-1).files||[]).toHaveLength(0);expect(requests.at(-1).data.availableAttachments).toBeUndefined();await page.screenshot({path:info.outputPath('multimodal-conversation.png'),animations:'disabled'});
  await page.reload();await openAI(page);await expect(conversation(page).locator('.chat-turn')).toHaveCount(2);await expect(conversation(page).locator('.chat-turn').first().locator('.chat-file')).toHaveCount(3);await conversation(page).getByRole('textbox',{name:'AI 对话内容'}).evaluate((el,bytes)=>{const transfer=new DataTransfer();transfer.items.add(new File([new Uint8Array(bytes)],'pasted.png',{type:'image/png'}));el.dispatchEvent(new ClipboardEvent('paste',{bubbles:true,cancelable:true,clipboardData:transfer}));},[...png]);await expect(conversation(page).locator('.chat-composer .chat-file')).toHaveCount(1);await conversation(page).getByRole('button',{name:'移除附件 pasted.png',exact:true}).click();
 });
 test('quotes whole notes and individual replies and detects edited citation sources',async()=>{
  await newSession();if(engine.includes('mobile'))await page.locator('.mobile-navigation').getByRole('button',{name:'阅读',exact:true}).click();
  await page.evaluate(async text=>{const el=document.querySelector('.reader-container .markdown-body p');el.scrollIntoView({block:'center'});await new Promise(resolve=>requestAnimationFrame(resolve));const range=document.createRange();range.selectNodeContents(el);window.getSelection().removeAllRanges();window.getSelection().addRange(range);},reference);
  await page.locator('.selection-toolbar').getByRole('button',{name:'评论',exact:true}).click();await page.getByRole('textbox',{name:'评论内容（支持 Markdown）',exact:true}).fill('旁注中需要解释的独特观点。');await page.getByRole('button',{name:'发布',exact:true}).click();await page.getByRole('button',{name:'引用旁注到 AI',exact:true}).click();await expect(conversation(page).locator('.chat-reference')).toContainText('独特观点');await ask('解释这条旁注');expect(requests.at(-1).data.commentCitation.text).toContain('独特观点');expect(requests.at(-1).data.selectedText).toBe(reference);
  await page.getByRole('tab',{name:/^旁注/}).click();await page.getByRole('button',{name:'评论操作',exact:true}).first().click();await page.getByRole('menuitem',{name:'编辑',exact:true}).click();await page.getByRole('textbox',{name:'编辑评论（支持 Markdown）',exact:true}).fill('修改后的新观点。');await page.locator('.inline-actions').getByRole('button',{name:'保存',exact:true}).click();await page.getByRole('tab',{name:'AI 对话',exact:true}).click();const count=requests.length;await ask('继续解释',false);await expect(conversation(page).getByRole('alert')).toContainText('旁注已更新');expect(requests.length).toBe(count);
  await page.getByRole('tab',{name:/^旁注/}).click();await page.getByRole('button',{name:'评论操作',exact:true}).first().click();await page.getByRole('menuitem',{name:'引用到 AI',exact:true}).click();await expect(conversation(page).locator('.chat-reference')).toContainText('修改后的新观点');await ask('解释修改后的旁注');expect(requests.at(-1).data.commentCitation.messageId).toBeTruthy();expect(requests.at(-1).data.commentCitation.text).toBe('修改后的新观点。');
 });
 test('opens history from another document and stores expanded-window questions in the selected session',async()=>{
  const other=await api(page,'/api/documents/import','POST',{name:'另一份会话资料.md',content:'# 另一份会话资料\n\n独立文档内容。'});if(engine.includes('mobile')){await page.locator('.mobile-navigation').getByRole('button',{name:'阅读',exact:true}).click();await page.locator('.mobile-navigation').getByRole('button',{name:'书库',exact:true}).click();}await page.getByRole('button',{name:'另一份会话资料',exact:true}).click();await expect(page.locator('.reader-container .markdown-body h1')).toHaveText('另一份会话资料');if(engine.includes('mobile'))await openAI(page);await ask('另一个文档的问题');
  await showHistory();await history().getByRole('button',{name:'全部文档',exact:true}).click();await chooseHistory('解释这条旁注');await expect(page.locator('.reader-container .markdown-body h1')).toHaveText('会话验证');await expect(conversation(page).locator('.chat-messages')).toContainText('解释修改后的旁注');
  await newSession();await conversation(page).getByRole('textbox',{name:'AI 对话内容'}).fill('展开窗口的问题');await conversation(page).getByRole('button',{name:'展开提问窗口',exact:true}).click();const modal=page.locator('.ai-modal');await modal.getByRole('button',{name:'发送问题',exact:true}).click();await expect(modal.locator('.ai-answer-heading')).toContainText('回答完成');await modal.getByRole('button',{name:'关闭',exact:true}).click();if(engine.includes('mobile'))await openAI(page);await expect(conversation(page).locator('.chat-turn')).toHaveCount(1);await expect(conversation(page).locator('.chat-messages')).toContainText('展开窗口的问题');
  expect(errors).toEqual([]);
 });
 test('shows complete pending history and immutable per-turn requests on desktop and mobile',async({},info)=>{
  await openAI(page);await newSession();
  for(let index=1;index<=6;index++) await ask(`上下文第${index}轮`);
  expect(requests.at(-1).data.previousQuestions).toHaveLength(5);
  expect(requests.at(-1).prompt).toContain('上下文第1轮');
  const c=conversation(page),before=requests.length;
  await c.getByRole('button',{name:'查看会话上下文',exact:true}).click();
  const popup=page.getByRole('dialog',{name:'当前会话上下文',exact:true});
  await expect(popup).toContainText('历史共 6 轮');
  await popup.getByRole('button',{name:/对话历史/}).click();
  await expect(popup.locator('pre')).toContainText('上下文第1轮');
  expect(requests.length).toBe(before);
  const box=await popup.boundingBox(),viewport=page.viewportSize();
  expect(box.x).toBeGreaterThanOrEqual(0);expect(box.x+box.width).toBeLessThanOrEqual(viewport.width+1);
  expect(box.y).toBeGreaterThanOrEqual(0);expect(box.y+box.height).toBeLessThanOrEqual(viewport.height+1);
  await page.screenshot({path:info.outputPath('conversation-context.png'),animations:'disabled'});
  await page.keyboard.press('Escape');await expect(popup).toHaveCount(0);
  await page.route('**/api/ai/context/turn?*',route=>route.fulfill({json:{configured:true,traces:[{trace:{id:'tr_ui_fixture',name:'agent',status:'ERROR'},entries:[
   {id:'app',type:'LLM',name:'answer',status:'ERROR',latency_ms:20,input:'full original input',attributes:{'doraeval.call.request':{captureLevel:'application',prompt:'stored application context'}}},
   {id:'provider',type:'TOOL',name:'provider HTTP',status:'ERROR',parent_observation_id:'app',latency_ms:10,attributes:{'doraeval.call.request':{captureLevel:'provider',payload:{model:'test-model',messages:[{role:'system',content:'IMMUTABLE SYSTEM RULES'}]}},'doraeval.error':{httpStatus:429,requestId:'req-fixture',stacktrace:'caller -> provider'}}}
  ]}]}}));
  await c.getByRole('button',{name:'查看此轮上下文',exact:true}).last().click();
  const modal=page.getByRole('dialog',{name:'本轮调用上下文',exact:true});
  await expect(modal).toContainText('IMMUTABLE SYSTEM RULES');await expect(modal).toContainText('req-fixture');
  await modal.getByRole('checkbox',{name:'只看异常'}).check();
  await page.screenshot({path:info.outputPath('turn-context-call-chain.png'),animations:'disabled'});
  await modal.getByRole('button',{name:'关闭',exact:true}).click();await page.unroute('**/api/ai/context/turn?*');
  expect(errors).toEqual([]);
 });

 test('keeps context usage visible when pinning a hover preview',async({},info)=>{
  await openAI(page);
  await page.route('**/api/ai/context/preview',async route=>{
   const response=await route.fetch(),data=await response.json();
   if(route.request().postDataJSON().contextDetails)await new Promise(resolve=>setTimeout(resolve,350));
   await route.fulfill({response,json:data});
  });
  const trigger=conversation(page).getByRole('button',{name:'查看会话上下文',exact:true});
  await trigger.hover();
  const popup=page.getByRole('dialog',{name:'当前会话上下文',exact:true});
  await expect(popup.locator('.context-token-count')).toContainText('Token');
  const text=await popup.locator('.context-token-count').innerText();
  await page.evaluate(()=>{
   window.contextPinFrames=[];window.contextPinDone=false;
   const until=performance.now()+700;
   const sample=()=>{
    const el=document.querySelector('.context-popover');
    window.contextPinFrames.push({expanded:!!el?.classList.contains('is-expanded'),visible:!!el&&getComputedStyle(el).visibility!=='hidden',tokens:el?.querySelector('.context-token-count')?.textContent||''});
    if(performance.now()<until)requestAnimationFrame(sample);else window.contextPinDone=true;
   };requestAnimationFrame(sample);
  });
  await trigger.click();
  await page.waitForFunction(()=>window.contextPinDone);
  const frames=await page.evaluate(()=>window.contextPinFrames),expanded=frames.filter(frame=>frame.expanded);
  expect(expanded.length).toBeGreaterThan(5);
  expect(expanded.every(frame=>frame.visible&&frame.tokens.replace(/\s/g,'')===text.replace(/\s/g,''))).toBe(true);
  const first=frames.findIndex(frame=>frame.expanded);
  expect(frames.slice(first).every(frame=>frame.expanded&&frame.visible)).toBe(true);
  await page.mouse.move(5,5);await page.waitForTimeout(200);await expect(popup).toBeVisible();
  await popup.getByRole('button',{name:/对话历史/}).click();
  await expect(popup.locator('pre')).not.toBeEmpty();
  await page.screenshot({path:info.outputPath('context-without-flicker.png'),animations:'disabled'});
  await page.keyboard.press('Escape');await expect(popup).toHaveCount(0);
  await trigger.click();await expect(popup).toContainText('当前待发送');
  await popup.getByRole('button',{name:'关闭上下文',exact:true}).click();await expect(popup).toHaveCount(0);
  await page.unrouteAll({behavior:'wait'});expect(errors).toEqual([]);
 });

 test('separates the pending estimate from the previous measured usage',async()=>{
  await openAI(page);await newSession();await ask('统计口径测试');
  await conversation(page).getByRole('button',{name:'查看会话上下文',exact:true}).click();
  const popup=page.getByRole('dialog',{name:'当前会话上下文',exact:true});
  await expect(popup.getByRole('tab',{name:'当前预估'})).toHaveAttribute('aria-selected','true');
  await expect(popup).toContainText('历史共');await expect(popup.locator('.context-token-count')).not.toContainText('已用');
  await popup.getByRole('tab',{name:'最近实测'}).click();
  await expect(popup.locator('.context-token-count')).toContainText('9 Token');
  await expect(popup.locator('.context-sections')).toHaveCount(0);
  await expect(popup).toContainText('已完成请求');
  await popup.getByRole('tab',{name:'当前预估'}).click();await expect(popup.locator('.context-sections')).toBeVisible();
  await page.keyboard.press('Escape');
 });
 test('opens all documents in the content area including files removed from recents',async()=>{
  const hidden=await api(page,'/api/documents/import','POST',{name:'未列入最近阅读.md',content:'# 完整书库验证\n\n仍然保存在云端资料库。'});
  await api(page,'/api/documents/'+hidden.path.slice(6)+'/recent','DELETE');
  if(engine.includes('mobile'))await page.locator('.mobile-navigation').getByRole('button',{name:'书库',exact:true}).click();
  await page.getByRole('button',{name:'查看所有文档',exact:true}).click();
  const library=page.getByRole('region',{name:'全部文档',exact:true});await expect(library).toBeVisible();
  await library.getByRole('textbox',{name:'搜索全部文档'}).fill('未列入最近');
  await expect(library.getByRole('button',{name:'阅读 未列入最近阅读.md',exact:true})).toBeVisible();
  await library.getByRole('button',{name:'阅读 未列入最近阅读.md',exact:true}).click();
  await expect(page.locator('.reader-container .markdown-body h1')).toHaveText('完整书库验证');
  await expect(library).toHaveCount(0);expect(errors).toEqual([]);
 });

});
