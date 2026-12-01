import { useRef, useState } from 'react';
import { Check, ChevronDown, ChevronRight, Network, Settings2, Sparkles, Wrench } from 'lucide-react';
import type { MCPServer } from '../cloud/mcp';
import FloatingMenu from './FloatingMenu';

export interface ToolSkill {
  id: string;
  name: string;
}

interface Props {
  servers: MCPServer[];
  skills: ToolSkill[];
  mcpSelected: string[];
  skillSelected: string[];
  onMCPChange: (ids: string[]) => void;
  onSkillChange: (ids: string[]) => void;
  onManageMCP: () => void;
  onManageSkills: () => void;
  onOpen?: () => void;
  disabled?: boolean;
}

export function ToolPicker({ servers, skills, mcpSelected, skillSelected, onMCPChange, onSkillChange, onManageMCP, onManageSkills, onOpen, disabled }: Props) {
  const [open, setOpen] = useState(false), [query, setQuery] = useState('');
  const anchor = useRef<HTMLButtonElement>(null);
  const needle = query.trim().toLowerCase();
  const availableServers = servers.filter(server => server.enabled && (server.name + ' ' + server.url).toLowerCase().includes(needle));
  const availableSkills = skills.filter(skill => skill.name.toLowerCase().includes(needle));
  const searchable = servers.length + skills.length > 6;
  const mcpAtLimit = mcpSelected.length >= 8, skillAtLimit = skillSelected.length >= 8;
  const total = mcpSelected.length + skillSelected.length;
  const close = () => { setOpen(false); setQuery(''); };

  return <>
    <button type="button" ref={anchor} className={`tool-picker-trigger${open ? ' is-open' : ''}`} aria-label="选择 MCP 与 Skill" aria-haspopup="menu" aria-expanded={open} title="选择 MCP 与 Skill" disabled={disabled} onClick={() => { if (!open) onOpen?.(); setOpen(!open); }}>
      <Wrench size={14}/><span>工具</span>{total > 0 && <small>{total}</small>}<ChevronDown size={12}/>
    </button>
    <FloatingMenu open={open} anchorRef={anchor} onClose={close} label="选择 MCP 与 Skill" className="tool-picker-menu">
      <div className="tool-picker-header"><span>使用工具</span><small aria-live="polite">MCP {mcpSelected.length}/8 · Skill {skillSelected.length}/8</small></div>
      {searchable && <input className="tool-picker-search" aria-label="搜索 MCP 或 Skill" value={query} placeholder="搜索 MCP 或 Skill…" onChange={event => setQuery(event.target.value)}/>}
      <div className="tool-picker-body">
        <section className="tool-picker-group" role="group" aria-label="MCP 服务">
          <div className="tool-picker-group-head"><Network size={12}/><span>MCP 服务</span><small>{mcpSelected.length} / 8</small></div>
          <div className="tool-picker-list">{availableServers.map(server => {
            const selected = mcpSelected.includes(server.id);
            return <button key={server.id} type="button" role="menuitemcheckbox" aria-checked={selected} aria-label={server.name} tabIndex={-1} title={selected ? server.name : mcpAtLimit ? server.name + '（已达 8 个上限）' : server.name} className={`tool-picker-item${selected ? ' is-selected' : ''}`} disabled={!selected && mcpAtLimit} onFocus={event => event.currentTarget.scrollIntoView({ block: 'nearest' })} onClick={event => {
              event.stopPropagation();
              onMCPChange(selected ? mcpSelected.filter(id => id !== server.id) : mcpAtLimit ? mcpSelected : [...mcpSelected, server.id]);
            }}><span className="tool-picker-icon" aria-hidden="true"><Network size={14}/></span><span className="tool-picker-text"><strong className="tool-picker-name">{server.name}</strong><small>{server.tools.length ? `${server.tools.length} 个工具` : '发送时发现工具'}</small></span><span className="tool-picker-check" aria-hidden="true">{selected && <Check size={15}/>}</span></button>;
          })}{!availableServers.length && <div className="tool-picker-empty">{servers.length ? '没有匹配的 MCP 服务' : '尚未配置 MCP 服务'}</div>}</div>
        </section>
        <section className="tool-picker-group" role="group" aria-label="Skill">
          <div className="tool-picker-group-head"><Sparkles size={12}/><span>Skill</span><small>{skillSelected.length} / 8</small></div>
          <div className="tool-picker-list">{availableSkills.map(skill => {
            const selected = skillSelected.includes(skill.id);
            return <button key={skill.id} type="button" role="menuitemcheckbox" aria-checked={selected} aria-label={skill.name} tabIndex={-1} title={selected ? skill.name : skillAtLimit ? skill.name + '（已达 8 个上限）' : skill.name} className={`tool-picker-item${selected ? ' is-selected' : ''}`} disabled={!selected && skillAtLimit} onFocus={event => event.currentTarget.scrollIntoView({ block: 'nearest' })} onClick={event => {
              event.stopPropagation();
              onSkillChange(selected ? skillSelected.filter(id => id !== skill.id) : skillAtLimit ? skillSelected : [...skillSelected, skill.id]);
            }}><span className="tool-picker-icon" aria-hidden="true"><Sparkles size={14}/></span><span className="tool-picker-text"><strong className="tool-picker-name">{skill.name}</strong><small>回答规则</small></span><span className="tool-picker-check" aria-hidden="true">{selected && <Check size={15}/>}</span></button>;
          })}{!availableSkills.length && <div className="tool-picker-empty">{skills.length ? '没有匹配的 Skill' : '尚未配置 Skill'}</div>}</div>
        </section>
      </div>
      <div className="tool-picker-footer">
        <button type="button" role="menuitem" tabIndex={-1} className="tool-picker-manage" onClick={() => { close(); onManageMCP(); }}><Settings2 size={14}/><span>管理 MCP</span><ChevronRight size={14}/></button>
        <button type="button" role="menuitem" tabIndex={-1} className="tool-picker-manage" onClick={() => { close(); onManageSkills(); }}><Settings2 size={14}/><span>管理 Skill</span><ChevronRight size={14}/></button>
      </div>
    </FloatingMenu>
  </>;
}
