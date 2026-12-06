import { useState, type FormEvent } from 'react';
import { FilePlus2, Loader2 } from 'lucide-react';
import { doraread, isCloud } from '../platform';
import type { ReaderDocument, Recent } from '../types';
import { Modal } from './UI';

interface Props {
  onClose: () => void;
  onCreated: (result: { document: ReaderDocument; recents: Recent[] }) => void;
}

export default function CreateDocument({ onClose, onCreated }: Props) {
  const [title, setTitle] = useState('未命名文档'), [busy, setBusy] = useState(false), [error, setError] = useState('');
  const value = title.trim();
  const validation = !value ? '请输入文档名称' : /[\\/:*?"<>|\u0000-\u001f]/.test(value) ? '名称不能包含 / \\ : * ? " < > | 等特殊字符' : new TextEncoder().encode(value).length > 240 ? '文档名称过长，请控制在 240 字节以内' : '';
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (validation || busy) return;
    setBusy(true); setError('');
    try {
      const result = await doraread.createDocument(value);
      if (result) onCreated(result); else onClose();
    } catch (caught) {
      setError((caught as Error).message);
      setBusy(false);
    }
  }
  return <Modal title="新建文档" className="create-document-modal" onClose={busy ? () => {} : onClose}>
    <p className="modal-subtitle">{isCloud ? '输入名称即可开始写作，文档会自动保存到你的书库。' : '输入名称后选择保存位置，文档会保存在本机并加入书库。'}</p>
    <form className="create-document-form" onSubmit={submit}>
      <label htmlFor="new-document-name">文档名称</label>
      <input id="new-document-name" aria-label="文档名称" autoFocus maxLength={240} value={title} onFocus={event => event.currentTarget.select()} onChange={event => { setTitle(event.target.value); setError(''); }} placeholder="例如：项目笔记"/>
      <small className="create-document-hint">使用 Markdown 格式，正文从同名一级标题开始。</small>
      {(validation || error) && <p className="create-document-error" role="alert">{error || validation}</p>}
      <div className="create-document-actions">
        <button type="button" className="subtle-button" disabled={busy} onClick={onClose}>取消</button>
        <button type="submit" className="primary-button compact" disabled={busy || !!validation}>{busy ? <Loader2 size={14} className="spin"/> : <FilePlus2 size={14}/>}创建文档</button>
      </div>
    </form>
  </Modal>;
}
