// ===== Wyszukiwarka plików na całym serwerze (część menedżera plików) =====
// Szuka w indeksie nazw budowanym przez panel co noc. Słowa muszą wystąpić w nazwie
// (bez względu na wielkość liter i polskie znaki); filtry: rodzaj, data zmiany, rozmiar.

const FS_KINDS = ['Foldery', 'Dokumenty', 'Zdjęcia', 'Wideo', 'Muzyka', 'Archiwa', 'Obrazy dysków', 'Kopie zapasowe', 'Bazy danych', 'Inne'];
const fsBytes = n => {
  const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0, v = n || 0;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return (i === 0 ? v : v.toLocaleString('pl-PL', { maximumFractionDigits: v >= 10 ? 0 : 1 })) + ' ' + u[i];
};
const fsDate = s => new Date(s * 1000).toLocaleDateString('pl-PL', { day: 'numeric', month: 'short', year: 'numeric' });
const fsWhen = iso => iso ? new Date(iso).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const fsIcon = n => { const e = (n.split('.').pop() || '').toLowerCase();
  return /^(mp4|mkv|avi|mov|m4v|webm|mp3|flac|wav|m4a|ogg|opus)$/.test(e) ? 'media' : /^(jpe?g|png|gif|heic|webp|tiff?|raw|cr2|nef|arw|dng)$/.test(e) ? 'dashboard'
    : /^(zip|rar|7z|tar|gz|tgz|xz|zst|bz2)$/.test(e) ? 'download' : 'log'; };
const fsParent = p => p.replace(/\/[^/]+$/, '') || '/';

// Podświetlenie trafionych słów (porównanie bez polskich znaków, jak na serwerze).
const fsFold = s => s.toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/ł/g, 'l');
function FsHighlight({ text, terms }) {
  if (!terms.length) return text;
  const f = fsFold(text), marks = new Array(text.length).fill(false);
  terms.forEach(t => { let i = f.indexOf(t); while (t && i >= 0) { for (let k = i; k < i + t.length; k++) marks[k] = true; i = f.indexOf(t, i + t.length); } });
  // NFD nie zmienia długości dla polskich liter po usunięciu znaków łączących — indeksy się zgadzają
  if (f.length !== text.length) return text;
  const out = []; let i = 0;
  while (i < text.length) { let j = i; while (j < text.length && marks[j] === marks[i]) j++; out.push(marks[i] ? <mark key={i}>{text.slice(i, j)}</mark> : text.slice(i, j)); i = j; }
  return out;
}

