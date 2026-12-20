// ===== Konta ograniczone (administrator) i Moje konto (użytkownik) =====

const puInput = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '6px 9px', color: 'var(--fg)', fontSize: 'var(--fs-sm)' };
const puBytes = b => { const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; b = b || 0; while (b >= 1024 && i < 4) { b /= 1024; i++; } return (i ? b.toFixed(b >= 10 ? 0 : 1).replace('.', ',') : b) + ' ' + u[i]; };
const puJSON = async (url, opts) => {
  const r = await fetch(url, { credentials: 'include', ...opts });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
  return d;
};

// Wybór folderu: wpisana ścieżka + lista jej podfolderów do kliknięcia.
const PuFolderPicker = ({ value, onChange }) => {
  const [open, setOpen] = React.useState(false);
  const [dirs, setDirs] = React.useState([]);
  const [err, setErr] = React.useState('');
  React.useEffect(() => {
    if (!open) return;
    const p = value && value.startsWith('/') ? value : '/';
    fetch('/api/files/list?path=' + encodeURIComponent(p), { credentials: 'include' }).then(r => r.json())
      .then(d => { if (d.error) { setErr(d.error); setDirs([]); } else { setErr(''); setDirs((d.entries || []).filter(e => e.is_dir && !e.name.startsWith('.')).map(e => e.name)); } })
      .catch(e => setErr(e.message));
  }, [open, value]);
  const base = (value || '/').replace(/\/$/, '');
  return (
    <div className="col" style={{ gap: 4, flex: 1, minWidth: 0 }}>
      <div className="row" style={{ gap: 6 }}>
        <input style={{ ...puInput, flex: 1, minWidth: 0 }} className="mono" value={value} onChange={e => onChange(e.target.value)} placeholder="/tank/dane/ola" aria-label="Ścieżka folderu" />
        <button className="btn sm" onClick={() => setOpen(o => !o)}>{open ? 'Zwiń' : 'Przeglądaj'}</button>
      </div>
      {open && <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, padding: 6, borderRadius: 5, background: 'var(--bg-2)', border: '1px solid var(--line)', maxHeight: 120, overflow: 'auto' }}>
        {base && <button className="btn sm" onClick={() => onChange(base.slice(0, base.lastIndexOf('/')) || '/')}>↑ wyżej</button>}
        {err ? <span style={{ color: 'var(--err)', fontSize: 'var(--fs-xs)' }}>{err}</span>
          : !dirs.length ? <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>brak podfolderów</span>
          : dirs.map(d => <button key={d} className="btn sm" onClick={() => onChange(base + '/' + d)}>📁 {d}</button>)}
      </div>}
    </div>
  );
};

