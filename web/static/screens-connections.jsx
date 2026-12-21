// ===== Kto jest teraz połączony =====
// Panel, udziały SMB, SSH/konsola i NFS na jednym ekranie. Adresy IP podpisane nazwami
// z „Urządzeń w sieci”. Rozłączenie zawsze z potwierdzeniem.

async function cnCall(path, body) {
  const r = await fetch(path, body === undefined ? { credentials: 'include' }
    : { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
}
const cnAgo = s => {
  const t = new Date(s).getTime();
  if (!s || isNaN(t) || s.startsWith('0001')) return null;
  const m = Math.max(0, (Date.now() - t) / 60000);
  if (m < 1.5) return 'przed chwilą';
  if (m < 60) return Math.round(m) + ' min temu';
  if (m < 48 * 60) return Math.round(m / 60) + ' godz. temu';
  return Math.round(m / 1440) + ' dni temu';
};
const cnSince = s => { const a = cnAgo(s); return a ? 'od ' + a.replace(' temu', '').replace('przed chwilą', 'chwili') : s ? 'od ' + s : ''; };
// „Chrome · Windows”, „Safari · iPhone”
function cnAgent(ua) {
  if (!ua) return '';
  const os = /iPhone/.test(ua) ? 'iPhone' : /iPad/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android' : /Windows/.test(ua) ? 'Windows'
    : /Mac OS X|Macintosh/.test(ua) ? 'Mac' : /Linux/.test(ua) ? 'Linux' : '';
  const br = /Edg\//.test(ua) ? 'Edge' : /OPR\//.test(ua) ? 'Opera' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome'
    : /Safari\//.test(ua) ? 'Safari' : /curl|python|Go-http/i.test(ua) ? 'program' : 'przeglądarka';
  return [br, os].filter(Boolean).join(' · ');
}
const cnCount = (n, one, few, many) => n + ' ' + (n === 1 ? one : (n % 10 >= 2 && n % 10 <= 4 && (n % 100 < 10 || n % 100 >= 20)) ? few : many);

const CnSection = ({ title, sub, count, children, empty }) => (
  <div className="card">
    <div className="card-head"><div><div className="card-title">{title} <span className="cn-count">{count}</span></div>{sub && <div className="card-sub">{sub}</div>}</div></div>
    <div className="card-body">{count ? children : <div className="mon-empty">{empty}</div>}</div>
  </div>
);

const CnSmb = ({ c, who, busy, onDisconnect }) => {
  const [open, setOpen] = React.useState(false);
  const writing = c.files.filter(f => f.write).length;
  return (
    <div className="mon-item cn-row">
      <span className="mon-dot up" aria-hidden="true" />
      <div className="cn-main">
        <b>{c.user}</b>
        <small>{who(c.ip, c.host)}{c.protocol ? ' · ' + c.protocol.replace('_', '.') : ''}{c.since ? ' · ' + cnSince(c.since) : ''}</small>
        <small>Udziały: {c.shares.length ? c.shares.join(', ') : '—'}</small>
        {c.files.length > 0 && (
          <button className="cn-files-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
            {cnCount(c.files.length, 'otwarty plik', 'otwarte pliki', 'otwartych plików')}{writing ? ` (${writing} do zapisu)` : ''} {open ? '▴' : '▾'}
          </button>
        )}
        {open && <ul className="cn-files">{c.files.map((f, i) => <li key={i}><span className="mono">{f.share}/{f.path}</span>{f.write && <span className="badge">zapis</span>}</li>)}</ul>}
      </div>
      <button className="btn sm" disabled={busy} onClick={onDisconnect}>Rozłącz</button>
    </div>
  );
};

const Connections = () => {
  const [d, setD] = React.useState(null);
  const [names, setNames] = React.useState({});
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState('');
  const [dlg, confirm] = window.useConfirm();
  const load = React.useCallback(async () => {
    try { setD(await cnCall('/api/connections')); setErr(''); } catch (e) { setErr(e.message); }
  }, []);
  React.useEffect(() => {
    load();
    cnCall('/api/net-devices').then(j => setNames(Object.fromEntries((j.devices || []).filter(x => x.name || x.hostname).map(x => [x.ip, x.name || x.hostname])))).catch(() => {});
    const t = setInterval(load, 10000);
    return () => clearInterval(t);
  }, [load]);

  if (!d) return <div className="mon-root">{err ? <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>{err}</div></div> : <div className="mon-empty">Wczytywanie…</div>}</div>;

  const who = (ip, host) => {
    const n = names[ip] || host;
    return n && n !== ip ? <>{n} <span className="mono cn-ip">{ip}</span></> : <span className="mono">{ip || 'nieznany adres'}</span>;
  };
  const act = async (key, title, msg, label, path, done) => {
    if (!(await confirm(title, msg, true, label))) return;
    setBusy(key);
    try { await cnCall(path, {}); window.toast?.success(done); await load(); } catch (e) { window.toast?.error(e.message); } finally { setBusy(''); }
  };
  const people = new Set([...d.panel.map(p => p.username), ...d.smb.map(c => c.user), ...d.shell.map(s => s.user)]);
  const total = d.panel.length + d.smb.length + d.shell.length + d.nfs.length;

  return (
    <div className="mon-root cn-root">
      {dlg}
      <div className="cn-summary" role="status">
        <b>{cnCount(people.size, 'osoba', 'osoby', 'osób')}</b> · {cnCount(total, 'połączenie', 'połączenia', 'połączeń')}
        <span>odświeżanie co 10 sekund</span>
      </div>

      <CnSection title="Panel" sub="Zalogowane przeglądarki i aplikacja na telefonie" count={d.panel.length} empty="Nikt.">
        {d.panel.map(p => (
          <div key={p.id} className="mon-item cn-row">
            <span className={'mon-dot ' + (p.last_active && Date.now() - new Date(p.last_active) < 5 * 60000 ? 'up' : 'off')} aria-hidden="true" />
            <div className="cn-main">
              <div className="cn-title"><b>{p.username}</b>{p.current && <span className="badge ok">To Ty</span>}{p.role !== 'admin' && <span className="badge">konto ograniczone</span>}</div>
              <small>{p.ip ? who(p.ip) : 'adres nieznany (brak aktywności od restartu panelu)'}{p.agent ? ' · ' + cnAgent(p.agent) : ''}</small>
              <small>zalogowano {cnAgo(p.started)}{cnAgo(p.last_active) ? ' · ostatnia aktywność ' + cnAgo(p.last_active) : ''}</small>
            </div>
            {!p.current && <button className="btn sm" disabled={busy === p.id} onClick={() => act(p.id, 'Wylogować tę sesję?',
              `Sesja konta „${p.username}”${p.ip ? ' z ' + (names[p.ip] || p.ip) : ''} zostanie zamknięta — trzeba będzie zalogować się ponownie.`, 'Wyloguj',
              '/api/connections/panel/' + p.id + '/logout', 'Sesja wylogowana')}>Wyloguj</button>}
          </div>
        ))}
      </CnSection>

      <CnSection title="Udziały SMB" sub="Komputery z podłączonymi dyskami sieciowymi (Windows, Mac, telewizory)" count={d.smb.length}
        empty={d.smb_available ? 'Nikt nie jest podłączony do udziałów.' : 'Samba nie jest zainstalowana.'}>
        {d.smb.map(c => <CnSmb key={c.pid} c={c} who={who} busy={busy === 'smb' + c.pid} onDisconnect={() => act('smb' + c.pid, 'Rozłączyć użytkownika „' + c.user + '”?',
          (c.files.some(f => f.write) ? 'Ten komputer ma otwarte pliki do zapisu — niezapisane zmiany mogą przepaść. ' : '') +
          'Windows i Mac zwykle łączą się ponownie same przy następnym otwarciu udziału. Żeby odciąć dostęp na stałe, zmień hasło albo uprawnienia użytkownika.',
          'Rozłącz', '/api/connections/smb/' + c.pid + '/disconnect', 'Rozłączono')} />)}
      </CnSection>

      <CnSection title="SSH i konsola" sub="Zalogowani do systemu serwera" count={d.shell.length} empty="Nikt nie jest zalogowany przez SSH.">
        {d.shell.map(s => (
          <div key={s.tty} className="mon-item cn-row">
            <span className="mon-dot up" aria-hidden="true" />
            <div className="cn-main">
              <b>{s.user}</b>
              <small>{s.from ? who(s.from) : 'konsola na serwerze'} · <span className="mono">{s.tty}</span> · od {s.since}</small>
            </div>
            <button className="btn sm" disabled={busy === s.tty} onClick={() => act(s.tty, 'Zakończyć sesję użytkownika „' + s.user + '”?',
              'Sesja ' + s.tty + ' zostanie zamknięta, a uruchomione w niej programy dostaną sygnał zakończenia.', 'Zakończ',
              '/api/connections/shell/' + s.tty.replace('/', '-') + '/disconnect', 'Sesja zakończona')}>Zakończ</button>
          </div>
        ))}
      </CnSection>

      {d.nfs.length > 0 && (
        <CnSection title="NFS" sub="Komputery z zamontowanymi udziałami NFS" count={d.nfs.length}>
          {d.nfs.map(n => (
            <div key={n.ip} className="mon-item cn-row">
              <span className="mon-dot up" aria-hidden="true" />
              <div className="cn-main"><b>{who(n.ip)}</b>{n.name && <small className="mono">{n.name}</small>}</div>
            </div>
          ))}
        </CnSection>
      )}
    </div>
  );
};

window.Connections = Connections;
