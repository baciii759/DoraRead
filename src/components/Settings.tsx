import { BookOpen, Check, Monitor, Moon, Network, Sparkles, Sun } from 'lucide-react';
import type { Preferences } from '../types';
import { Modal } from './UI';

export default function Settings({ prefs, onChange, onClose, onSkills, onMCP }: { prefs: Preferences; onChange: (value: Partial<Preferences>) => void; onClose: () => void; onSkills?: () => void; onMCP?: () => void }) {
  return <Modal title="把阅读调成喜欢的样子" onClose={onClose} className="settings-modal">
    <p className="modal-subtitle">设置自动保存，下一次阅读依然熟悉。</p>
    <label className="setting-caption">外观</label>
    <div className="theme-options">{([{ id: 'light', title: '晨光', icon: Sun }, { id: 'sepia', title: '暖纸', icon: BookOpen }, { id: 'dark', title: '夜读', icon: Moon }, { id: 'system', title: '跟随系统', icon: Monitor }] as const).map(theme => <button key={theme.id} className={`theme-choice theme-preview-${theme.id} ${prefs.theme === theme.id ? 'chosen' : ''}`} onClick={() => onChange({ theme: theme.id })}><span className="theme-swatch"><span/><span/><span/>{prefs.theme === theme.id && <Check size={14}/>}</span><span><theme.icon size={13}/>{theme.title}</span></button>)}</div>
    <label className="setting-caption">正文字体</label>
    <div className="segmented font-options">{([{ id: 'sans', label: '现代黑体' }, { id: 'serif', label: '人文宋体' }, { id: 'mono', label: '等宽字体' }] as const).map(font => <button key={font.id} className={`${prefs.fontFamily === font.id ? 'active' : ''} font-${font.id}`} onClick={() => onChange({ fontFamily: font.id })}>{font.label}</button>)}</div>
    <div className="setting-slider"><label htmlFor="font-size">字号<span>{prefs.fontSize} px</span></label><input id="font-size" type="range" min="13" max="26" step="1" value={prefs.fontSize} onChange={e => onChange({ fontSize: +e.target.value })}/><div><span>小</span><span>大</span></div></div>
    <div className="setting-slider"><label htmlFor="line-height">行间距<span>{prefs.lineHeight.toFixed(1)}</span></label><input id="line-height" type="range" min="1.4" max="2.4" step="0.1" value={prefs.lineHeight} onChange={e => onChange({ lineHeight: +e.target.value })}/></div>
    <div className="setting-slider"><label htmlFor="content-width">阅读宽度<span>{prefs.contentWidth} px</span></label><input id="content-width" type="range" min="540" max="1040" step="20" value={prefs.contentWidth} onChange={e => onChange({ contentWidth: +e.target.value })}/></div>
    <div className="settings-divider"/>
    <label className="setting-row"><span>评论署名<small>用于新增评论与回复</small></span><input className="author-input" aria-label="评论署名" maxLength={40} value={prefs.author} onChange={e => onChange({ author: e.target.value })} onBlur={() => { if (!prefs.author.trim()) onChange({ author: '我' }); }}/></label>
    <label className="setting-row"><span>重新打开上次的文件<small>启动时恢复标签页和阅读位置</small></span><input className="switch" type="checkbox" checked={prefs.restoreSession} onChange={e => onChange({ restoreSession: e.target.checked })}/></label>
    <label className="setting-row"><span>代码行号</span><input className="switch" type="checkbox" checked={prefs.showLineNumbers} onChange={e => onChange({ showLineNumbers: e.target.checked })}/></label>
    {onMCP && <><div className="settings-divider"/><button className="settings-skills" onClick={onMCP}><Network size={17}/><span>AI MCP<small>连接对话可调用的外部工具</small></span><span>管理</span></button></>}
    {onSkills && <><div className="settings-divider"/><button className="settings-skills" onClick={onSkills}><Sparkles size={17}/><span>AI Skill<small>配置提问和文档补充时使用的规则</small></span><span>管理</span></button></>}
  </Modal>;
}
