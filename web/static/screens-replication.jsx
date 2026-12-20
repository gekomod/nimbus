// ===== Replikacja ZFS na drugi serwer / inną pulę =====

const RP_DAYS = ['poniedziałek', 'wtorek', 'środa', 'czwartek', 'piątek', 'sobota', 'niedziela'];
const RP_DAYS_ACC = ['w poniedziałek', 'we wtorek', 'w środę', 'w czwartek', 'w piątek', 'w sobotę', 'w niedzielę'];
const rpInput = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '6px 9px', color: 'var(--fg)', fontSize: 'var(--fs-sm)' };
const rpBytes = b => { const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; b = b || 0; while (b >= 1024 && i < 4) { b /= 1024; i++; } return (i ? b.toFixed(b >= 10 ? 0 : 1).replace('.', ',') : b) + ' ' + u[i]; };
const rpDate = s => s && !s.startsWith('0001') ? new Date(s).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '—';
const rpJSON = async (url, opts) => {
  const r = await fetch(url, { credentials: 'include', ...opts });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
  return d;
};
const rpPost = (url, body) => rpJSON(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body || {}) });
const rpSchedText = j => j.schedule === 'manual' ? 'ręcznie' : j.schedule === 'hourly' ? `co godzinę (:${j.time.slice(3)})` : j.schedule === 'daily' ? `codziennie ${j.time}` : `${RP_DAYS_ACC[j.weekday]} ${j.time}`;

const RpLabel = ({ label, children, hint }) => (
  <label className="col" style={{ gap: 4, fontSize: 'var(--fs-sm)' }}>
    <span style={{ fontWeight: 500 }}>{label}</span>
    {children}
    {hint && <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>{hint}</span>}
  </label>
);

