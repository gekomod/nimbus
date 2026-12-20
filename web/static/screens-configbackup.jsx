// ===== Eksport i import konfiguracji =====

const cbBytes = b => { const u = ['B', 'KB', 'MB', 'GB']; let i = 0; while (b >= 1024 && i < 3) { b /= 1024; i++; } return (i ? b.toFixed(b >= 10 ? 0 : 1) : b) + ' ' + u[i]; };
const cbDate = s => { try { return new Date(s).toLocaleString('pl-PL', { dateStyle: 'medium', timeStyle: 'short' }); } catch { return s; } };
const cbInput = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '6px 9px', color: 'var(--fg)', fontSize: 'var(--fs-sm)' };

const cbJSON = async (url, opts) => {
  const r = await fetch(url, { credentials: 'include', ...opts });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.error) { const e = new Error(d.error || 'HTTP ' + r.status); e.data = d; throw e; }
  return d;
};

const CbCatList = ({ cats, sel, setSel, render }) => (
  <div className="col" style={{ gap: 2 }}>
    {cats.map(c => (
      <label key={c.id} className="row" style={{ gap: 10, alignItems: 'flex-start', padding: '7px 4px', borderBottom: '1px solid var(--line)', cursor: 'pointer' }}>
        <input type="checkbox" checked={!!sel[c.id]} onChange={e => setSel(s => ({ ...s, [c.id]: e.target.checked }))} style={{ marginTop: 3 }} />
        <span style={{ flex: 1, minWidth: 0 }}>
          <span style={{ fontWeight: 500 }}>{c.label}</span>
          <span className="dim" style={{ fontSize: 'var(--fs-xs)', display: 'block' }}>{c.desc}</span>
        </span>
        <span style={{ fontSize: 'var(--fs-xs)', textAlign: 'right', whiteSpace: 'nowrap' }}>{render(c)}</span>
      </label>
    ))}
  </div>
);

