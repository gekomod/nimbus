// Centrum bezpieczeństwa systemu: status narzędzi i bezpieczna instalacja brakujących pakietów.
const SecurityCenter = () => {
  const [items, setItems] = React.useState([]);
  const [meta, setMeta] = React.useState(null);
  const [loading, setLoading] = React.useState(true);
  const [installing, setInstalling] = React.useState('');
  const [error, setError] = React.useState('');
  const [notice, setNotice] = React.useState('');
  const [expanded, setExpanded] = React.useState({});
  const [refreshKey, setRefreshKey] = React.useState(0);

  const load = React.useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const r = await fetch('/api/security/status', { credentials: 'include' });
      const data = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(data.error || data.message || 'Nie udało się pobrać statusu zabezpieczeń.');
      setItems(data.components || []);
      setMeta(data);
    } catch (e) {
      setError(e.message || 'Błąd odczytu statusu zabezpieczeń.');
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => { load(); }, [load, refreshKey]);

  const install = async (id) => {
    if (!window.confirm('Zainstalować pakiet ' + id + '? Instalacja nie włączy automatycznie zapory ani nie zmieni reguł sieciowych.')) return;
    setInstalling(id);
    setError('');
    setNotice('');
    try {
      const r = await fetch('/api/security/install', {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ id }),
      });
      const data = await r.json().catch(() => ({}));
      if (!r.ok || !data.ok) throw new Error(data.message || data.error || 'Instalacja nie powiodła się.');
      setNotice(data.message || 'Instalacja zakończona.');
      await load();
    } catch (e) {
      setError(e.message || 'Instalacja nie powiodła się.');
    } finally {
      setInstalling('');
    }
  };

  const cardStyle = { background: 'var(--bg-1)', border: '1px solid var(--line)', borderRadius: 12, padding: 16, minWidth: 0 };
  const muted = { color: 'var(--fg-muted)', fontSize: 12, lineHeight: 1.5 };
  const buttonStyle = { border: '1px solid var(--line-strong)', borderRadius: 7, padding: '8px 12px', color: 'var(--fg)', background: 'var(--bg-2)', cursor: 'pointer', fontSize: 12, fontWeight: 600 };
  const statusPill = (ok, label) => <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, borderRadius: 20, padding: '4px 8px', fontSize: 11, background: ok ? 'color-mix(in oklch,var(--ok) 14%,transparent)' : 'color-mix(in oklch,var(--warn) 14%,transparent)', color: ok ? 'var(--ok)' : 'var(--warn)', border: '1px solid ' + (ok ? 'color-mix(in oklch,var(--ok) 28%,transparent)' : 'color-mix(in oklch,var(--warn) 28%,transparent)') }}><span>{ok ? '●' : '○'}</span>{label}</span>;

  return <div style={{ display: 'flex', flexDirection: 'column', gap: 16, maxWidth: 1120 }}>
    <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap' }}>
      <div>
        <h2 style={{ margin: 0, fontSize: 22, fontWeight: 700 }}>Zabezpieczenia</h2>
        <p style={{ ...muted, margin: '6px 0 0' }}>Stan narzędzi ochrony systemu, zapory sieciowej i ochrony przed próbami logowania.</p>
      </div>
      <button style={buttonStyle} onClick={() => setRefreshKey(v => v + 1)} disabled={loading}>{loading ? 'Sprawdzanie…' : '↻ Odśwież status'}</button>
    </div>

    {meta && <div style={{ ...cardStyle, display: 'flex', gap: 16, alignItems: 'center', flexWrap: 'wrap' }}>
      <div><div style={muted}>System</div><strong>{meta.os || 'Nieznany'}</strong></div>
      <div><div style={muted}>Menedżer pakietów</div><strong>{meta.package_manager?.apt ? 'APT dostępny' : 'APT niedostępny'}</strong></div>
      <div style={{ ...muted, flex: '1 1 280px' }}>Instalator obsługuje obecnie Debian/Ubuntu z APT. Samo zainstalowanie pakietu nie aktywuje zapory ani nie zmienia reguł — dzięki temu nie odetnie przypadkowo dostępu do panelu.</div>
    </div>}

    {error && <div role="alert" style={{ ...cardStyle, borderColor: 'var(--err)', color: 'var(--err)' }}><strong>Wystąpił problem</strong><div style={{ marginTop: 5, whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{error}</div></div>}
    {notice && <div role="status" style={{ ...cardStyle, borderColor: 'var(--ok)' }}>{notice}</div>}

    {loading && items.length === 0 ? <div style={cardStyle}>Sprawdzam zainstalowane narzędzia…</div> : <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit,minmax(min(100%,300px),1fr))', gap: 12 }}>
      {items.map(item => <section key={item.id} style={cardStyle}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 10 }}>
          <div style={{ minWidth: 0 }}>
            <h3 style={{ margin: '0 0 7px', fontSize: 16 }}>{item.name}</h3>
            <p style={{ ...muted, margin: 0 }}>{item.description}</p>
          </div>
          <span aria-hidden="true" style={{ fontSize: 23, lineHeight: 1 }}>{item.id === 'fail2ban' ? '🛡️' : item.id === 'crowdsec' ? '🧠' : '🔥'}</span>
        </div>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 7, marginTop: 14 }}>
          {statusPill(item.installed, item.installed ? 'Zainstalowano' : 'Brak usługi / pakietu')}
          {item.service && statusPill(item.active, item.active ? 'Usługa aktywna' : 'Usługa nieaktywna')}
        </div>
        <div style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap', marginTop: 14 }}>
          {!item.installed ? <button style={{ ...buttonStyle, background: 'var(--accent)', color: 'var(--accent-fg)', borderColor: 'transparent', opacity: installing ? .6 : 1 }} disabled={!!installing || !meta?.package_manager?.apt} onClick={() => install(item.id)}>{installing === item.id ? 'Instalowanie…' : 'Zainstaluj'}</button> : <span style={{ ...muted, color: 'var(--ok)' }}>Pakiet dostępny</span>}
          {item.details && <button style={buttonStyle} onClick={() => setExpanded(v => ({ ...v, [item.id]: !v[item.id] }))}>{expanded[item.id] ? 'Ukryj szczegóły' : 'Pokaż szczegóły'}</button>}
        </div>
        {expanded[item.id] && <pre style={{ margin: '12px 0 0', padding: 10, maxHeight: 220, overflow: 'auto', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', background: 'var(--bg-2)', border: '1px solid var(--line)', borderRadius: 7, fontSize: 11, fontFamily: 'var(--font-mono)' }}>{item.details || 'Brak szczegółowych danych.'}</pre>}
      </section>)}
    </div>}

    <div style={{ ...cardStyle, borderColor: 'color-mix(in oklch,var(--warn) 35%,var(--line))' }}>
      <strong style={{ display: 'block', marginBottom: 6 }}>Uwaga przed włączeniem zapory</strong>
      <p style={{ ...muted, margin: 0 }}>UFW, nftables i iptables mogą zmienić dostęp SSH oraz do panelu Nimbus. Ta strona na razie tylko odczytuje stan i instaluje brakujące pakiety — nie uruchamia zapory, nie czyści reguł i nie odcina bieżącego połączenia.</p>
    </div>
  </div>;
};
window.SecurityCenter = SecurityCenter;