const ReplEditor = ({ job, datasets, publicKey, onClose, onSaved, onKey }) => {
  const [j, setJ] = React.useState(() => job || { name: '', enabled: true, source: datasets.find(d => d.includes('/')) || datasets[0] || '', recursive: false, mode: 'ssh', host: '', user: 'root', port: 22, target: '', schedule: 'daily', time: '02:30', weekday: 6, keep_target: 14, limit_mbs: 0, notify: true });
  const [remote, setRemote] = React.useState(null);
  const [testing, setTesting] = React.useState(false);
  const [testErr, setTestErr] = React.useState('');
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const up = p => setJ(x => ({ ...x, ...p }));
  const suggested = j.source ? 'backup/' + j.source.replace(/\//g, '-') : '';

  const test = async () => {
    setTesting(true); setTestErr(''); setRemote(null);
    try { const d = await rpPost('/api/replication/test', j); setRemote(d.datasets); }
    catch (e) { setTestErr(e.message); }
    finally { setTesting(false); }
  };
  const save = async () => {
    setBusy(true); setErr('');
    try { await rpPost('/api/replication', j); window.toast?.success('Zapisano zadanie replikacji'); onSaved(); }
    catch (e) { setErr(e.message); setBusy(false); }
  };
  const copyKey = () => { navigator.clipboard?.writeText(publicKey).then(() => window.toast?.success('Skopiowano klucz')); };
  const authLine = publicKey ? `echo '${publicKey}' >> ~/.ssh/authorized_keys` : '';

  return (
    <window.Modal title={job ? 'Edycja replikacji' : 'Nowa replikacja ZFS'} sub="Kopia zbioru ZFS z całą historią migawek, wysyłana przyrostowo" onClose={onClose} width={680}
      footer={<><button className="btn sm" onClick={onClose}>Anuluj</button><button className="btn sm primary" disabled={busy} onClick={save}>{busy ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
      <div className="col" style={{ gap: 14 }}>
        <RpLabel label="Nazwa"><input style={rpInput} value={j.name} onChange={e => up({ name: e.target.value })} placeholder="np. Dane na drugi NAS" autoFocus /></RpLabel>
        <div className="row" style={{ gap: 12, flexWrap: 'wrap', alignItems: 'flex-end' }}>
          <RpLabel label="Co replikować">
            <select style={{ ...rpInput, minWidth: 220 }} value={j.source} onChange={e => up({ source: e.target.value })} disabled={!!job}>
              {datasets.map(d => <option key={d} value={d}>{d}</option>)}
            </select>
          </RpLabel>
          <label className="row" style={{ gap: 6, alignItems: 'center', fontSize: 'var(--fs-sm)', paddingBottom: 6 }}>
            <input type="checkbox" checked={j.recursive} onChange={e => up({ recursive: e.target.checked })} /> razem z podzbiorami</label>
        </div>

        <div className="col" style={{ gap: 6 }}>
          <span style={{ fontWeight: 500, fontSize: 'var(--fs-sm)' }}>Dokąd</span>
          <div className="segmented" role="tablist" aria-label="Rodzaj celu">
            {[['ssh', 'Inny serwer (SSH)'], ['local', 'Inna pula na tym serwerze']].map(([id, l]) => (
              <button key={id} role="tab" aria-selected={j.mode === id} className={j.mode === id ? 'active' : ''} onClick={() => { up({ mode: id }); setRemote(null); setTestErr(''); }}>{l}</button>))}
          </div>
        </div>

        {j.mode === 'ssh' && <div className="col" style={{ gap: 10, padding: 12, borderRadius: 8, background: 'var(--bg-2)', border: '1px solid var(--line)' }}>
          <div className="row" style={{ gap: 10, flexWrap: 'wrap' }}>
            <RpLabel label="Adres serwera"><input style={{ ...rpInput, width: 200 }} value={j.host} onChange={e => up({ host: e.target.value.trim() })} placeholder="192.168.1.50 albo nas2.lan" /></RpLabel>
            <RpLabel label="Użytkownik"><input style={{ ...rpInput, width: 110 }} value={j.user} onChange={e => up({ user: e.target.value.trim() })} /></RpLabel>
            <RpLabel label="Port"><input style={{ ...rpInput, width: 80 }} type="number" value={j.port} onChange={e => up({ port: Number(e.target.value) })} /></RpLabel>
          </div>
          {!publicKey
            ? <div style={{ fontSize: 'var(--fs-sm)' }}>Panel loguje się na drugi serwer kluczem SSH. <button className="btn sm" onClick={onKey}>Wygeneruj klucz</button></div>
            : <div className="col" style={{ gap: 4, fontSize: 'var(--fs-xs)' }}>
                <span>Na serwerze docelowym (jako <b>{j.user || 'root'}</b>) dodaj klucz panelu — jedno polecenie:</span>
                <div className="row" style={{ gap: 6, alignItems: 'center' }}>
                  <code className="mono" style={{ flex: 1, padding: '5px 8px', borderRadius: 5, background: 'var(--bg-1)', border: '1px solid var(--line)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{authLine}</code>
                  <button className="btn sm" onClick={() => navigator.clipboard?.writeText(authLine).then(() => window.toast?.success('Skopiowano polecenie'))}>Kopiuj</button>
                </div>
                {j.user && j.user !== 'root' && <span className="dim">Użytkownik inny niż root potrzebuje uprawnień ZFS na serwerze docelowym, np.: <span className="mono">zfs allow {j.user} create,mount,receive,destroy,rollback,readonly,hold,release {(j.target || 'backup').split('/')[0]}</span></span>}
                <button className="btn sm" style={{ alignSelf: 'flex-start', marginTop: 2 }} onClick={copyKey}>Kopiuj sam klucz</button>
              </div>}
          <div className="row" style={{ gap: 8, alignItems: 'center' }}>
            <button className="btn sm" disabled={!j.host || testing || !publicKey} onClick={test}>{testing ? 'Łączenie…' : 'Sprawdź połączenie'}</button>
            {remote && <span style={{ color: 'var(--ok)', fontSize: 'var(--fs-sm)' }}>✓ Połączono — ZFS działa</span>}
            {testErr && <span role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{testErr}</span>}
          </div>
        </div>}
        {j.mode === 'local' && <div className="row" style={{ gap: 8, alignItems: 'center' }}>
          <button className="btn sm" disabled={testing} onClick={test}>{testing ? 'Sprawdzanie…' : 'Pokaż pule'}</button>
          <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>Np. pula na dysku USB albo osobnym dysku — chroni przed awarią głównej puli.</span>
          {testErr && <span role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{testErr}</span>}
        </div>}

        <RpLabel label="Zbiór docelowy" hint={<>Zostanie utworzony przy pierwszej replikacji (pula docelowa musi istnieć). Kopia będzie tylko do odczytu.{remote && remote.length > 0 && <> Dostępne: {remote.filter(d => !d.name.includes('/')).map(d => <button key={d.name} className="btn sm" style={{ marginLeft: 4, padding: '0 6px' }} onClick={() => up({ target: d.name + '/' + j.source.replace(/\//g, '-') })}>{d.name} ({rpBytes(d.avail)} wolne)</button>)}</>}</>}>
          <input style={{ ...rpInput, width: 320 }} value={j.target} onChange={e => up({ target: e.target.value.trim() })} placeholder={suggested} list="rp-remote" />
          {remote && <datalist id="rp-remote">{remote.map(d => <option key={d.name} value={d.name + '/' + j.source.replace(/\//g, '-')} />)}</datalist>}
        </RpLabel>

        <div className="row" style={{ gap: 12, flexWrap: 'wrap', alignItems: 'flex-end' }}>
          <RpLabel label="Harmonogram">
            <select style={rpInput} value={j.schedule} onChange={e => up({ schedule: e.target.value })}>
              <option value="hourly">co godzinę</option><option value="daily">codziennie</option><option value="weekly">co tydzień</option><option value="manual">tylko ręcznie</option>
            </select>
          </RpLabel>
          {j.schedule === 'weekly' && <RpLabel label="Dzień"><select style={rpInput} value={j.weekday} onChange={e => up({ weekday: Number(e.target.value) })}>{RP_DAYS.map((d, i) => <option key={i} value={i}>{d}</option>)}</select></RpLabel>}
          {j.schedule === 'hourly' && <RpLabel label="Minuta"><select style={rpInput} value={j.time.slice(3)} onChange={e => up({ time: '00:' + e.target.value })}>{[0, 5, 10, 15, 20, 30, 40, 45, 50].map(m => { const v = String(m).padStart(2, '0'); return <option key={v} value={v}>:{v}</option>; })}</select></RpLabel>}
          {(j.schedule === 'daily' || j.schedule === 'weekly') && <RpLabel label="Godzina"><input type="time" style={rpInput} value={j.time} onChange={e => up({ time: e.target.value })} /></RpLabel>}
          <RpLabel label="Historia na celu" hint="ostatnich migawek replikacji"><input type="number" min={1} max={1000} style={{ ...rpInput, width: 90 }} value={j.keep_target} onChange={e => up({ keep_target: Number(e.target.value) })} /></RpLabel>
          <RpLabel label="Limit prędkości" hint="MB/s, 0 = bez limitu"><input type="number" min={0} style={{ ...rpInput, width: 90 }} value={j.limit_mbs} onChange={e => up({ limit_mbs: Number(e.target.value) })} /></RpLabel>
        </div>
        <div className="row" style={{ gap: 16, flexWrap: 'wrap', fontSize: 'var(--fs-sm)' }}>
          <label className="row" style={{ gap: 6, alignItems: 'center' }}><input type="checkbox" checked={j.enabled} onChange={e => up({ enabled: e.target.checked })} /> włączone</label>
          <label className="row" style={{ gap: 6, alignItems: 'center' }}><input type="checkbox" checked={j.notify} onChange={e => up({ notify: e.target.checked })} /> powiadom o błędzie</label>
        </div>
        {err && <div role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{err}</div>}
      </div>
    </window.Modal>
  );
};

const ReplicationTab = () => {
  const [confirmEl, confirm] = window.useConfirm();
  const [data, setData] = React.useState(null);
  const [error, setError] = React.useState('');
  const [edit, setEdit] = React.useState(null); // null | 'new' | job
  const load = React.useCallback(async () => {
    try { setData(await rpJSON('/api/replication')); setError(''); } catch (e) { setError(e.message); }
  }, []);
  const running = !!data && Object.values(data.states || {}).some(s => s.status === 'running');
  React.useEffect(() => { load(); const id = setInterval(load, running ? 3000 : 30000); return () => clearInterval(id); }, [load, running]);

  const genKey = async () => { try { await rpPost('/api/backup/sshkey'); await load(); } catch (e) { window.toast?.error(e.message); } };
  const act = async (j, a) => {
    try {
      if (a === 'delete') {
        if (!await confirm(`Usunąć zadanie „${j.name}”?`, 'Migawki replikacji na tym serwerze zostaną usunięte. Kopia na celu zostaje nietknięta.', true)) return;
        await rpJSON('/api/replication/' + j.id, { method: 'DELETE' });
      } else await rpPost(`/api/replication/${j.id}/${a}`);
      setTimeout(load, 400);
    } catch (e) { window.toast?.error(e.message); }
  };

  if (!data) return error ? <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div></div> : <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {confirmEl}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Replikacja ZFS</div>
            <div className="card-sub">Wierna kopia zbioru ZFS na drugim serwerze albo innej puli — razem z migawkami, wysyłana przyrostowo (tylko zmiany od poprzedniej replikacji). Po awarii serwera dane są gotowe na drugim, bez odtwarzania.</div></div>
          <div className="card-actions"><button className="btn primary" disabled={!data.datasets.length} onClick={() => setEdit('new')}>Nowa replikacja</button></div>
        </div>
        {!data.datasets.length ? <div className="card-body dim">Brak zbiorów ZFS na tym serwerze.</div>
          : !data.jobs.length ? <div className="card-body dim">Nie ma jeszcze zadań replikacji. Potrzebny jest drugi serwer z ZFS (dostęp przez SSH) albo druga pula na tym serwerze.</div>
          : <table className="table">
              <thead><tr><th>Zadanie</th><th>Harmonogram</th><th>Stan</th><th></th></tr></thead>
              <tbody>{data.jobs.map(j => {
                const st = data.states[j.id] || {};
                const pct = st.total > 0 ? Math.min(100, st.bytes / st.total * 100) : null;
                return (
                  <tr key={j.id} style={{ opacity: j.enabled ? 1 : .6 }}>
                    <td><div style={{ fontWeight: 500 }}>{j.name}</div>
                      <div className="mono dim" style={{ fontSize: 'var(--fs-xs)' }}>{j.source}{j.recursive ? ' (+podzbiory)' : ''} → {j.mode === 'ssh' ? `${j.user}@${j.host}:` : ''}{j.target}</div></td>
                    <td style={{ fontSize: 'var(--fs-sm)' }}>{j.enabled ? rpSchedText(j) : 'wyłączone'}</td>
                    <td style={{ fontSize: 'var(--fs-xs)', minWidth: 200 }}>
                      {st.status === 'running' ? <div>
                          <div>{st.full ? 'Pierwsza, pełna kopia' : 'Wysyłanie zmian'}: {rpBytes(st.bytes)}{st.total ? ` z ${rpBytes(st.total)}` : ''}</div>
                          {pct !== null && <div style={{ height: 5, borderRadius: 3, background: 'var(--line)', marginTop: 3 }}><div style={{ width: pct + '%', height: '100%', borderRadius: 3, background: 'var(--accent)' }} /></div>}
                        </div>
                        : st.status === 'ok' ? <><span className="badge ok">OK</span> {rpDate(st.finished)} · {st.message}</>
                        : st.status === 'error' ? <><span className="badge err">błąd</span> {rpDate(st.finished)}<div style={{ color: 'var(--err)', marginTop: 2 }}>{st.message}</div>{st.last_ok && !st.last_ok.startsWith('0001') && <div className="dim">ostatnia udana: {rpDate(st.last_ok)}</div>}</>
                        : st.status === 'cancelled' ? <><span className="badge">przerwano</span> {rpDate(st.finished)}</>
                        : <span className="dim">jeszcze nie uruchamiano</span>}
                    </td>
                    <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                      {st.status === 'running'
                        ? <button className="btn sm" onClick={() => act(j, 'cancel')}>Przerwij</button>
                        : <button className="btn sm" onClick={() => act(j, 'run')}>Uruchom teraz</button>}
                      <button className="btn sm" style={{ marginLeft: 6 }} onClick={() => setEdit(j)}>Edytuj</button>
                      <button className="btn sm danger" style={{ marginLeft: 6 }} disabled={st.status === 'running'} onClick={() => act(j, 'delete')}>Usuń</button>
                    </td>
                  </tr>);
              })}</tbody>
            </table>}
        <div className="card-body dim" style={{ fontSize: 'var(--fs-xs)', paddingTop: data.jobs.length ? 12 : 0 }}>
          Kopia na celu jest tylko do odczytu i nie jest montowana w miejscu oryginału. Żeby z niej skorzystać po awarii, na serwerze docelowym: <span className="mono">zfs set readonly=off cel</span> i ustaw punkt montowania. Pierwsza replikacja wysyła cały zbiór — przy dużych danych może trwać wiele godzin.
        </div>
      </div>
      {edit && <ReplEditor job={edit === 'new' ? null : edit} datasets={data.datasets} publicKey={data.public_key} onKey={genKey}
        onClose={() => setEdit(null)} onSaved={() => { setEdit(null); load(); }} />}
    </div>
  );
};

window.ReplicationTab = ReplicationTab;
