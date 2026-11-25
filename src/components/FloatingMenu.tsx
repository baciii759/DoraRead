import { Children, cloneElement, isValidElement, useLayoutEffect, useRef, useState } from 'react';
import type { ButtonHTMLAttributes, ReactNode, RefObject } from 'react';
import { createPortal } from 'react-dom';

interface Props {
  open: boolean;
  anchorRef: RefObject<HTMLElement | null>;
  onClose: () => void;
  label: string;
  className: string;
  children: ReactNode;
}

export default function FloatingMenu({ open, anchorRef, onClose, label, className, children }: Props) {
  const menuRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef(onClose); closeRef.current = onClose;
  const [position, setPosition] = useState({ left: 0, top: 0, maxHeight: 0, ready: false });

  useLayoutEffect(() => {
    if (!open) { setPosition(previous => previous.ready ? { ...previous, ready: false } : previous); return; }
    const menu = menuRef.current, anchor = anchorRef.current;
    if (!menu || !anchor) return;
    const ancestorScroll = new Map<Element, { top: number; left: number }>();
    for (let parent = anchor.parentElement; parent; parent = parent.parentElement) {
      ancestorScroll.set(parent, { top: parent.scrollTop, left: parent.scrollLeft });
    }
    const update = () => {
      if (!anchor.isConnected) { closeRef.current(); return; }
      const trigger = anchor.getBoundingClientRect();
      const viewport = window.visualViewport;
      const viewportLeft = viewport?.offsetLeft ?? 0, viewportTop = viewport?.offsetTop ?? 0;
      const viewportWidth = viewport?.width ?? innerWidth, viewportHeight = viewport?.height ?? innerHeight;
      const margin = 8, gap = 6;
      const bottom = viewportTop + viewportHeight - margin;
      if (trigger.bottom < viewportTop || trigger.top > bottom) { closeRef.current(); return; }
      const below = Math.max(0, bottom - trigger.bottom - gap);
      const above = Math.max(0, trigger.top - viewportTop - margin - gap);
      const naturalHeight = menu.scrollHeight + menu.offsetHeight - menu.clientHeight;
      const upward = naturalHeight > below && above > below;
      const maxHeight = Math.floor(upward ? above : below);
      const height = Math.min(naturalHeight, maxHeight);
      const left = Math.max(viewportLeft + margin, Math.min(trigger.right - menu.offsetWidth, viewportLeft + viewportWidth - margin - menu.offsetWidth));
      const top = upward ? trigger.top - gap - height : trigger.bottom + gap;
      setPosition(previous => previous.ready && previous.left === left && previous.top === top && previous.maxHeight === maxHeight ? previous : { left, top, maxHeight, ready: true });
    };
    const outside = (event: PointerEvent | FocusEvent) => {
      if (event.target instanceof Node && !menu.contains(event.target) && !anchor.contains(event.target)) closeRef.current();
    };
    const dismissOnScroll = (event: Event) => {
      const target = event.target === document ? document.scrollingElement : event.target;
      if (!(target instanceof Element)) return;
      const initial = ancestorScroll.get(target);
      // Revealing a partially clipped trigger can queue a scroll event before opening.
      // Only a subsequent movement of the anchor's own containers dismisses the menu.
      if (initial && (target.scrollTop !== initial.top || target.scrollLeft !== initial.left)) closeRef.current();
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault(); event.stopPropagation();
      closeRef.current(); anchor.focus({ preventScroll: true });
    };
    update();
    const observer = new ResizeObserver(update); observer.observe(menu); observer.observe(anchor);
    window.addEventListener('resize', update);
    window.visualViewport?.addEventListener('resize', update);
    window.addEventListener('scroll', dismissOnScroll, true);
    document.addEventListener('pointerdown', outside, true);
    document.addEventListener('focusin', outside);
    document.addEventListener('keydown', escape, true);
    return () => {
      observer.disconnect(); window.removeEventListener('resize', update);
      window.visualViewport?.removeEventListener('resize', update);
      window.removeEventListener('scroll', dismissOnScroll, true);
      document.removeEventListener('pointerdown', outside, true);
      document.removeEventListener('focusin', outside);
      document.removeEventListener('keydown', escape, true);
    };
  }, [open, anchorRef]);

  useLayoutEffect(() => {
    if (open && position.ready) menuRef.current?.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus({ preventScroll: true });
  }, [open, position.ready]);

  if (!open) return null;
  return createPortal(<div ref={menuRef} className={`floating-menu ${className}`} role="menu" aria-label={label}
    style={{ left: position.left, top: position.top, maxHeight: position.maxHeight || undefined, visibility: position.ready ? 'visible' : 'hidden' }}
    onKeyDown={event => {
      const buttons = [...(menuRef.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') || [])];
      const index = buttons.indexOf(document.activeElement as HTMLButtonElement);
      if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
        event.preventDefault(); event.stopPropagation();
        const next = event.key === 'Home' ? 0 : event.key === 'End' ? buttons.length - 1 : (index + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length;
        buttons[next]?.focus({ preventScroll: true });
      } else if (event.key === 'Tab') {
        anchorRef.current?.focus({ preventScroll: true }); onClose();
      }
    }}
    onClick={event => { if ((event.target as Element).closest('button:not(:disabled)')) onClose(); }}>
    {Children.map(children, child => isValidElement<ButtonHTMLAttributes<HTMLButtonElement>>(child) && child.type === 'button' ? cloneElement(child, { role: 'menuitem', tabIndex: -1 }) : child)}
  </div>, document.body);
}
