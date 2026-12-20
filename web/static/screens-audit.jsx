// ===== Dziennik zdarzeń panelu =====

const auInput = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '6px 9px', color: 'var(--fg)', fontSize: 'var(--fs-sm)' };
const AU_PAGE = 100;
const auTime = s => {
  const d = new Date(s), now = new Date();
  const sameDay = d.toDateString() === now.toDateString();
  const y = new Date(now); y.setDate(now.getDate() - 1);
  const hm = d.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
  if (sameDay) return 'dziś ' + hm;
  if (d.toDateString() === y.toDateString()) return 'wczoraj ' + hm;
  return d.toLocaleDateString('pl-PL', { day: 'numeric', month: 'short', year: d.getFullYear() === now.getFullYear() ? undefined : 'numeric' }) + ' ' + hm;
};
const AU_PERIODS = [['1', 'ostatnia doba'], ['7', 'ostatnie 7 dni'], ['30', 'ostatnie 30 dni'], ['', 'cała historia']];

const AuditLog = () => {
  const [f, setF] = React.useState({ q: '', category: '', user: '', result: '', days: '7' });
  const [qInput, setQInput] = React.useState('');
  const [data, setData] = React.useState(null);
  const [entries, setEntries] = React.useState([]);
  const [error, setError] = React.useState('');
  const [loading, setLoading] = React.useState(false);
  const [open, setOpen] = React.useState(null);
  const params = (extra = {}) => new URLSearchParams(Object.entries({ ...f, ...extra }).filter(([, v]) => v !== '' && v != null)).toString();

  const load = React.useCallback(async (offset = 0) => {
    setLoading(true);
    try {
      const r = await fetch('/api/audit?' + params({ offset, limit: AU_PAGE }), { credentials: 'include' });
      const d = await r.json();
      if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
      setData(d); setEntries(e => offset ? [...e, ...d.entries] : d.entries); setError('');
    } catch (e) { setError(e.message); }
    finally { setLoading(false); }
  }, [f]);
  React.useEffect(() => { load(0); }, [load]);
  React.useEffect(() => { const t = setTimeout(() => setF(x => x.q === qInput ? x : { ...x, q: qInput }), 300); return () => clearTimeout(t); }, [qInput]);
  const up = p => setF(x => ({ ...x, ...p }));
  const filtered = f.q || f.category || f.user || f.result;
  const failedLogins = entries.filter(e => e.category === 'Logowanie' && !e.ok).length;

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Dziennik zdarzeń</div>
            <div className="card-sub">Kto, kiedy i skąd zalogował się do panelu i co w nim zmienił. Zapisywane są zmiany i logowania — samo przeglądanie nie. Hasła i klucze nigdy nie trafiają do dziennika.</div></div>
          <div className="card-actions">
            <a className="btn" href={'/api/audit/export?' + params()} download>Pobierz CSV</a>
          </div>
        </div>
        <div className="card-body row" style={{ gap: 8, flexWrap: 'wrap', alignItems: 'center', paddingTop: 0 }}>
          <input type="search" aria-label="Szukaj w dzienniku" style={{ ...auInput, flex: '1 1 220px' }} placeholder="Szukaj: plik, udział, adres IP, błąd…" value={qInput} onChange={e => setQInput(e.target.value)} />
          <select aria-label="Okres" style={auInput} value={f.days} onChange={e => up({ days: e.target.value })}>{AU_PERIODS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select>
          <select aria-label="Obszar" style={auInput} value={f.category} onChange={e => up({ category: e.target.value })}>
            <option value="">wszystkie obszary</option>{(data?.categories || []).map(c => <option key={c} value={c}>{c}</option>)}</select>
          <select aria-label="Użytkownik" style={auInput} value={f.user} onChange={e => up({ user: e.target.value })}>
            <option value="">wszyscy użytkownicy</option>{(data?.users || []).map(u => <option key={u} value={u}>{u}</option>)}</select>
          <select aria-label="Wynik" style={auInput} value={f.result} onChange={e => up({ result: e.target.value })}>
            <option value="">każdy wynik</option><option value="ok">udane</option><option value="error">nieudane</option></select>
          {filtered && <button className="btn sm" onClick={() => { setQInput(''); setF(x => ({ ...x, q: '', category: '', user: '', result: '' })); }}>Wyczyść filtry</button>}
        </div>
        {error && <div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div>}
        {data && <div className="card-body dim" style={{ fontSize: 'var(--fs-xs)', paddingTop: 0 }}>
          {data.total === 0 ? 'Brak zdarzeń dla wybranych filtrów.' : `Zdarzeń: ${data.total.toLocaleString('pl-PL')}`}
          {!f.result && !f.category && failedLogins > 0 && <> · <button className="btn sm" style={{ padding: '0 6px' }} onClick={() => up({ category: 'Logowanie', result: 'error' })}>nieudane logowania: {failedLogins}{entries.length < data.total ? '+' : ''}</button></>}
        </div>}
        {entries.length > 0 && <table className="table">
          <thead><tr><th style={{ width: 150 }}>Kiedy</th><th>Kto</th><th>Co</th><th>Wynik</th></tr></thead>
          <tbody>{entries.map((e, i) => {
            const isOpen = open === i;
            return (
              <tr key={i} onClick={() => setOpen(isOpen ? null : i)} style={{ cursor: 'pointer', verticalAlign: 'top' }} aria-expanded={isOpen}>
                <td style={{ fontSize: 'var(--fs-sm)', whiteSpace: 'nowrap' }} title={new Date(e.time).toLocaleString('pl-PL')}>{auTime(e.time)}</td>
                <td style={{ fontSize: 'var(--fs-sm)' }}><div style={{ fontWeight: 500 }}>{e.user || '—'}</div><div className="dim mono" style={{ fontSize: 'var(--fs-xs)' }}>{e.ip}</div></td>
                <td style={{ fontSize: 'var(--fs-sm)' }}>
                  <span className="dim">{e.category} · </span>{e.action}
                  {e.object && <div className="mono dim" style={{ fontSize: 'var(--fs-xs)', marginTop: 2, wordBreak: 'break-all' }}>{e.object}</div>}
                  {!e.ok && e.error && <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--err)', marginTop: 2 }}>{e.error}</div>}
                  {isOpen && e.path && <div className="mono dim" style={{ fontSize: 'var(--fs-xs)', marginTop: 4 }}>{e.method} {e.path}{e.status ? ` → ${e.status}` : ''}</div>}
                </td>
                <td>{e.ok ? <span className="badge ok">OK</span> : <span className="badge err">nieudane</span>}</td>
              </tr>);
          })}</tbody>
        </table>}
        {data && entries.length < data.total && <div className="card-body" style={{ textAlign: 'center' }}>
          <button className="btn sm" disabled={loading} onClick={() => load(entries.length)}>{loading ? 'Wczytywanie…' : `Pokaż starsze (jeszcze ${(data.total - entries.length).toLocaleString('pl-PL')})`}</button>
        </div>}
        {!data && !error && <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>}
        <div className="card-body dim" style={{ fontSize: 'var(--fs-xs)' }}>
          Dziennika nie da się wyczyścić z panelu. Najstarsze wpisy są usuwane automatycznie, gdy dziennik urośnie (zostaje kilkadziesiąt tysięcy ostatnich zdarzeń){data?.oldest && !data.oldest.startsWith('0001') ? `; najstarszy wpis: ${new Date(data.oldest).toLocaleDateString('pl-PL')}` : ''}.
          Po kilku nieudanych logowaniach z jednego adresu zostaje on zablokowany na 15 minut, a Ty dostajesz powiadomienie.
        </div>
      </div>
    </div>
  );
};

window.AuditLog = AuditLog;
