// ===== Duplikaty plików: identyczna zawartość w kilku miejscach =====
// Porównanie zawartości (SHA-256), nie nazw. Zaznaczone kopie idą do kosza (.kosz),
// w każdej grupie zawsze zostaje co najmniej jedna — pilnuje tego ekran i serwer.

const dpNum = (v, d = 1) => Number(v).toLocaleString('pl-PL', { minimumFractionDigits: d, maximumFractionDigits: d });
const dpBytes = n => {
  if (n == null || !isFinite(n)) return '—';
  const u = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']; let i = 0, v = Math.abs(n);
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return dpNum(v, v >= 100 || i === 0 ? 0 : 1) + ' ' + u[i];
};
const dpDate = s => new Date(typeof s === 'number' ? s * 1000 : s).toLocaleString('pl-PL', { day: 'numeric', month: 'short', year: 'numeric' });
const dpWhen = s => s ? new Date(s).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const dpBase = p => p.split('/').filter(Boolean).pop() || p;
const dpParent = p => p.replace(/\/[^/]+\/?$/, '') || '/';
const dpCount = (n, one, few, many) => n === 1 ? one : (n % 10 >= 2 && n % 10 <= 4 && (n % 100 < 10 || n % 100 >= 20)) ? few : many;
const DP_MINS = [[1 << 20, '1 MB'], [10 << 20, '10 MB'], [100 << 20, '100 MB'], [1 << 30, '1 GB']];
const DP_PAGE = 40;

