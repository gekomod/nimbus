// ===== Szybkie akcje na pulpicie (Przegląd serwera) =====
// Kafelki z najczęstszymi czynnościami. Akcje ryzykowne (restart, wyłączenie) pytają
// o potwierdzenie. Wynik pokazuje się pod kafelkiem i jest ogłaszany czytnikom ekranu.

const QA_MAX = 12;
async function qaCall(path, body) {
  const r = await fetch('/api/quick-actions' + path, body === undefined ? { credentials: 'include' }
    : { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok || j.error) { const e = new Error(j.error || 'HTTP ' + r.status); e.status = r.status; throw e; }
  return j;
}

const QaEditor = ({ catalog, pinned, onClose, onSaved }) => {
  const Modal = window.Modal;
  const [sel, setSel] = React.useState(pinned.filter(id => catalog.some(a => a.id === id)));
  const [busy, setBusy] = React.useState(false);
  const byId = Object.fromEntries(catalog.map(a => [a.id, a]));
  const groups = [...new Set(catalog.map(a => a.group))];
  const toggle = id => setSel(s => s.includes(id) ? s.filter(x => x !== id) : s.length >= QA_MAX ? s : [...s, id]);
  const move = (i, d) => setSel(s => { const n = [...s]; [n[i], n[i + d]] = [n[i + d], n[i]]; return n; });
  const save = async () => {
    setBusy(true);
    try { await qaCall('/pin', { pinned: sel }); onSaved(); } catch (e) { window.toast?.error(e.message); } finally { setBusy(false); }
  };
  return (
    <Modal title="Dostosuj szybkie akcje" onClose={onClose} width={640}
      footer={<><span className="qa-count">{sel.length} z {QA_MAX}</span><button className="btn" onClick={onClose}>Anuluj</button><button className="btn primary" disabled={busy} onClick={save}>{busy ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
      <div className="qa-edit">
        <section>
          <h3>Na pulpicie, w tej kolejności</h3>
          {sel.length === 0 && <p className="qa-hint">Nic nie wybrano — zaznacz akcje poniżej.</p>}
          <ol>{sel.map((id, i) => (
            <li key={id}>
              <span>{byId[id]?.label}</span>
              <button className="btn sm ghost" disabled={i === 0} aria-label={'Wyżej: ' + byId[id]?.label} onClick={() => move(i, -1)}>↑</button>
              <button className="btn sm ghost" disabled={i === sel.length - 1} aria-label={'Niżej: ' + byId[id]?.label} onClick={() => move(i, 1)}>↓</button>
              <button className="btn sm ghost" aria-label={'Usuń z pulpitu: ' + byId[id]?.label} onClick={() => toggle(id)}>×</button>
            </li>))}
          </ol>
        </section>
        {groups.map(g => (
          <section key={g}>
            <h3>{g}</h3>
            {catalog.filter(a => a.group === g).map(a => (
              <label key={a.id} className="qa-opt">
                <input type="checkbox" checked={sel.includes(a.id)} disabled={!sel.includes(a.id) && sel.length >= QA_MAX} onChange={() => toggle(a.id)} />
                <span>{a.label}{a.confirm && <small> · z potwierdzeniem</small>}</span>
              </label>
            ))}
          </section>
        ))}
      </div>
    </Modal>
  );
};

const QuickActions = () => {
  const [d, setD] = React.useState(null);
  const [hidden, setHidden] = React.useState(false);
  const [busy, setBusy] = React.useState({});
  const [res, setRes] = React.useState({}); // id → {ok, text}
  const [edit, setEdit] = React.useState(false);
  const [dlg, confirm] = window.useConfirm();
  const timers = React.useRef({});

  const load = React.useCallback(async () => {
    try { setD(await qaCall('')); } catch (e) { if (e.status === 403 || e.status === 401) setHidden(true); }
  }, []);
  React.useEffect(() => { load(); const t = setInterval(load, 30000); return () => { clearInterval(t); Object.values(timers.current).forEach(clearTimeout); }; }, [load]);

  if (hidden || !d) return null;
  const byId = Object.fromEntries((d.catalog || []).map(a => [a.id, a]));
  const tiles = (d.pinned || []).map(id => byId[id]).filter(Boolean);

  const run = async a => {
    if (a.confirm && !(await confirm(a.label + '?', a.confirm, true, 'Tak, wykonaj'))) return;
    clearTimeout(timers.current[a.id]);
    setBusy(b => ({ ...b, [a.id]: true }));
    setRes(r => { const n = { ...r }; delete n[a.id]; return n; });
    let out;
    try { const j = await qaCall('/run', { id: a.id }); out = { ok: true, text: j.message }; }
    catch (e) { out = { ok: false, text: e.message }; }
    setBusy(b => { const n = { ...b }; delete n[a.id]; return n; });
    setRes(r => ({ ...r, [a.id]: out }));
    timers.current[a.id] = setTimeout(() => setRes(r => { const n = { ...r }; delete n[a.id]; return n; }), out.ok ? 8000 : 15000);
    load();
  };

  return (
    <section className="nd-panel qa-panel">
      {dlg}
      <div className="nd-panel-head">
        <h2><window.Icon name="bolt" size={18} />Szybkie akcje</h2>
        <button className="btn ghost sm" onClick={() => setEdit(true)}>Dostosuj</button>
      </div>
      {tiles.length === 0
        ? <p className="nd-empty">Nie wybrano żadnych akcji. <button className="btn sm" onClick={() => setEdit(true)}>Wybierz akcje</button></p>
        : <div className="qa-grid">
            {tiles.map(a => {
              const r = res[a.id];
              const running = busy[a.id];
              return (
                <div key={a.id} className="qa-cell">
                  <button className={'qa-tile' + (a.confirm ? ' risky' : '')} disabled={running} onClick={() => run(a)}>
                    <span className="qa-ico"><window.Icon name={a.icon} size={20} /></span>
                    <span className="qa-txt">
                      <b>{a.label}</b>
                      <small>{running ? 'Wykonywanie…' : a.sub ? <><i className={'qa-dot ' + (a.tone || '')} aria-hidden="true" />{a.sub}</> : a.confirm ? 'z potwierdzeniem' : '\u00a0'}</small>
                    </span>
                  </button>
                  <div className="qa-res" role="status" aria-live="polite">{r && <span className={r.ok ? 'ok' : 'err'}>{r.ok ? '✓ ' : '✕ '}{r.text}</span>}</div>
                </div>
              );
            })}
          </div>}
      {edit && <QaEditor catalog={d.catalog || []} pinned={d.pinned || []} onClose={() => setEdit(false)} onSaved={() => { setEdit(false); load(); }} />}
    </section>
  );
};

window.QuickActions = QuickActions;
