import { test, expect } from '@playwright/test';
import { _electron as electron } from 'playwright';
import { mkdtemp, writeFile, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { testPDF } from './fixtures/pdf.mjs';

test('native PDF import, original export and catalog work with an isolated profile',async()=>{
 const project=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'..'),directory=await mkdtemp(path.join(tmpdir(),'doraread-native-pdf-')),source=path.join(directory,'阅读.pdf'),output=path.join(directory,'原件副本.pdf');let app;const errors=[];
 try{
  await writeFile(source,testPDF());
  app=await electron.launch({args:[project],env:{...process.env,DORAREAD_ALLOW_MULTIPLE:'1',DORAREAD_DATA_DIR:path.join(directory,'data')}});const page=await app.firstWindow();page.on('pageerror',error=>errors.push(error.message));
  await expect(page.locator('.reader-container .markdown-body h1')).toBeVisible();
  await app.evaluate(({dialog},source)=>{dialog.showOpenDialog=async()=>({canceled:false,filePaths:[source]});},source);
  await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].webContents.send('command','open'));
  await expect(page.locator('.pdf-text-layer').first()).toContainText('中文解析验证');
  await app.evaluate(({dialog},output)=>{dialog.showSaveDialog=async()=>({canceled:false,filePath:output});},output);
  await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].webContents.send('command','export-pdf'));
  await expect.poll(async()=>{try{return(await readFile(output)).equals(testPDF());}catch{return false;}}).toBe(true);
  await page.evaluate(async source=>{await window.doraread.removeRecent(source);},source);
  await page.getByRole('button',{name:'查看所有文档',exact:true}).click();
  await expect(page.getByRole('region',{name:'全部文档'}).getByRole('button',{name:'阅读 阅读.pdf',exact:true})).toBeVisible();
  expect((await readFile(source)).equals(testPDF())).toBe(true);expect(errors).toEqual([]);
 } finally {if(app)await app.close();await rm(directory,{recursive:true,force:true});}
});
