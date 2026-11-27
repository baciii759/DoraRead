import { useEffect, useState } from 'react';
import { Brain, Loader2 } from 'lucide-react';

export default function ReasoningPanel({ text, streaming }: { text?: string; streaming: boolean }) {
  const [open, setOpen] = useState(streaming);
  useEffect(() => {
    if (streaming) setOpen(true);
  }, [streaming]);
  if (!text?.trim()) return null;
  return <details className="thinking-panel" open={open} onToggle={event => setOpen(event.currentTarget.open)}>
    <summary><Brain size={12}/><span>思考过程</span>{streaming ? <Loader2 size={11} className="spin"/> : <small>{text.length.toLocaleString()} 字</small>}</summary>
    <pre>{text}</pre>
  </details>;
}
