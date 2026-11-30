import { useEffect, useRef, useState } from 'react';
import { Check, CheckCircle2, ChevronDown, ChevronRight, Loader2, Network, Plus, Save, Settings2, Trash2, Upload, X } from 'lucide-react';
import { context7Preset, mcpServers, removeMCP, saveMCP, testMCP, type MCPServer } from '../cloud/mcp';
import FloatingMenu from './FloatingMenu';
import { StyledSelect } from './UI';

export function MCPPicker({ servers, selected, onChange, onManage, disabled }: { servers: MCPServer[]; selected: string[]; onChange: (ids: string[]) => void; onManage: () => void; disabled?: boolean }) {
  const [open, setOpen] = useState(false), [query, setQuery] = useState(''); const anchor = useRef<HTMLButtonElement>(null);
  const available = servers.filter(item => item.enabled && (item.name + item.url).toLowerCase().includes(query.toLowerCase()));
  const atLimit = selected.length >= 8;
  return <><button type="button" ref={anchor} className={`mcp-picker-trigger${open ? ' is-open' : ''}`} aria-label="选择 MCP" aria-haspopup="menu" aria-expanded={open} disabled={disabled} onClick={() => setOpen(!open)}><Network size={14}/><span>MCP</span>{selected.length > 0 && <small>{selected.length}</small>}<ChevronDown size={12}/></button><FloatingMenu open={open} anchorRef={anchor} onClose={() => { setOpen(false); setQuery(''); }} label="选择 MCP" className="mcp-picker-menu"><div className="mcp-picker-header"><span>使用 MCP</span><small aria-live="polite">已选 {selected.length} / 8</small></div>{servers.length > 4 && <input className="mcp-picker-search" autoFocus aria-label="搜索 MCP 服务" value={query} placeholder="搜索服务…" onChange={event => setQuery(event.target.value)}/>}<div className="mcp-picker-list">{available.map(server => {
    const isSelected = selected.includes(server.id);
    return <button key={server.id} type="button" role="menuitemcheckbox" aria-checked={isSelected} tabIndex={-1} title={server.name} className={`mcp-picker-item${isSelected ? ' is-selected' : ''}`} disabled={!isSelected && atLimit} onFocus={event => event.currentTarget.scrollIntoView({ block: 'nearest' })} onClick={event => {
      event.stopPropagation();
      onChange(isSelected ? selected.filter(id => id !== server.id) : atLimit ? selected : [...selected, server.id]);
    }}><span className="mcp-picker-icon" aria-hidden="true"><Network size={14}/></span><span className="mcp-picker-text"><strong className="mcp-picker-name">{server.name}</strong><small>{server.tools.length ? `${server.tools.length} 个工具` : '发送时发现工具'}</small></span><span className="mcp-picker-check" aria-hidden="true">{isSelected && <Check size={15}/>}</span></button>;
  })}{!available.length && <div className="mcp-picker-empty">还没有可用服务</div>}</div><div className="mcp-picker-footer"><button type="button" role="menuitem" tabIndex={-1} className="mcp-picker-manage" onClick={() => { setOpen(false); onManage(); }}><Settings2 size={14}/><span>管理 MCP</span><ChevronRight size={14}/></button></div></FloatingMenu></>;
}

