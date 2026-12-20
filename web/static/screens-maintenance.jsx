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


// ── Dyski w pulach i wymiana dysku ──────────────────────────────────────────
const mtSize = b => { if (!b) return ''; const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; while (b >= 1000 && i < 4) { b /= 1000; i++; } return (b >= 10 ? b.toFixed(0) : b.toFixed(1)).replace('.', ',') + ' ' + u[i]; };
const MT_STATE = { ONLINE: 'ok', AVAIL: 'ok', INUSE: '', DEGRADED: 'err', FAULTED: 'err', UNAVAIL: 'err', REMOVED: 'err', OFFLINE: '' };
const mtErrs = d => ['read', 'write', 'cksum'].reduce((a, k) => a + (parseInt(d[k], 10) || 0), 0);

const ReplaceDialog = ({ pool, dev, free, onClose, onDone }) => {
  const [sel, setSel] = React.useState('');
  const [confirm, setConfirm] = React.useState('');
  const [overwrite, setOverwrite] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState('');
  const nd = free.find(f => f.name === sel);
  const tooSmall = f => dev.size > 0 && f.size < dev.size;
  const ok = nd && !tooSmall(nd) && confirm === nd.name && (!nd.has_data || overwrite);
  const go = async () => {
    setBusy(true); setErr('');
    try {
      await mtJSON('/api/pool-disks/replace', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ pool: pool.name, old: dev.name, new: nd.name, confirm, overwrite }) });
      window.toast?.success('Wymiana rozpoczęta — trwa odbudowa puli');
      onDone();
    } catch (e) { setErr(e.message); setBusy(false); }
  };
  const missing = !dev.disk;
  return (
    <window.Modal title={`Wymiana dysku w puli ${pool.name}`} sub={dev.label} onClose={busy ? () => {} : onClose} width={620}
      footer={<><button className="btn sm" disabled={busy} onClick={onClose}>Anuluj</button><button className="btn sm danger" disabled={!ok || busy} onClick={go}>{busy ? 'Uruchamianie…' : 'Wymień dysk'}</button></>}>
      <div className="col" style={{ gap: 14, fontSize: 'var(--fs-sm)' }}>
        <div style={{ padding: '10px 12px', borderRadius: 8, border: '1px solid var(--line-strong)', background: 'var(--bg-2)' }}>
          <div style={{ fontWeight: 500 }}>Wymieniany: {dev.disk ? `/dev/${dev.disk}` : 'dysk niedostępny'} <span className={'badge ' + (MT_STATE[dev.state] || '')}>{dev.state}</span></div>
          <div className="dim" style={{ fontSize: 'var(--fs-xs)', marginTop: 2 }}>{[dev.model, dev.serial && 'nr seryjny ' + dev.serial, dev.size && (dev.size_guess ? 'ok. ' : '') + mtSize(dev.size)].filter(Boolean).join(' · ') || dev.label}</div>
          {missing && <div style={{ fontSize: 'var(--fs-xs)', marginTop: 4 }}>System już nie widzi tego dysku. Wyjmij go (numer seryjny jest w nazwie: <span className="mono">{dev.label}</span>), włóż nowy i wybierz go poniżej.</div>}
        </div>
        {dev.no_redundancy && <div style={{ color: 'var(--warn)' }}>⚠️ Ten dysk nie ma kopii nadmiarowej w puli — stary dysk musi działać do końca kopiowania, a jeśli padnie w trakcie, dane z puli przepadną. Najpierw upewnij się, że masz kopię zapasową.</div>}
        {!missing && !dev.no_redundancy && <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>Jeśli masz wolne miejsce na nowy dysk, nie wyjmuj starego przed końcem odbudowy — pula zachowa pełną ochronę w trakcie. Stary dysk zostanie odłączony z puli automatycznie.</div>}
        <div>
          <div style={{ fontWeight: 500, marginBottom: 6 }}>Nowy dysk</div>
          {free.length === 0
            ? <div className="dim">Brak wolnego dysku. Podłącz nowy dysk i odśwież — pokazuję tylko dyski spoza pul, niezamontowane i niebędące dyskiem systemowym.</div>
            : <div className="col" style={{ gap: 4 }} role="radiogroup" aria-label="Nowy dysk">
                {free.map(f => (
                  <label key={f.name} className="row" style={{ gap: 10, alignItems: 'flex-start', padding: '6px 8px', borderRadius: 6, border: '1px solid ' + (sel === f.name ? 'var(--accent)' : 'var(--line)'), cursor: tooSmall(f) ? 'not-allowed' : 'pointer', opacity: tooSmall(f) ? .5 : 1 }}>
                    <input type="radio" name="newdisk" disabled={tooSmall(f)} checked={sel === f.name} onChange={() => { setSel(f.name); setConfirm(''); setOverwrite(false); }} style={{ marginTop: 3 }} />
                    <span style={{ flex: 1 }}>
                      <span className="mono" style={{ fontWeight: 500 }}>/dev/{f.name}</span> · {mtSize(f.size)} · {f.model || '—'}{f.tran === 'usb' ? ' · USB' : ''}
                      <span className="dim mono" style={{ display: 'block', fontSize: 'var(--fs-xs)' }}>{f.serial}{tooSmall(f) ? ' — za mały' : f.has_data ? ' — zawiera dane: ' + f.detail : ''}</span>
                    </span>
                  </label>))}
              </div>}
        </div>
        {nd && <>
          {nd.has_data && <label className="row" style={{ gap: 8, alignItems: 'flex-start', color: 'var(--warn)', cursor: 'pointer' }}>
            <input type="checkbox" checked={overwrite} onChange={e => setOverwrite(e.target.checked)} style={{ marginTop: 3 }} />
            <span>Dysk /dev/{nd.name} zawiera dane ({nd.detail}). Rozumiem, że zostaną bezpowrotnie skasowane.</span></label>}
          <label className="col" style={{ gap: 4 }}>
            <span>Żeby potwierdzić, wpisz nazwę nowego dysku: <b className="mono">{nd.name}</b></span>
            <input value={confirm} onChange={e => setConfirm(e.target.value.trim())} aria-label="Potwierdź nazwę nowego dysku" autoComplete="off"
              style={{ background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '6px 9px', color: 'var(--fg)', fontFamily: 'var(--font-mono)', width: 200 }} />
          </label>
        </>}
        {err && <div role="alert" style={{ color: 'var(--err)' }}>{err}</div>}
      </div>
    </window.Modal>
  );
};

