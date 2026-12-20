// ===== Konserwacja dysków: harmonogram testów SMART i scrubu =====

const MT_DAYS = ['poniedziałek', 'wtorek', 'środa', 'czwartek', 'piątek', 'sobota', 'niedziela'];
const mtSel = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '5px 8px', color: 'var(--fg)', fontSize: 'var(--fs-sm)' };
const mtDate = s => s && !s.startsWith('0001') ? new Date(s).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const mtJSON = async (url, opts) => {
  const r = await fetch(url, { credentials: 'include', ...opts });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
  return d;
};

const MtToggle = ({ on, onChange, label }) => (
  <div className={'toggle' + (on ? ' on' : '')} role="switch" aria-checked={on} aria-label={label} tabIndex={0}
    onClick={() => onChange(!on)} onKeyDown={e => { if (e.key === ' ' || e.key === 'Enter') { e.preventDefault(); onChange(!on); } }} />
);

const MtTestCell = ({ t }) => {
  if (!t) return <span className="dim">jeszcze nie testowano</span>;
  const kind = t.type === 'long' ? 'długi' : 'krótki';
  if (t.status === 'running') return (
    <div style={{ minWidth: 140 }}>
      <div style={{ fontSize: 'var(--fs-xs)' }}>Test {kind} w toku — {t.progress || 0}%</div>
      <div style={{ height: 5, borderRadius: 3, background: 'var(--bg-3, var(--line))', marginTop: 3 }}><div style={{ width: (t.progress || 0) + '%', height: '100%', borderRadius: 3, background: 'var(--accent)' }} /></div>
    </div>);
  const badge = t.status === 'passed' ? <span className="badge ok">OK</span> : t.status === 'failed' ? <span className="badge err">BŁĄD</span> : <span className="badge">nie wykonano</span>;
  return (
    <div className="row" style={{ gap: 8, alignItems: 'baseline', flexWrap: 'wrap' }}>
      {badge}
      <span style={{ fontSize: 'var(--fs-xs)' }}>test {kind} · {mtDate(t.finished || t.started)}</span>
      {t.status !== 'passed' && t.result && <span className="dim" style={{ fontSize: 'var(--fs-xs)', flexBasis: '100%' }}>{t.result}</span>}
    </div>);
};

