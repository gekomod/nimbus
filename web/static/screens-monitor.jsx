// ===== Monitor dostępności: strony, porty i urządzenia w sieci =====
// Stan każdej usługi zawsze słowem i kolorem (nigdy samym kolorem); pasek 48 godzin
// z opisem w dymku i legendą; dostępność z 24 h / 7 / 30 dni; lista przerw.

const MON_TYPES = { http: 'Strona www', tcp: 'Port TCP', ping: 'Ping' };
const MON_INTERVALS = [[1, 'co minutę'], [5, 'co 5 minut'], [15, 'co 15 minut'], [60, 'co godzinę']];
const monPct = u => u?.pct == null ? '—' : (u.pct >= 99.995 ? '100' : u.pct.toLocaleString('pl-PL', { minimumFractionDigits: u.pct >= 99 ? 2 : 1, maximumFractionDigits: u.pct >= 99 ? 2 : 1 })) + '%';
const monWhen = iso => iso && !iso.startsWith('0001') ? new Date(iso).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '—';
const monDur = ms => {
  const m = Math.round(ms / 60000);
  if (m < 1) return 'mniej niż minutę';
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60), r = m % 60;
  if (h < 48) return r ? `${h} godz. ${r} min` : `${h} godz.`;
  return `${Math.round(h / 24)} dni`;
};
const monTarget = c => c.type === 'tcp' ? `${c.target.includes(':') ? '[' + c.target + ']' : c.target}:${c.port}` : c.target;

// stan do wyświetlenia: słowo + klasa koloru
function monStatus(c, st, busy) {
  if (busy) return ['wait', 'Sprawdzanie…'];
  if (!c.enabled) return ['off', 'Wstrzymane'];
  if (!st || !st.last_check || st.last_check.startsWith('0001')) return ['off', 'Czeka na pierwszą próbę'];
  if (st.status === 'down') return ['down', 'Nie odpowiada'];
  if (st.fails > 0) return ['warn', st.fails === 1 ? 'Błąd przy ostatniej próbie' : `Błędy przy ${st.fails} ostatnich próbach`];
  return ['up', 'Działa'];
}

const MonStrip = ({ hours, now }) => {
  // 48 kratek po godzinie, od najstarszej; brak danych = szara
  const end = Math.floor(new Date(now).getTime() / 3600e3) * 3600;
  const by = {}; (hours || []).forEach(h => by[h.t] = h);
  const cells = [];
  for (let i = 47; i >= 0; i--) {
    const t = end - i * 3600, h = by[t];
    const label = new Date(t * 1000).toLocaleString('pl-PL', { weekday: 'short', hour: '2-digit', minute: '2-digit' });
    if (!h || h.ok + h.fail === 0) cells.push({ t, cls: 'none', title: `${label}: brak sprawdzeń` });
    else if (h.fail === 0) cells.push({ t, cls: 'up', title: `${label}: działało (${h.ok} ${h.ok === 1 ? 'próba' : 'prób'})` });
    else if (h.ok === 0) cells.push({ t, cls: 'down', title: `${label}: nie odpowiadało (${h.fail} nieudanych prób)` });
    else cells.push({ t, cls: 'part', title: `${label}: z przerwami (${h.fail} z ${h.ok + h.fail} prób nieudanych)` });
  }
  const bad = cells.filter(c => c.cls === 'down' || c.cls === 'part').length;
  return (
    <div className="mon-strip" role="img" aria-label={bad ? `Ostatnie 48 godzin: ${bad} godz. z problemami` : 'Ostatnie 48 godzin bez problemów'}>
      {cells.map(c => <i key={c.t} className={c.cls} title={c.title} />)}
    </div>
  );
};