const PuEditDialog = ({ row, onClose, onSaved }) => {
  const [enabled, setEnabled] = React.useState(row.enabled || !row.folders.length);
  const [folders, setFolders] = React.useState(row.folders.length ? row.folders : [{ path: '', write: true }]);
  const [shareLinks, setShareLinks] = React.useState(row.folders.length ? !!row.share_links : true);
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState('');
  const setF = (i, p) => setFolders(fs => fs.map((f, j) => j === i ? { ...f, ...p } : f));
  const save = async () => {
    setBusy(true); setErr('');
    try {
      const d = await puJSON('/api/panel-users', { method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ username: row.username, enabled, share_links: shareLinks, folders: folders.filter(f => f.path.trim()).map(f => ({ path: f.path.trim(), write: f.write })) }) });
      window.toast?.success(enabled ? `Konto ${row.username} ma dostęp do panelu` : `Wyłączono dostęp dla ${row.username}` + (d.sessions_ended ? ' (wylogowano)' : ''));
      onSaved();
    } catch (e) { setErr(e.message); setBusy(false); }
  };
  return (
    <window.Modal title={'Dostęp do panelu: ' + row.username} sub="Konto zobaczy tylko menedżer plików w tych folderach, swoje linki i swoje limity" onClose={onClose} width={640}
      footer={<><button className="btn sm" onClick={onClose}>Anuluj</button><button className="btn sm primary" disabled={busy} onClick={save}>{busy ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
      <div className="col" style={{ gap: 14 }}>
        <label className="row" style={{ gap: 8, alignItems: 'center', fontSize: 'var(--fs-sm)', fontWeight: 500 }}>
          <input type="checkbox" checked={enabled} onChange={e => setEnabled(e.target.checked)} /> Może logować się do panelu</label>
        <div className="col" style={{ gap: 8 }}>
          <span style={{ fontWeight: 500, fontSize: 'var(--fs-sm)' }}>Foldery</span>
          {folders.map((f, i) => (
            <div key={i} className="row" style={{ gap: 8, alignItems: 'flex-start' }}>
              <PuFolderPicker value={f.path} onChange={v => setF(i, { path: v })} />
              <select style={puInput} value={f.write ? 'rw' : 'ro'} onChange={e => setF(i, { write: e.target.value === 'rw' })} aria-label="Uprawnienia do folderu">
                <option value="rw">odczyt i zapis</option><option value="ro">tylko odczyt</option></select>
              <button className="btn sm" aria-label="Usuń folder z listy" onClick={() => setFolders(fs => fs.filter((_, j) => j !== i))}>✕</button>
            </div>))}
          <button className="btn sm" style={{ alignSelf: 'flex-start' }} onClick={() => setFolders(fs => [...fs, { path: '', write: false }])}>+ Dodaj folder</button>
        </div>
        <label className="row" style={{ gap: 8, alignItems: 'center', fontSize: 'var(--fs-sm)' }}>
          <input type="checkbox" checked={shareLinks} onChange={e => setShareLinks(e.target.checked)} /> Może tworzyć linki do udostępniania (do plików z tych folderów)</label>
        <div className="dim" style={{ fontSize: 'var(--fs-xs)', lineHeight: 1.5 }}>
          Nowe pliki i foldery utworzone w panelu będą należały do konta <b>{row.username}</b>, więc będzie miało do nich dostęp także przez SMB.
          Na serwerze nic się nie zmienia poza dostępem w panelu — uprawnienia SMB/NFS ustawiasz jak dotąd.
        </div>
        {err && <div role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{err}</div>}
      </div>
    </window.Modal>
  );
};

const PanelUsers = () => {
  const [data, setData] = React.useState(null);
  const [error, setError] = React.useState('');
  const [edit, setEdit] = React.useState(null);
  const [showAll, setShowAll] = React.useState(false);
  const load = React.useCallback(() => puJSON('/api/panel-users').then(d => { setData(d); setError(''); }, e => setError(e.message)), []);
  React.useEffect(() => { load(); }, [load]);
  if (!data) return error ? <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div></div> : <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  const configured = data.users.filter(u => u.folders.length || u.enabled);
  const rows = showAll ? data.users : configured;
  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Konta ograniczone</div>
            <div className="card-sub">Zwykli użytkownicy serwera (np. domownicy) mogą logować się do panelu, żeby przeglądać i wysyłać pliki w swoich folderach, tworzyć linki do udostępniania i sprawdzić swój limit miejsca. Nie widzą niczego więcej — ustawień, innych folderów ani dziennika.</div></div>
        </div>
        {!rows.length && !showAll
          ? <div className="card-body dim">Żadne konto nie ma jeszcze dostępu. Kliknij „Pokaż wszystkie konta” i wybierz użytkownika.</div>
          : <table className="table">
              <thead><tr><th>Konto</th><th>Dostęp</th><th>Foldery</th><th></th></tr></thead>
              <tbody>{rows.map(u => (
                <tr key={u.username}>
                  <td style={{ fontWeight: 500 }}>{u.username}</td>
                  <td>{u.admin ? <span className="badge">administrator</span> : u.enabled ? <span className="badge ok">włączony</span> : <span className="badge">wyłączony</span>}
                    {u.enabled && u.share_links && <div className="dim" style={{ fontSize: 'var(--fs-xs)', marginTop: 2 }}>+ linki do udostępniania</div>}</td>
                  <td style={{ fontSize: 'var(--fs-xs)' }}>{u.admin ? <span className="dim">pełny dostęp</span> : u.folders.length
                    ? u.folders.map(f => <div key={f.path} className="mono">{f.path} <span className="dim">{f.write ? '(zapis)' : '(odczyt)'}</span></div>)
                    : <span className="dim">—</span>}</td>
                  <td style={{ textAlign: 'right' }}>{!u.admin && <button className="btn sm" onClick={() => setEdit(u)}>{u.folders.length || u.enabled ? 'Edytuj' : 'Daj dostęp'}</button>}</td>
                </tr>))}</tbody>
            </table>}
        <div className="card-body row" style={{ justifyContent: 'space-between', alignItems: 'center', gap: 12, flexWrap: 'wrap' }}>
          <button className="btn sm" onClick={() => setShowAll(v => !v)}>{showAll ? 'Pokaż tylko konta z dostępem' : `Pokaż wszystkie konta (${data.users.length})`}</button>
          <span className="dim" style={{ fontSize: 'var(--fs-xs)', maxWidth: 640 }}>
            Użytkownik loguje się na tej samej stronie, nazwą konta i <b>hasłem systemowym</b> (tym do SSH/SFTP). Jeśli ma ustawione tylko hasło Samby, ustaw mu hasło w ekranie Użytkownicy.
            Wyłączenie dostępu od razu kończy jego otwarte sesje.
          </span>
        </div>
      </div>
      {edit && <PuEditDialog row={edit} onClose={() => setEdit(null)} onSaved={() => { setEdit(null); load(); }} />}
    </div>
  );
};