const DiskMaintenance = () => {
  const [data, setData] = React.useState(null);
  const [cfg, setCfg] = React.useState(null);
  const [dirty, setDirty] = React.useState(false);
  const [busy, setBusy] = React.useState('');
  const [error, setError] = React.useState('');
  const [pools, setPools] = React.useState([]);
  const dirtyRef = React.useRef(false); dirtyRef.current = dirty;

  const load = React.useCallback(async () => {
    try {
      const [d, p] = await Promise.all([mtJSON('/api/maintenance'), mtJSON('/api/zfs/scrub').catch(() => ({ pools: [] }))]);
      setData(d); setPools(p.pools || []); setCfg(c => (dirtyRef.current && c) ? c : d.config); setError('');
    } catch (e) { setError(e.message); }
  }, []);
  React.useEffect(() => { load(); const id = setInterval(load, 60000); return () => clearInterval(id); }, [load]);

  const up = (part, p) => { setCfg(c => ({ ...c, [part]: { ...c[part], ...p } })); setDirty(true); };
  const save = async () => {
    setBusy('save'); setError('');
    try { await mtJSON('/api/maintenance', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(cfg) }); setDirty(false); window.toast?.success('Zapisano harmonogram'); load(); }
    catch (e) { setError(e.message); }
    finally { setBusy(''); }
  };
  const run = async kind => {
    setBusy(kind); setError('');
    try {
      const d = await mtJSON('/api/maintenance/run', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ kind }) });
      if (kind === 'scrub') window.toast?.success('Sprawdzanie pul uruchomione');
      else window.toast?.success(`Uruchomiono test na ${d.started} ${d.started === 1 ? 'dysku' : 'dyskach'}` + ((d.errors || []).length ? ` · ${d.errors.length} bez obsługi testów` : ''));
      setTimeout(load, 1500);
    } catch (e) { setError(e.message); }
    finally { setBusy(''); }
  };

  if (!data || !cfg) return error ? <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div></div> : <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  const anyRunning = data.disks.some(d => d.last?.status === 'running');
  const row = { gap: 10, flexWrap: 'wrap', alignItems: 'center', fontSize: 'var(--fs-sm)' };

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      <div className="card">
        <div className="card-head"><div>
          <div className="card-title">Testy SMART dysków</div>
          <div className="card-sub">Dysk sam sprawdza swoją mechanikę i powierzchnię. Krótki test trwa kilka minut, długi czyta całą powierzchnię (na dużym HDD nawet kilkanaście godzin) — dysk działa normalnie, tylko trochę wolniej. Nieudany test = powiadomienie.</div>
        </div></div>
        <div className="card-body col" style={{ gap: 10 }}>
          {!data.smartctl && <div style={{ color: 'var(--warn)', fontSize: 'var(--fs-sm)' }}>Brak programu smartctl — doinstaluj moduł smartmontools instalatorem.</div>}
          <div className="row" style={row}>
            <MtToggle on={cfg.short.enabled} label="Test krótki co tydzień" onChange={v => up('short', { enabled: v })} />
            <span style={{ minWidth: 150, fontWeight: 500 }}>Krótki — co tydzień</span>
            <select style={mtSel} disabled={!cfg.short.enabled} value={cfg.short.weekday} aria-label="Dzień testu krótkiego" onChange={e => up('short', { weekday: Number(e.target.value) })}>
              {MT_DAYS.map((d, i) => <option key={i} value={i}>{d}</option>)}
            </select>
            <input type="time" style={mtSel} disabled={!cfg.short.enabled} value={cfg.short.time} aria-label="Godzina testu krótkiego" onChange={e => up('short', { time: e.target.value })} />
          </div>
          <div className="row" style={row}>
            <MtToggle on={cfg.long.enabled} label="Test długi co miesiąc" onChange={v => up('long', { enabled: v })} />
            <span style={{ minWidth: 150, fontWeight: 500 }}>Długi — co miesiąc</span>
            <label className="row" style={{ gap: 6, alignItems: 'center' }}>dnia
              <select style={mtSel} disabled={!cfg.long.enabled} value={cfg.long.day} aria-label="Dzień miesiąca testu długiego" onChange={e => up('long', { day: Number(e.target.value) })}>
                {Array.from({ length: 28 }, (_, i) => <option key={i} value={i + 1}>{i + 1}.</option>)}
              </select></label>
            <input type="time" style={mtSel} disabled={!cfg.long.enabled} value={cfg.long.time} aria-label="Godzina testu długiego" onChange={e => up('long', { time: e.target.value })} />
            <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>w ten dzień zamiast krótkiego</span>
          </div>
        </div>
        {data.disks.length > 0 && <table className="table">
          <thead><tr><th>Dysk</th><th>Model</th><th>Ostatni test</th></tr></thead>
          <tbody>{data.disks.map(d => (
            <tr key={d.name}>
              <td className="mono" style={{ fontWeight: 500 }}>/dev/{d.name}{d.tran === 'usb' && <span className="dim" style={{ fontWeight: 400 }}> · USB</span>}</td>
              <td style={{ fontSize: 'var(--fs-sm)' }}>{d.model || '—'}<div className="mono dim" style={{ fontSize: 'var(--fs-xs)' }}>{d.serial}</div></td>
              <td><MtTestCell t={d.last} /></td>
            </tr>))}
          </tbody>
        </table>}
        <div className="card-body row" style={{ gap: 8, justifyContent: 'flex-end', flexWrap: 'wrap', paddingTop: data.disks.length ? 12 : 0 }}>
          <span className="dim" style={{ fontSize: 'var(--fs-xs)', marginRight: 'auto', alignSelf: 'center' }}>
            {anyRunning ? 'Postęp odświeża się co minutę.' : 'Dysk usypiany w Oszczędzaniu energii może przerwać długi test — wtedy zobaczysz „nie wykonano”.'}
          </span>
          <button className="btn sm" disabled={!!busy || !data.smartctl} onClick={() => run('short')}>{busy === 'short' ? 'Uruchamianie…' : 'Krótki test teraz'}</button>
          <button className="btn sm" disabled={!!busy || !data.smartctl} onClick={() => run('long')}>{busy === 'long' ? 'Uruchamianie…' : 'Długi test teraz'}</button>
        </div>
      </div>

      {data.zfs && <div className="card">
        <div className="card-head"><div>
          <div className="card-title">Sprawdzanie pul (scrub)</div>
          <div className="card-sub">Odczytuje wszystkie dane puli i naprawia uszkodzone z kopii nadmiarowej. Gdy scrub coś naprawi albo znajdzie błędy nie do naprawienia, dostaniesz powiadomienie.</div>
        </div></div>
        <div className="card-body col" style={{ gap: 10 }}>
          {data.system_scrub
            ? <div style={{ fontSize: 'var(--fs-sm)' }}>✅ System uruchamia scrub sam — w drugą niedzielę każdego miesiąca (pakiet zfsutils-linux). Panel go nie dubluje.</div>
            : <div className="row" style={row}>
                <MtToggle on={cfg.scrub.enabled} label="Scrub co miesiąc" onChange={v => up('scrub', { enabled: v })} />
                <span style={{ minWidth: 150, fontWeight: 500 }}>Co miesiąc</span>
                <label className="row" style={{ gap: 6, alignItems: 'center' }}>dnia
                  <select style={mtSel} disabled={!cfg.scrub.enabled} value={cfg.scrub.day} aria-label="Dzień miesiąca scrubu" onChange={e => up('scrub', { day: Number(e.target.value) })}>
                    {Array.from({ length: 28 }, (_, i) => <option key={i} value={i + 1}>{i + 1}.</option>)}
                  </select></label>
                <input type="time" style={mtSel} disabled={!cfg.scrub.enabled} value={cfg.scrub.time} aria-label="Godzina scrubu" onChange={e => up('scrub', { time: e.target.value })} />
              </div>}
        </div>
        {pools.length > 0 && <table className="table">
          <thead><tr><th>Pula</th><th>Stan</th><th>Ostatnie sprawdzenie</th></tr></thead>
          <tbody>{pools.map(p => (
            <tr key={p.name}>
              <td className="mono" style={{ fontWeight: 500 }}>{p.name}</td>
              <td><span className={'badge ' + (p.health === 'ONLINE' ? 'ok' : 'err')}>{p.health}</span></td>
              <td style={{ fontSize: 'var(--fs-xs)' }}>{p.scan}</td>
            </tr>))}
          </tbody>
        </table>}
        <div className="card-body row" style={{ justifyContent: 'flex-end', paddingTop: pools.length ? 12 : 0 }}>
          <button className="btn sm" disabled={!!busy || pools.some(p => /in progress/.test(p.scan))} onClick={() => run('scrub')}>{pools.some(p => /in progress/.test(p.scan)) ? 'Scrub trwa…' : busy === 'scrub' ? 'Uruchamianie…' : 'Sprawdź wszystkie pule teraz'}</button>
        </div>
      </div>}

      {error && <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{error}</div></div>}
      <div className="row" style={{ gap: 8, justifyContent: 'flex-end' }}>
        {dirty && <button className="btn" disabled={!!busy} onClick={() => { setCfg(data.config); setDirty(false); }}>Odrzuć</button>}
        <button className="btn primary" disabled={!dirty || !!busy} onClick={save}>{busy === 'save' ? 'Zapisywanie…' : 'Zapisz harmonogram'}</button>
      </div>
    </div>
  );
};

window.DiskMaintenance = DiskMaintenance;
