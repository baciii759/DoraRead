import { test, expect } from '@playwright/test';
import { _electron as electron } from 'playwright';
import { mkdtemp, mkdir, writeFile, realpath, rm } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const require = createRequire(import.meta.url);
const { Store } = require('../electron/core.cjs');
const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
let app, page, directory;
const geometry = locator => locator.evaluate(element => ({
  height: element.clientHeight, width: element.clientWidth,
  scrollHeight: element.scrollHeight, scrollWidth: element.scrollWidth,
  scrollTop: element.scrollTop, scrollLeft: element.scrollLeft,
}));
async function expectClickable(locator) {
  await expect(locator).toBeVisible();
  expect(await locator.evaluate(element => {
    const box = element.getBoundingClientRect();
    const top = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2);
    return top === element || element.contains(top);
  })).toBe(true);
}

test.describe.serial('Dropdown clipping and scroll regression', () => {
  test.beforeAll(async () => {
    directory = await realpath(await mkdtemp(path.join(tmpdir(), 'doraread-menus-')));
    const documentPath = path.join(directory, '阅读记录.md');
    const anotherPath = path.join(directory, '另一份文档.md');
    await writeFile(documentPath, '# 阅读记录\n\n这是评论对应的原文。\n\n## 第二节\n\n正文保持原来的位置。');
    await writeFile(anotherPath, '# 另一份文档');
    const store = new Store(path.join(directory, 'data'));
    store.touch(anotherPath, '另一份文档');
    store.touch(documentPath, '阅读记录');
    store.updateDocument(documentPath, {
      scroll: 0, bookmarks: [],
      comments: [{ id: 'thread', anchor: { quote: '这是评论对应的原文。', start: 5, prefix: '', suffix: '' }, resolved: false, createdAt: 1,
        messages: Array.from({ length: 14 }, (_, i) => ({ id: `message-${i}`, author: '读者', createdAt: 1000 + i, text: `第 ${i + 1} 条补充。这是一段用来确认评论菜单不会影响滚动区域的文字。` })) }],
    });
    store.state.session = { paths: [documentPath], active: documentPath }; store.flush();
    app = await electron.launch({ args: [project], env: { ...process.env, DORAREAD_ALLOW_MULTIPLE: '1', DORAREAD_DATA_DIR: path.join(directory, 'data') } });
    page = await app.firstWindow();
    await expect(page.locator('.loading-screen')).toHaveCount(0);
    await expect(page.locator('.markdown-body h1')).toHaveText('阅读记录');
  });
  test.afterAll(async () => { if (app) await app.close(); if (directory) await rm(directory, { recursive: true, force: true }); });

  test('recent-file dropdown stays clickable beyond the list without adding scrollbars', async () => {
    const list = page.locator('.recent-files');
    const before = await geometry(list);
    const trigger = page.getByRole('button', { name: '管理 阅读记录.md', exact: true });
    await trigger.click();
    await expectClickable(page.locator('.recent-context').getByRole('menuitem', { name: '置顶文件', exact: true }));
    await expectClickable(page.locator('.recent-context').getByRole('menuitem', { name: '移出最近列表', exact: true }));
    expect(await geometry(list)).toEqual(before);
    await page.locator('.recent-context').getByRole('menuitem', { name: '置顶文件', exact: true }).click();
    await expect(page.locator('.recent-context')).toHaveCount(0);
    await trigger.click();
    await expect(page.locator('.recent-context').getByRole('menuitem', { name: '取消置顶', exact: true })).toBeVisible();
    await page.keyboard.press('ArrowUp');
    await expect(page.locator('.recent-context').getByRole('menuitem', { name: '移出最近列表', exact: true })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(page.locator('.recent-context')).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await trigger.click();
    await page.getByRole('textbox', { name: '查找最近文件' }).click();
    await expect(page.locator('.recent-context')).toHaveCount(0);
  });

  test('a bottom-edge comment dropdown flips upward and preserves the comments scroll area', async () => {
    await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1000, 620));
    const trigger = page.getByRole('button', { name: '评论操作', exact: true }).nth(8);
    await trigger.evaluate(element => {
      const scroller = document.querySelector('.comments-scroll');
      scroller.scrollTop += element.getBoundingClientRect().bottom - scroller.getBoundingClientRect().bottom + 2;
    });
    const before = await geometry(page.locator('.comments-scroll'));
    await trigger.click();
    const menu = page.locator('.mini-menu');
    await expectClickable(menu.getByRole('menuitem', { name: '编辑', exact: true }));
    await expectClickable(menu.getByRole('menuitem', { name: '删除回复', exact: true }));
    expect(await geometry(page.locator('.comments-scroll'))).toEqual(before);
    const menuBounds = await menu.boundingBox(), triggerBounds = await trigger.boundingBox();
    expect(menuBounds.y + menuBounds.height).toBeLessThanOrEqual(triggerBounds.y);
    await menu.getByRole('menuitem', { name: '编辑', exact: true }).click();
    await expect(page.getByRole('textbox', { name: '编辑评论' })).toBeVisible();
    await page.getByRole('textbox', { name: '编辑评论' }).fill('菜单已经完整显示。');
    await page.locator('.inline-actions').getByRole('button', { name: '保存', exact: true }).click();
    await expect(page.getByText('菜单已经完整显示。', { exact: false })).toBeVisible();
  });

  test('long recent lists and the main menu retain their scroll geometry and dismiss correctly', async () => {
    const files = [];
    for (let i = 0; i < 12; i++) { const file = path.join(directory, `更多记录-${i}.md`); await writeFile(file, '# 更多记录'); files.push(file); }
    await app.evaluate(({ dialog }, files) => { dialog.showOpenDialog = async () => ({ canceled: false, filePaths: files }); }, files);
    await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].webContents.send('command', 'open'));
    await expect(page.locator('.recent-file')).toHaveCount(14);
    const list = page.locator('.recent-files');
    await list.evaluate(el => { el.scrollTop = el.scrollHeight; });
    const trigger = page.getByRole('button', { name: '管理 另一份文档.md', exact: true });
    await trigger.hover();
    const before = await geometry(list);
    await trigger.click();
    await expectClickable(page.locator('.recent-context').getByRole('menuitem', { name: '移出最近列表', exact: true }));
    expect(await geometry(list)).toEqual(before);
    await list.evaluate(el => { el.scrollTop -= 20; });
    await expect(page.locator('.recent-context')).toHaveCount(0);
    const rootBefore = await page.locator('.workspace').evaluate(el => ({ width: el.scrollWidth, height: el.scrollHeight }));
    await page.getByRole('button', { name: '更多操作', exact: true }).click();
    await expectClickable(page.locator('.more-menu').getByRole('menuitem', { name: /键盘快捷键/ }));
    expect(await page.locator('.workspace').evaluate(el => ({ width: el.scrollWidth, height: el.scrollHeight }))).toEqual(rootBefore);
    const box = await page.locator('.more-menu').boundingBox();
    expect(box.y).toBeGreaterThanOrEqual(8);
    expect(box.y + box.height).toBeLessThanOrEqual((await page.evaluate(() => innerHeight)) - 8);
    await page.locator('.more-menu').getByRole('menuitem', { name: /键盘快捷键/ }).click();
    await expect(page.getByRole('dialog', { name: '让阅读顺手一点' })).toBeVisible();
    await expect(page.locator('.more-menu')).toHaveCount(0);
    await page.getByRole('dialog').getByRole('button', { name: '关闭', exact: true }).click();
    await mkdir(path.join(project, 'docs/screenshots'), { recursive: true });
    await trigger.click();
    // A queued event from revealing a partially clipped trigger must not dismiss it.
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await expectClickable(page.locator('.recent-context').getByRole('menuitem', { name: '移出最近列表', exact: true }));
    await page.screenshot({ path: path.join(project, 'docs/screenshots/doraread-menu-fixed.png'), animations: 'disabled' });
    await expect(page.locator('.recent-context')).toBeVisible();
  });
});
