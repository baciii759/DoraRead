import { useEffect, useState } from 'react';
import { Cloud, LockKeyhole, LogIn, RefreshCw } from 'lucide-react';
import { isCloud } from '../platform';
import { ApiError, request } from './bridge';
import { Logo } from '../components/UI';
import App from '../App';

export default function Gateway() {
  const [status, setStatus] = useState<'checking' | 'ready' | 'login' | 'error'>(isCloud ? 'checking' : 'ready');
  const [username, setUsername] = useState('baciiipan');
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const check = () => { setStatus('checking'); void request('/api/auth').then(() => setStatus('ready')).catch(error => { setStatus(error instanceof ApiError && error.status === 401 ? 'login' : 'error'); setError((error as Error).message); }); };
  useEffect(() => { if (!isCloud) return; check(); const loginRequired = () => setStatus('login'); window.addEventListener('folio-login-required', loginRequired); return () => window.removeEventListener('folio-login-required', loginRequired); }, []);
  if (status === 'ready') return <App/>;
  return <main className="cloud-gateway"><section className="login-card"><div className="login-brand"><Logo size={40}/><span>Folio <small>墨读</small></span></div><span className="cloud-badge"><Cloud size={13}/>个人云端阅读空间</span><h1>{status === 'error' ? '暂时无法连接资料库' : '把阅读，接着读下去。'}</h1><p>文件、评论、书签和阅读进度，在 Web 与桌面 App 之间同步。</p>
    {status === 'checking' ? <p className="login-checking">正在连接云端资料库…</p> : status === 'error' ? <><p className="login-error">{error}</p><button className="primary-button" onClick={check}><RefreshCw size={15}/>重新连接</button></> : <form onSubmit={event => { event.preventDefault(); setBusy(true); setError(''); void request('/api/login', 'POST', { username, password }).then(() => { setPassword(''); setStatus('ready'); }).catch(error => setError((error as Error).message)).finally(() => setBusy(false)); }}><label>用户名<input name="username" autoComplete="username" value={username} onChange={event => setUsername(event.target.value)} required/></label><label>密码<input name="password" type="password" autoComplete="current-password" value={password} onChange={event => setPassword(event.target.value)} required/></label>{error && <p className="login-error" role="alert">{error}</p>}<button className="primary-button" type="submit" disabled={busy}><LogIn size={15}/>{busy ? '正在登录…' : '进入阅读空间'}</button></form>}
    <div className="login-note"><LockKeyhole size={12}/>资料保存在你的 CVM，仅登录后可访问</div></section></main>;
}
