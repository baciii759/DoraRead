import type { PendingDocumentEdit } from './ai';

const storageKey = 'doraread-pending-edits';
const appliedStorageKey = 'doraread-applied-edits';
const maxAppliedEdits = 24;

export type AppliedDocumentEdit = PendingDocumentEdit & { appliedAt: number };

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

function appliedEdit(value: unknown): value is AppliedDocumentEdit {
  return pendingEdit(value) && typeof (value as Partial<AppliedDocumentEdit>).appliedAt === 'number';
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

export function loadAppliedEdits(): Record<string, AppliedDocumentEdit> {
  try {
    const stored = JSON.parse(localStorage.getItem(appliedStorageKey) || '{}');
    if (!record(stored)) return {};
    const restored: Record<string, AppliedDocumentEdit> = {};
    for (const [turnId, value] of Object.entries(stored)) {
      if (appliedEdit(value) && value.turnId === turnId) restored[turnId] = value;
    }
    return restored;
  } catch {
    return {};
  }
}

export function saveAppliedEdit(value: PendingDocumentEdit) {
  try {
    const stored = loadAppliedEdits();
    stored[value.turnId] = {
      ...value,
      appliedAt: Date.now(),
      preview: { ...value.preview, content: '' },
    };
    const recent = Object.entries(stored)
      .sort((left, right) => right[1].appliedAt - left[1].appliedAt)
      .slice(0, maxAppliedEdits);
    localStorage.setItem(appliedStorageKey, JSON.stringify(Object.fromEntries(recent)));
    return true;
  } catch {
    return false;
  }
}
