// ===== Limity miejsca dla użytkowników i grup (ZFS userquota/groupquota) =====

const QIcon = window.Icon;

const qBytes = b => {
  if (!b) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; let v = b;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return (i === 0 ? v : v.toFixed(v >= 10 ? 0 : 1).replace('.', ',')) + ' ' + u[i];
};
const qInput = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '5px 8px',
  color: 'var(--fg)', fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-sm)', outline: 'none' };

const QuotaRow = ({ e, dataset, onSaved }) => {
  const toGB = q => q ? String(Math.round(q / 1073741824 * 10) / 10).replace('.', ',') : '';
  const [val, setVal] = React.useState(toGB(e.quota));
  const [busy, setBusy] = React.useState(false);
  React.useEffect(() => { setVal(toGB(e.quota)); }, [e.quota]);
  const gb = parseFloat(String(val).replace(',', '.'));
  const newQuota = val.trim() === '' ? 0 : Math.round(gb * 1073741824);
  const valid = val.trim() === '' || (isFinite(gb) && gb >= 0.01);
  const changed = valid && val.trim() !== toGB(e.quota);
  const save = async (quota) => {
    setBusy(true);
    try {
      const r = await fetch('/api/quotas', { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ dataset, type: e.type, name: e.name, quota }) });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
      window.toast?.success(quota ? `Limit dla ${e.name}: ${qBytes(quota)}` : `Usunięto limit dla ${e.name}`);
      onSaved();
    } catch (err) { window.toast?.error('Limit: ' + err.message); }
    finally { setBusy(false); }
  };
  const pct = e.quota ? Math.min(100, e.used * 100 / e.quota) : 0;
  const color = pct >= 100 ? 'var(--err)' : pct >= 90 ? 'var(--warn)' : 'var(--ok)';
  return (
    <tr>
      <td><span style={{ fontWeight: 500 }}>{e.type === 'group' ? '👥 ' : '👤 '}{e.name}</span></td>
      <td className="mono" style={{ whiteSpace: 'nowrap' }}>{qBytes(e.used)}</td>
      <td style={{ minWidth: 160 }}>
        {e.quota ? (<>
          <div style={{ height: 6, borderRadius: 3, background: 'var(--bg-2)', overflow: 'hidden' }} role="progressbar" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100} aria-label={'Zajętość limitu ' + e.name}>
            <div style={{ width: pct + '%', height: '100%', background: color }} />
          </div>
          <div style={{ fontSize: 'var(--fs-xs)', color: pct >= 90 ? color : 'var(--fg-dim)', marginTop: 3 }}>
            {Math.round(pct)}% z {qBytes(e.quota)}{pct >= 100 ? ' — zapis zablokowany' : ''}
          </div>
        </>) : <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>bez limitu</span>}
      </td>
      <td>
        <form className="row" style={{ gap: 6, alignItems: 'center', justifyContent: 'flex-end' }} onSubmit={ev => { ev.preventDefault(); if (changed && !busy) save(newQuota); }}>
          <input style={{ ...qInput, width: 80, borderColor: valid ? undefined : 'var(--err)' }} inputMode="decimal" placeholder="brak"
            aria-label={'Limit w GB dla ' + e.name} value={val} onChange={ev => setVal(ev.target.value)} />
          <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>GB</span>
          <button className="btn sm primary" type="submit" disabled={!changed || busy}>{busy ? '…' : 'Ustaw'}</button>
          {e.quota > 0 && <button className="btn sm" type="button" disabled={busy} onClick={() => save(0)}>Usuń limit</button>}
        </form>
      </td>
    </tr>
  );
};