const MonForm = ({ check, onClose, onSaved }) => {
  const Modal = window.Modal;
  const [f, setF] = React.useState({ ...check });
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState('');
  const up = p => setF(x => ({ ...x, ...p }));
  const save = async () => {
    setBusy(true); setErr('');
    try {
      const body = { ...f, port: Number(f.port) || 0, interval: Number(f.interval), threshold: Number(f.threshold) };
      const r = await fetch('/api/monitor', { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
      const j = await r.json(); if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
      window.toast?.success(check.id ? 'Zapisano' : 'Dodano — pierwsza próba za chwilę');
      onSaved();
    } catch (e) { setErr(e.message); } finally { setBusy(false); }
  };
  const ph = f.type === 'http' ? 'http://192.168.1.10:8096' : f.type === 'tcp' ? '192.168.1.20' : '192.168.1.1';
  return (
    <Modal title={check.id ? 'Edytuj: ' + check.name : 'Nowe sprawdzenie'} onClose={onClose} width={560}
      footer={<><button className="btn" onClick={onClose}>Anuluj</button><button className="btn primary" disabled={busy} onClick={save}>{busy ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
      <div className="mon-form">
        <label>Nazwa<input className="input" value={f.name} maxLength={60} placeholder="np. Jellyfin, Kamera w garażu" onChange={e => up({ name: e.target.value })} /></label>
        <div><span className="mon-lbl">Co sprawdzać</span>
          <div className="segmented" role="group" aria-label="Rodzaj sprawdzenia">{Object.entries(MON_TYPES).map(([k, l]) => <button key={k} type="button" className={f.type === k ? 'active' : ''} aria-pressed={f.type === k} onClick={() => up({ type: k })}>{l}</button>)}</div>
          <small>{f.type === 'http' ? 'Czy strona odpowiada (kod poniżej 400) — np. Jellyfin, Home Assistant, Nextcloud.' : f.type === 'tcp' ? 'Czy da się połączyć z portem — np. SSH (22), baza danych, serwer gry.' : 'Czy urządzenie odpowiada w sieci — router, kamera, drukarka, drugi serwer.'}</small>
        </div>
        <div className="mon-row">
          <label style={{ flex: 1 }}>{f.type === 'http' ? 'Adres strony' : 'Adres (nazwa albo IP)'}<input className="input" value={f.target} placeholder={ph} onChange={e => up({ target: e.target.value })} /></label>
          {f.type === 'tcp' && <label style={{ width: 110 }}>Port<input className="input" type="number" min="1" max="65535" value={f.port || ''} onChange={e => up({ port: e.target.value })} /></label>}
        </div>
        {f.type === 'http' && <>
          <label>Na stronie musi być tekst (opcjonalnie)<input className="input" value={f.keyword || ''} maxLength={100} placeholder="np. Jellyfin" onChange={e => up({ keyword: e.target.value })} />
            <small>Wykryje sytuację, gdy zamiast usługi odpowiada strona błędu albo logowania routera.</small></label>
          <label className="mon-check"><input type="checkbox" checked={!!f.insecure} onChange={e => up({ insecure: e.target.checked })} /> Nie sprawdzaj certyfikatu HTTPS (domowy, samopodpisany)</label>
        </>}
        <div className="mon-row">
          <label style={{ flex: 1 }}>Sprawdzaj<select className="input" value={f.interval} onChange={e => up({ interval: e.target.value })}>{MON_INTERVALS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select></label>
          <label style={{ flex: 1 }}>Alarm po<select className="input" value={f.threshold} onChange={e => up({ threshold: e.target.value })}>{[1, 2, 3, 5, 10].map(n => <option key={n} value={n}>{n === 1 ? 'pierwszym błędzie' : `${n} błędach z rzędu`}</option>)}</select></label>
        </div>
        <label className="mon-check"><input type="checkbox" checked={f.notify} onChange={e => up({ notify: e.target.checked })} /> Powiadom, gdy przestanie odpowiadać i gdy wróci (kanały z modułu Powiadomienia)</label>
        <label className="mon-check"><input type="checkbox" checked={f.enabled} onChange={e => up({ enabled: e.target.checked })} /> Sprawdzanie włączone</label>
        {err && <div className="mon-err" role="alert">{err}</div>}
      </div>
    </Modal>
  );
};

const AvailabilityMonitor = () => {
  const [d, setD] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [form, setForm] = React.useState(null);
  const [busy, setBusy] = React.useState({});
  const [open, setOpen] = React.useState({});
  const [dlg, confirm] = window.useConfirm();

  const load = React.useCallback(async () => {
    try {
      const r = await fetch('/api/monitor', { credentials: 'include' });
      const j = await r.json(); if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
      setD(j); setErr('');
    } catch (e) { setErr(e.message); }
  }, []);
  React.useEffect(() => { load(); const t = setInterval(load, 30000); return () => clearInterval(t); }, [load]);

  const post = async (c, action, body) => {
    setBusy(b => ({ ...b, [c.id || c.name]: action }));
    try {
      const r = await fetch(action === 'save' ? '/api/monitor' : `/api/monitor/${c.id}/${action}`, { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body || {}) });
      const j = await r.json(); if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
      return j;
    } catch (e) { window.toast?.error(e.message); return null; }
    finally { setBusy(b => { const n = { ...b }; delete n[c.id || c.name]; return n; }); load(); }
  };
  const checkNow = async c => { const j = await post(c, 'check'); if (j) window.toast?.[j.state.status === 'down' || j.state.last_err ? 'error' : 'success'](j.state.last_err ? `${c.name}: ${j.state.last_err}` : `${c.name}: działa (${j.state.last_ms} ms)`); };
  const remove = async c => { if (await confirm(`Usunąć „${c.name}”?`, 'Sprawdzenie i jego historia dostępności zostaną usunięte.', true, 'Usuń')) post(c, 'delete'); };
  const toggle = c => post(c, 'save', { ...c, enabled: !c.enabled });
  const addSugg = s => post(s, 'save', s);

  if (err && !d) return <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>Nie udało się wczytać: {err}</div></div>;
  if (!d) return <div className="card"><div className="card-body" style={{ color: 'var(--fg-dim)' }}>Wczytywanie…</div></div>;

  const checks = d.checks || [];
  const active = checks.filter(c => c.enabled);
  const down = active.filter(c => d.states?.[c.id]?.status === 'down');
  const sugg = (d.suggestions || []).filter(s => !checks.some(c => c.type === s.type && c.target === s.target));
  const blank = { name: '', type: 'http', target: '', port: 0, interval: 5, threshold: 2, keyword: '', insecure: false, enabled: true, notify: true };

  return (
    <div className="mon-root">
      {dlg}
      <div className={'card mon-summary ' + (down.length ? 'bad' : active.length ? 'good' : '')}>
        <div className="card-body">
          <div className="mon-sum-text">
            <span className={'mon-dot ' + (down.length ? 'down' : active.length ? 'up' : 'off')} aria-hidden="true" />
            <div>
              <b>{!active.length ? 'Nic jeszcze nie jest monitorowane' : down.length ? `${down.length} z ${active.length} nie odpowiada` : `Wszystko działa — ${active.length} z ${active.length}`}</b>
              <small>{down.length ? down.map(c => c.name).join(', ') : 'Panel sprawdza usługi w tle, także gdy ta strona jest zamknięta.'}</small>
            </div>
          </div>
          <button className="btn primary" onClick={() => setForm(blank)}>+ Dodaj sprawdzenie</button>
        </div>
      </div>

      {sugg.length > 0 && (
        <div className="mon-sugg">
          <span>Szybki start:</span>
          {sugg.map(s => <button key={s.target} className="btn sm" disabled={!!busy[s.name]} onClick={() => addSugg(s)}>+ {s.name}</button>)}
        </div>
      )}

      {checks.length > 0 && (
        <div className="card">
          <div className="card-head"><div><div className="card-title">Sprawdzenia</div><div className="card-sub">Pasek: ostatnie 48 godzin, każda kratka to godzina</div></div>
            <div className="mon-legend" aria-label="Legenda paska"><span><i className="up" />działało</span><span><i className="part" />z przerwami</span><span><i className="down" />nie odpowiadało</span><span><i className="none" />brak sprawdzeń</span></div>
          </div>
          {checks.map(c => {
            const st = d.states?.[c.id];
            const [cls, label] = monStatus(c, st, busy[c.id] === 'check');
            const inc = (st?.incidents || []).slice().reverse();
            return (
              <div key={c.id} className="mon-item">
                <div className="mon-main">
                  <span className={'mon-state ' + cls}><span className={'mon-dot ' + cls} aria-hidden="true" />{label}</span>
                  <div className="mon-name">
                    <b>{c.name}</b>
                    <small>{MON_TYPES[c.type]} · {monTarget(c)} · {MON_INTERVALS.find(x => x[0] === c.interval)?.[1]}</small>
                  </div>
                  <div className="mon-nums">
                    <span><small>odpowiedź</small>{c.enabled && st && !st.last_err && st.last_ms != null && st.last_check && !st.last_check.startsWith('0001') ? `${st.last_ms} ms` : '—'}</span>
                    <span><small>24 h</small>{monPct(st?.up_24h)}</span>
                    <span><small>7 dni</small>{monPct(st?.up_7d)}</span>
                    <span><small>30 dni</small>{monPct(st?.up_30d)}</span>
                  </div>
                </div>
                <MonStrip hours={st?.hours} now={d.now} />
                {(st?.last_err && c.enabled) && <div className={'mon-err-line' + (st.status === 'down' ? '' : ' soft')}>{st.status === 'down' ? `Od ${monWhen(st.since)} (${monDur(new Date(d.now) - new Date(st.since))}): ` : 'Ostatnia próba: '}{st.last_err}</div>}
                {c.type === 'http' && st?.cert_days != null && st.cert_days <= 14 && <div className="mon-err-line warn">⚠ Certyfikat HTTPS {st.cert_days < 0 ? `wygasł ${-st.cert_days} dni temu` : `wygasa za ${st.cert_days} dni`}</div>}
                <div className="mon-actions">
                  {inc.length > 0 && <button className="btn sm ghost" aria-expanded={!!open[c.id]} onClick={() => setOpen(o => ({ ...o, [c.id]: !o[c.id] }))}>{open[c.id] ? 'Ukryj przerwy' : `Przerwy (${inc.length})`}</button>}
                  <span className="mon-meta">{st?.last_check && !st.last_check.startsWith('0001') ? `sprawdzono ${monWhen(st.last_check)}` : ''}{c.type === 'http' && st?.cert_days != null && st.cert_days > 14 ? ` · certyfikat ważny ${st.cert_days} dni` : ''}</span>
                  <button className="btn sm" disabled={!!busy[c.id]} onClick={() => checkNow(c)}>Sprawdź teraz</button>
                  <button className="btn sm" disabled={!!busy[c.id]} onClick={() => toggle(c)}>{c.enabled ? 'Wstrzymaj' : 'Wznów'}</button>
                  <button className="btn sm" onClick={() => setForm(c)}>Edytuj</button>
                  <button className="btn sm danger" onClick={() => remove(c)}>Usuń</button>
                </div>
                {open[c.id] && (
                  <table className="table mon-inc">
                    <thead><tr><th>Początek</th><th>Trwała</th><th>Powód</th></tr></thead>
                    <tbody>{inc.map(x => <tr key={x.start}><td>{monWhen(x.start)}</td><td>{x.end ? monDur(new Date(x.end) - new Date(x.start)) : <b style={{ color: 'var(--err)' }}>trwa — {monDur(new Date(d.now) - new Date(x.start))}</b>}</td><td>{x.reason}</td></tr>)}</tbody>
                  </table>
                )}
              </div>
            );
          })}
        </div>
      )}
      {!checks.length && (
        <div className="card"><div className="card-body mon-empty">
          <b>Co warto monitorować?</b>
          <ul>
            <li><b>Router i internet</b> — ping; od razu wiesz, czy padł internet, czy serwer.</li>
            <li><b>Usługi w kontenerach</b> — strona www, np. <code>http://192.168.1.10:8096</code> dla Jellyfina.</li>
            <li><b>Urządzenia</b> — kamery, drukarka, drugi NAS (ping albo port).</li>
            <li><b>Strony z certyfikatem</b> — panel ostrzeże 14 dni przed wygaśnięciem.</li>
          </ul>
        </div></div>
      )}
      {form && <MonForm check={form} onClose={() => setForm(null)} onSaved={() => { setForm(null); load(); setTimeout(load, 4000); }} />}
    </div>
  );
};

window.AvailabilityMonitor = AvailabilityMonitor;
