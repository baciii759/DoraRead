import { test, expect } from '@playwright/test';
import { chromium, webkit, devices } from 'playwright';
import { webkit as compatibleWebkit } from 'playwright-webkit-legacy';
import { createServer } from 'node:http';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir, release } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const project=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'..'),origin='http://127.0.0.1:4405';
for(const engine of ['Chrome desktop','WebKit mobile'])test.describe.serial(`MCP tools with ${engine}`,()=>{
 let directory,service,upstream,tools,browser,page;let calls=0;const errors=[];
 test.beforeAll(async()=>{
  directory=await mkdtemp(path.join(tmpdir(),'doraread-mcp-'));
  tools=createServer(async(req,res)=>{
   const chunks=[];for await(const chunk of req)chunks.push(chunk);const rpc=JSON.parse(Buffer.concat(chunks).toString());
   if(!rpc.id){res.writeHead(202);res.end();return;}
   res.setHeader('Content-Type','application/json');let result,error;
   if(req.headers.authorization!=='Bearer fixture-auth'){res.writeHead(401);res.end('{}');return;}
   if(rpc.method==='initialize')result={protocolVersion:'2025-11-25',capabilities:{tools:{}},serverInfo:{name:'fixture',version:'1'}};
   else if(rpc.method==='tools/list')result={tools:[{name:'lookup',description:'Look up documentation',inputSchema:{type:'object',properties:{query:{type:'string'}},required:['query']}}]};
   else if(rpc.method==='tools/call'){calls++;result={content:[{type:'text',text:'Fixture MCP fact: use a stable prefix.'}]};}
   else error={code:-32601,message:'Unsupported method'};
   res.end(JSON.stringify({jsonrpc:'2.0',id:rpc.id,...(error?{error}:{result})}));
  });await new Promise(resolve=>tools.listen(0,'127.0.0.1',resolve));
  upstream=createServer(async(req,res)=>{
   if(req.url==='/api/models'){res.setHeader('Content-Type','application/json');res.end(JSON.stringify({models:['fixture-model'],default_model:'fixture-model',model_details:{'fixture-model':{context_window:128000}}}));return;}
   let raw='';for await(const data of req)raw+=data;const body=JSON.parse(raw);let text;
   if(body.format?.name==='agent_route')text=JSON.stringify({action:'answer'});
   else if(body.format?.name==='mcp_tool_decision')text=JSON.stringify(body.prompt.includes('Fixture MCP fact:')?{action:'finish',tool:'',arguments:'{}',reason:'资料足够'}:{action:'call',tool:body.prompt.match(/[a-f0-9]{32}:lookup/)[0],arguments:'{"query":"cache"}',reason:'查询缓存资料'});
   else {expect(body.prompt).toContain('Fixture MCP fact:');text='根据 MCP 资料：使用稳定的前缀。';}
   res.writeHead(200,{'Content-Type':'text/event-stream'});res.end('event: delta\ndata: '+JSON.stringify({text})+'\n\nevent: done\ndata: {}\n\n');
  });await new Promise(resolve=>upstream.listen(0,'127.0.0.1',resolve));
  const binary=path.join(project,'deploy/doraread-server-local');expect(spawnSync(binary,['-data',directory,'-init'],{input:JSON.stringify({username:'reader',password:'mcp-fixture-password'})}).status).toBe(0);
  service=spawn(binary,['-data',directory,'-origin',origin,'-listen','127.0.0.1:4405','-static',path.join(project,'dist'),'-examples',path.join(project,'examples')],{env:{...process.env,DORAEVAL_BASE_URL:'',DORAREAD_AI_BRIDGE:'http://127.0.0.1:'+upstream.address().port},stdio:'ignore'});
  await expect.poll(async()=>{try{return(await fetch(origin+'/api/health')).status;}catch{return 0;}}).toBe(200);
  const frozen=process.platform==='darwin'&&Number(release().split('.')[0])<=23;
  browser=engine.includes('Chrome')?await chromium.launch({channel:'chrome',headless:true}):frozen?await compatibleWebkit.launch({executablePath:webkit.executablePath(),headless:true}):await webkit.launch({headless:true});
  const context=await browser.newContext(engine.includes('mobile')?{...devices['iPhone 13'],viewport:{width:390,height:844}}:{viewport:{width:1480,height:950}});
  page=await context.newPage();page.on('pageerror',error=>errors.push(error.message));if(engine.includes('WebKit')&&frozen)Object.defineProperty(Object.getPrototypeOf(page.locator('body')),'_apiName',{value:'Locator'});
  await page.goto(origin);await page.locator('input[name=username]').fill('reader');await page.locator('input[name=password]').fill('mcp-fixture-password');await page.getByRole('button',{name:'进入阅读空间'}).click();await expect(page.locator('.reader-container .markdown-body h1')).toBeVisible();
 });
 test.afterAll(async()=>{if(browser)await browser.close();if(service?.exitCode===null){const done=new Promise(resolve=>service.once('exit',resolve));service.kill();await done;}for(const server of [upstream,tools])if(server)await new Promise(resolve=>{server.close(resolve);server.closeAllConnections();});if(directory)await rm(directory,{recursive:true,force:true});});
 test('configures a remote MCP, tests discovery and uses its result in a conversation',async({},info)=>{
  if(engine.includes('mobile'))await page.locator('.mobile-navigation').getByRole('button',{name:'设置',exact:true}).click();else await page.getByRole('button',{name:'阅读设置 ⌘,',exact:true}).click();
  await page.getByRole('button',{name:/AI MCP.*管理/}).click();const manager=page.getByRole('dialog',{name:'配置 AI MCP',exact:true});
  await manager.getByRole('button',{name:'添加服务',exact:true}).click();await manager.getByRole('textbox',{name:'MCP 名称',exact:true}).fill('Fixture docs');await manager.getByRole('textbox',{name:'MCP 地址',exact:true}).fill('http://127.0.0.1:'+tools.address().port);
  await manager.getByRole('textbox',{name:'MCP 授权头',exact:true}).fill('{"Authorization":"Bearer fixture-auth"}');await manager.getByRole('checkbox',{name:'新会话默认选择'}).check();await manager.getByRole('button',{name:'保存服务',exact:true}).click();
  await manager.getByRole('button',{name:'测试连接',exact:true}).click();await expect(manager).toContainText('连接成功');await expect(manager).toContainText('1 个工具');await expect(manager).not.toContainText('fixture-auth');
  await manager.getByRole('button',{name:'关闭',exact:true}).click();await page.getByRole('button',{name:'AI 对话',exact:true}).click();
  const chat=page.locator('.chat-document-session:not([hidden]) .chat-conversation-instance:not([hidden]) .ai-chat');await expect(chat.getByRole('button',{name:'选择 MCP 与 Skill',exact:true})).toContainText('1');
  await chat.getByRole('button',{name:'选择 MCP 与 Skill',exact:true}).click();await expect(page.getByRole('menuitemcheckbox',{name:/Fixture docs/})).toHaveAttribute('aria-checked','true');await page.keyboard.press('Escape');
  await chat.getByRole('textbox',{name:'AI 对话内容'}).fill('查阅缓存文档');await chat.getByRole('button',{name:'发送',exact:true}).click();await expect(chat.locator('.chat-turn-status').last()).toHaveText('回答完成');await expect(chat.locator('.chat-answer')).toContainText('稳定的前缀');expect(calls).toBe(1);
  await expect(chat.locator('.chat-mcp-activity')).toContainText('工具调用完成');await expect(chat.locator('.chat-mcp-activity .spin')).toHaveCount(0);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);await page.screenshot({path:info.outputPath('mcp-conversation.png'),animations:'disabled'});expect(errors).toEqual([]);
 });
});
