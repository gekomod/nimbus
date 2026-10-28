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
