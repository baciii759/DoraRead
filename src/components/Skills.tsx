import { useEffect, useRef, useState } from 'react';
import { Check, FileUp, Loader2, Plus, RefreshCw, Sparkles, Trash2 } from 'lucide-react';
import { request } from '../cloud/bridge';
import type { AISkill } from '../cloud/ai';

type SkillDraft = Pick<AISkill, 'name' | 'instructions' | 'enabled'> & Partial<Pick<AISkill, 'id' | 'version'>>;
const empty = (): SkillDraft => ({ name: '', instructions: '', enabled: true });

export default function SkillsPanel({ onChange }: { onChange?: () => void }) {
  const [skills, setSkills] = useState<AISkill[]>([]);
  const [draft, setDraft] = useState<SkillDraft | null>(null);
  const [initial, setInitial] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [deleting, setDeleting] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const alive = useRef(true);
  async function load() {
    setLoading(true);
    try { const value = await request<{ skills: AISkill[] }>('/api/ai/skills'); if (alive.current) setSkills(value.skills); }
    catch (error) { if (alive.current) setError((error as Error).message); }
    finally { if (alive.current) setLoading(false); }
  }
  useEffect(() => { alive.current = true; void load(); return () => { alive.current = false; }; }, []);
  function edit(value: SkillDraft | null) {
    if (draft && JSON.stringify(draft) !== initial && !window.confirm('当前 Skill 尚未保存，是否放弃修改？')) return;
    setDraft(value); setInitial(JSON.stringify(value)); setDeleting(false); setError(''); setMessage('');
  }
  async function save() {
    if (!draft || saving) return;
    setSaving(true); setError(''); setMessage('');
    try {
      const item = await request<AISkill>(draft.id ? `/api/ai/skills/${draft.id}` : '/api/ai/skills', draft.id ? 'PUT' : 'POST', draft);
      if (!alive.current) return;
      setDraft(item); setInitial(JSON.stringify(item)); setMessage('Skill 已保存到云端'); onChange?.(); await load();
    } catch (error) { if (alive.current) setError((error as Error).message); }
    finally { if (alive.current) setSaving(false); }
  }
  async function remove() {
    if (!draft?.id || saving) return;
    setSaving(true); setError('');
    try {
      await request(`/api/ai/skills/${draft.id}`, 'DELETE', { version: draft.version });
      if (!alive.current) return;
      setDraft(null); setInitial(''); setDeleting(false); setMessage('Skill 已删除'); onChange?.(); await load();
    } catch (error) { if (alive.current) setError((error as Error).message); }
    finally { if (alive.current) setSaving(false); }
  }
  async function importFile(file?: File) {
    if (!file) return;
    if (file.size > 32000) { setError('请选择 32 KB 以内的 Markdown 或文本文件'); return; }
    try {
      const instructions = await file.text();
      const name = instructions.match(/^---\r?\n[\s\S]*?^name:\s*(.+)$/m)?.[1]?.trim().replace(/^['"]|['"]$/g, '') || file.name.replace(/\.(md|markdown|txt)$/i, '');
      edit({ name: name.slice(0, 80), instructions, enabled: true });
    } catch { setError('文件读取失败，请重新选择'); }
  }
  return <div className="skills-panel">
    <p className="modal-subtitle">用 Skill 约定回答方式、分析步骤和补充格式。配置保存在云端，电脑和手机共用。</p>
    <div className="skills-toolbar"><button className="subtle-button" disabled={saving} onClick={() => edit(empty())}><Plus size={14}/>新建 Skill</button><button className="subtle-button" disabled={saving} onClick={() => picker.current?.click()}><FileUp size={14}/>导入 SKILL.md</button><button className="icon-button" title="刷新 Skill 列表" aria-label="刷新 Skill 列表" disabled={loading || saving} onClick={() => { setError(''); void load(); }}><RefreshCw size={15} className={loading ? 'spin' : ''}/></button><input ref={picker} type="file" accept=".md,.markdown,.txt" hidden onChange={event => { void importFile(event.target.files?.[0]); event.target.value = ''; }}/></div>
    {error && <div className="ai-error" role="alert"><span>{error}</span></div>}
    {message && <p className="skill-message" role="status"><Check size={14}/>{message}</p>}
    <div className={`skills-layout ${draft ? 'has-editor' : ''}`}>
      <div className="skills-list" aria-label="已保存的 Skill">{skills.map(skill => <button key={skill.id} className={draft?.id === skill.id ? 'selected' : ''} disabled={saving} onClick={() => edit(skill)}><Sparkles size={15}/><span><strong>{skill.name}</strong><small>{skill.enabled ? '默认使用' : '按需选择'}</small></span></button>)}{!skills.length && !loading && <p className="skills-empty">还没有 Skill。新建一个，或导入已有的 SKILL.md。</p>}</div>
      {draft && <form className="skill-editor" onSubmit={event => { event.preventDefault(); void save(); }}>
        <label>Skill 名称<input aria-label="Skill 名称" value={draft.name} maxLength={80} required disabled={saving} placeholder="例如：技术问答补充" onChange={event => setDraft({ ...draft, name: event.target.value })}/></label>
        <label>规则内容<textarea aria-label="Skill 规则" value={draft.instructions} required disabled={saving} placeholder="说明模型应如何分析、组织回答，以及补充文档时应遵循的规则…" onChange={event => setDraft({ ...draft, instructions: event.target.value })}/></label>
        <label className="skill-default"><input type="checkbox" checked={draft.enabled} disabled={saving} onChange={event => setDraft({ ...draft, enabled: event.target.checked })}/>提问时默认选中</label>
        <p className="ai-note">仅使用文本规则；导入文件中的脚本和外部资源不会执行。</p>
        {deleting ? <div className="skill-delete-confirm"><p>删除「{draft.name}」？此操作会同步到所有设备。</p><div><button type="button" className="subtle-button" disabled={saving} onClick={() => setDeleting(false)}>取消</button><button type="button" className="danger" disabled={saving} onClick={() => void remove()}>确认删除</button></div></div> : <div className="skill-editor-actions">{draft.id && <button type="button" className="subtle-button danger" disabled={saving} onClick={() => setDeleting(true)}><Trash2 size={14}/>删除</button>}<button type="submit" className="primary-button" disabled={saving || !draft.name.trim() || !draft.instructions.trim()}>{saving ? <Loader2 size={14} className="spin"/> : <Check size={14}/>}保存 Skill</button></div>}
      </form>}
    </div>
  </div>;
}
