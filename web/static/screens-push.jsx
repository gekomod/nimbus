// ===== Powiadomienia na telefonie (aplikacja PWA + Web Push) =====
// To urządzenie: instalacja aplikacji i włączenie powiadomień. Lista wszystkich urządzeń:
// poziom (wszystkie / tylko ważne), próbne powiadomienie, usuwanie.

// Chrome/Edge/Samsung: przechwycenie podpowiedzi instalacji (zdarzenie przychodzi raz, wcześnie)
window.__nimbusInstall = null;
window.addEventListener('beforeinstallprompt', e => { e.preventDefault(); window.__nimbusInstall = e; window.dispatchEvent(new Event('nimbus-install-ready')); });
window.addEventListener('appinstalled', () => { window.__nimbusInstall = null; window.dispatchEvent(new Event('nimbus-install-ready')); });
// kliknięcie w powiadomienie, gdy panel był otwarty — przejście do wskazanego ekranu
navigator.serviceWorker?.addEventListener?.('message', e => { if (e.data?.type === 'nimbus-open') location.href = e.data.url; });

const pwKey = s => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4)), c => c.charCodeAt(0));
const pwHash = async s => [...new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(s)))].slice(0, 8).map(b => b.toString(16).padStart(2, '0')).join('');
const pwWhen = s => s && !s.startsWith('0001') ? new Date(s).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const pwIOS = /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
const pwStandalone = () => window.matchMedia?.('(display-mode: standalone)').matches || navigator.standalone === true;
async function pwCall(path, body) {
  const r = await fetch('/api/push' + path, body === undefined ? { credentials: 'include' }
    : { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
}

const PushDevices = () => {
  const [d, setD] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [mine, setMine] = React.useState(null);  // hash adresu subskrypcji tego urządzenia
  const [perm, setPerm] = React.useState(typeof Notification !== 'undefined' ? Notification.permission : 'unsupported');
  const [level, setLevel] = React.useState('all');
  const [busy, setBusy] = React.useState('');
  const [canInstall, setCanInstall] = React.useState(!!window.__nimbusInstall);
  const [dlg, confirm] = window.useConfirm();

  const supported = window.isSecureContext && 'serviceWorker' in navigator && 'PushManager' in window && typeof Notification !== 'undefined';
  const load = React.useCallback(async () => {
    try { setD(await pwCall('')); setErr(''); } catch (e) { setErr(e.message); }
    if (supported) {
      try {
        const reg = await navigator.serviceWorker.getRegistration('/');
        const sub = reg && await reg.pushManager.getSubscription();
        setMine(sub ? await pwHash(sub.endpoint) : null);
      } catch (_) { setMine(null); }
    }
  }, [supported]);
  React.useEffect(() => { load(); }, [load]);
  React.useEffect(() => {
    const f = () => setCanInstall(!!window.__nimbusInstall);
    window.addEventListener('nimbus-install-ready', f);
    return () => window.removeEventListener('nimbus-install-ready', f);
  }, []);

  const enable = async () => {
    setBusy('enable');
    try {
      const p = await Notification.requestPermission();
      setPerm(p);
      if (p !== 'granted') throw new Error(p === 'denied' ? 'Powiadomienia są zablokowane — odblokuj je w ustawieniach przeglądarki dla tej strony.' : 'Nie udzielono zgody na powiadomienia.');
      const reg = await navigator.serviceWorker.register('/sw.js');
      await navigator.serviceWorker.ready;
      const key = pwKey(d.public_key);
      let sub = await reg.pushManager.getSubscription();
      if (sub) {
        const old = sub.options?.applicationServerKey && new Uint8Array(sub.options.applicationServerKey);
        if (!old || old.length !== key.length || old.some((b, i) => b !== key[i])) { await sub.unsubscribe(); sub = null; }
      }
      if (!sub) sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
      const j = await pwCall('/subscribe', { ...sub.toJSON(), level });
      window.toast?.success('Powiadomienia włączone na tym urządzeniu');
      await load();
      try { await pwCall('/' + j.id + '/test', {}); } catch (e) { window.toast?.error('Próbne powiadomienie nie dotarło: ' + e.message); }
    } catch (e) { window.toast?.error(e.message); } finally { setBusy(''); }
  };
  const disableHere = async () => {
    setBusy('disable');
    try {
      const reg = await navigator.serviceWorker.getRegistration('/');
      const sub = reg && await reg.pushManager.getSubscription();
      if (sub) { await pwCall('/unsubscribe', { endpoint: sub.endpoint }); await sub.unsubscribe(); }
      window.toast?.success('Powiadomienia wyłączone na tym urządzeniu');
      await load();
    } catch (e) { window.toast?.error(e.message); } finally { setBusy(''); }
  };
  const install = async () => {
    const ev = window.__nimbusInstall; if (!ev) return;
    ev.prompt(); try { await ev.userChoice; } catch (_) {}
    window.__nimbusInstall = null; setCanInstall(false);
  };
  const test = async dev => {
    setBusy('test-' + dev.id);
    try { await pwCall('/' + dev.id + '/test', {}); window.toast?.success('Wysłano — powiadomienie powinno pojawić się na „' + dev.name + '”'); }
    catch (e) { window.toast?.error(e.message); } finally { setBusy(''); load(); }
  };
  const setDevLevel = async (dev, lv) => { try { await pwCall('/' + dev.id + '/level', { level: lv }); load(); } catch (e) { window.toast?.error(e.message); } };
  const remove = async dev => {
    if (!(await confirm(`Usunąć „${dev.name}”?`, 'To urządzenie przestanie dostawać powiadomienia. Można je potem włączyć ponownie na samym telefonie.', true, 'Usuń'))) return;
    try { await pwCall('/' + dev.id + '/delete', {}); load(); } catch (e) { window.toast?.error(e.message); }
  };

  if (err && !d) return <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>Nie udało się wczytać: {err}</div></div>;
  if (!d) return <div className="card"><div className="card-body" style={{ color: 'var(--fg-dim)' }}>Wczytywanie…</div></div>;
  const devs = d.devices || [];
  const here = devs.find(x => x.endpoint_hash === mine);

  // stan tego urządzenia — jedna z kilku sytuacji, każda z konkretną wskazówką
  let hereBox;
  if (!window.isSecureContext) {
    hereBox = <div className="pw-state warn"><b>Potrzebny adres HTTPS.</b> Telefony pozwalają instalować aplikację i wysyłać powiadomienia tylko ze stron otwartych przez <code>https://</code>. Ten panel jest otwarty przez <code>{location.origin}</code>. Ustaw domenę z certyfikatem (Sieć → Dostęp zdalny / Proxy) i otwórz panel na telefonie pod tym adresem.</div>;
  } else if (pwIOS && !pwStandalone()) {
    hereBox = <div className="pw-state"><b>iPhone / iPad:</b> najpierw dodaj aplikację do ekranu początkowego — w Safari przycisk <b>Udostępnij</b> (kwadrat ze strzałką) → <b>Do ekranu początkowego</b>. Potem otwórz Nimbusa z ikony i wróć tutaj, żeby włączyć powiadomienia (wymagany iOS 16.4 lub nowszy).</div>;
  } else if (!supported) {
    hereBox = <div className="pw-state warn">Ta przeglądarka nie obsługuje powiadomień push. Na Androidzie użyj Chrome, Edge, Firefoksa albo Samsung Internet.</div>;
  } else if (here) {
    hereBox = <div className="pw-state ok"><span><b>✓ To urządzenie dostaje powiadomienia</b> ({here.level === 'important' ? 'tylko ostrzeżenia i awarie' : 'wszystkie'}).</span><button className="btn sm" disabled={!!busy} onClick={disableHere}>{busy === 'disable' ? 'Wyłączanie…' : 'Wyłącz na tym urządzeniu'}</button></div>;
  } else if (perm === 'denied') {
    hereBox = <div className="pw-state warn"><b>Powiadomienia są zablokowane</b> dla tej strony. Odblokuj je w ustawieniach przeglądarki (ikona kłódki przy adresie → Uprawnienia → Powiadomienia) i odśwież stronę.</div>;
  } else {
    hereBox = (
      <div className="pw-state">
        <span>Na tym urządzeniu powiadomienia są wyłączone.</span>
        <select className="input" aria-label="Które powiadomienia" value={level} onChange={e => setLevel(e.target.value)}>
          <option value="all">Wszystkie</option>
          <option value="important">Tylko ostrzeżenia i awarie</option>
        </select>
        <button className="btn primary" disabled={!!busy} onClick={enable}>{busy === 'enable' ? 'Włączanie…' : 'Włącz powiadomienia'}</button>
      </div>
    );
  }

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {dlg}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">To urządzenie</div><div className="card-sub">Aplikacja Nimbus na telefonie: ikona na ekranie głównym i alarmy z serwera</div></div>
          {canInstall && !pwStandalone() && <div className="card-actions"><button className="btn primary" onClick={install}>Zainstaluj aplikację</button></div>}
        </div>
        <div className="card-body">{hereBox}</div>
      </div>

      <div className="card">
        <div className="card-head"><div><div className="card-title">Urządzenia z powiadomieniami</div><div className="card-sub">Każde zdarzenie z historii powiadomień trafia też na te urządzenia</div></div></div>
        {devs.length === 0
          ? <div className="card-body" style={{ color: 'var(--fg-muted)' }}>Żadne urządzenie nie dostaje jeszcze powiadomień.</div>
          : devs.map(dev => (
            <div key={dev.id} className="pw-dev">
              <div className="pw-name">
                <b>{dev.name}{dev.endpoint_hash === mine && <span className="badge ok" style={{ marginLeft: 8 }}>to urządzenie</span>}</b>
                <small>{dev.user ? dev.user + ' · ' : ''}dodane {pwWhen(dev.created)}{dev.last_ok && !dev.last_ok.startsWith('0001') ? ' · ostatnio dostarczone ' + pwWhen(dev.last_ok) : ''}</small>
                {dev.last_err && <small className="pw-err">Ostatni błąd: {dev.last_err}</small>}
              </div>
              <select className="input" aria-label={'Które powiadomienia: ' + dev.name} value={dev.level} onChange={e => setDevLevel(dev, e.target.value)}>
                <option value="all">Wszystkie</option>
                <option value="important">Tylko ostrzeżenia i awarie</option>
              </select>
              <button className="btn sm" disabled={!!busy} onClick={() => test(dev)}>{busy === 'test-' + dev.id ? 'Wysyłanie…' : 'Wyślij próbne'}</button>
              <button className="btn sm danger" onClick={() => remove(dev)}>Usuń</button>
            </div>
          ))}
      </div>

      <div className="card">
        <div className="card-head"><div><div className="card-title">Jak dodać telefon</div></div></div>
        <div className="card-body mon-empty">
          <ol>
            <li>Otwórz panel na telefonie pod adresem <b>https://</b> (domena z certyfikatem — bez niej telefon nie pozwoli na powiadomienia).</li>
            <li>Zaloguj się. <b>Android:</b> menu przeglądarki → „Zainstaluj aplikację” (albo „Dodaj do ekranu głównego”). <b>iPhone:</b> Safari → Udostępnij → „Do ekranu początkowego”, potem otwórz Nimbusa z ikony.</li>
            <li>W aplikacji: Powiadomienia → <b>Na telefonie</b> → „Włącz powiadomienia” i zezwól, gdy telefon zapyta. Przyjdzie próbne powiadomienie.</li>
          </ol>
          <p style={{ margin: '8px 0 0' }}>Powiadomienia idą przez usługę producenta przeglądarki (Google, Apple, Mozilla) — serwer potrzebuje dostępu do internetu. Treść jest szyfrowana: usługa jej nie odczyta.</p>
        </div>
      </div>
    </div>
  );
};

window.PushDevices = PushDevices;
