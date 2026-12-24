// Ochrona logowania do panelu: blokady adresów IP i kont, biała lista, zapora nftables.
const lgCall = async (url, body) => {
  const r = await fetch(url, body ? { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : { credentials: 'include' });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.error) throw new Error(d.error || d.message || 'HTTP ' + r.status);
  return d;
};
const lgTime = t => t ? new Date(t).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const lgLeft = t => {
  if (!t || t.startsWith('0001')) return 'bez końca';
  const m = Math.max(1, Math.round((new Date(t) - Date.now()) / 60000));
  return m >= 120 ? 'jeszcze ' + Math.round(m / 60) + ' h' : 'jeszcze ' + m + ' min';
};
const lgOwnNet = ip => /^\d+\.\d+\.\d+\.\d+$/.test(ip || '') ? ip.split('.').slice(0, 3).join('.') + '.0/24' : ip;

const LoginGuardPanel = ({ card, muted, btn, pill }) => {
  const [d, setD] = React.useState(null);
  const [cfg, setCfg] = React.useState(null);
  const [allow, setAllow] = React.useState('');
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState('');
  const [showCfg, setShowCfg] = React.useState(false);
  const [showRecent, setShowRecent] = React.useState(false);
  const [ban, setBan] = React.useState({ ip: '', minutes: 1440, reason: '' });
  const [dlg, confirm] = window.useConfirm();

  const load = React.useCallback(async () => {
    try {
      const j = await lgCall('/api/security/login-guard');
      setD(j); setErr('');
      setCfg(c => c || j.config);
      setAllow(a => a !== '' ? a : (j.config.allowlist || []).join('\n'));
    } catch (e) { setErr(e.message); }
  }, []);
  React.useEffect(() => { load(); const t = setInterval(load, 15000); return () => clearInterval(t); }, [load]);

  const run = async (key, fn, done) => {
    setBusy(key);
    try { const j = await fn(); if (j && j.warning) window.toast?.error(j.warning); else if (done) window.toast?.success(done); await load(); }
    catch (e) { window.toast?.error(e.message); }
    finally { setBusy(''); }
  };
  const save = async () => {
    const next = { ...cfg, allowlist: allow.split(/[\n,]/).map(x => x.trim()).filter(Boolean) };
    if (next.firewall && !d.config.firewall && !(await confirm('Blokować adresy także w zaporze?',
      'Zablokowany adres nie połączy się z serwerem wcale — ani z panelem, ani przez SSH, SMB czy inne usługi — dopóki blokada nie minie. Nimbus używa własnej tabeli nftables „nimbus_guard” i nie zmienia innych reguł. Adresy z białej listy oraz te, z których ktoś już się poprawnie logował, nigdy nie trafią do zapory.', true, 'Włącz'))) return;
    await run('cfg', async () => { const j = await lgCall('/api/security/login-guard', next); setCfg(null); setAllow(''); return j; }, 'Zapisano ustawienia ochrony logowania');
  };
  const unban = (b) => run('u:' + b.key, () => lgCall('/api/security/login-guard/unban', { key: b.key }), 'Odblokowano ' + b.key);
  const unlock = (l) => run('a:' + l.user, () => lgCall('/api/security/login-guard/unban', { user: l.user }), 'Odblokowano konto ' + l.user);
  const doBan = async (ip, minutes, reason) => {
    if (!(await confirm('Zablokować adres ' + ip + '?', (minutes ? 'Na ' + (minutes >= 1440 ? Math.round(minutes / 1440) + ' dni' : Math.round(minutes / 60) + ' h') : 'Bez końca — do ręcznego odblokowania') + '. Z tego adresu nie będzie można się zalogować do panelu' + (d.config.firewall ? ', a zapora odrzuci z niego cały ruch.' : '.'), true, 'Zablokuj'))) return;
    await run('ban', () => lgCall('/api/security/login-guard/ban', { ip, minutes, reason }), 'Zablokowano ' + ip);
    setBan({ ip: '', minutes: 1440, reason: '' });
  };

  if (!d || !cfg) return <section style={card}>{err ? <span style={{ color: 'var(--err)' }}>{err}</span> : 'Wczytywanie ochrony logowania…'}</section>;

  const inp = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 6, padding: '7px 10px', color: 'var(--fg)', fontSize: 13, width: '100%', boxSizing: 'border-box' };
  const num = (key, label, hint, min, max) => <label style={{ display: 'block' }}>
    <div style={{ ...muted, marginBottom: 4 }}>{label}</div>
    <input type="number" min={min} max={max} style={inp} value={cfg[key]} onChange={e => setCfg({ ...cfg, [key]: Number(e.target.value) })} />
    {hint && <div style={{ ...muted, fontSize: 11, marginTop: 3 }}>{hint}</div>}
  </label>;
  const th = { textAlign: 'left', padding: '6px 8px', ...muted, fontWeight: 600, borderBottom: '1px solid var(--line)' };
  const td = { padding: '7px 8px', borderBottom: '1px solid var(--line)', fontSize: 13, verticalAlign: 'top' };
  const fw = d.firewall || {};
  const resultPill = r => r === 'błąd' ? pill('warn', 'złe dane') : r === 'odrzucona' ? pill('missing', 'odrzucona') : pill('danger', r);

  return <section style={card} aria-labelledby="lg-title">
    {dlg}
    <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 16, flexWrap: 'wrap' }}>
      <div style={{ flex: '1 1 360px', minWidth: 0 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
          <h3 id="lg-title" style={{ margin: 0, fontSize: 17 }}>Ochrona logowania do panelu</h3>
          {d.bans.length ? pill('danger', 'Zablokowane adresy: ' + d.bans.length) : pill('ok', 'Brak blokad')}
          {d.account_locks.length > 0 && pill('danger', 'Zablokowane konta: ' + d.account_locks.length)}
          {cfg.firewall ? (fw.error ? pill('danger', 'Zapora: błąd') : pill('ok', 'Blokada także w zaporze')) : pill('missing', 'Blokada tylko w panelu')}
        </div>
        <p style={{ ...muted, margin: '7px 0 0' }}>
          Po {d.config.max_fails} nieudanych próbach (hasło lub kod 2FA) w ciągu {d.config.window_min} min adres jest blokowany na {d.config.ban_min} min; kolejne blokady w tym samym tygodniu: co najmniej godzina, potem doba.
          Gdy na jedno konto przyjdzie {d.config.account_max_fails} błędów w godzinę z różnych adresów, logować się na nie można tylko z adresów już znanych.
          Ostatnia doba: <b>{d.failed_24h}</b> nieudanych prób. Twój adres: <span style={{ fontFamily: 'var(--font-mono)' }}>{d.your_ip}</span>.
        </p>
        {fw.error && <p role="alert" style={{ color: 'var(--err)', fontSize: 12, margin: '6px 0 0' }}>{fw.error}</p>}
      </div>
      <button style={btn} onClick={() => setShowCfg(v => !v)} aria-expanded={showCfg}>{showCfg ? 'Ukryj ustawienia' : 'Ustawienia'}</button>
    </div>

    {showCfg && <div style={{ marginTop: 14, padding: 14, borderRadius: 8, background: 'var(--bg-2)', border: '1px solid var(--line)' }}>
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit,minmax(min(100%,170px),1fr))', gap: 12 }}>
        {num('max_fails', 'Nieudane próby z adresu', '3–50', 3, 50)}
        {num('window_min', 'W ciągu (min)', '', 1, 1440)}
        {num('ban_min', 'Pierwsza blokada (min)', 'kolejne: ≥1 h, potem 24 h', 1, 1440)}
        {num('account_max_fails', 'Błędy na konto w godzinę', 'ze wszystkich adresów', 5, 1000)}
        {num('account_lock_min', 'Blokada konta (min)', 'tylko dla nowych adresów', 1, 1440)}
      </div>
      <label style={{ display: 'block', marginTop: 12 }}>
        <div style={{ ...muted, marginBottom: 4 }}>Biała lista — adresy i sieci, których nigdy nie blokować (jeden w linii, np. 192.168.1.0/24 albo sieć VPN 10.8.0.0/24)</div>
        <textarea rows={3} style={{ ...inp, fontFamily: 'var(--font-mono)', resize: 'vertical' }} value={allow} onChange={e => setAllow(e.target.value)} placeholder="192.168.1.0/24" />
      </label>
      {d.your_ip && !allow.includes(lgOwnNet(d.your_ip)) && <button style={{ ...btn, marginTop: 6 }} onClick={() => setAllow(a => (a.trim() ? a.trim() + '\n' : '') + lgOwnNet(d.your_ip))}>+ Dodaj moją sieć ({lgOwnNet(d.your_ip)})</button>}
      <label style={{ display: 'flex', gap: 8, alignItems: 'flex-start', marginTop: 12, fontSize: 13 }}>
        <input type="checkbox" checked={!!cfg.firewall} disabled={!fw.available && !cfg.firewall} onChange={e => setCfg({ ...cfg, firewall: e.target.checked })} />
        <span>Blokuj zablokowane adresy także w zaporze (nftables) — odcina cały ruch, nie tylko logowanie do panelu.
          {!fw.available && <span style={{ ...muted, display: 'block' }}>Brak programu nft — zainstaluj pakiet nftables w sekcji niżej.</span>}</span>
      </label>
      <label style={{ display: 'flex', gap: 8, alignItems: 'center', marginTop: 8, fontSize: 13 }}>
        <input type="checkbox" checked={!!cfg.notify_new_ip} onChange={e => setCfg({ ...cfg, notify_new_ip: e.target.checked })} />
        <span>Powiadom, gdy ktoś zaloguje się z nowego adresu</span>
      </label>
      <div style={{ display: 'flex', gap: 8, marginTop: 12 }}>
        <button style={{ ...btn, background: 'var(--accent)', color: 'var(--accent-fg)', borderColor: 'transparent' }} disabled={busy === 'cfg'} onClick={save}>{busy === 'cfg' ? 'Zapisywanie…' : 'Zapisz ustawienia'}</button>
        <button style={btn} onClick={() => { setCfg(d.config); setAllow((d.config.allowlist || []).join('\n')); }}>Przywróć</button>
      </div>
    </div>}

    <h4 style={{ margin: '18px 0 6px', fontSize: 14 }}>Zablokowane adresy</h4>
    {d.bans.length === 0 ? <p style={{ ...muted, margin: 0 }}>Żaden adres nie jest teraz zablokowany.</p> :
      <div style={{ overflowX: 'auto' }}><table style={{ width: '100%', borderCollapse: 'collapse' }}>
        <thead><tr><th style={th}>Adres</th><th style={th}>Od</th><th style={th}>Do końca</th><th style={th}>Powód</th><th style={th}><span className="sr-only">Akcje</span></th></tr></thead>
        <tbody>{d.bans.map(b => <tr key={b.key}>
          <td style={td}><span style={{ fontFamily: 'var(--font-mono)' }}>{b.key}</span>{b.firewall && <div>{pill('danger', 'zapora')}</div>}</td>
          <td style={td}>{lgTime(b.since)}</td>
          <td style={td}>{lgLeft(b.until)}{b.offenses > 1 && <div style={muted}>{b.offenses}. blokada w tygodniu</div>}</td>
          <td style={td}>{b.reason}{b.user && <div style={muted}>ostatni login: {b.user}</div>}</td>
          <td style={{ ...td, textAlign: 'right' }}><button style={btn} disabled={busy === 'u:' + b.key} onClick={() => unban(b)}>Odblokuj</button></td>
        </tr>)}</tbody>
      </table></div>}

    {d.account_locks.length > 0 && <>
      <h4 style={{ margin: '18px 0 6px', fontSize: 14 }}>Konta zablokowane dla nowych adresów</h4>
      {d.account_locks.map(l => <div key={l.user} style={{ display: 'flex', alignItems: 'center', gap: 10, padding: '6px 0', borderBottom: '1px solid var(--line)' }}>
        <b style={{ flex: 1 }}>{l.user}</b><span style={muted}>{lgLeft(l.until)}</span>
        <button style={btn} disabled={busy === 'a:' + l.user} onClick={() => unlock(l)}>Odblokuj</button>
      </div>)}
    </>}

    <h4 style={{ margin: '18px 0 6px', fontSize: 14 }}>Zablokuj adres ręcznie</h4>
    <form style={{ display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'flex-end' }} onSubmit={e => { e.preventDefault(); if (ban.ip.trim()) doBan(ban.ip.trim(), ban.minutes, ban.reason); }}>
      <label style={{ flex: '1 1 180px' }}><div style={{ ...muted, marginBottom: 4 }}>Adres IP</div><input style={{ ...inp, fontFamily: 'var(--font-mono)' }} value={ban.ip} onChange={e => setBan({ ...ban, ip: e.target.value })} placeholder="203.0.113.5" /></label>
      <label style={{ flex: '0 1 150px' }}><div style={{ ...muted, marginBottom: 4 }}>Na jak długo</div>
        <select style={inp} value={ban.minutes} onChange={e => setBan({ ...ban, minutes: Number(e.target.value) })}>
          <option value={60}>1 godzina</option><option value={1440}>1 dzień</option><option value={10080}>7 dni</option><option value={43200}>30 dni</option><option value={0}>bez końca</option>
        </select></label>
      <label style={{ flex: '2 1 200px' }}><div style={{ ...muted, marginBottom: 4 }}>Powód (opcjonalnie)</div><input style={inp} value={ban.reason} maxLength={120} onChange={e => setBan({ ...ban, reason: e.target.value })} /></label>
      <button type="submit" style={btn} disabled={!ban.ip.trim() || busy === 'ban'}>Zablokuj</button>
    </form>

    <div style={{ marginTop: 18 }}>
      <button style={btn} onClick={() => setShowRecent(v => !v)} aria-expanded={showRecent}>{showRecent ? 'Ukryj ostatnie nieudane próby' : 'Pokaż ostatnie nieudane próby (' + d.recent.length + ')'}</button>
      {showRecent && (d.recent.length === 0 ? <p style={{ ...muted, marginTop: 8 }}>Brak nieudanych prób.</p> :
        <div style={{ overflowX: 'auto', marginTop: 8 }}><table style={{ width: '100%', borderCollapse: 'collapse' }}>
          <thead><tr><th style={th}>Kiedy</th><th style={th}>Adres</th><th style={th}>Login</th><th style={th}>Co</th><th style={th}>Wynik</th><th style={th}><span className="sr-only">Akcje</span></th></tr></thead>
          <tbody>{d.recent.map((a, i) => <tr key={i}>
            <td style={td}>{lgTime(a.time)}</td>
            <td style={{ ...td, fontFamily: 'var(--font-mono)' }}>{a.ip}</td>
            <td style={td}>{a.user}</td>
            <td style={td}>{a.kind}</td>
            <td style={td}>{resultPill(a.result)}</td>
            <td style={{ ...td, textAlign: 'right' }}>{a.ip !== d.your_ip && !d.bans.some(b => b.key === a.ip) && <button style={btn} onClick={() => doBan(a.ip, 1440, 'próby logowania')}>Zablokuj</button>}</td>
          </tr>)}</tbody>
        </table></div>)}
    </div>
  </section>;
};