export default function MCPManager({ onChange }: { onChange?: () => void }) {
  const [servers, setServers] = useState<MCPServer[]>([]), [loading, setLoading] = useState(true), [error, setError] = useState(''), [message, setMessage] = useState('');
  const [editing, setEditing] = useState<Partial<MCPServer> | null>(null), [headers, setHeaders] = useState(''), [clearHeaders, setClearHeaders] = useState(false), [busy, setBusy] = useState(''), [confirmDelete, setConfirmDelete] = useState('');
  const file = useRef<HTMLInputElement>(null), alive = useRef(true);
  const refresh = async () => { const value = await mcpServers(); if (alive.current) setServers(value.servers); };
  useEffect(() => { alive.current = true; void refresh().catch(error => setError(error.message)).finally(() => setLoading(false)); return () => { alive.current = false; }; }, []);
  async function mutate(work: () => Promise<unknown>, id: string, success = '') {
    setBusy(id); setError(''); setMessage('');
    try { await work(); if (alive.current) { await refresh(); setMessage(success); onChange?.(); } }
    catch (error) { if (alive.current) setError((error as Error).message); }
    finally { if (alive.current) setBusy(''); }
  }
  function edit(server?: MCPServer) { setEditing(server ? { ...server } : { name: '', url: '', transport: 'streamable-http', enabled: true, default: false }); setHeaders(''); setClearHeaders(false); setError(''); }
  async function save() {
    if (!editing) return;
    let parsed: Record<string, string> | undefined;
    try { if (headers.trim()) { parsed = JSON.parse(headers); if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed) || Object.values(parsed).some(value => typeof value !== 'string')) throw new Error(); } else if (clearHeaders) parsed = {}; }
    catch { setError('授权头应为 JSON 对象，例如 {"Authorization":"Bearer …"}'); return; }
    await mutate(async () => { await saveMCP({ ...editing, headers: parsed }); setEditing(null); }, 'save', 'MCP 配置已保存');
  }
  async function importJSON(input: File) {
    if (input.size > 256 * 1024) { setError('配置文件超过 256 KB'); return; }
    try {
      const raw = JSON.parse(await input.text()), values = raw.mcpServers || raw.servers || raw;
      const imported = Object.entries(values).map(([name, value]) => {
        const item = value as Record<string, unknown>; if (!item || typeof (item.url || item.serverUrl) !== 'string' || item.command) throw new Error('导入支持远程 HTTP/SSE 配置；stdio 服务请先部署为远程端点');
        return { name, url: String(item.url || item.serverUrl), transport: (item.type === 'sse' || item.transport === 'sse' ? 'sse' : 'streamable-http') as MCPServer['transport'], enabled: true, default: false, headers: item.headers as Record<string, string> | undefined };
      });
      if (!imported.length) throw new Error('没有找到 MCP 服务配置');
      await mutate(async () => { for (const item of imported) await saveMCP(item); }, 'import', `已导入 ${imported.length} 个服务`);
    } catch (error) { setError((error as Error).message); }
  }
  return <section className="mcp-manager" aria-label="MCP 配置"><p className="modal-subtitle">为 AI 对话连接外部工具。配置在云端共用，授权头加密保存；可在每次对话中选择使用的服务。</p><div className="mcp-manager-actions"><button type="button" className="subtle-button" disabled={!!busy} onClick={() => edit()}><Plus size={14}/>添加服务</button><button type="button" className="subtle-button" disabled={!!busy} onClick={() => file.current?.click()}><Upload size={14}/>导入 JSON</button><button type="button" className="subtle-button" disabled={!!busy || servers.some(server => server.url === context7Preset.url)} onClick={() => void mutate(async () => { const created = await saveMCP(context7Preset); await testMCP(created.id); }, 'context7', 'Context7 已连接')}><Network size={14}/>添加 Context7</button><input ref={file} type="file" accept=".json,application/json" hidden onChange={event => { const selected = event.target.files?.[0]; if (selected) void importJSON(selected); event.target.value = ''; }}/></div>
    {loading && <p className="mcp-status"><Loader2 size={15} className="spin"/>正在读取配置…</p>}{error && <p className="chat-error" role="alert">{error}</p>}{message && <p className="mcp-success" role="status"><CheckCircle2 size={14}/>{message}</p>}
    {editing && <form className="mcp-editor" onSubmit={event => { event.preventDefault(); void save(); }}><div className="mcp-editor-heading"><strong>{editing.id ? '编辑服务' : '新建服务'}</strong><button type="button" aria-label="取消编辑 MCP" onClick={() => setEditing(null)}><X size={16}/></button></div><label>名称<input aria-label="MCP 名称" autoFocus value={editing.name || ''} maxLength={80} onChange={event => setEditing({ ...editing, name: event.target.value })}/></label><label>服务地址<input aria-label="MCP 地址" type="url" placeholder="https://example.com/mcp" value={editing.url || ''} onChange={event => setEditing({ ...editing, url: event.target.value })}/></label><label>传输方式<StyledSelect aria-label="MCP 传输方式" value={editing.transport} onChange={event => setEditing({ ...editing, transport: event.target.value as MCPServer['transport'] })}><option value="streamable-http">Streamable HTTP</option><option value="sse">SSE</option></StyledSelect></label><label>授权头（JSON）<textarea aria-label="MCP 授权头" spellCheck={false} autoComplete="off" placeholder={'{"Authorization":"Bearer …"}'} value={headers} onChange={event => setHeaders(event.target.value)}/><small>{editing.hasHeaders ? `已保存 ${editing.headerNames?.join('、') || '授权头'}。留空保留，填写会整体替换。` : '无需授权时留空。授权值不会在列表中返回。'}</small></label>{editing.hasHeaders && <label className="mcp-option"><input type="checkbox" checked={clearHeaders} onChange={event => setClearHeaders(event.target.checked)}/>清除已保存的授权头</label>}<div className="mcp-editor-options"><label className="mcp-option"><input type="checkbox" checked={!!editing.enabled} onChange={event => setEditing({ ...editing, enabled: event.target.checked })}/>允许会话使用</label><label className="mcp-option"><input type="checkbox" disabled={!editing.enabled} checked={!!editing.default} onChange={event => setEditing({ ...editing, default: event.target.checked })}/>新会话默认选择</label></div><button type="submit" className="primary-button compact" disabled={!!busy || !editing.name?.trim() || !editing.url?.trim()}>{busy === 'save' ? <Loader2 size={14} className="spin"/> : <Save size={14}/>}保存服务</button></form>}
    <div className="mcp-server-list">{servers.map(server => <article className="mcp-server-card" key={server.id}><div className="mcp-server-title"><span className="mcp-server-icon"><Network size={19}/></span><div><strong>{server.name}</strong><small>{server.url}</small></div><span className="tiny-badge">{server.enabled ? '已启用' : '已停用'}</span></div><div className="mcp-server-meta"><span>{server.transport === 'sse' ? 'SSE' : 'Streamable HTTP'}</span><span>{server.tools?.length || 0} 个工具</span>{server.hasHeaders && <span>已保存授权</span>}{server.default && <span>默认选择</span>}</div>{server.tools?.length > 0 && <details><summary>工具清单</summary>{server.tools.map(tool => <div className="mcp-tool-description" key={tool.name}><strong>{tool.name}</strong><p>{tool.description}</p></div>)}</details>}<div className="mcp-server-actions"><button type="button" className="subtle-button" disabled={!!busy} onClick={() => void mutate(async () => { await testMCP(server.id); }, server.id, '连接成功，工具目录已更新')}>{busy === server.id ? <Loader2 size={13} className="spin"/> : <CheckCircle2 size={13}/>}测试连接</button><button type="button" className="subtle-button" disabled={!!busy} onClick={() => edit(server)}><Settings2 size={13}/>编辑</button><button type="button" aria-label={`删除 MCP ${server.name}`} disabled={!!busy} onClick={() => setConfirmDelete(server.id)}><Trash2 size={14}/></button></div>{confirmDelete === server.id && <div className="mcp-delete-confirm"><span>删除这项配置？已有会话与工具调用日志会保留。</span><button type="button" onClick={() => setConfirmDelete('')}>取消</button><button type="button" className="danger" onClick={() => void mutate(async () => { await removeMCP(server); setConfirmDelete(''); }, 'delete')}>删除</button></div>}</article>)}</div>{!loading && !servers.length && !editing && <div className="mcp-empty"><Network size={28}/><h3>把工具带进对话</h3><p>添加一个远程 MCP 服务，或从现有 JSON 配置导入。</p></div>}</section>;
}
