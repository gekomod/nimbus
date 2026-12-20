// ===== Co zajmuje miejsce: drzewo folderów z rozmiarami, największe pliki, co rośnie =====
// Skan liczy miejsce faktycznie zajęte na dysku (po kompresji ZFS). Każdy wiersz: pasek
// udziału w bieżącym folderze (jeden kolor — to wielkość, nie kategoria), rozmiar, zmiana
// od poprzedniego skanu. „Do kosza” przenosi do .kosz (kosz udziału SMB, jeśli jest).

const spNum = (v, d = 1) => Number(v).toLocaleString('pl-PL', { minimumFractionDigits: d, maximumFractionDigits: d });
const spBytes = n => {
  if (n == null || !isFinite(n)) return '—';
  const u = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']; let i = 0, v = Math.abs(n);
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return (n < 0 ? '−' : '') + spNum(v, v >= 100 || i === 0 ? 0 : 1) + ' ' + u[i];
};
const spDelta = d => d == null ? '' : Math.abs(d) < 1 << 20 ? 'bez zmian' : (d > 0 ? '+' : '') + spBytes(d);
const spDate = s => s ? new Date(s).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const spAgo = sec => {
  if (!sec) return '';
  const d = (Date.now() / 1000 - sec) / 86400;
  return d < 1 ? 'dziś' : d < 2 ? 'wczoraj' : d < 60 ? `${Math.floor(d)} dni temu` : d < 730 ? `${Math.floor(d / 30.4)} mies. temu` : `${Math.floor(d / 365)} lat temu`;
};
const spPct = (a, b) => b > 0 ? a / b * 100 : 0;
const spPctTxt = p => p >= 10 ? spNum(p, 0) + '%' : p >= 0.1 ? spNum(p, 1) + '%' : '<0,1%';
const spBase = p => p.split('/').filter(Boolean).pop() || p;
const spParent = p => p.replace(/\/[^/]+\/?$/, '') || '/';

