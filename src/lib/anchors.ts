import type { Anchor } from '../types';

export function makeAnchor(text: string, start: number, end: number): Anchor {
  return { quote: text.slice(start, end), start, prefix: text.slice(Math.max(0, start - 48), start), suffix: text.slice(end, end + 48) };
}

export function locateAnchor(text: string, anchor: Anchor): { start: number; end: number } | null {
  if (!anchor.quote) return null;
  const candidates: { start: number; score: number; distance: number }[] = [];
  let from = 0, at: number;
  while ((at = text.indexOf(anchor.quote, from)) !== -1) {
    let score = 0;
    for (let i = 1; i <= anchor.prefix.length && at >= i; i++) {
      if (text[at - i] !== anchor.prefix[anchor.prefix.length - i]) break;
      score++;
    }
    const end = at + anchor.quote.length;
    for (let i = 0; i < anchor.suffix.length; i++) { if (text[end + i] !== anchor.suffix[i]) break; score++; }
    candidates.push({ start: at, score, distance: Math.abs(at - anchor.start) });
    from = at + 1;
  }
  if (!candidates.length) return null;
  candidates.sort((a, b) => b.score - a.score || a.distance - b.distance);
  const best = candidates[0];
  if (candidates[1]?.score === best.score && candidates[1]?.distance === best.distance) return null;
  return { start: best.start, end: best.start + anchor.quote.length };
}

export function findMatches(text: string, query: string, caseSensitive = false): { start: number; end: number }[] {
  if (!query) return [];
  // Regex preserves UTF-16 offsets when case folding expands a Unicode character.
  const expression = new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), caseSensitive ? 'gu' : 'giu');
  const matches = [];
  for (const match of text.matchAll(expression)) {
    matches.push({ start: match.index, end: match.index + match[0].length });
    if (matches.length >= 5000) break;
  }
  return matches;
}

export function textNodes(root: Node): Text[] {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, { acceptNode(node) {
    return node.parentElement?.closest('[data-no-anchor], script, style') ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT;
  } });
  const nodes: Text[] = [];
  let node: Node | null;
  while ((node = walker.nextNode())) nodes.push(node as Text);
  return nodes;
}
export function plainText(root: Node): string { return textNodes(root).map(n => n.data).join(''); }
export function rangeForOffsets(root: Node, start: number, end: number): Range | null {
  const nodes = textNodes(root);
  let offset = 0, range: Range | null = null;
  for (const node of nodes) {
    const next = offset + node.length;
    if (!range && start >= offset && start < next) { range = document.createRange(); range.setStart(node, start - offset); }
    if (range && end <= next) { range.setEnd(node, Math.max(0, end - offset)); return range; }
    offset = next;
  }
  return null;
}
export function captureSelection(root: HTMLElement): { anchor: Anchor; rect: DOMRect } | null {
  const selection = window.getSelection();
  if (!selection?.rangeCount || selection.isCollapsed) return null;
  const range = selection.getRangeAt(0);
  if (!root.contains(range.startContainer) || !root.contains(range.endContainer)) return null;
  const before = document.createRange();
  before.selectNodeContents(root); before.setEnd(range.startContainer, range.startOffset);
  const raw = plainText(range.cloneContents());
  const quote = raw.trim();
  if (!quote || quote.length > 20000) return null;
  const start = plainText(before.cloneContents()).length + raw.indexOf(quote);
  return { anchor: makeAnchor(plainText(root), start, start + quote.length), rect: range.getBoundingClientRect() };
}