async function dpCall(path, body) {
  const r = await fetch('/api/dupes' + path, body === undefined ? { credentials: 'include' }
    : { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
}
function dpOpen(path) {
  const q = { dir: dpParent(path), select: dpBase(path) };
  sessionStorage.setItem('nimbus_fm_open', JSON.stringify(q));
  window.dispatchEvent(new CustomEvent('nimbus-fm-open', { detail: q }));
  location.hash = 'files';
}

const DupeFinder = () => {
  const [d, setD] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [root, setRoot] = React.useState('');
  const [min, setMin] = React.useState(10 << 20);
  const [sel, setSel] = React.useState({});   // ścieżka → true (do kosza)
  const [kind, setKind] = React.useState('');
  const [shown, setShown] = React.useState(DP_PAGE);
  const [busy, setBusy] = React.useState(false);
  const [dlg, confirm] = window.useConfirm();

  const load = React.useCallback(async () => {
    try { const j = await dpCall(''); setD(j); setErr(''); return j; } catch (e) { setErr(e.message); }
  }, []);
  React.useEffect(() => { load(); }, [load]);
  const running = d?.job?.running;
  React.useEffect(() => {
    if (!running) return;
    const t = setInterval(async () => { const j = await load(); if (j && !j.job?.running) setSel({}); }, 1500);
    return () => clearInterval(t);
  }, [running, load]);

  const start = async () => {
    setBusy(true);
    try { await dpCall('/scan', { root, min: Number(min) }); setSel({}); setShown(DP_PAGE); await load(); }
    catch (e) { window.toast?.error(e.message); } finally { setBusy(false); }
  };
  const cancel = async () => { try { await dpCall('/cancel', {}); setTimeout(load, 500); } catch (e) { window.toast?.error(e.message); } };

  if (err && !d) return <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>Nie udało się wczytać: {err}</div></div>;
  if (!d) return <div className="card"><div className="card-body" style={{ color: 'var(--fg-dim)' }}>Wczytywanie…</div></div>;

  const res = d.result;
  const job = d.job;
  const groups = res?.groups || [];
  const kinds = [...new Set(groups.map(g => g.kind))].sort((a, b) => a.localeCompare(b, 'pl'));
  const visible = groups.filter(g => !kind || g.kind === kind);
  const selFiles = groups.flatMap(g => g.files.filter(f => sel[f.path]).map(f => ({ ...f, size: g.size })));
  const selBytes = selFiles.reduce((a, f) => a + f.size, 0);

  const toggle = (g, f) => setSel(s => {
    const n = { ...s };
    if (n[f.path]) delete n[f.path];
    else if (g.files.filter(x => !n[x.path]).length > 1) n[f.path] = true;
    return n;
  });
  // kopie na różnych pulach/dyskach to często celowa kopia zapasowa — automat ich nie zaznacza
  const volOf = p => (d.volumes || []).reduce((best, v) => (p === v.path || p.startsWith(v.path.replace(/\/$/, '') + '/')) && v.path.length > best.length ? v.path : best, '');
  const crossVol = g => new Set(g.files.map(f => volOf(f.path))).size > 1;
  // automat: w każdej (widocznej) grupie zostaje jedna kopia — najstarsza albo o najkrótszej ścieżce
  const autoSelect = how => setSel(s => {
    const n = { ...s };
    visible.forEach(g => {
      if (crossVol(g)) return;
      const keep = how === 'oldest' ? g.files[0] : [...g.files].sort((a, b) => a.path.length - b.path.length || a.mtime - b.mtime)[0];
      g.files.forEach(f => { if (f.path === keep.path) delete n[f.path]; else n[f.path] = true; });
    });
    return n;
  });
  const doTrash = async () => {
    const ok = await confirm(
      `Przenieść ${selFiles.length} ${dpCount(selFiles.length, 'plik', 'pliki', 'plików')} do kosza?`,
      `${dpBytes(selBytes)}. Pliki trafią do kosza (.kosz) na tym samym dysku — można je stamtąd przywrócić. Miejsce zwolni się po opróżnieniu kosza (na ZFS także po wygaśnięciu migawek, które je zawierają). W każdej grupie zostaje co najmniej jedna kopia.`,
      true, 'Przenieś do kosza');
    if (!ok) return;
    setBusy(true);
    try {
      const j = await dpCall('/trash', { paths: selFiles.map(f => f.path) });
      const failed = Object.entries(j.failed || {});
      if ((j.moved || []).length) window.toast?.success(`Przeniesiono do kosza: ${j.moved.length} ${dpCount(j.moved.length, 'plik', 'pliki', 'plików')} (${dpBytes(j.freed)})`);
      if (failed.length) window.toast?.error(`${failed.length} ${dpCount(failed.length, 'pliku', 'plików', 'plików')} nie przeniesiono: ${failed[0][1]}`);
      setSel({}); await load();
    } catch (e) { window.toast?.error(e.message); } finally { setBusy(false); }
  };

  const pct = job?.phase === 'full' && job.bytes_total ? Math.min(100, job.bytes_done / job.bytes_total * 100) : null;
  const phaseTxt = !job ? '' : job.phase === 'list' ? `Lista plików… ${dpNum(job.files, 0)} ${dpCount(job.files, 'plik', 'pliki', 'plików')} spełnia warunek`
    : job.phase === 'quick' ? `Szybkie porównanie ${dpNum(job.candidates, 0)} plików o tym samym rozmiarze…`
    : `Porównywanie całej zawartości… ${dpBytes(job.bytes_done)} z ${dpBytes(job.bytes_total)}`;
  const rootName = r => r ? (d.volumes || []).find(v => v.path === r)?.name || r : 'cały serwer';

  return (
    <div className="mon-root">
      {dlg}
      <div className="card">
        <div className="card-body dp-start">
          <label>Gdzie szukać
            <select className="input" value={root} disabled={running} onChange={e => setRoot(e.target.value)}>
              <option value="">Cały serwer</option>
              {(d.volumes || []).map(v => <option key={v.path} value={v.path}>{v.name} ({v.path})</option>)}
            </select>
          </label>
          <label>Pliki większe niż
            <select className="input" value={min} disabled={running} onChange={e => setMin(e.target.value)}>
              {DP_MINS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
            </select>
          </label>
          {running
            ? <button className="btn" onClick={cancel}>Przerwij</button>
            : <button className="btn primary" disabled={busy} onClick={start}>{res ? 'Szukaj ponownie' : 'Szukaj duplikatów'}</button>}
          <p className="dp-note">Porównywana jest zawartość plików, nie nazwy — „IMG_1.jpg” i „kopia zdjęcia.jpg” o tej samej treści to duplikaty. Przy dużych dyskach może to potrwać, a dyski będą w tym czasie mocno czytane. Pomijane: kosz, migawki, katalogi systemowe i inne dyski zamontowane w środku.</p>
        </div>
        {running && (
          <div className="card-body dp-progress" role="status">
            <div>{phaseTxt}</div>
            <div className="dp-bar" aria-hidden="true"><i className={pct == null ? 'ind' : ''} style={pct == null ? {} : { width: pct + '%' }} /></div>
            <small>Szukam w: {rootName(job.root)} · od {dpWhen(job.started)}. Możesz zamknąć tę stronę — wyszukiwanie trwa na serwerze.</small>
          </div>
        )}
        {!running && job?.canceled && <div className="card-body dp-msg">Wyszukiwanie przerwane.</div>}
        {!running && job?.error && <div className="card-body dp-msg bad">Błąd: {job.error}</div>}
      </div>

      {!running && res && (
        <div className="card">
          <div className="card-head">
            <div>
              <div className="card-title">{groups.length ? `${dpNum(groups.length, 0)} ${dpCount(groups.length, 'plik ma', 'pliki mają', 'plików ma')} kopie · do odzyskania ${dpBytes(res.wasted)}` : 'Nie znaleziono duplikatów'}</div>
              <div className="card-sub">{rootName(res.root)} · pliki większe niż {DP_MINS.find(m => m[0] === res.min_size)?.[1]} · {dpNum(res.scanned, 0)} sprawdzonych · {dpWhen(res.finished)}{res.more ? ` · pokazano ${dpNum(groups.length, 0)} największych grup` : ''}</div>
            </div>
          </div>
          {groups.length > 0 && <>
            <div className="dp-tools">
              <select className="input" aria-label="Rodzaj plików" value={kind} onChange={e => { setKind(e.target.value); setShown(DP_PAGE); }}>
                <option value="">Wszystkie rodzaje</option>
                {kinds.map(k => <option key={k} value={k}>{k}</option>)}
              </select>
              <span className="dp-lbl">Zaznacz kopie, zostaw:</span>
              <button className="btn sm" onClick={() => autoSelect('oldest')}>najstarszą</button>
              <button className="btn sm" onClick={() => autoSelect('short')}>najkrótszą ścieżkę</button>
              {selFiles.length > 0 && <button className="btn sm ghost" onClick={() => setSel({})}>Odznacz</button>}
              <span className="dp-sel">{selFiles.length ? `Zaznaczono ${selFiles.length} · ${dpBytes(selBytes)}` : ''}</span>
              <button className="btn danger" disabled={!selFiles.length || busy} onClick={doTrash}>Przenieś do kosza</button>
            </div>
            {visible.slice(0, shown).map(g => {
              const left = g.files.filter(f => !sel[f.path]).length;
              return (
                <div key={g.hash + g.files[0].path} className="dp-group">
                  <div className="dp-ghead">
                    <b>{dpBase(g.files[0].path)}</b>
                    <span>{dpBytes(g.size)} × {g.files.length} {dpCount(g.files.length, 'kopia', 'kopie', 'kopii')} · {g.kind}</span>
                    {crossVol(g) && <span className="dp-cross">na różnych pulach lub dyskach — to może być celowa kopia zapasowa; automatyczne zaznaczanie jej pomija</span>}
                  </div>
                  {g.files.map((f, i) => {
                    const on = !!sel[f.path];
                    const lastLeft = !on && left === 1;
                    return (
                      <div key={f.path} className={'dp-file' + (on ? ' on' : '')}>
                        <label title={lastLeft ? 'Ostatnia kopia w grupie — musi zostać' : ''}>
                          <input type="checkbox" checked={on} disabled={lastLeft} onChange={() => toggle(g, f)} aria-label={'Do kosza: ' + f.path} />
                          <bdi dir="ltr" className="dp-path">{f.path}</bdi>
                        </label>
                        <span className="dp-meta">{on ? <span className="badge err">do kosza</span> : lastLeft || (left === g.files.length && i === 0) ? <span className="badge ok">zostaje</span> : null}{i === 0 && <span className="dp-old">najstarsza</span>}{dpDate(f.mtime)}</span>
                        <button className="btn sm ghost" onClick={() => dpOpen(f.path)}>Pokaż</button>
                      </div>
                    );
                  })}
                </div>
              );
            })}
            {visible.length > shown && <div className="card-body" style={{ textAlign: 'center' }}><button className="btn" onClick={() => setShown(n => n + DP_PAGE)}>Pokaż kolejne ({visible.length - shown})</button></div>}
          </>}
        </div>
      )}
    </div>
  );
};

window.DupeFinder = DupeFinder;
