import workerURL from 'pdfjs-dist/legacy/build/pdf.worker.min.mjs?url';
import type { PDFDocumentProxy } from 'pdfjs-dist';
import type { TextContent, TextItem } from 'pdfjs-dist/types/src/display/api';
import type { PDFOutline } from '../types';

export type { PDFDocumentProxy, PDFPageProxy } from 'pdfjs-dist';
let runtime: Promise<typeof import('pdfjs-dist/legacy/build/pdf.mjs')> | undefined;
export async function pdfRuntime() {
  const library = await (runtime ||= import('pdfjs-dist/legacy/build/pdf.mjs'));
  library.GlobalWorkerOptions.workerSrc = workerURL;
  return library;
}
export interface PDFPasswordRequest { name: string; incorrect: boolean; resolve: (password: string | null) => void }
function password(name: string, incorrect: boolean) {
  return new Promise<string | null>(resolve => {
    const event = new CustomEvent<PDFPasswordRequest>('doraread-pdf-password', { cancelable: true, detail: { name, incorrect, resolve } });
    if (window.dispatchEvent(event)) resolve(window.prompt(incorrect ? 'PDF 密码不正确，请重新输入' : '请输入 PDF 密码'));
  });
}
export async function loadPDF(source: string | Uint8Array, name: string) {
  const library = await pdfRuntime();
  const assets = new URL('pdfjs/', document.baseURI).href;
  const task = library.getDocument({ ...(typeof source === 'string' ? { url: source, withCredentials: true } : { data: source.slice() }),
    cMapUrl: assets + 'cmaps/', cMapPacked: true, standardFontDataUrl: assets + 'standard_fonts/', wasmUrl: assets + 'wasm/',
    useSystemFonts: true });
  task.onPassword = (update: (password: string) => void, reason: number) => { void password(name, reason === library.PasswordResponses.INCORRECT_PASSWORD).then(value => { if (value === null) void task.destroy(); else update(value); }); };
  return task;
}
export function textItems(content: TextContent): TextItem[] { return content.items.filter((item): item is TextItem => 'str' in item); }
export function pageText(content: TextContent): string { return textItems(content).map(item => item.str + (item.hasEOL ? '\n' : '')).join(''); }
export async function parsePDF(source: Uint8Array, name: string) {
  const task = await loadPDF(source, name);
  let pdf: PDFDocumentProxy | undefined;
  try {
    pdf = await task.promise;
    if (pdf.numPages > 2000) throw new Error('PDF 超过 2000 页，请拆分后导入');
    const pages: string[] = [], dimensions: { width: number; height: number }[] = [];
    let totalText = 0;
    for (let number = 1; number <= pdf.numPages; number++) {
      if (number === 1 || number % 5 === 0) window.dispatchEvent(new CustomEvent('doraread-pdf-progress', { detail: { name, page: number, total: pdf.numPages } }));
      const page = await pdf.getPage(number), content = await page.getTextContent(), viewport = page.getViewport({ scale: 1 });
      const text = pageText(content); totalText += new TextEncoder().encode(text).byteLength;
      if (totalText > 8 * 1024 * 1024) throw new Error('PDF 提取文字超过 8 MB，请拆分文件');
      pages.push(text); dimensions.push({ width: viewport.width, height: viewport.height }); page.cleanup();
    }
    const labels = await pdf.getPageLabels(), outline: PDFOutline[] = [];
    const visit = async (items: Awaited<ReturnType<PDFDocumentProxy['getOutline']>>, level: number) => {
      for (const item of items || []) {
        if (outline.length >= 3000) break;
        try {
          const dest = typeof item.dest === 'string' ? await pdf!.getDestination(item.dest) : item.dest;
          if (dest?.length) {
            const index = typeof dest[0] === 'number' ? dest[0] : await pdf!.getPageIndex(dest[0]);
            if (index >= 0 && index < pdf!.numPages) outline.push({ title: item.title.slice(0, 500), page: index + 1, level: Math.min(6, level) });
          }
        } catch { /* A malformed outline does not prevent reading the pages. */ }
        await visit(item.items, level + 1);
      }
    };
    await visit(await pdf.getOutline(), 1);
    return { pages, dimensions, labels: labels || [], outline };
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    throw new Error(/destroy|abort|cancel/i.test(message) ? '已取消 PDF 解析' : `PDF 无法解析：${message}`);
  } finally { await task.destroy(); window.dispatchEvent(new CustomEvent('doraread-pdf-progress', { detail: null })); }
}
export function base64Bytes(data: string) { return Uint8Array.from(atob(data), value => value.charCodeAt(0)); }
export async function bytesBase64(bytes: Uint8Array) {
  return new Promise<string>((resolve, reject) => { const reader = new FileReader(); reader.onload = () => resolve(String(reader.result).split(',')[1]); reader.onerror = reject; reader.readAsDataURL(new Blob([bytes.slice().buffer])); });
}