async function spCall(path, body) {
  const r = await fetch(path, body === undefined ? { credentials: 'include' }
    : { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
}

// Otwiera folder (albo folder pliku z zaznaczonym plikiem) w menedżerze plików.
function spOpenInFiles(path, isDir) {
  const q = isDir ? { dir: path } : { dir: spParent(path), select: spBase(path) };
  sessionStorage.setItem('nimbus_fm_open', JSON.stringify(q));
  window.dispatchEvent(new CustomEvent('nimbus-fm-open', { detail: q }));
  location.hash = 'files';
}

const SpIcon = p => window.Icon ? <window.Icon {...p} /> : null;

const SpBar = ({ pct, label }) => (
  <span className="sp-bar" role="img" aria-label={label}><i style={{ width: Math.max(pct > 0 ? 1.5 : 0, Math.min(100, pct)) + '%' }} /></span>
);

const SpaceAnalyzer = () => {
  const [st, setSt] = React.useState(null);
  const [root, setRoot] = React.useState(() => localStorage.getItem('nimbus_space_root') || '');
  const [path, setPath] = React.useState('');
  const [view, setView] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState('');
  const [more, setMore] = React.useState(15);
  const [dlg, confirm] = window.useConfirm();
  const wasRunning = React.useRef(false);

  const loadState = React.useCallback(async () => {
    try { const j = await spCall('/api/space'); setSt(j); setErr(''); return j; }
    catch (e) { setErr(e.message); return null; }
  }, []);
  const loadView = React.useCallback(async (r, p) => {
    if (!r) return;
    try { setView(await spCall(`/api/space/view?root=${encodeURIComponent(r)}&path=${encodeURIComponent(p || '')}`)); }
    catch (e) { window.toast?.error(e.message); }
  }, []);

  React.useEffect(() => { loadState(); }, []);
  // wybór woluminu: zapamiętany, jeśli nadal istnieje; inaczej pierwszy przeskanowany albo pierwszy
  React.useEffect(() => {
    const vols = st?.volumes || [];
    if (!vols.length || vols.some(v => v.path === root)) return;
    setRoot((vols.find(v => v.scanned) || vols[0]).path);
  }, [st]);
  React.useEffect(() => { if (root) { localStorage.setItem('nimbus_space_root', root); setPath(''); setMore(15); loadView(root, ''); } }, [root]);
  React.useEffect(() => { if (root && path) loadView(root, path); }, [path]);

  // postęp skanu: odświeżanie co 1,5 s, a po końcu — nowy wynik
  const job = st?.job, running = job?.status === 'running';
  React.useEffect(() => {
    if (!running) {
      if (wasRunning.current) { wasRunning.current = false; loadView(root, path); }
      return;
    }
    wasRunning.current = true;
    const t = setInterval(loadState, 1500);
    return () => clearInterval(t);
  }, [running, job?.root]);

  const act = async (key, url, body, ok) => {
    setBusy(key);
    try { const j = await spCall(url, body); if (ok) window.toast?.success(typeof ok === 'function' ? ok(j) : ok); await loadState(); return j; }
    catch (e) { window.toast?.error(e.message); return null; }
    finally { setBusy(''); }
  };
  const scan = () => act('scan', '/api/space/scan', { root });
  const cancel = () => act('cancel', '/api/space/cancel', {}, 'Skan przerwany');
  const setAuto = v => act('auto', '/api/space/settings', { auto: v }, 'Zapisano');

  const trash = async (p, size, isDir) => {
    const ok = await confirm('Przenieść do kosza?',
      `${isDir ? 'Folder' : 'Plik'} „${spBase(p)}” (${spBytes(size)}) trafi do folderu .kosz na tym samym dysku — w udziale SMB do jego kosza, z którego użytkownik może go odzyskać. Miejsce zwolni się dopiero po opróżnieniu kosza (sam lub po ustawionej liczbie dni).`,
      false, 'Przenieś do kosza');
    if (!ok) return;
    const j = await act('trash:' + p, '/api/space/trash', { path: p }, 'Przeniesiono do kosza');
    if (j) loadView(root, path);
  };
  const emptyTrash = async (p, size) => {
    const ok = await confirm('Opróżnić kosz?',
      `Cała zawartość ${p} (${spBytes(size)}) zostanie usunięta na stałe — również pliki skasowane przez użytkowników z udziałów SMB. Tego nie da się cofnąć.`,
      true, 'Usuń na stałe');
    if (!ok) return;
    const j = await act('empty:' + p, '/api/space/empty-trash', { path: p }, r => `Zwolniono ${spBytes(r.freed)}`);
    if (j) loadView(root, path);
  };

  if (err && !st) return <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>Nie udało się wczytać: {err}</div></div>;
  if (!st) return <div className="card"><div className="card-body" style={{ color: 'var(--fg-dim)' }}>Wczytywanie…</div></div>;
  const vols = st.volumes || [];
  if (!vols.length) return <div className="card"><div className="card-body">Nie znaleziono pul ZFS ani dysków z danymi.</div></div>;

  const vol = vols.find(v => v.path === root) || vols[0];
  const myJob = job && job.root === vol.path ? job : null;
  const last = st.last?.[vol.path];
  const scanInfo = view?.volume?.path === vol.path ? view.scan : null;
  const node = view?.node;
  const kids = view?.children || [];
  const snaps = (view?.datasets || []).reduce((a, d) => a + d.snapshots, 0);

  return (
    <div className="sp-root">
      {dlg}
      <div className="sp-top">
        {vols.length <= 5 ? (
          <div className="segmented" role="group" aria-label="Wolumin">
            {vols.map(v => <button key={v.path} className={v.path === vol.path ? 'active' : ''} aria-pressed={v.path === vol.path} onClick={() => setRoot(v.path)}>{v.name}</button>)}
          </div>
        ) : (
          <select className="input" aria-label="Wolumin" value={vol.path} onChange={e => setRoot(e.target.value)}>
            {vols.map(v => <option key={v.path} value={v.path}>{v.name} — {v.path}</option>)}
          </select>
        )}
        <label className="sp-auto">Skanuj automatycznie
          <select className="input" value={st.settings?.auto || 'off'} disabled={busy === 'auto'} onChange={e => setAuto(e.target.value)}>
            <option value="off">nie</option><option value="daily">co noc (3:15)</option><option value="weekly">w niedzielę (3:15)</option>
          </select>
        </label>
      </div>

      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">{vol.name} <span className="sp-path">{vol.path}</span></div>
            <div className="card-sub">Zajęte {spBytes(vol.used)} z {spBytes(vol.size)} · wolne {spBytes(vol.avail)}</div>
          </div>
          <div className="card-actions">
            {running && myJob
              ? <button className="btn sm" disabled={busy === 'cancel'} onClick={cancel}>Przerwij skan</button>
              : <button className="btn sm primary" disabled={running || busy === 'scan'} title={running ? `Trwa skan ${job.root}` : ''} onClick={scan}>{scanInfo ? 'Skanuj ponownie' : 'Skanuj teraz'}</button>}
          </div>
        </div>
        <div className="card-body">
          <SpBar pct={spPct(vol.used, vol.size)} label={`Zajęte ${spPctTxt(spPct(vol.used, vol.size))}`} />
          {myJob && running ? (
            <div className="sp-progress" role="status">
              Liczę… {myJob.files.toLocaleString('pl-PL')} plików, {spBytes(myJob.bytes)}
              <div className="sp-current" title={myJob.current}><bdi dir="ltr">{myJob.current}</bdi></div>
            </div>
          ) : running ? (
            <div className="sp-muted">Trwa skan {job.root} — ten wolumin poczeka na swoją kolej.</div>
          ) : last && last.status !== 'done' && (!scanInfo || new Date(last.started) > new Date(scanInfo.finished)) ? (
            <div className="sp-muted" style={{ color: last.status === 'failed' ? 'var(--err)' : undefined }}>
              {last.status === 'cancelled' ? 'Ostatni skan przerwano — pokazuję poprzedni wynik.' : 'Skan się nie udał: ' + last.error}
            </div>
          ) : null}
          {scanInfo && (
            <div className="sp-muted">
              Skan z {spDate(scanInfo.finished)}: pliki zajmują {spBytes(scanInfo.total)} ({scanInfo.files.toLocaleString('pl-PL')} plików)
              {snaps > 0 && <> · migawki ZFS: {spBytes(snaps)}</>}
              {scanInfo.errors > 0 && <> · {scanInfo.errors} folderów nie dało się odczytać</>}
              {scanInfo.prev_finished && <> · zmiany liczone od skanu z {spDate(scanInfo.prev_finished)}</>}
              {scanInfo.dirty && <><br />Po przeniesieniu do kosza wynik poprawiono bez skanowania — przeskanuj, jeśli w międzyczasie zmieniło się coś jeszcze.</>}
            </div>
          )}
          {!scanInfo && !running && (
            <div className="sp-empty">
              <b>Ten wolumin nie był jeszcze skanowany.</b>
              <div className="sp-muted">Skan czyta tylko listę plików i ich rozmiary — niczego nie zmienia. Na dużej puli może potrwać od kilku minut do godziny; w tym czasie panel działa normalnie.</div>
            </div>
          )}
        </div>
      </div>

      {(view?.datasets || []).length > 1 || snaps > 0 ? <SpDatasets ds={view.datasets} onOpen={p => { if (p !== vol.path && p.startsWith(vol.path)) setPath(p); }} /> : null}

      {scanInfo && node && (
        <div className="sp-cols">
          <div className="card sp-main">
            <div className="card-head">
              <div>
                <nav className="sp-crumbs" aria-label="Ścieżka">
                  {(view.crumbs || []).map((c, i, a) => i < a.length - 1
                    ? <React.Fragment key={c.path}><button className="sp-link" onClick={() => setPath(c.path)}>{c.name}</button><span aria-hidden="true">›</span></React.Fragment>
                    : <b key={c.path}>{c.name}</b>)}
                </nav>
                <div className="card-sub">{spBytes(node.size)} · {node.files.toLocaleString('pl-PL')} plików{node.delta != null && Math.abs(node.delta) >= 1 << 20 ? ` · ${spDelta(node.delta)} od poprzedniego skanu` : ''}</div>
              </div>
              <div className="card-actions">
                {view.path !== vol.path && <button className="btn sm" onClick={() => setPath(spParent(view.path))}>↑ Wyżej</button>}
                <button className="btn sm" onClick={() => spOpenInFiles(view.path, true)}>Otwórz w plikach</button>
              </div>
            </div>
            <div className="card-body sp-list" role="table" aria-label="Zawartość folderu">
              <div className="sp-row sp-head" role="row">
                <span role="columnheader">Nazwa</span><span role="columnheader">Udział</span><span role="columnheader" className="r">Rozmiar</span>
                <span role="columnheader" className="r">Zmiana</span><span role="columnheader" className="r">Ostatnia zmiana</span><span role="columnheader"><span className="sr-only">Akcje</span></span>
              </div>
              {kids.map((c, i) => {
                const pct = spPct(c.size, node.size);
                const name = c.other ? `pozostałe (${c.other.toLocaleString('pl-PL')} ${c.other === 1 ? 'element' : 'elementów'})` : c.name;
                return (
                  <div key={c.path || 'other' + i} className={'sp-row' + (c.skip ? ' skip' : '') + (c.other ? ' other' : '')} role="row">
                    <span role="cell" className="sp-name">
                      {c.dir && c.more && !c.skip
                        ? <button className="sp-link" onClick={() => setPath(c.path)} title={c.path}><SpIcon name="folder" size={14} /> {name}</button>
                        : <span title={c.path || ''}>{c.dir ? <SpIcon name="folder" size={14} /> : <i className="sp-noicon" />} {name}</span>}
                      {c.trash && <span className="badge">kosz</span>}
                      {c.skip && <span className="sp-why">{c.skip} — nie liczone tutaj</span>}
                    </span>
                    <span role="cell">{!c.skip && <SpBar pct={pct} label={spPctTxt(pct)} />}</span>
                    <span role="cell" className="r num">{c.skip ? '—' : spBytes(c.size)}<small>{c.skip ? '' : spPctTxt(pct)}</small></span>
                    <span role="cell" className="r num sp-delta">{spDelta(c.delta)}</span>
                    <span role="cell" className="r sp-muted">{c.mtime ? spAgo(c.mtime) : ''}</span>
                    <span role="cell" className="sp-acts">
                      {c.path && !c.skip && <button className="btn sm ghost" onClick={() => spOpenInFiles(c.path, c.dir)} aria-label={'Otwórz w plikach: ' + c.name}>Pokaż</button>}
                      {c.trash
                        ? c.size > 0 && <button className="btn sm danger" disabled={busy === 'empty:' + c.path} onClick={() => emptyTrash(c.path, c.size)}>Opróżnij</button>
                        : c.path && !c.skip && !node.in_trash && <button className="btn sm" disabled={busy === 'trash:' + c.path} onClick={() => trash(c.path, c.size, c.dir)} aria-label={'Do kosza: ' + c.name}>Do kosza</button>}
                    </span>
                  </div>
                );
              })}
              {!kids.length && <div className="sp-muted" style={{ padding: 12 }}>Folder jest pusty.</div>}
            </div>
          </div>

          <div className="sp-side">
            {view.growth && (
              <div className="card">
                <div className="card-head"><div><div className="card-title">Najbardziej urosło</div><div className="card-sub">Od skanu z {spDate(scanInfo.prev_finished)}</div></div></div>
                <div className="card-body sp-mini">
                  {view.growth.length ? view.growth.slice(0, 8).map(g => (
                    <button key={g.path} className="sp-mini-row" onClick={() => setPath(g.path)} title={g.path}>
                      <span className="sp-mini-name"><bdi dir="ltr">{g.path.slice(vol.path.length).replace(/^\//, '') || '/'}</bdi></span><b className="num">+{spBytes(g.delta)}</b>
                    </button>
                  )) : <div className="sp-muted">Nic istotnie nie urosło.</div>}
                </div>
              </div>
            )}
            <div className="card">
              <div className="card-head"><div><div className="card-title">Rodzaje plików</div><div className="card-sub">Na całym woluminie, po rozszerzeniu</div></div></div>
              <div className="card-body sp-mini">
                {(view.types || []).map(t => (
                  <div key={t.kind} className="sp-type">
                    <span>{t.kind}</span><b className="num">{spBytes(t.size)}</b>
                    <SpBar pct={spPct(t.size, scanInfo.total)} label={spPctTxt(spPct(t.size, scanInfo.total))} />
                    <small className="sp-muted">{t.files.toLocaleString('pl-PL')} plików · {spPctTxt(spPct(t.size, scanInfo.total))}</small>
                  </div>
                ))}
              </div>
            </div>
          </div>
        </div>
      )}

      {scanInfo && (view?.largest || []).length > 0 && (
        <div className="card">
          <div className="card-head"><div><div className="card-title">Największe pliki</div><div className="card-sub">Na całym woluminie</div></div></div>
          <div className="card-body" style={{ padding: 0 }}>
            <table className="table">
              <thead><tr><th>Plik</th><th className="r">Rozmiar</th><th className="r">Ostatnia zmiana</th><th><span className="sr-only">Akcje</span></th></tr></thead>
              <tbody>
                {view.largest.slice(0, more).map(f => (
                  <tr key={f.path}>
                    <td className="sp-file"><b>{spBase(f.path)}</b><small>{spParent(f.path)}</small></td>
                    <td className="r num">{spBytes(f.size)}</td>
                    <td className="r sp-muted">{spAgo(f.mtime)}</td>
                    <td className="sp-acts">
                      <button className="btn sm ghost" onClick={() => spOpenInFiles(f.path, false)} aria-label={'Pokaż w plikach: ' + spBase(f.path)}>Pokaż</button>
                      {!f.path.split('/').includes('.kosz') && <button className="btn sm" disabled={busy === 'trash:' + f.path} onClick={() => trash(f.path, f.size, false)} aria-label={'Do kosza: ' + spBase(f.path)}>Do kosza</button>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {view.largest.length > more && <div style={{ padding: 10 }}><button className="btn sm" onClick={() => setMore(m => m + 50)}>Pokaż więcej ({view.largest.length - more})</button></div>}
          </div>
        </div>
      )}
    </div>
  );
};

// Pula ZFS: ile zajmują pliki, a ile migawki — skan plików migawek nie widzi.
const SpDatasets = ({ ds, onOpen }) => {
  // „used” w ZFS obejmuje zbiory podrzędne — tu każdy wiersz pokazuje tylko swoje miejsce
  const own = d => Math.max(0, d.used - d.children);
  const rows = ds.filter(d => own(d) > 0).sort((a, b) => own(b) - own(a)).slice(0, 15);
  const total = ds.length ? ds[0].used : 0; // pierwszy wiersz zfs list -r to korzeń puli
  const snaps = ds.reduce((a, d) => a + d.snapshots, 0);
  return (
    <div className="card">
      <div className="card-head">
        <div><div className="card-title">Zbiory danych i migawki</div>
          <div className="card-sub">{snaps > 0 ? `Migawki trzymają ${spBytes(snaps)} — tego miejsca nie zwolni usuwanie plików, tylko usunięcie starych migawek.` : 'Według ZFS (po kompresji)'}</div></div>
        {snaps > 0 && <div className="card-actions"><button className="btn sm" onClick={() => { location.hash = 'protect'; }}>Kopie i snapshoty</button></div>}
      </div>
      <div className="card-body" style={{ padding: 0 }}>
        <table className="table">
          <thead><tr><th>Zbiór danych</th><th className="r">Pliki</th><th className="r">Migawki</th><th className="r">Razem<span className="sr-only"> (bez zbiorów podrzędnych)</span></th><th style={{ width: '22%' }}>Udział w puli</th></tr></thead>
          <tbody>{rows.map(d => (
            <tr key={d.name}>
              <td>{d.mount ? <button className="sp-link" onClick={() => onOpen(d.mount)} title={d.mount}>{d.name}</button> : d.name}{d.type === 'volume' && <span className="badge" style={{ marginLeft: 6 }}>wolumin blokowy</span>}</td>
              <td className="r num">{spBytes(d.data)}</td>
              <td className="r num">{d.snapshots ? spBytes(d.snapshots) : '—'}</td>
              <td className="r num">{spBytes(own(d))}</td>
              <td><SpBar pct={spPct(own(d), total)} label={spPctTxt(spPct(own(d), total))} /></td>
            </tr>
          ))}</tbody>
        </table>
      </div>
    </div>
  );
};

window.SpaceAnalyzer = SpaceAnalyzer;