const Quotas = () => {
  const [base, setBase] = React.useState(null);
  const [dataset, setDataset] = React.useState('');
  const [entries, setEntries] = React.useState(null);
  const [error, setError] = React.useState('');
  const [filter, setFilter] = React.useState('');

  React.useEffect(() => {
    fetch('/api/quotas', { credentials: 'include' }).then(r => r.json()).then(d => {
      if (d.error) throw new Error(d.error);
      setBase(d);
      const ds = d.datasets || [];
      // domyślnie pierwszy zbiór z danymi (nie sam korzeń puli, jeśli są podzbiory)
      const pick = ds.find(x => x.name.includes('/')) || ds[0];
      if (pick) setDataset(pick.name);
    }).catch(e => setError(e.message));
  }, []);
  const load = React.useCallback(async () => {
    if (!dataset) return;
    try {
      const r = await fetch('/api/quotas?dataset=' + encodeURIComponent(dataset), { credentials: 'include' });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
      setEntries(d.entries || []); setError('');
    } catch (e) { setError(e.message); setEntries([]); }
  }, [dataset]);
  React.useEffect(() => { setEntries(null); load(); }, [load]);

  if (error && !base) return <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>Nie udało się wczytać limitów: {error}</div></div>;
  if (!base) return <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  if (!base.zfs) return <div className="card"><div className="card-body">Limity miejsca działają na pulach ZFS, a ZFS nie jest zainstalowany. Doinstaluj go instalatorem: <span className="mono">sudo bash install.sh --update --packages zfs</span></div></div>;
  if (!(base.datasets || []).length) return <div className="card"><div className="card-body dim">Brak zbiorów danych ZFS. Utwórz pulę w „Dyski i pule”.</div></div>;

  const ds = base.datasets.find(d => d.name === dataset);
  const shown = (entries || []).filter(e => !filter || e.name.toLowerCase().includes(filter.toLowerCase()));
  const withLimit = (entries || []).filter(e => e.quota > 0).length;

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Limity miejsca</div>
            <div className="card-sub">Ile miejsca może zająć każdy użytkownik lub grupa w wybranym zbiorze danych. Liczą się pliki, których jest właścicielem — zapisane przez SMB, NFS, FTP czy aplikacje.</div></div>
        </div>
        <div className="card-body row" style={{ gap: 10, flexWrap: 'wrap', alignItems: 'center' }}>
          <label className="row" style={{ gap: 6, alignItems: 'center', fontSize: 'var(--fs-sm)' }}>Zbiór danych
            <select style={{ ...qInput, minWidth: 220 }} value={dataset} onChange={e => setDataset(e.target.value)}>
              {base.datasets.map(d => <option key={d.name} value={d.name}>{d.name} ({d.mountpoint})</option>)}
            </select>
          </label>
          {ds && <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>zajęte {qBytes(ds.used)} · wolne {qBytes(ds.avail)} · limitów: {withLimit}</span>}
          <div style={{ flex: 1 }} />
          <input style={{ ...qInput, width: 200 }} placeholder="Szukaj konta…" aria-label="Szukaj konta" value={filter} onChange={e => setFilter(e.target.value)} />
        </div>
        {error && <div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div>}
        {entries === null ? <div className="card-body dim">Wczytywanie zajętości…</div>
          : shown.length === 0 ? <div className="card-body dim">{filter ? 'Brak pasujących kont.' : 'Brak kont użytkowników — dodaj je w „Użytkownicy”.'}</div>
          : <table className="table">
              <thead><tr><th>Konto</th><th>Zajęte</th><th>Limit</th><th style={{ textAlign: 'right' }}>Ustaw limit</th></tr></thead>
              <tbody>{shown.map(e => <QuotaRow key={e.type + e.name} e={e} dataset={dataset} onSaved={load} />)}</tbody>
            </table>}
      </div>
      <div className="dim" style={{ fontSize: 'var(--fs-xs)', padding: '0 4px', lineHeight: 1.6 }}>
        Limit dotyczy tylko wybranego zbioru danych (podzbiory mają własne). Snapshoty się do niego nie wliczają.
        Po przekroczeniu limitu zapis kończy się komunikatem o braku miejsca, a odczyt i usuwanie działają dalej.
        Przy 90% limitu przychodzi powiadomienie (kanały z modułu Powiadomienia). Limit grupy obejmuje pliki należące do tej grupy, niezależnie od właściciela.
      </div>
    </div>
  );
};

window.Quotas = Quotas;
