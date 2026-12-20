// ===== Wake-on-LAN: budzenie komputerów w sieci =====
// Pakiet wysyła panel. Po „Obudź” — odliczanie i sprawdzanie pingiem, aż komputer odpowie
// (do 3 minut), z podpowiedzią, co sprawdzić, gdy się nie obudzi.

const WOL_WAIT = 180; // sekund czekania na odpowiedź po obudzeniu
const wolApi = async (path, opts) => {
  const r = await fetch('/api/wol' + path, { credentials: 'include', ...(opts || {}), headers: { 'Content-Type': 'application/json' } });
  const j = await r.json().catch(() => ({}));
  if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
};
const wolClock = s => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;

const WolForm = ({ dev, onClose, onSaved }) => {
  const Modal = window.Modal;
  const [f, setF] = React.useState({ ...dev });
  const [busy, setBusy] = React.useState('');
  const [err, setErr] = React.useState('');
  const up = p => setF(x => ({ ...x, ...p }));
  const save = async () => {
    setBusy('save'); setErr('');
    try { await wolApi('', { method: 'POST', body: JSON.stringify(f) }); window.toast?.success(dev.id ? 'Zapisano' : 'Dodano „' + f.name.trim() + '”'); onSaved(); }
    catch (e) { setErr(e.message); } finally { setBusy(''); }
  };
  const lookup = async () => {
    setBusy('lookup'); setErr('');
    try { const j = await wolApi('/lookup?ip=' + encodeURIComponent(f.ip.trim())); up({ mac: j.mac }); }
    catch (e) { setErr(e.message); } finally { setBusy(''); }
  };
  return (
    <Modal title={dev.id ? 'Edytuj: ' + dev.name : 'Nowe urządzenie'} onClose={onClose} width={520}
      footer={<><button className="btn" onClick={onClose}>Anuluj</button><button className="btn primary" disabled={!!busy} onClick={save}>{busy === 'save' ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
      <div className="mon-form">
        <label>Nazwa<input className="input" value={f.name} maxLength={60} placeholder="np. Komputer w salonie" onChange={e => up({ name: e.target.value })} autoFocus /></label>
        <label>Adres IP (opcjonalnie)
          <div className="mon-row">
            <input className="input" style={{ flex: 1 }} value={f.ip || ''} placeholder="192.168.1.20" onChange={e => up({ ip: e.target.value })} />
            <button type="button" className="btn" disabled={!f.ip || !!busy} onClick={lookup}>{busy === 'lookup' ? 'Szukam…' : 'Odczytaj MAC'}</button>
          </div>
          <small>Z adresem IP panel pokaże, czy komputer jest włączony, i sprawdzi, czy się obudził. „Odczytaj MAC” działa, gdy komputer jest teraz włączony.</small>
        </label>
        <label>Adres MAC karty sieciowej<input className="input mono" value={f.mac} placeholder="a4:bb:6d:12:34:56" onChange={e => up({ mac: e.target.value })} />
          <small>W Windows: <code>ipconfig /all</code> → „Adres fizyczny”. W Linuksie: <code>ip link</code>. Kreski, dwukropki i wielkość liter bez znaczenia.</small>
        </label>
        {err && <div className="mon-err" role="alert">{err}</div>}
      </div>
    </Modal>
  );
};

const WakeOnLan = () => {
  const [d, setD] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [form, setForm] = React.useState(null);
  const [wake, setWake] = React.useState({}); // id → {phase: sending|waiting|up|timeout|sent|error, t0, secs, msg}
  const [nb, setNb] = React.useState(null);
  const [nbBusy, setNbBusy] = React.useState(false);
  const [dlg, confirm] = window.useConfirm();
  const timers = React.useRef({});

  const load = React.useCallback(async () => {
    try { setD(await wolApi('')); setErr(''); } catch (e) { setErr(e.message); }
  }, []);
  React.useEffect(() => { load(); const t = setInterval(load, 30000); return () => { clearInterval(t); Object.values(timers.current).forEach(clearInterval); }; }, [load]);

  const setW = (id, v) => setWake(w => ({ ...w, [id]: v && { ...(w[id] || {}), ...v } }));
  const doWake = async dev => {
    clearInterval(timers.current[dev.id]);
    setW(dev.id, { phase: 'sending', secs: 0, msg: '' });
    let j;
    try { j = await wolApi('/' + dev.id + '/wake', { method: 'POST' }); }
    catch (e) { setW(dev.id, { phase: 'error', msg: e.message }); return; }
    if (!j.can_check) { setW(dev.id, { phase: 'sent' }); return; }
    const t0 = Date.now();
    setW(dev.id, { phase: 'waiting', secs: 0 });
    let polling = false;
    timers.current[dev.id] = setInterval(async () => {
      const secs = Math.round((Date.now() - t0) / 1000);
      if (secs >= WOL_WAIT) { clearInterval(timers.current[dev.id]); setW(dev.id, { phase: 'timeout', secs }); return; }
      setW(dev.id, { secs });
      if (polling || secs % 4) return;
      polling = true;
      try {
        const s = await wolApi('/' + dev.id + '/status');
        if (s.online) { clearInterval(timers.current[dev.id]); setW(dev.id, { phase: 'up', secs }); load(); }
      } catch (e) { /* spróbuj za chwilę */ } finally { polling = false; }
    }, 1000);
  };
  const remove = async dev => {
    if (await confirm(`Usunąć „${dev.name}”?`, 'Urządzenie zniknie z listy. Sam komputer nic nie zauważy.', true, 'Usuń')) {
      try { await wolApi('/' + dev.id + '/delete', { method: 'POST' }); load(); } catch (e) { window.toast?.error(e.message); }
    }
  };
  const discover = async () => {
    setNbBusy(true);
    try { setNb((await wolApi('/discover')).neighbors || []); } catch (e) { window.toast?.error(e.message); } finally { setNbBusy(false); }
  };

  if (err && !d) return <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>Nie udało się wczytać: {err}</div></div>;
  if (!d) return <div className="card"><div className="card-body" style={{ color: 'var(--fg-dim)' }}>Wczytywanie…</div></div>;
  const devs = d.devices || [];
  const blank = { name: '', mac: '', ip: '' };
  const nbFree = (nb || []).filter(n => !devs.some(x => x.mac === n.mac));

  const wakeLine = dev => {
    const w = wake[dev.id];
    if (!w) return null;
    const close = <button className="wol-x" aria-label="Zamknij komunikat" onClick={() => { clearInterval(timers.current[dev.id]); setW(dev.id, null); }}>×</button>;
    switch (w.phase) {
      case 'sending': return <div className="wol-msg" role="status">Wysyłanie pakietu…</div>;
      case 'waiting': return <div className="wol-msg" role="status"><span className="mon-dot wait" aria-hidden="true" />Pakiet wysłany · czekam, aż komputer się uruchomi i odpowie… <b>{wolClock(w.secs)}</b>{close}</div>;
      case 'up': return <div className="wol-msg ok" role="status">✓ Włączył się — odpowiedział po {w.secs < 60 ? w.secs + ' s' : wolClock(w.secs) + ' min'}.{close}</div>;
      case 'sent': return <div className="wol-msg" role="status">Pakiet wysłany. Bez adresu IP panel nie sprawdzi, czy komputer się włączył.{close}</div>;
      case 'timeout': return <div className="wol-msg bad" role="status">Nie odpowiada po 3 minutach. Sprawdź podpowiedzi poniżej, czy komputer na pewno może być budzony.{close}</div>;
      case 'error': return <div className="wol-msg bad" role="alert">Nie udało się: {w.msg}{close}</div>;
    }
    return null;
  };

  return (
    <div className="mon-root">
      {dlg}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Urządzenia</div><div className="card-sub">Komputery, które serwer może włączyć przez sieć</div></div>
          <div className="card-actions"><button className="btn primary" onClick={() => setForm(blank)}>+ Dodaj urządzenie</button></div>
        </div>
        {devs.length === 0 && <div className="card-body" style={{ color: 'var(--fg-muted)' }}>Nie ma jeszcze żadnego urządzenia. Dodaj je ręcznie albo wybierz z listy „Urządzenia w sieci” poniżej.</div>}
        {devs.map(dev => {
          const on = d.online?.[dev.id];
          const [cls, label] = on === true ? ['up', 'Włączony'] : on === false ? ['off', 'Wyłączony'] : ['none', dev.ip ? 'Stan nieznany' : 'Stan nieznany (brak IP)'];
          const w = wake[dev.id];
          const waking = w && (w.phase === 'sending' || w.phase === 'waiting');
          return (
            <div key={dev.id} className="mon-item">
              <div className="wol-main">
                <span className={'mon-state ' + (cls === 'up' ? '' : 'off')}><span className={'mon-dot ' + cls} aria-hidden="true" />{label}</span>
                <div className="mon-name"><b>{dev.name}</b><small className="mono">{dev.mac}{dev.ip ? ' · ' + dev.ip : ''}</small></div>
                <div className="wol-acts">
                  <button className="btn sm" onClick={() => setForm(dev)}>Edytuj</button>
                  <button className="btn sm danger" onClick={() => remove(dev)}>Usuń</button>
                  <button className="btn primary" disabled={waking} onClick={() => doWake(dev)} title={on === true ? 'Komputer już odpowiada — pakiet nic nie zmieni' : ''}>{waking ? 'Budzenie…' : 'Obudź'}</button>
                </div>
              </div>
              {wakeLine(dev)}
            </div>
          );
        })}
      </div>

      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Urządzenia w sieci</div><div className="card-sub">Widziane przez serwer (tablica ARP i dzierżawy DHCP) — żeby nie przepisywać adresu MAC</div></div>
          <div className="card-actions"><button className="btn" disabled={nbBusy} onClick={discover}>{nbBusy ? 'Szukam…' : nb ? 'Odśwież' : 'Pokaż'}</button></div>
        </div>
        {nb && (nbFree.length === 0
          ? <div className="card-body" style={{ color: 'var(--fg-muted)' }}>Brak nowych urządzeń. Serwer widzi tylko te, które ostatnio coś wysyłały w sieci — włącz komputer i odśwież.</div>
          : <table className="table">
              <thead><tr><th>Nazwa</th><th>Adres IP</th><th>Adres MAC</th><th></th></tr></thead>
              <tbody>{nbFree.map(n => (
                <tr key={n.mac}>
                  <td>{n.hostname || <span style={{ color: 'var(--fg-dim)' }}>bez nazwy</span>}</td>
                  <td className="mono">{n.ip}</td>
                  <td className="mono">{n.mac}</td>
                  <td style={{ textAlign: 'right' }}><button className="btn sm" onClick={() => setForm({ name: n.hostname || '', mac: n.mac, ip: n.ip })}>+ Dodaj</button></td>
                </tr>))}
              </tbody>
            </table>)}
      </div>

      <div className="card">
        <div className="card-head"><div><div className="card-title">Jeśli komputer się nie budzi</div></div></div>
        <div className="card-body mon-empty">
          <ul>
            <li><b>BIOS/UEFI:</b> włącz „Wake on LAN”, „Power On By PCI-E” albo „Resume by LAN” (nazwa zależy od płyty głównej).</li>
            <li><b>Windows:</b> Menedżer urządzeń → karta sieciowa → Zarządzanie energią → „Zezwalaj temu urządzeniu na wznawianie pracy komputera” i „Tylko magiczny pakiet”. Wyłącz też „Szybkie uruchamianie” w opcjach zasilania — przy nim karta po zamknięciu systemu jest wyłączona.</li>
            <li><b>Kabel:</b> budzenie działa przez kabel Ethernet; przez Wi-Fi zwykle nie.</li>
            <li><b>Ta sama sieć:</b> pakiet nie przechodzi przez router do innej sieci. Panel wysyła go do każdej sieci, w której jest serwer{d.networks?.length ? ` (${d.networks.map(n => n.broadcast).join(', ')})` : ''}.</li>
            <li><b>Po odłączeniu prądu</b> część komputerów nie budzi się, dopóki nie zostaną raz włączone przyciskiem.</li>
          </ul>
        </div>
      </div>
      {form && <WolForm dev={form} onClose={() => setForm(null)} onSaved={() => { setForm(null); load(); }} />}
    </div>
  );
};

window.WakeOnLan = WakeOnLan;
