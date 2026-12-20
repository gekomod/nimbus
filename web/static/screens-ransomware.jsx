// ===== Ochrona przed ransomware =====
// Ukryte pliki-pułapki w udziałach SMB. Gdy ktoś je zmieni/zaszyfruje/usunie: migawka pul,
// zatrzymanie SMB i alarm. Odblokowanie ręczne, po sprawdzeniu sytuacji.

async function rwCall(path, body) {
  const r = await fetch('/api/ransomware' + path, body === undefined ? { credentials: 'include' }
    : { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
}
const rwWhen = s => s ? new Date(s).toLocaleString('pl-PL', { day: 'numeric', month: 'long', hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '';
const rwAgo = s => {
  if (!s || s.startsWith('0001')) return 'jeszcze nie';
  const sec = Math.max(0, (Date.now() - new Date(s)) / 1000);
  return sec < 90 ? 'przed chwilą' : sec < 3600 ? Math.round(sec / 60) + ' min temu' : Math.round(sec / 3600) + ' godz. temu';
};
const RW_STATUS = {
  ok: ['up', 'Pilnowany'], pending: ['wait', 'Zakładanie pułapek…'], off: ['off', 'Ochrona wyłączona'],
  readonly: ['none', 'Tylko do odczytu — nie trzeba'], skipped: ['off', 'Pominięty'], missing: ['warn', 'Folder niedostępny'],
};

const RansomwareGuard = () => {
  const [d, setD] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState('');
  const [dlg, confirm] = window.useConfirm();

  const load = React.useCallback(async () => {
    try { setD(await rwCall('')); setErr(''); } catch (e) { setErr(e.message); }
  }, []);
  React.useEffect(() => { load(); const t = setInterval(load, 10000); return () => clearInterval(t); }, [load]);

  if (!d) return <div className="mon-root">{err ? <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>{err}</div></div> : <div className="mon-empty">Wczytywanie…</div>}</div>;

  const cfg = d.config;
  const save = async (patch, label) => {
    setBusy(label);
    try { await rwCall('/config', { ...cfg, ...patch }); await load(); } catch (e) { window.toast?.error(e.message); } finally { setBusy(''); }
  };
  const toggleShare = name => save({ skip: cfg.skip.includes(name) ? cfg.skip.filter(x => x !== name) : [...cfg.skip, name] }, 'share:' + name);
  const unlock = async () => {
    if (!(await confirm('Odblokować udziały?', 'Zrób to dopiero, gdy podejrzany komputer jest odłączony od sieci albo wiesz, że to fałszywy alarm. Panel założy nowe pułapki' + (d.alarm.stopped_smb ? ' i z powrotem uruchomi udostępnianie SMB.' : '.'), true, 'Odblokuj'))) return;
    setBusy('unlock');
    try { await rwCall('/unlock', {}); window.toast?.success('Udziały odblokowane, ochrona działa dalej'); await load(); } catch (e) { window.toast?.error(e.message); } finally { setBusy(''); }
  };
  const test = async () => {
    setBusy('test');
    try { await rwCall('/test', {}); window.toast?.success('Wysłano próbny alarm — sprawdź powiadomienia'); } catch (e) { window.toast?.error(e.message); } finally { setBusy(''); }
  };
  const guarded = d.shares.filter(s => s.status === 'ok').length;
  const a = d.alarm;

  return (
    <div className="mon-root rw-root">
      {dlg}
      {a ? (
        <div className="card rw-alarm" role="alert">
          <div className="card-body">
            <h2><window.Icon name="shield" size={22} />Możliwy atak ransomware</h2>
            <p className="rw-lead">{rwWhen(a.time)} — w udziale <b>„{a.share}”</b> plik-pułapka <span className="mono">{a.file}</span>: <b>{a.what}</b>.</p>
            {a.suspects?.length > 0 && <p>W tej chwili pliki w tym udziale miał otwarte: <b>{a.suspects.join(', ')}</b>.</p>}
            {a.actions?.length > 0 && <ul className="rw-actions">{a.actions.map((x, i) => <li key={i}>{x}</li>)}</ul>}
            <h3>Co teraz zrobić</h3>
            <ol className="rw-steps">
              <li>Odłącz {a.suspects?.length ? 'ten komputer' : 'podejrzany komputer'} od sieci (wyjmij kabel, wyłącz Wi-Fi). Nie wyłączaj go — może być potrzebny do analizy.</li>
              <li>Sprawdź pliki w udziale „{a.share}”. Zaszyfrowane pliki odzyskasz z migawki {a.actions?.some(x => x.startsWith('Migawka') && !x.includes('nieudana')) ? 'zrobionej przy alarmie' : 'albo kopii zapasowej'} — w <a href="#protect">Kopie i snapshoty</a> albo przez „Poprzednie wersje” w Windows.</li>
              <li>Gdy komputer jest odłączony albo to był fałszywy alarm — odblokuj udziały.</li>
            </ol>
            <div className="rw-btns">
              <button className="btn danger" disabled={busy === 'unlock'} onClick={unlock}>{busy === 'unlock' ? 'Odblokowywanie…' : 'Odblokuj udziały'}</button>
              {!d.smb_active && <span className="rw-note">Udostępnianie SMB jest teraz zatrzymane.</span>}
            </div>
          </div>
        </div>
      ) : (
        <div className={'card rw-hero ' + (cfg.enabled ? 'on' : 'off')}>
          <div className="card-body">
            <span className={'mon-dot ' + (cfg.enabled ? 'up' : 'off')} aria-hidden="true" />
            <div className="rw-hero-txt">
              <h2>{cfg.enabled ? 'Ochrona działa' : 'Ochrona wyłączona'}</h2>
              <p>{cfg.enabled
                ? <>Pilnuje {guarded} {guarded === 1 ? 'udziału' : 'udziałów'} · sprawdzanie co 10 sekund · ostatnio {rwAgo(d.last_check)}</>
                : 'Panel podłoży w udziałach SMB ukryte pliki-pułapki i zareaguje, gdy ktoś je zaszyfruje.'}</p>
            </div>
            <button className={'btn ' + (cfg.enabled ? '' : 'primary')} disabled={busy === 'enable'} onClick={() => save({ enabled: !cfg.enabled }, 'enable')}>
              {busy === 'enable' ? 'Zapisywanie…' : cfg.enabled ? 'Wyłącz' : 'Włącz ochronę'}
            </button>
          </div>
        </div>
      )}

      <div className="card">
        <div className="card-head"><div><div className="card-title">Gdy pułapka zostanie ruszona</div><div className="card-sub">Alarm idzie zawsze — e-mailem, Telegramem i na telefon, jeśli są ustawione w Powiadomieniach</div></div>
          <div className="card-actions"><button className="btn sm" disabled={busy === 'test'} onClick={test}>Próbny alarm</button></div></div>
        <div className="card-body rw-opts">
          <label><input type="checkbox" checked={cfg.snapshot} disabled={!!busy} onChange={e => save({ snapshot: e.target.checked }, 'snap')} />
            <span><b>Zrób migawkę wszystkich pul</b><small>Stan sprzed dalszego szyfrowania. Migawka jest tylko do odczytu — program szyfrujący przez SMB jej nie zmieni. Działa przy pulach ZFS.</small></span></label>
          <label><input type="checkbox" checked={cfg.stop_smb} disabled={!!busy} onChange={e => save({ stop_smb: e.target.checked }, 'smb')} />
            <span><b>Zatrzymaj udostępnianie SMB</b><small>Odcina wszystkie komputery od udziałów, żeby szyfrowanie nie poszło dalej. Wraca po kliknięciu „Odblokuj udziały”.</small></span></label>
        </div>
      </div>

      <div className="card">
        <div className="card-head"><div><div className="card-title">Udziały SMB</div><div className="card-sub">W każdym zapisywalnym udziale dwa ukryte pliki: {d.files.join(', ')}</div></div></div>
        <div className="card-body">
          {d.shares.length === 0 ? <div className="mon-empty">Nie ma udziałów SMB — dodaj je w Usługach plików.</div> :
            d.shares.map(s => {
              const [dot, label] = RW_STATUS[s.status] || ['none', s.status];
              const canSkip = s.status !== 'readonly';
              return (
                <div key={s.name} className="mon-item rw-share">
                  <span className={'mon-dot ' + dot} aria-hidden="true" />
                  <div className="rw-share-txt"><b>{s.name}</b><small className="mono">{s.path}</small></div>
                  <span className="rw-share-st">{label}</span>
                  {canSkip && <button className="btn sm ghost" disabled={!!busy} onClick={() => toggleShare(s.name)}>{s.status === 'skipped' ? 'Pilnuj' : 'Pomiń'}</button>}
                </div>
              );
            })}
        </div>
      </div>

      <div className="card">
        <div className="card-head"><div className="card-title">Jak to działa</div></div>
        <div className="card-body rw-how">
          <p>Program szyfrujący na zarażonym komputerze przechodzi po wszystkich podłączonych dyskach sieciowych i szyfruje pliki jeden po drugim. Pliki-pułapki wyglądają jak zwykły dokument i zdjęcie, ale nikt ich nie używa — gdy ktoś je zmieni, zmieni im nazwę albo usunie, panel w ciągu kilkunastu sekund reaguje.</p>
          <p>Ochrona nie zastąpi kopii zapasowej: ogranicza szkody i daje punkt do odtworzenia. Najlepiej działa razem z automatycznymi migawkami i „Poprzednimi wersjami” w udziałach.</p>
          <p>Fałszywy alarm wywoła tylko ręczne usunięcie albo edycja pliku-pułapki — pliki są ukryte, więc zwykle nikt ich nie widzi. Odczyt, kopia zapasowa i antywirus alarmu nie wywołują.</p>
        </div>
      </div>
    </div>
  );
};

window.RansomwareGuard = RansomwareGuard;
