import type { PendingDocumentEdit } from './ai';

const storageKey = 'folio-pending-edits';

function record(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === 'object' && !Array.isArray(value);
}

function pendingEdit(value: unknown): value is PendingDocumentEdit {
  if (!record(value) || !record(value.preview) || !record(value.preview.stats)) return false;
  return typeof value.turnId === 'string'
    && typeof value.path === 'string'
    && typeof value.version === 'string'
    && typeof value.instruction === 'string'
    && typeof value.model === 'string'
    && Array.isArray(value.feedback)
    && value.feedback.every(item => typeof item === 'string')
    && typeof value.preview.path === 'string'
    && typeof value.preview.version === 'string'
    && typeof value.preview.content === 'string'
    && typeof value.preview.summary === 'string'
    && typeof value.preview.edits === 'number'
    && Array.isArray(value.preview.hunks)
    && typeof value.preview.stats.added === 'number'
    && typeof value.preview.stats.removed === 'number';
}

export function loadPendingEdits(): Record<string, PendingDocumentEdit> {
  try {
    const stored = JSON.parse(localStorage.getItem(storageKey) || '{}');
    if (!record(stored)) return {};
    const restored: Record<string, PendingDocumentEdit> = {};
    for (const [path, value] of Object.entries(stored)) {
      if (pendingEdit(value) && value.path === path && value.preview.path === path) restored[path] = value;
    }
    return restored;
  } catch {
    return {};
  }
}

export function savePendingEdits(value: Record<string, PendingDocumentEdit | undefined>) {
  try {
    const stored = Object.fromEntries(Object.entries(value).filter((entry): entry is [string, PendingDocumentEdit] => !!entry[1]));
    localStorage.setItem(storageKey, JSON.stringify(stored));
    return true;
  } catch {
    return false;
  }
}
