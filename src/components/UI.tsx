import type { ButtonHTMLAttributes, ReactNode, Ref, SelectHTMLAttributes } from 'react';
import { ChevronDown, X } from 'lucide-react';

export function StyledSelect({ className = '', children, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return <span className={`styled-select ${className}`}><select {...props}>{children}</select><ChevronDown size={16} aria-hidden="true"/></span>;
}

export function IconButton({ label, children, className = '', ...props }: ButtonHTMLAttributes<HTMLButtonElement> & { label: string; children: ReactNode; ref?: Ref<HTMLButtonElement> }) {
  return <button className={`icon-button ${className}`} title={label} aria-label={label} {...props}>{children}</button>;
}
export function Logo({ size = 28 }: { size?: number }) {
  return <svg width={size} height={size} viewBox="0 0 32 32" fill="none" aria-hidden="true"><rect width="32" height="32" rx="10" fill="currentColor"/><path d="M9 9.5C12 8.7 14.5 9.5 16 11C17.5 9.5 20 8.7 23 9.5V22C20.3 21.2 18 21.8 16 23C14 21.8 11.7 21.2 9 22V9.5Z" stroke="var(--logo-ink, #fff)" strokeWidth="1.5" strokeLinejoin="round"/><path d="M16 11V22.5M12 13H13.5M19 13H20.5M12 16H13.5M19 16H20.5" stroke="var(--logo-ink, #fff)" strokeWidth="1.2" strokeLinecap="round"/></svg>;
}
export function Modal({ title, children, onClose, className = '' }: { title: string; children: ReactNode; onClose: () => void; className?: string }) {
  return <div className="modal-backdrop" onMouseDown={event => { if (event.button === 0 && event.target === event.currentTarget) onClose(); }}><section className={`modal ${className}`} role="dialog" aria-modal="true" aria-label={title} onKeyDown={e => { if (e.key === 'Escape') { e.stopPropagation(); onClose(); } }}><div className="modal-heading"><h2>{title}</h2><IconButton label="关闭" onClick={onClose}><X size={18}/></IconButton></div>{children}</section></div>;
}