// Centrum bezpieczeństwa: diagnostyka rzeczywistego stanu, logów i usług.
const SecurityCenter = () => {
  const [items, setItems] = React.useState([]);
  const [meta, setMeta] = React.useState(null);
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState('');
  const [error, setError] = React.useState('');
  const [notice, setNotice] = React.useState('');
  const [expanded, setExpanded] = React.useState({});
  const [refreshKey, setRefreshKey] = React.useState(0);

  const load = React.useCallback(async () => {
    setLoading(true); setError('');
    try {
      const r = await fetch('/api/security/status', { credentials: 'include' });
      const data = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(data.error || data.message || 'Nie udało się pobrać diagnostyki.');
      setItems(data.components || []); setMeta(data);
    } catch (e) { setError(e.message || 'Błąd odczytu zabezpieczeń.'); }
    finally { setLoading(false); }
  }, []);
  React.useEffect(() => { load(); }, [load, refreshKey]);

  const runAction = async (id, action) => {
    const labels = { start: 'uruchomić', stop: 'zatrzymać', restart: 'zrestartować', enable: 'włączyć przy starcie systemu', disable: 'wyłączyć autostart' };
    if (!window.confirm('Czy na pewno chcesz ' + (labels[action] || action) + ' usługę ' + id + '?')) return;
    setBusy(id + ':' + action); setError(''); setNotice('');
    try {
      const r = await fetch('/api/security/action', { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id, action }) });
      const data = await r.json().catch(() => ({}));
      if (!r.ok || !data.ok) throw new Error(data.message || data.error || 'Akcja nie powiodła się.');
      setNotice(data.message || 'Akcja wykonana.');
      await load();
    } catch (e) { setError(e.message || 'Akcja nie powiodła się.'); }
    finally { setBusy(''); }
  };

  const install = async (id) => {
    if (!window.confirm('Zainstalować pakiet ' + id + '? Instalacja pakietu nie jest równoznaczna z uruchomieniem i konfiguracją ochrony.')) return;
    setBusy(id + ':install'); setError(''); setNotice('');
    try {
      const r = await fetch('/api/security/install', { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id }) });
      const data = await r.json().catch(() => ({}));
      if (!r.ok || !data.ok) throw new Error([data.message || data.error || 'Instalacja nie powiodła się.', data.output].filter(Boolean).join('\n'));
      setNotice([data.message, data.output].filter(Boolean).join('\n')); await load();
    } catch (e) { setError(e.message || 'Instalacja nie powiodła się.'); }
    finally { setBusy(''); }
  };

  const card = { background: 'var(--bg-1)', border: '1px solid var(--line)', borderRadius: 12, padding: 18, minWidth: 0, width: '100%', boxSizing: 'border-box' };
  const muted = { color: 'var(--fg-muted)', fontSize: 12, lineHeight: 1.6 };
  const btn = { border: '1px solid var(--line-strong)', borderRadius: 7, padding: '8px 12px', color: 'var(--fg)', background: 'var(--bg-2)', cursor: 'pointer', fontSize: 12, fontWeight: 600 };
  const pill = (kind, label) => {
    const color = kind === 'ok' ? 'var(--ok)' : kind === 'danger' ? 'var(--err)' : kind === 'missing' ? 'var(--fg-muted)' : 'var(--warn)';
    return <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, borderRadius: 20, padding: '4px 9px', fontSize: 11, background: 'color-mix(in oklch,' + color + ' 12%,transparent)', color, border: '1px solid color-mix(in oklch,' + color + ' 30%,transparent)' }}>{label}</span>;
  };
  const health = item => item.health === 'ok' ? pill('ok','Kontrola podstawowa OK') : item.health === 'missing' ? pill('missing','Brak programu') : item.health === 'inactive' ? pill('danger','Usługa nieaktywna') : item.health === 'error' ? pill('danger','Błąd diagnostyki') : pill('warn','Wymaga sprawdzenia');
  const serviceActions = item => {
    if (!item.service || !item.installed) return null;
    const actions = [];
    if (item.id === 'fail2ban') {
      actions.push(item.active ? ['restart','Restart'] : ['start','Uruchom']);
      actions.push(item.enabled ? ['disable','Wyłącz autostart'] : ['enable','Włącz autostart']);
      if (item.active) actions.push(['stop','Zatrzymaj']);
    } else {
      // Uruchamianie zapory z GUI może zerwać sesję SSH/panelu; pokazujemy tylko działania ograniczające ryzyko.
      if (item.active) actions.push(['stop','Zatrzymaj usługę']);
      if (item.enabled) actions.push(['disable','Wyłącz autostart']);
    }
    return <>{actions.map(([action,label]) => <button key={action} style={btn} disabled={!!busy} onClick={() => runAction(item.id, action)}>{busy === item.id + ':' + action ? 'Wykonywanie…' : label}</button>)}{item.id !== 'fail2ban' && !item.enabled && <span style={muted}>Włączanie zapory tylko z konsoli po audycie reguł</span>}</>;
  };

  return <div style={{ display: 'flex', flexDirection: 'column', gap: 16, width: '100%', maxWidth: 'none', minWidth: 0, boxSizing: 'border-box' }}>
    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap' }}>
      <div style={{ minWidth: 0 }}>
        <p style={{ ...muted, margin: 0 }}>Diagnostyka zapory, blokad adresów IP, usług systemowych i reguł filtrowania. Status „zainstalowano” nie oznacza, że serwer jest chroniony.</p>
      </div>
      <button style={btn} onClick={() => setRefreshKey(v => v + 1)} disabled={loading}>{loading ? 'Sprawdzanie…' : '↻ Uruchom ponowną kontrolę'}</button>
    </div>

    {meta && <div style={{ ...card, display: 'grid', gridTemplateColumns: 'repeat(auto-fit,minmax(min(100%,180px),1fr))', gap: 16 }}>
      <div><div style={muted}>System</div><strong>{meta.os || 'Nieznany'} · {meta.platform || 'Linux'}</strong></div>
      <div><div style={muted}>Menedżer pakietów</div><strong>{meta.package_manager?.apt ? 'APT dostępny' : 'APT niedostępny'}</strong></div>
      <div><div style={muted}>Ostatnia kontrola</div><strong>{meta.checked_at ? new Date(meta.checked_at).toLocaleString() : '—'}</strong></div>
      <div><div style={muted}>Wynik</div><strong>{items.filter(x => x.health === 'ok').length} podstawowych kontroli OK / {items.length} narzędzi</strong></div>
      <div style={{ ...muted, gridColumn: '1 / -1' }}>{meta.note || 'Diagnostyka odczytuje stan systemu.'}</div>
    </div>}

    {error && <div role="alert" style={{ ...card, borderColor: 'var(--err)', color: 'var(--err)' }}><strong>Wystąpił problem</strong><div style={{ marginTop: 6, whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{error}</div></div>}
    {notice && <div role="status" style={{ ...card, borderColor: 'var(--ok)' }}><strong>Wynik akcji</strong><div style={{ marginTop: 6, whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', fontSize: 12 }}>{notice}</div></div>}

    <LoginGuardPanel card={card} muted={muted} btn={btn} pill={pill} />

    <div style={{ display: 'flex', flexDirection: 'column', gap: 14, width: '100%' }}>
      {loading && items.length === 0 ? <div style={card}>Odczytuję stan usług, reguły i blokady…</div> : items.map(item => <section key={item.id} style={card}>
        <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 16, flexWrap: 'wrap' }}>
          <div style={{ flex: '1 1 360px', minWidth: 0 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
              <h3 style={{ margin: 0, fontSize: 17 }}>{item.name}</h3>{health(item)}
            </div>
            <p style={{ ...muted, margin: '7px 0 0' }}>{item.description}</p>
          </div>
          <div style={{ display: 'flex', gap: 7, flexWrap: 'wrap' }}>
            {pill(item.installed ? 'ok' : 'missing', item.installed ? 'Program zainstalowany' : 'Brak programu')}
            {item.service && pill(item.active ? 'ok' : 'danger', item.active ? 'Usługa działa' : 'Usługa nieaktywna')}
            {item.service && pill(item.enabled ? 'ok' : 'warn', item.enabled ? 'Autostart włączony' : 'Autostart wyłączony')}
          </div>
        </div>
        <div style={{ marginTop: 14, padding: '12px 14px', borderRadius: 8, background: 'var(--bg-2)', border: '1px solid var(--line)', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', fontSize: 13, lineHeight: 1.6 }}>{item.summary || 'Brak podsumowania diagnostyki.'}</div>
        <div style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap', marginTop: 12 }}>
          {!item.installed && <button style={{ ...btn, background: 'var(--accent)', color: 'var(--accent-fg)', borderColor: 'transparent' }} disabled={!!busy || !meta?.package_manager?.apt} onClick={() => install(item.id)}>{busy === item.id + ':install' ? 'Instalowanie…' : 'Zainstaluj pakiet'}</button>}
          {serviceActions(item)}
          {item.details && <button style={btn} onClick={() => setExpanded(v => ({ ...v, [item.id]: !v[item.id] }))}>{expanded[item.id] ? 'Ukryj dane diagnostyczne' : 'Pokaż reguły / jail / szczegóły'}</button>}
        </div>
        {expanded[item.id] && <pre style={{ margin: '12px 0 0', padding: 14, maxHeight: 420, overflow: 'auto', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', background: 'var(--bg-2)', border: '1px solid var(--line)', borderRadius: 8, fontSize: 12, lineHeight: 1.5, fontFamily: 'var(--font-mono)' }}>{item.details || 'Brak szczegółowych danych. Możliwe, że Nimbus nie ma uprawnień do odczytu.'}</pre>}
      </section>)}
    </div>

    <div style={{ ...card, borderColor: 'color-mix(in oklch,var(--warn) 35%,var(--line))' }}>
      <strong style={{ display: 'block', marginBottom: 6 }}>Ważne — bezpieczne zarządzanie zaporą</strong>
      <p style={{ ...muted, margin: 0 }}>Nimbus nie czyści ani nie nadpisuje reguł zapory. Uruchomienie lub restart nftables/UFW z panelu może odciąć SSH i dostęp do Nimbusa, dlatego włączenie tych usług należy wykonać z lokalnej konsoli po sprawdzeniu reguł. „Kontrola podstawowa OK” oznacza wyłącznie wynik automatycznych kontroli, nie pełny audyt bezpieczeństwa ani gwarancję odporności na atak.</p>
    </div>
  </div>;
};
window.SecurityCenter = SecurityCenter;
