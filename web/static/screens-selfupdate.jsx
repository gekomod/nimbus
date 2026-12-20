// ===== Aktualizacja panelu z poziomu panelu =====

const suInput = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '6px 9px', color: 'var(--fg)', fontSize: 'var(--fs-sm)', fontFamily: 'var(--font-mono)' };
const SU_STAGES = [['fetch', 'Pobieranie zmian'], ['backup', 'Kopia obecnej wersji'], ['pull', 'Nowe źródła'], ['build', 'Kompilacja i instalacja'], ['verify', 'Sprawdzenie działania']];
const suDate = s => {
  if (!s || s.startsWith('0001')) return '';
  const d = new Date(s);
  return d.toLocaleDateString('pl-PL', { day: 'numeric', month: 'short', year: d.getFullYear() === new Date().getFullYear() ? undefined : 'numeric' }) + ' ' + d.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' });
};
const suPlural = n => n === 1 ? 'zmiana' : (n % 10 >= 2 && n % 10 <= 4 && (n % 100 < 10 || n % 100 >= 20)) ? 'zmiany' : 'zmian';

const SelfUpdate = () => {
  const [d, setD] = React.useState(null);
  const [error, setError] = React.useState('');
  const [busy, setBusy] = React.useState('');
  const [path, setPath] = React.useState('');
  const [showLog, setShowLog] = React.useState(false);
  const [waitingRestart, setWaitingRestart] = React.useState(false);
  const [confirmEl, confirm] = window.useConfirm();

  const load = React.useCallback(async () => {
    try {
      const r = await fetch('/api/self-update', { credentials: 'include' });
      const j = await r.json();
      if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
      setD(j); setError(''); setWaitingRestart(false);
    } catch (e) {
      // w trakcie instalacji panel jest przez chwilę wyłączony — to normalne
      if (d && (d.running || d.state?.status === 'running')) setWaitingRestart(true); else setError(e.message);
    }
  }, [d]);
  React.useEffect(() => { load(); }, []);
  const running = d && (d.running || d.state?.status === 'running');
  React.useEffect(() => {
    if (!running && !waitingRestart) return;
    const t = setInterval(load, 3000);
    return () => clearInterval(t);
  }, [running, waitingRestart, load]);
  // po udanej aktualizacji przeładuj stronę, żeby wczytać nowy interfejs
  const prevStatus = React.useRef(null);
  React.useEffect(() => {
    const s = d?.state?.status;
    if (prevStatus.current === 'running' && s === 'ok') {
      window.toast?.success('Panel zaktualizowany — wczytuję nową wersję');
      setTimeout(() => location.reload(), 1500);
    }
    prevStatus.current = s;
  }, [d?.state?.status]);

  const post = async (action, body, label) => {
    setBusy(action);
    try {
      const r = await fetch('/api/self-update/' + action, { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body || {}) });
      const j = await r.json();
      if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
      if (label) window.toast?.success(label);
      return j;
    } catch (e) { window.toast?.error(e.message); return null; }
    finally { setBusy(''); }
  };
  const check = async () => {
    const j = await post('check');
    if (j) { setD(x => ({ ...x, info: j.info })); if (!j.info.git_error) window.toast?.info(j.info.behind ? `Dostępne: ${j.info.behind} ${suPlural(j.info.behind)}` : 'Masz najnowszą wersję'); }
  };
  const start = async () => {
    const n = d.info.behind;
    const ok = await confirm('Zaktualizować panel?',
      `Zostanie wczytanych ${n} ${suPlural(n)} z GitHuba, a panel skompiluje się i uruchomi ponownie (zwykle 2–5 minut, w tym czasie panel będzie przez chwilę niedostępny). Jeśli nowa wersja się nie uruchomi, wróci poprzednia.`,
      false, 'Aktualizuj');
    if (!ok) return;
    const j = await post('start', null, 'Aktualizacja rozpoczęta');
    if (j) { prevStatus.current = 'running'; load(); }
  };
  const saveSource = async () => {
    if (await post('source', { path }, 'Zapisano katalog ze źródłami')) { setPath(''); load(); }
  };
  const toggleAuto = async v => {
    if (await post('settings', { auto_check: v })) setD(x => ({ ...x, settings: { ...x.settings, auto_check: v } }));
  };

  if (error) return <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>Nie udało się wczytać: {error}</div></div>;
  if (!d) return <div className="card"><div className="card-body" style={{ color: 'var(--fg-dim)' }}>Wczytywanie…</div></div>;

  const info = d.info, st = d.state;
  const stageIdx = st ? SU_STAGES.findIndex(([k]) => k === st.stage) : -1;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      {confirmEl}

      {(running || waitingRestart) && (
        <div className="card">
          <div className="card-head"><div><div className="card-title">Trwa aktualizacja panelu</div>
            <div className="card-sub">{waitingRestart ? 'Panel uruchamia się ponownie — strona odświeży się sama.' : (st?.message || 'Uruchamianie…')}</div></div></div>
          <div className="card-body">
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
              {SU_STAGES.map(([k, label], i) => {
                const done = waitingRestart ? i < 4 : i < stageIdx, cur = waitingRestart ? i === 3 : i === stageIdx;
                return <span key={k} className={'badge' + (done ? ' ok' : '')} style={cur ? { background: 'var(--accent)', color: '#fff' } : (done ? {} : { opacity: .55 })}>{done ? '✓ ' : cur ? '● ' : ''}{label}</span>;
              })}
              {st?.stage === 'rollback' && <span className="badge err">↩ Przywracanie poprzedniej wersji</span>}
            </div>
            <div style={{ fontSize: 'var(--fs-sm)', color: 'var(--fg-dim)', marginTop: 10 }}>{st?.from && st?.to ? `${st.from} → ${st.to}` : ''} Możesz zamknąć tę kartę — aktualizacja działa na serwerze niezależnie od przeglądarki.</div>
          </div>
        </div>
      )}

      {!running && !waitingRestart && st && st.status !== 'running' && (
        <div className="card">
          <div className="card-head">
            <div>
              <div className="card-title">Ostatnia aktualizacja: {{ ok: 'udana', rolled_back: 'wycofana', failed: 'nieudana' }[st.status] || st.status}</div>
              <div className="card-sub">{suDate(st.finished || st.started)}{st.from && st.to ? ` · ${st.from} → ${st.to}` : ''}</div>
            </div>
            <div className="card-actions">
              <span className={'badge ' + (st.status === 'ok' ? 'ok' : 'err')}>{st.status === 'ok' ? 'OK' : st.status === 'rolled_back' ? 'przywrócono poprzednią' : 'błąd'}</span>
              {d.log && <button className="btn sm" onClick={() => setShowLog(v => !v)}>{showLog ? 'Ukryj dziennik' : 'Pokaż dziennik'}</button>}
            </div>
          </div>
          {st.status !== 'ok' && <div className="card-body" style={{ fontSize: 'var(--fs-sm)' }}>{st.message}</div>}
          {showLog && d.log && <pre style={{ margin: 0, padding: '10px 14px', maxHeight: 320, overflow: 'auto', fontSize: 11, background: 'var(--bg-2)', borderTop: '1px solid var(--line)', whiteSpace: 'pre-wrap' }}>{d.log}</pre>}
        </div>
      )}

      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">Wersja panelu</div>
            <div className="card-sub">Nowe wersje pochodzą z GitHuba (repozytorium, z którego zainstalowano panel).</div>
          </div>
          <div className="card-actions">
            {d.source_dir && <button className="btn sm" disabled={!!busy || running} onClick={check}>{busy === 'check' ? 'Sprawdzanie…' : 'Sprawdź teraz'}</button>}
            {info && info.behind > 0 && !info.git_error && <button className="btn sm primary" disabled={!!busy || running || !d.systemd_run || info.dirty.length > 0 || info.ahead > 0} onClick={start}>Aktualizuj ({info.behind})</button>}
          </div>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          {!d.source_dir && (
            <div>
              <div style={{ marginBottom: 8 }}>Nie znalazłem katalogu, z którego zainstalowano panel (sklonowanego repozytorium). Podaj go — kolejne aktualizacje instalatora zapamiętają go same.</div>
              <div style={{ display: 'flex', gap: 8 }}>
                <input style={{ ...suInput, flex: 1 }} placeholder="/root/nimbus" value={path} onChange={e => setPath(e.target.value)} aria-label="Katalog ze źródłami" />
                <button className="btn sm primary" disabled={!path.trim() || !!busy} onClick={saveSource}>Zapisz</button>
              </div>
            </div>
          )}
          {d.source_dir && info && (<>
            <table className="table" style={{ fontSize: 'var(--fs-sm)' }}><tbody>
              <tr><td style={{ width: 180, color: 'var(--fg-dim)' }}>Zainstalowana</td><td>{info.current ? <><code>{info.current.hash}</code> {info.current.subject} <span style={{ color: 'var(--fg-dim)' }}>· {suDate(info.current.date)}</span></> : '—'}{d.version && d.version !== 'dev' ? <span style={{ color: 'var(--fg-dim)' }}> · {d.version}</span> : ''}</td></tr>
              <tr><td style={{ color: 'var(--fg-dim)' }}>Na GitHubie ({info.branch})</td><td>{info.remote ? <><code>{info.remote.hash}</code> {info.remote.subject} <span style={{ color: 'var(--fg-dim)' }}>· {suDate(info.remote.date)}</span></> : '—'}</td></tr>
              <tr><td style={{ color: 'var(--fg-dim)' }}>Źródła</td><td><code>{d.source_dir}</code></td></tr>
            </tbody></table>
            {info.git_error && <div style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{info.git_error}</div>}
            {!info.git_error && info.behind === 0 && info.ahead === 0 && <div><span className="badge ok">✓ Masz najnowszą wersję</span> <span style={{ fontSize: 'var(--fs-sm)', color: 'var(--fg-dim)' }}>{d.settings?.last_check && !d.settings.last_check.startsWith('0001') ? `sprawdzono ${suDate(d.settings.last_check)}` : 'kliknij „Sprawdź teraz”, żeby pobrać informacje z GitHuba'}</span></div>}
            {info.dirty.length > 0 && <div style={{ color: 'var(--warn, #b7791f)', fontSize: 'var(--fs-sm)' }}>W źródłach są lokalne zmiany ({info.dirty.length} plików) — aktualizacja z panelu jest wyłączona, żeby ich nie nadpisać. Zatwierdź je albo cofnij: <code>git -C {d.source_dir} stash</code></div>}
            {info.ahead > 0 && <div style={{ color: 'var(--warn, #b7791f)', fontSize: 'var(--fs-sm)' }}>Źródła mają {info.ahead} lokalnych commitów, których nie ma na GitHubie — aktualizuj ręcznie.</div>}
            {!d.systemd_run && <div style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>Brak systemd-run — aktualizacja z panelu niedostępna; użyj <code>sudo bash update.sh</code>.</div>}
            {info.commits.length > 0 && (
              <div>
                <div style={{ fontWeight: 600, margin: '4px 0 6px' }}>Co nowego ({info.behind} {suPlural(info.behind)})</div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 4, maxHeight: 280, overflow: 'auto' }}>
                  {info.commits.map(c => (
                    <div key={c.hash} style={{ display: 'flex', gap: 10, fontSize: 'var(--fs-sm)' }}>
                      <code style={{ color: 'var(--fg-dim)' }}>{c.hash}</code><span style={{ flex: 1 }}>{c.subject}</span><span style={{ color: 'var(--fg-dim)', whiteSpace: 'nowrap' }}>{suDate(c.date)}</span>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </>)}
          {d.source_dir && !info && <div style={{ color: 'var(--fg-dim)' }}>{running || waitingRestart ? 'Informacje o wersji pojawią się po zakończeniu aktualizacji.' : 'Wczytywanie informacji o wersji…'}</div>}
        </div>
      </div>

      <div className="card">
        <div className="card-head"><div><div className="card-title">Ustawienia</div></div></div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 8, fontSize: 'var(--fs-sm)' }}>
          <label style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
            <input type="checkbox" checked={!!d.settings?.auto_check} disabled={!!busy} onChange={e => toggleAuto(e.target.checked)} />
            Sprawdzaj raz dziennie i powiadamiaj o nowej wersji (panel nie aktualizuje się sam)
          </label>
          <div style={{ color: 'var(--fg-dim)' }}>
            Jak to działa: przed aktualizacją panel robi kopię obecnych plików, potem wczytuje nowe źródła, kompiluje je i uruchamia.
            Jeśli kompilacja się nie uda albo nowa wersja nie wstanie w ciągu minuty, wraca poprzednia wersja i dostaniesz powiadomienie.
            Konfiguracja i dane nie są ruszane (instalator i tak robi ich kopię w /var/backups).
          </div>
        </div>
      </div>
    </div>
  );
};

window.SelfUpdate = SelfUpdate;
