import { useEffect, useRef, useState, type RefObject } from 'react';
import { isDesktop } from '../platform';

export function useCompactLayout() {
  const [compact, setCompact] = useState(() => !isDesktop && matchMedia('(max-width: 900px)').matches);
  useEffect(() => {
    if (isDesktop) return;
    const media = matchMedia('(max-width: 900px)');
    const update = () => setCompact(media.matches);
    media.addEventListener('change', update);
    return () => media.removeEventListener('change', update);
  }, []);
  return compact;
}

export function installMobileViewport() {
  if (isDesktop) return;
  const viewport = window.visualViewport;
  const update = () => {
    const root = document.documentElement;
    if (!matchMedia('(max-width: 900px)').matches) {
      root.style.removeProperty('--app-height'); root.style.removeProperty('--app-top'); return;
    }
    // Keep editing controls above the software keyboard without disabling pinch zoom.
    if (viewport && Math.abs(viewport.scale - 1) > 0.01) return;
    root.style.setProperty('--app-height', `${Math.round(viewport?.height ?? innerHeight)}px`);
    root.style.setProperty('--app-top', `${Math.round(viewport?.offsetTop ?? 0)}px`);
  };
  update();
  window.addEventListener('resize', update);
  viewport?.addEventListener('resize', update); viewport?.addEventListener('scroll', update);
  return () => {
    window.removeEventListener('resize', update);
    viewport?.removeEventListener('resize', update); viewport?.removeEventListener('scroll', update);
  };
}

export function usePanelFocus(ref: RefObject<HTMLElement | null>, open: boolean, onClose: () => void) {
  const closeRef = useRef(onClose); closeRef.current = onClose;
  useEffect(() => {
    const panel = ref.current;
    if (!open || !panel) return;
    const previous = document.activeElement;
    if (!panel.contains(previous)) panel.focus({ preventScroll: true });
    const keyboard = (event: KeyboardEvent) => {
      // A modal or portaled menu handles its own focus and Escape key.
      if (!(event.target instanceof Node) || !panel.contains(event.target)) return;
      if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); closeRef.current(); }
      if (event.key !== 'Tab') return;
      const controls = [...panel.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), textarea:not(:disabled), select:not(:disabled), a[href], [tabindex="0"]')].filter(element => element.getClientRects().length);
      const index = controls.indexOf(document.activeElement as HTMLElement);
      if (!controls.length) { event.preventDefault(); return; }
      if (event.shiftKey && index <= 0 || !event.shiftKey && (index < 0 || index === controls.length - 1)) {
        event.preventDefault(); controls[event.shiftKey ? controls.length - 1 : 0].focus();
      }
    };
    panel.addEventListener('keydown', keyboard);
    return () => {
      panel.removeEventListener('keydown', keyboard);
      if (previous instanceof HTMLElement && previous.isConnected) previous.focus({ preventScroll: true });
    };
  }, [open, ref]);
}