const PoolDisks = () => {
  const [data, setData] = React.useState(null);
  const [error, setError] = React.useState('');
  const [repl, setRepl] = React.useState(null);
  const load = React.useCallback(async () => {
    try { setData(await mtJSON('/api/pool-disks')); setError(''); } catch (e) { setError(e.message); }
  }, []);
  const resilvering = !!data?.pools?.some(p => p.resilvering);
  React.useEffect(() => { load(); const id = setInterval(load, resilvering ? 10000 : 60000); return () => clearInterval(id); }, [load, resilvering]);
  if (error) return <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div></div>;
  if (!data || !data.zfs || !data.pools.length) return null;
  return (
    <div className="card">
      <div className="card-head"><div>
        <div className="card-title">Dyski w pulach ZFS</div>
        <div className="card-sub">Stan każdego dysku i liczniki błędów (odczyt / zapis / sumy kontrolne). Uszkodzony albo wypadający dysk wymienisz tutaj — panel sprawdzi, że nowy jest wolny i wystarczająco duży, a potem odbuduje na nim dane.</div>
      </div></div>
      {data.pools.map(p => (
        <div key={p.name} style={{ borderTop: '1px solid var(--line)' }}>
          <div className="card-body col" style={{ gap: 6, paddingBottom: 8 }}>
            <div className="row" style={{ gap: 8, alignItems: 'center' }}>
              <span className="mono" style={{ fontWeight: 600 }}>{p.name}</span>
              <span className={'badge ' + (p.state === 'ONLINE' ? 'ok' : 'err')}>{p.state}</span>
              {p.errors && p.errors !== 'No known data errors' && <span style={{ color: 'var(--err)', fontSize: 'var(--fs-xs)' }}>{p.errors}</span>}
            </div>
            {p.resilvering && <div>
              <div style={{ fontSize: 'var(--fs-sm)' }}>Odbudowa danych na nowym dysku: <b>{p.progress.toFixed(1).replace('.', ',')}%</b>{p.eta ? ` · pozostało ok. ${p.eta}` : ''}</div>
              <div style={{ height: 6, borderRadius: 3, background: 'var(--line)', marginTop: 4 }}><div style={{ width: p.progress + '%', height: '100%', borderRadius: 3, background: 'var(--accent)' }} /></div>
              <div className="dim" style={{ fontSize: 'var(--fs-xs)', marginTop: 3 }}>Pula działa normalnie, tylko wolniej. Nie wyjmuj dysków do końca — o zakończeniu dostaniesz powiadomienie.</div>
            </div>}
            {!p.resilvering && p.state !== 'ONLINE' && p.status && <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>{p.status}</div>}
          </div>
          <table className="table">
            <thead><tr><th>Urządzenie</th><th>Dysk</th><th>Stan</th><th title="błędy odczytu / zapisu / sum kontrolnych">Błędy</th><th></th></tr></thead>
            <tbody>{p.devices.filter(d => d.kind !== 'pool').map((d, i) => (
              <tr key={i}>
                <td style={{ paddingLeft: 12 + Math.max(0, d.depth - 1) * 18 }}>
                  {d.kind === 'section' ? <span className="dim" style={{ fontSize: 'var(--fs-xs)', textTransform: 'uppercase' }}>{{ logs: 'dziennik (log)', cache: 'pamięć podręczna', spares: 'zapasowe', special: 'special', dedup: 'dedup' }[d.name] || d.name}</span>
                    : d.kind === 'group' ? <span className="mono" style={{ fontWeight: 500 }}>{d.name}</span>
                    : <span className="mono" style={{ fontSize: 'var(--fs-xs)' }}>{d.label}</span>}
                </td>
                <td style={{ fontSize: 'var(--fs-xs)' }}>{d.disk ? <><span className="mono">/dev/{d.disk}</span> · {mtSize(d.size)}<div className="dim">{d.model}{d.serial ? ' · ' + d.serial : ''}</div></> : d.kind === 'disk' ? <span style={{ color: 'var(--err)' }}>{d.note || 'niedostępny'}</span> : ''}</td>
                <td>{d.state && <span className={'badge ' + (MT_STATE[d.state] ?? '')}>{d.state}</span>}{d.kind === 'disk' && d.note && d.note.startsWith('(') && <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}> {d.note === '(resilvering)' ? 'odbudowa' : d.note}</span>}</td>
                <td className="mono" style={{ fontSize: 'var(--fs-xs)', color: mtErrs(d) ? 'var(--err)' : 'var(--fg-dim)' }}>{d.kind === 'section' || !d.state ? '' : `${d.read || 0} / ${d.write || 0} / ${d.cksum || 0}`}</td>
                <td style={{ textAlign: 'right' }}>{d.replaceable && <button className={'btn sm' + (d.state !== 'ONLINE' || mtErrs(d) ? ' primary' : '')} onClick={() => setRepl({ pool: p, dev: d })}>Wymień</button>}</td>
              </tr>))}
            </tbody>
          </table>
        </div>
      ))}
      {repl && <ReplaceDialog pool={repl.pool} dev={repl.dev} free={data.free} onClose={() => setRepl(null)} onDone={() => { setRepl(null); load(); }} />}
    </div>
  );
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
      <PoolDisks />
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
