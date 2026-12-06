import MarkdownIt from 'markdown-it';
import footnote from 'markdown-it-footnote';
import taskLists from 'markdown-it-task-lists';
import texmath from 'markdown-it-texmath';
import katex from 'katex';
import hljs from 'highlight.js/lib/common';
import DOMPurify from 'dompurify';
import type { Heading } from '../types';

export function renderMarkdown(source: string, assetBase: string): { html: string; headings: Heading[] } {
  const headings: Heading[] = [];
  const slugs = new Map<string, number>();
  const md = new MarkdownIt({
    html: true, linkify: true, typographer: true, breaks: false,
    highlight(code, language): string {
      const safe = language && hljs.getLanguage(language);
      const output = safe ? hljs.highlight(code, { language, ignoreIllegals: true }).value : md.utils.escapeHtml(code);
      return output;
    },
  }).use(footnote).use(taskLists, { enabled: false, label: true }).use(texmath, { engine: katex, delimiters: 'dollars', katexOptions: { throwOnError: false, trust: false, strict: 'ignore' } });
  const defaultImage = md.renderer.rules.image!;
  md.renderer.rules.image = (tokens, index, options, env, self) => {
    const token = tokens[index], src = String(token.attrGet('src') || '');
    if (!/^(https?:|data:|\/\/)/i.test(src) && !/^[a-z][a-z\d+.-]*:/i.test(src)) {
      const clean = src.replace(/^\.\//, '');
      token.attrSet('src', assetBase + clean.split('/').map(segment => encodeURIComponent(decodeURIComponent(segment))).join('/'));
    }
    token.attrSet('loading', 'lazy');
    return defaultImage(tokens, index, options, env, self);
  };
  md.renderer.rules.heading_open = (tokens, index, options, _env, self) => {
    const inline = tokens[index + 1];
    const text = inline?.children?.map(t => t.type === 'image' ? t.content : t.type === 'text' || t.type === 'code_inline' ? t.content : '').join('') || inline?.content || '';
    const base = text.toLowerCase().replace(/[^\p{L}\p{N}\s_-]/gu, '').trim().replace(/\s+/g, '-') || 'section';
    const count = slugs.get(base) || 0; slugs.set(base, count + 1);
    const id = count ? `${base}-${count}` : base;
    tokens[index].attrSet('id', id);
    headings.push({ id, text, level: Number(tokens[index].tag.slice(1)) });
    return self.renderToken(tokens, index, options);
  };
  const defaultFence = md.renderer.rules.fence!;
  md.renderer.rules.fence = (tokens, index, options, env, self) => {
    const language = tokens[index].info.trim().split(/\s/)[0];
    if (language === 'mermaid') return `<div class="mermaid-source" data-diagram="true">${md.utils.escapeHtml(tokens[index].content)}</div>`;
    const rendered = defaultFence(tokens, index, options, env, self);
    return `<div class="code-block"><div class="code-toolbar" data-no-anchor="true"><span>${md.utils.escapeHtml(language || 'TEXT')}</span><button type="button" data-copy-code="true" title="复制代码">复制</button></div>${rendered}</div>`;
  };
  md.renderer.rules.table_open = () => '<div class="table-scroll"><table>';
  md.renderer.rules.table_close = () => '</table></div>';
  let raw;
  try { raw = md.render(source); }
  catch { raw = `<pre>${md.utils.escapeHtml(source)}</pre>`; }
  const html = DOMPurify.sanitize(raw, {
    ADD_ATTR: ['loading', 'data-no-anchor', 'data-copy-code', 'data-diagram', 'data-line'],
    ALLOW_DATA_ATTR: false,
    FORBID_TAGS: ['script', 'style', 'iframe', 'object', 'embed', 'form', 'textarea', 'video', 'audio'],
    FORBID_ATTR: ['srcset', 'autofocus', 'formaction', 'contenteditable', 'name'],
    ALLOWED_URI_REGEXP: /^(?:(?:https?|mailto|doraread-asset):|data:image\/(?:png|jpeg|gif|webp|avif|svg\+xml);|[^a-z]|[a-z+.-]+(?:[^a-z+.:\d-]|$))/i,
  });
  return { html, headings };
}

export function wordCount(source: string) {
  const clean = source.replace(/```[\s\S]*?```/g, '').replace(/[#*`_>\[\]()~|]/g, ' ');
  const chinese = clean.match(/[\p{Script=Han}]/gu)?.length || 0;
  const words = clean.replace(/[\p{Script=Han}]/gu, ' ').match(/[\p{L}\p{N}]+/gu)?.length || 0;
  return chinese + words;
}
