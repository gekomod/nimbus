// ===== Urządzenia w sieci: lista i powiadomienie o nowym urządzeniu =====
// Skan co 5 minut na serwerze. Pierwszy skan zapamiętuje to, co już jest w sieci —
// później każde nieznane urządzenie oznaczone jest jako „Nowe” i przychodzi powiadomienie.

async function ndCall(path, body) {
  const r = await fetch('/api/net-devices' + path, body === undefined ? { credentials: 'include' }
    : { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
}
const ndAgo = s => {
  if (!s || s.startsWith('0001')) return 'jeszcze nie';
  const m = Math.max(0, (Date.now() - new Date(s)) / 60000);
  if (m < 2) return 'przed chwilą';
  if (m < 60) return Math.round(m) + ' min temu';
  if (m < 48 * 60) return Math.round(m / 60) + ' godz. temu';
  return Math.round(m / 1440) + ' dni temu';
};
const ndDate = s => new Date(s).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const ndCount = (n, one, few, many) => n === 1 ? one : (n % 10 >= 2 && n % 10 <= 4 && (n % 100 < 10 || n % 100 >= 20)) ? few : many;

const NdRow = ({ d, online, busy, onSave, onForget }) => {
  const [edit, setEdit] = React.useState(false);
  const [name, setName] = React.useState(d.name || '');
  const title = d.name || d.hostname || d.vendor || (d.random ? 'Urządzenie z prywatnym adresem' : 'Nieznane urządzenie');
  const sub = [d.name && d.hostname, d.vendor, d.random && !d.vendor && 'prywatny adres MAC — zwykle telefon lub laptop'].filter(Boolean).join(' · ');
  const submit = async e => { e.preventDefault(); if (await onSave({ name })) setEdit(false); };
  return (
    <div className={'mon-item nd-row' + (d.known ? '' : ' fresh')}>
      <span className={'mon-dot ' + (online ? 'up' : 'off')} title={online ? 'W sieci' : 'Nie ma w sieci'} aria-label={online ? 'W sieci' : 'Nie ma w sieci'} />
      <div className="nd-main">
        {edit ? (
          <form className="nd-edit" onSubmit={submit}>
            <input className="input" autoFocus value={name} maxLength={60} placeholder="np. Telewizor w salonie" aria-label={'Nazwa dla ' + d.mac} onChange={e => setName(e.target.value)} />
            <button className="btn sm primary" disabled={busy}>Zapisz</button>
            <button type="button" className="btn sm ghost" onClick={() => { setEdit(false); setName(d.name || ''); }}>Anuluj</button>
          </form>
        ) : (
          <div className="nd-title"><b>{title}</b>{!d.known && <span className="badge err">Nowe</span>}</div>
        )}
        {sub && !edit && <small>{sub}</small>}
        <small className="mono">{d.ip} · {d.mac}</small>
      </div>
      <div className="nd-when"><span>{online ? 'w sieci' : 'widziane ' + ndAgo(d.last_seen)}</span><small>pierwszy raz {ndDate(d.first_seen)}</small></div>
      {!edit && (
        <div className="nd-acts">
          {!d.known && <button className="btn sm primary" disabled={busy} onClick={() => onSave({ known: true })}>Znam je</button>}
          <button className="btn sm" disabled={busy} onClick={() => setEdit(true)}>{d.name ? 'Zmień nazwę' : 'Nazwij'}</button>
          <button className="btn sm ghost" disabled={busy} onClick={onForget} aria-label={'Zapomnij ' + title}>Zapomnij</button>
        </div>
      )}
    </div>
  );
};

const NetDevices = () => {
  const [d, setD] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState('');
  const [filter, setFilter] = React.useState('all');
  const [dlg, confirm] = window.useConfirm();
  const load = React.useCallback(async () => {
    try { setD(await ndCall('')); setErr(''); } catch (e) { setErr(e.message); }
  }, []);
  React.useEffect(() => { load(); const t = setInterval(load, 30000); return () => clearInterval(t); }, [load]);

  if (!d) return <div className="mon-root">{err ? <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>{err}</div></div> : <div className="mon-empty">Wczytywanie…</div>}</div>;

  const scanAt = new Date(d.last_scan).getTime();
  const isOnline = x => scanAt - new Date(x.last_seen).getTime() < d.online_window * 1000 && Date.now() - scanAt < 30 * 60000;
  const fresh = d.devices.filter(x => !x.known);
  const online = d.devices.filter(isOnline);
  const shown = filter === 'new' ? fresh : filter === 'online' ? online : d.devices;

  const act = async (key, fn, ok) => {
    setBusy(key);
    try { const r = await fn(); if (ok) window.toast?.success(typeof ok === 'function' ? ok(r) : ok); await load(); return true; }
    catch (e) { window.toast?.error(e.message); return false; }
    finally { setBusy(''); }
  };
  const scan = () => act('scan', () => ndCall('/scan', {}), r => r.new ? 'Nowe urządzenia: ' + r.new : 'Skan zakończony — nic nowego');
  const forget = async x => {
    if (!(await confirm('Zapomnieć to urządzenie?', 'Zniknie z listy. Gdy znów pojawi się w sieci, panel potraktuje je jak nowe i wyśle powiadomienie.', false, 'Zapomnij'))) return;
    act(x.mac, () => ndCall('/' + x.mac + '/delete', {}));
  };

  return (
    <div className="mon-root nd-root">
      {dlg}
      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">{d.baseline ? <>{online.length} {ndCount(online.length, 'urządzenie', 'urządzenia', 'urządzeń')} w sieci teraz</> : 'Pierwszy skan…'}</div>
            <div className="card-sub">Skan co 5 minut · ostatni {ndAgo(d.last_scan)} · zapamiętane: {d.devices.length}</div>
          </div>
          <div className="card-actions">
            <button className="btn sm" disabled={busy === 'scan' || d.scanning} onClick={scan}>{busy === 'scan' || d.scanning ? 'Skanowanie…' : 'Skanuj teraz'}</button>
          </div>
        </div>
        <div className="card-body nd-settings">
          <label><input type="checkbox" checked={d.alerts} disabled={!!busy} onChange={e => act('alerts', () => ndCall('/settings', { alerts: e.target.checked }))} />
            <span><b>Powiadamiaj o nowym urządzeniu</b><small>E-mailem, Telegramem i na telefon — jak inne alarmy z Powiadomień. Urządzenia obecne przy pierwszym skanie są uznane za znane.</small></span></label>
        </div>
      </div>

      {fresh.length > 0 && (
        <div className="nd-banner" role="status">
          <span><b>{fresh.length} {ndCount(fresh.length, 'nowe urządzenie', 'nowe urządzenia', 'nowych urządzeń')}</b> — nazwij je albo kliknij „Znam je”. Nieznane? Sprawdź je w routerze i zablokuj.</span>
          <button className="btn sm" disabled={!!busy} onClick={() => act('all', () => ndCall('/accept-all', {}), 'Wszystkie oznaczone jako znane')}>Wszystkie znam</button>
        </div>
      )}

      <div className="card">
        <div className="card-head">
          <div className="segmented" role="group" aria-label="Filtr urządzeń">
            {[['all', 'Wszystkie', d.devices.length], ['new', 'Nowe', fresh.length], ['online', 'W sieci', online.length]].map(([k, l, n]) =>
              <button key={k} className={filter === k ? 'active' : ''} aria-pressed={filter === k} onClick={() => setFilter(k)}>{l} ({n})</button>)}
          </div>
        </div>
        <div className="card-body">
          {shown.length === 0
            ? <div className="mon-empty">{!d.baseline ? 'Trwa pierwszy skan sieci — lista pojawi się za chwilę.' : filter === 'new' ? 'Brak nowych urządzeń.' : 'Brak urządzeń.'}</div>
            : shown.map(x => <NdRow key={x.mac} d={x} online={isOnline(x)} busy={busy === x.mac}
                onSave={body => act(x.mac, () => ndCall('/' + x.mac + '/save', body))} onForget={() => forget(x)} />)}
        </div>
      </div>
      <p className="nd-foot">Panel widzi urządzenia w tej samej sieci lokalnej co serwer. Telefony często używają prywatnego (losowego) adresu MAC — po zmianie ustawień albo resecie mogą pojawić się jako nowe.</p>
    </div>
  );
};

window.NetDevices = NetDevices;