const FmServerSearch = ({ query, under, isAdmin, onOpen }) => {
  const Icon = window.Icon;
  const [kind, setKind] = React.useState('');
  const [days, setDays] = React.useState('');
  const [min, setMin] = React.useState('');
  const [here, setHere] = React.useState(false);
  const [res, setRes] = React.useState(null);
  const [loading, setLoading] = React.useState(false);
  const [err, setErr] = React.useState('');
  const [tick, setTick] = React.useState(0);
  const reqId = React.useRef(0);

  const q = query.trim();
  const active = q.replace(/\*/g, '').length >= 2 || kind || days || min;
  React.useEffect(() => {
    const id = ++reqId.current;
    const t = setTimeout(async () => {
      const p = new URLSearchParams({ q, kind, days, min });
      if (here && under) p.set('under', under);
      setLoading(!!active);
      try {
        const r = await fetch('/api/files/search?' + p, { credentials: 'include' });
        const j = await r.json();
        if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
        if (id === reqId.current) { setRes(j); setErr(''); }
      } catch (e) { if (id === reqId.current) setErr(e.message); }
      finally { if (id === reqId.current) setLoading(false); }
    }, active ? 250 : 0);
    return () => clearTimeout(t);
  }, [q, kind, days, min, here, under, tick]);

  // podczas budowania indeksu odświeżaj stan co 3 s
  const building = res?.index?.building;
  React.useEffect(() => { if (!building) return; const t = setInterval(() => setTick(x => x + 1), 3000); return () => clearInterval(t); }, [building]);

  const rebuild = async () => {
    try {
      const r = await fetch('/api/files/search/rebuild', { method: 'POST', credentials: 'include' });
      const j = await r.json(); if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
      window.toast?.info('Odświeżam indeks — wyszukiwanie działa w tym czasie na poprzednim');
      setTick(x => x + 1);
    } catch (e) { window.toast?.error(e.message); }
  };

  const idx = res?.index || {};
  const terms = fsFold(q).split(/\s+/).map(t => t.replace(/\*/g, '')).filter(Boolean);
  const results = res?.results || [];

  return (
    <div className="fs-wrap">
      <div className="fs-filters" role="group" aria-label="Filtry wyszukiwania">
        <select aria-label="Rodzaj" value={kind} onChange={e => setKind(e.target.value)}><option value="">Wszystkie rodzaje</option>{FS_KINDS.map(k => <option key={k} value={k}>{k}</option>)}</select>
        <select aria-label="Data zmiany" value={days} onChange={e => setDays(e.target.value)}><option value="">Zmienione kiedykolwiek</option><option value="1">Ostatnia doba</option><option value="7">Ostatnie 7 dni</option><option value="30">Ostatnie 30 dni</option><option value="365">Ostatni rok</option></select>
        <select aria-label="Rozmiar" value={min} onChange={e => setMin(e.target.value)}><option value="">Dowolny rozmiar</option><option value={String(10 << 20)}>Ponad 10 MB</option><option value={String(100 << 20)}>Ponad 100 MB</option><option value={String(1 << 30)}>Ponad 1 GB</option><option value={String(10 * 2 ** 30)}>Ponad 10 GB</option></select>
        {under && under !== '/' && <label className="fs-here"><input type="checkbox" checked={here} onChange={e => setHere(e.target.checked)} /> tylko w <b title={under}>{under.split('/').pop()}</b></label>}
      </div>

      <div className="fs-status" role="status">
        {building ? <>Buduję indeks{idx.volume ? ` (${idx.volume})` : ''}… {Number(idx.progress || 0).toLocaleString('pl-PL')} plików{idx.built ? ' — do tego czasu wyniki z poprzedniego indeksu' : ''}</>
          : idx.built ? <>Indeks z {fsWhen(idx.built)}{idx.entries != null && <> · {Number(idx.entries).toLocaleString('pl-PL')} plików i folderów</>} · odświeżany co noc. Pliki dodane później jeszcze się nie znajdą.</>
          : res ? 'Indeks jeszcze nie powstał — panel buduje go w tle; pierwsze wyniki za kilka minut.' : ''}
        {isAdmin && !building && res && <button className="fs-link" onClick={rebuild}>Odśwież indeks teraz</button>}
        {idx.error && <span style={{ color: 'var(--err)' }}> · {idx.error}</span>}
      </div>

      {err && <div className="dlw-error" role="alert">{err}</div>}
      {!active ? (
        <div className="dlw-empty"><Icon name="search" size={36} /><h3>Szukaj na całym serwerze</h3><p>Wpisz co najmniej 2 znaki nazwy albo wybierz filtr. Polskie znaki i wielkość liter nie mają znaczenia — „zdjecia” znajdzie „Zdjęcia”, a „*.pdf” wszystkie PDF-y.</p></div>
      ) : loading && !res?.results?.length ? (
        <div className="dlw-empty" role="status">Szukam…</div>
      ) : (<>
        <div className="fm-section-heading"><h3>Wyniki</h3><span>{res?.total > results.length ? `pokazuję ${results.length} z ${res.total.toLocaleString('pl-PL')} — zawęź wyszukiwanie` : `${results.length} ${results.length === 1 ? 'wynik' : 'wyników'}`}{loading ? ' · szukam…' : ''}</span></div>
        {results.length === 0 ? <div className="dlw-empty"><h3>Nic nie znaleziono</h3><p>Sprawdź pisownię, usuń filtry albo poczekaj na nocne odświeżenie indeksu, jeśli plik jest nowy.</p></div> : (
          <ul className="fs-results">
            {results.map(r => (
              <li key={r.path}>
                <button className="fs-hit" onClick={() => onOpen(r.path, r.dir)} title={r.dir ? 'Otwórz folder' : 'Pokaż w folderze'}>
                  <span className={'fs-ico' + (r.dir ? ' dir' : '')}><Icon name={r.dir ? 'folder' : fsIcon(r.name)} size={16} /></span>
                  <span className="fs-main">
                    <strong><FsHighlight text={r.name} terms={terms} /></strong>
                    <small>{fsParent(r.path)}</small>
                  </span>
                  {r.trash && <span className="badge">w koszu</span>}
                  <span className="fs-meta">{r.dir ? 'folder' : fsBytes(r.size)}<small>{fsDate(r.mtime)}</small></span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </>)}
    </div>
  );
};

window.FmServerSearch = FmServerSearch;