const ConfigBackup = () => {
  const [confirmEl, confirm] = window.useConfirm();
  const [info, setInfo] = React.useState(null);
  const [error, setError] = React.useState('');
  const [expSel, setExpSel] = React.useState({});
  const [pass, setPass] = React.useState('');
  const [pass2, setPass2] = React.useState('');
  const [exporting, setExporting] = React.useState(false);

  const [file, setFile] = React.useState(null);
  const [impPass, setImpPass] = React.useState('');
  const [needPass, setNeedPass] = React.useState(false);
  const [staged, setStaged] = React.useState(null);
  const [impSel, setImpSel] = React.useState({});
  const [busy, setBusy] = React.useState(false);
  const [impError, setImpError] = React.useState('');
  const [results, setResults] = React.useState(null);
  const fileRef = React.useRef(null);

  const load = React.useCallback(async () => {
    try {
      const d = await cbJSON('/api/config-backup');
      setInfo(d); setError('');
      setExpSel(s => Object.keys(s).length ? s : Object.fromEntries(d.categories.map(c => [c.id, c.files > 0])));
    } catch (e) { setError(e.message); }
  }, []);
  React.useEffect(() => { load(); }, [load]);

  const doExport = async () => {
    const cats = Object.keys(expSel).filter(k => expSel[k]);
    setExporting(true); setError('');
    try {
      const r = await fetch('/api/config-backup/export', { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ categories: cats, password: pass }) });
      if (!r.ok) { const d = await r.json().catch(() => ({})); throw new Error(d.error || 'HTTP ' + r.status); }
      const blob = await r.blob();
      const name = (/filename="([^"]+)"/.exec(r.headers.get('Content-Disposition') || '') || [])[1] || 'nimbus-konfiguracja.tar.gz';
      const a = document.createElement('a'); a.href = URL.createObjectURL(blob); a.download = name;
      document.body.appendChild(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(a.href), 5000);
      window.toast?.success('Pobrano ' + name);
    } catch (e) { setError(e.message); }
    finally { setExporting(false); }
  };

  const resetImport = () => { setFile(null); setStaged(null); setNeedPass(false); setImpPass(''); setImpError(''); if (fileRef.current) fileRef.current.value = ''; };

  const inspect = async (f = file) => {
    if (!f) return;
    setBusy(true); setImpError(''); setResults(null);
    try {
      const fd = new FormData(); fd.append('file', f); if (impPass) fd.append('password', impPass);
      const d = await cbJSON('/api/config-backup/inspect', { method: 'POST', body: fd });
      setStaged(d); setNeedPass(false);
      setImpSel(Object.fromEntries(d.categories.map(c => [c.id, c.changed + c.new + c.removed > 0])));
    } catch (e) {
      setStaged(null); setImpError(e.message);
      if (e.data?.need_password) setNeedPass(true);
    } finally { setBusy(false); }
  };

  const afterApply = d => {
    setResults(d.results);
    if (d.panel_restart) {
      window.toast?.info?.('Panel uruchamia się ponownie…');
      setTimeout(() => location.reload(), 8000);
    }
    load();
  };

  const apply = async () => {
    const cats = Object.keys(impSel).filter(k => impSel[k]);
    const labels = staged.categories.filter(c => impSel[c.id]).map(c => c.label).join(', ');
    const panel = staged.categories.some(c => impSel[c.id] && c.panel);
    const ok = await confirm('Zaimportować konfigurację?', `Zostaną nadpisane: ${labels}. Usługi, których to dotyczy, uruchomią się ponownie${panel ? ', panel też' : ''}. Obecne pliki zostaną zachowane — import można cofnąć.`, true, 'Importuj');
    if (!ok) return;
    setBusy(true); setImpError('');
    try {
      const d = await cbJSON('/api/config-backup/apply', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id: staged.id, categories: cats }) });
      resetImport(); afterApply(d);
    } catch (e) { setImpError(e.message); }
    finally { setBusy(false); }
  };

  const undo = async () => {
    const ok = await confirm('Cofnąć ostatni import?', 'Pliki konfiguracji wrócą do stanu sprzed importu, a usługi uruchomią się ponownie.', true, 'Cofnij import');
    if (!ok) return;
    setBusy(true); setImpError('');
    try { afterApply(await cbJSON('/api/config-backup/undo', { method: 'POST' })); }
    catch (e) { setImpError(e.message); }
    finally { setBusy(false); }
  };

  if (!info) return error ? <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div></div> : <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  const expCount = Object.values(expSel).filter(Boolean).length;
  const passBad = pass !== '' && (pass.length < 8 || pass !== pass2);
  const impCount = Object.values(impSel).filter(Boolean).length;
  const LABELS = Object.fromEntries(info.categories.map(c => [c.id, c.label]));

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {confirmEl}
      <div className="card">
        <div className="card-head"><div>
          <div className="card-title">Eksport konfiguracji</div>
          <div className="card-sub">Jeden plik z ustawieniami panelu i usług — do przechowania na wypadek awarii albo przeniesienia na nowy serwer. Nie zawiera danych z dysków ani kont użytkowników systemu.</div>
        </div></div>
        <div className="card-body col" style={{ gap: 12 }}>
          <CbCatList cats={info.categories} sel={expSel} setSel={setExpSel}
            render={c => c.files ? <span className="dim">{c.files} {c.files === 1 ? 'plik' : c.files < 5 ? 'pliki' : 'plików'} · {cbBytes(c.size)}</span> : <span className="dim">brak</span>} />
          <div className="col" style={{ gap: 6 }}>
            <div style={{ fontSize: 'var(--fs-sm)', fontWeight: 500 }}>Hasło do pliku <span className="dim" style={{ fontWeight: 400 }}>(zalecane)</span></div>
            <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>Plik zawiera hasła i klucze (VPN, rsync, kopie zapasowe, powiadomienia). Z hasłem jest zaszyfrowany (AES-256) — bez hasła nie da się go odczytać ani zaimportować.</div>
            <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
              <input type="password" style={cbInput} placeholder="hasło (min. 8 znaków)" autoComplete="new-password" value={pass} onChange={e => setPass(e.target.value)} aria-label="Hasło do pliku" />
              <input type="password" style={cbInput} placeholder="powtórz hasło" autoComplete="new-password" value={pass2} onChange={e => setPass2(e.target.value)} aria-label="Powtórz hasło" disabled={!pass} />
            </div>
            {passBad && <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--warn)' }}>{pass.length < 8 ? 'Hasło musi mieć co najmniej 8 znaków.' : 'Hasła się różnią.'}</div>}
          </div>
          {error && <div role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{error}</div>}
          <div className="row" style={{ justifyContent: 'flex-end' }}>
            <button className="btn primary" disabled={!expCount || passBad || exporting} onClick={doExport}>{exporting ? 'Przygotowywanie…' : pass ? 'Pobierz zaszyfrowany plik' : 'Pobierz plik'}</button>
          </div>
        </div>
      </div>

      <div className="card">
        <div className="card-head"><div>
          <div className="card-title">Import konfiguracji</div>
          <div className="card-sub">Wczytaj plik z eksportu. Przed zapisem zobaczysz, co się zmieni, i wybierzesz, co przywrócić. Pakiety usług nie są instalowane — doinstaluj brakujące moduły instalatorem.</div>
        </div></div>
        <div className="card-body col" style={{ gap: 12 }}>
          <div className="row" style={{ gap: 8, flexWrap: 'wrap', alignItems: 'center' }}>
            <input ref={fileRef} type="file" accept=".gz,.enc,application/gzip,application/octet-stream" aria-label="Plik konfiguracji"
              onChange={e => { const f = e.target.files[0] || null; setFile(f); setStaged(null); setNeedPass(false); setImpPass(''); setImpError(''); setResults(null); if (f) inspect(f); }} />
            {needPass && <>
              <input type="password" style={cbInput} placeholder="hasło do pliku" autoComplete="off" value={impPass} onChange={e => setImpPass(e.target.value)} aria-label="Hasło do pliku importu"
                onKeyDown={e => { if (e.key === 'Enter' && impPass) inspect(); }} autoFocus />
              <button className="btn sm primary" disabled={!impPass || busy} onClick={() => inspect()}>Odszyfruj</button>
            </>}
          </div>
          {impError && <div role="alert" style={{ color: needPass && !impPass ? 'var(--fg-2)' : 'var(--err)', fontSize: 'var(--fs-sm)' }}>{impError}</div>}
          {busy && !staged && <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>Sprawdzanie pliku…</div>}
          {staged && <>
            <div style={{ fontSize: 'var(--fs-sm)' }}>Plik z serwera <b>{staged.hostname || '—'}</b>, utworzony {cbDate(staged.created)}.</div>
            <CbCatList cats={staged.categories} sel={impSel} setSel={setImpSel}
              render={c => {
                const parts = [];
                if (c.changed) parts.push(<span key="c" style={{ color: 'var(--warn)' }}>{c.changed} zmienionych</span>);
                if (c.new) parts.push(<span key="n" style={{ color: 'var(--ok)' }}>{c.new} nowych</span>);
                if (c.removed) parts.push(<span key="r" style={{ color: 'var(--err)' }}>{c.removed} do usunięcia</span>);
                return parts.length ? parts.reduce((a, b) => [a, ' · ', b]) : <span className="dim">bez zmian ({c.files})</span>;
              }} />
            <div className="row" style={{ gap: 8, justifyContent: 'flex-end' }}>
              <button className="btn" disabled={busy} onClick={resetImport}>Anuluj</button>
              <button className="btn primary" disabled={!impCount || busy} onClick={apply}>{busy ? 'Importowanie…' : 'Importuj wybrane'}</button>
            </div>
          </>}
          {results && <div className="col" style={{ gap: 4 }} role="status">
            <div style={{ fontSize: 'var(--fs-sm)', fontWeight: 500 }}>Wynik</div>
            {results.map(r => (
              <div key={r.id} className="row" style={{ gap: 8, fontSize: 'var(--fs-sm)', alignItems: 'baseline' }}>
                <span className={'badge ' + (r.status === 'ok' ? 'ok' : 'err')}>{r.status === 'ok' ? 'OK' : 'błąd'}</span>
                <span style={{ fontWeight: 500 }}>{r.label}</span>
                <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>{r.message || `${r.files} ${r.files === 1 ? 'plik' : 'plików'}`}</span>
              </div>
            ))}
          </div>}
        </div>
      </div>

      {info.undo && <div className="card">
        <div className="card-head">
          <div><div className="card-title">Cofnij ostatni import</div>
            <div className="card-sub">Kopia plików sprzed importu z {cbDate(info.undo.created)}: {(info.undo.categories || []).map(id => LABELS[id] || id).join(', ')}.</div></div>
          <div className="card-actions"><button className="btn" disabled={busy} onClick={undo}>Cofnij import</button></div>
        </div>
      </div>}
    </div>
  );
};

window.ConfigBackup = ConfigBackup;