// ── Ekran użytkownika ─────────────────────────────────────────────────────────
const MyAccount = () => {
  const [me, setMe] = React.useState(window.NIMBUS_ME || null);
  const [links, setLinks] = React.useState(null);
  const [error, setError] = React.useState('');
  const load = React.useCallback(async () => {
    try {
      const m = await puJSON('/api/me'); setMe(m); window.NIMBUS_ME = { folders: [], ...m };
      const l = await puJSON('/api/share-links'); setLinks(l.links || []);
    } catch (e) { setError(e.message); }
  }, []);
  React.useEffect(() => { load(); }, [load]);
  const delLink = async l => {
    try { await puJSON('/api/share-links/' + l.id, { method: 'DELETE' }); window.toast?.success('Usunięto link'); load(); }
    catch (e) { window.toast?.error(e.message); }
  };
  if (!me) return error ? <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div></div> : <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  const STATE = { active: ['ok', 'aktywny'], expired: ['', 'wygasł'], exhausted: ['', 'limit pobrań'], missing: ['err', 'plik usunięty'] };
  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      <div className="card">
        <div className="card-head"><div><div className="card-title">Cześć, {me.username}</div>
          <div className="card-sub">Masz dostęp do folderów poniżej. Pliki otworzysz w Menedżerze plików.</div></div>
          <div className="card-actions"><button className="btn primary" onClick={() => { location.hash = 'files'; }}>Otwórz pliki</button></div></div>
        <table className="table">
          <thead><tr><th>Folder</th><th>Uprawnienia</th></tr></thead>
          <tbody>{(me.folders || []).map(f => (
            <tr key={f.path}><td><div style={{ fontWeight: 500 }}>📁 {f.name}</div><div className="mono dim" style={{ fontSize: 'var(--fs-xs)' }}>{f.path}</div></td>
              <td>{!f.exists ? <span className="badge err">folder nie istnieje</span> : f.write ? <span className="badge ok">odczyt i zapis</span> : <span className="badge">tylko odczyt</span>}</td></tr>))}</tbody>
        </table>
      </div>
      {(me.quotas || []).length > 0 && <div className="card">
        <div className="card-head"><div><div className="card-title">Moje miejsce</div><div className="card-sub">Ile zajmują Twoje pliki i jaki masz limit.</div></div></div>
        <div className="card-body col" style={{ gap: 12 }}>{me.quotas.map(q => {
          const pct = q.quota > 0 ? Math.min(100, q.used / q.quota * 100) : null;
          return (
            <div key={q.dataset}>
              <div className="row" style={{ justifyContent: 'space-between', fontSize: 'var(--fs-sm)' }}>
                <span className="mono">{q.mountpoint || q.dataset}</span>
                <span>{puBytes(q.used)}{q.quota > 0 ? ` z ${puBytes(q.quota)}` : ' · bez limitu'}</span></div>
              {pct !== null && <div style={{ height: 6, borderRadius: 3, background: 'var(--line)', marginTop: 4 }}>
                <div style={{ width: pct + '%', height: '100%', borderRadius: 3, background: pct >= 90 ? 'var(--err)' : pct >= 80 ? 'var(--warn, #c80)' : 'var(--accent)' }} /></div>}
              {pct !== null && pct >= 90 && <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--err)', marginTop: 2 }}>Prawie cały limit jest zajęty — usuń niepotrzebne pliki albo poproś administratora o więcej miejsca.</div>}
            </div>);
        })}</div>
      </div>}
      <div className="card">
        <div className="card-head"><div><div className="card-title">Moje linki do udostępniania</div>
          <div className="card-sub">{me.share_links ? 'Link tworzysz w Menedżerze plików: zaznacz plik albo folder i wybierz „Udostępnij link”.' : 'Administrator nie włączył Ci tworzenia linków. Możesz usuwać istniejące.'}</div></div></div>
        {links === null ? <div className="card-body dim">Wczytywanie…</div> : !links.length ? <div className="card-body dim">Nie masz żadnych linków.</div>
          : <table className="table"><thead><tr><th>Co</th><th>Stan</th><th>Pobrania</th><th></th></tr></thead>
              <tbody>{links.map(l => (
                <tr key={l.id}>
                  <td><div style={{ fontWeight: 500 }}>{l.is_dir ? '📁' : '📄'} {l.name}</div><div className="mono dim" style={{ fontSize: 'var(--fs-xs)' }}>{location.origin + l.url}</div></td>
                  <td><span className={'badge ' + (STATE[l.state] || ['', l.state])[0]}>{(STATE[l.state] || ['', l.state])[1]}</span>{l.has_password && <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>z hasłem</div>}</td>
                  <td style={{ fontSize: 'var(--fs-sm)' }}>{l.downloads}{l.max_downloads ? ' / ' + l.max_downloads : ''}</td>
                  <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                    <button className="btn sm" onClick={() => navigator.clipboard?.writeText(location.origin + l.url).then(() => window.toast?.success('Skopiowano link'))}>Kopiuj</button>
                    <button className="btn sm danger" style={{ marginLeft: 6 }} onClick={() => delLink(l)}>Usuń</button></td>
                </tr>))}</tbody></table>}
      </div>
    </div>
  );
};

window.PanelUsers = PanelUsers;
window.MyAccount = MyAccount;
