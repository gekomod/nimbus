// ===== Tygodniowy raport o stanie serwera =====

const WR_DAYS = ['poniedziałek', 'wtorek', 'środa', 'czwartek', 'piątek', 'sobota', 'niedziela'];
const WR_DAYS_ACC = ['w poniedziałek', 'we wtorek', 'w środę', 'w czwartek', 'w piątek', 'w sobotę', 'w niedzielę'];
const WR_COLOR = { ok: 'var(--ok)', info: 'var(--fg-dim)', warn: 'var(--warn)', crit: 'var(--err)', sleep: 'var(--fg-dim)' };
const WR_ICON = { ok: '✅', info: 'ℹ️', warn: '⚠️', crit: '🔴', sleep: '💤' };
const wrSel = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '5px 8px', color: 'var(--fg)', fontSize: 'var(--fs-sm)' };

const wrJSON = async (url, opts) => {
  const r = await fetch(url, { credentials: 'include', ...opts });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
  return d;
};

const WeeklyReport = () => {
  const [info, setInfo] = React.useState(null);
  const [cfg, setCfg] = React.useState(null);
  const [dirty, setDirty] = React.useState(false);
  const [preview, setPreview] = React.useState(null);
  const [loadingPrev, setLoadingPrev] = React.useState(false);
  const [busy, setBusy] = React.useState('');
  const [error, setError] = React.useState('');

  const load = React.useCallback(async () => {
    try { const d = await wrJSON('/api/weekly-report'); setInfo(d); setCfg(c => c || d.config); }
    catch (e) { setError(e.message); }
  }, []);
  const loadPreview = React.useCallback(async () => {
    setLoadingPrev(true);
    try { setPreview(await wrJSON('/api/weekly-report/preview')); }
    catch (e) { setError(e.message); }
    finally { setLoadingPrev(false); }
  }, []);
  React.useEffect(() => { load(); loadPreview(); }, [load, loadPreview]);

  const up = p => { setCfg(c => ({ ...c, ...p })); setDirty(true); };
  const save = async () => {
    setBusy('save'); setError('');
    try { await wrJSON('/api/weekly-report', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(cfg) }); setDirty(false); window.toast?.success('Zapisano'); load(); }
    catch (e) { setError(e.message); }
    finally { setBusy(''); }
  };
  const sendNow = async () => {
    setBusy('send'); setError('');
    try {
      const d = await wrJSON('/api/weekly-report/send', { method: 'POST' });
      if (d.failed) window.toast?.error(`Wysłano ${d.sent}, nie udało się ${d.failed} — sprawdź kanały w Powiadomieniach`);
      else window.toast?.success('Raport wysłany');
      load();
    } catch (e) { setError(e.message); }
    finally { setBusy(''); }
  };

  if (!info || !cfg) return error ? <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div></div> : <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  const lastSent = info.last_sent && !info.last_sent.startsWith('0001') ? new Date(info.last_sent).toLocaleString('pl-PL', { dateStyle: 'medium', timeStyle: 'short' }) : null;

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Raport tygodniowy</div>
            <div className="card-sub">Raz w tygodniu podsumowanie stanu serwera: dyski i SMART, pule, miejsce, kopie zapasowe, migawki, kontenery, aktualizacje. Na górze to, co wymaga uwagi. Wysyłany wszystkimi włączonymi kanałami powiadomień.</div></div>
          <div className="card-actions"><div className={'toggle' + (cfg.enabled ? ' on' : '')} role="switch" aria-checked={cfg.enabled} aria-label="Raport tygodniowy" tabIndex={0}
            onClick={() => up({ enabled: !cfg.enabled })} onKeyDown={e => { if (e.key === ' ' || e.key === 'Enter') { e.preventDefault(); up({ enabled: !cfg.enabled }); } }} /></div>
        </div>
        <div className="card-body col" style={{ gap: 12 }}>
          <div className="row" style={{ gap: 14, flexWrap: 'wrap', alignItems: 'center', opacity: cfg.enabled ? 1 : .55 }}>
            <label className="row" style={{ gap: 6, alignItems: 'center', fontSize: 'var(--fs-sm)' }}>W każdy
              <select style={wrSel} value={cfg.weekday} disabled={!cfg.enabled} onChange={e => up({ weekday: Number(e.target.value) })}>
                {WR_DAYS.map((d, i) => <option key={i} value={i}>{d}</option>)}
              </select></label>
            <label className="row" style={{ gap: 6, alignItems: 'center', fontSize: 'var(--fs-sm)' }}>o godz.
              <input type="time" style={wrSel} value={cfg.time} disabled={!cfg.enabled} onChange={e => up({ time: e.target.value })} /></label>
            <label className="row" style={{ gap: 6, alignItems: 'center', fontSize: 'var(--fs-sm)', cursor: 'pointer' }}>
              <input type="checkbox" checked={cfg.only_issues} disabled={!cfg.enabled} onChange={e => up({ only_issues: e.target.checked })} />
              wysyłaj tylko, gdy coś wymaga uwagi</label>
          </div>
          {info.channels === 0
            ? <div style={{ fontSize: 'var(--fs-sm)', color: 'var(--warn)' }}>Nie ma włączonego kanału powiadomień — raport nie ma dokąd trafić. Dodaj kanał (e-mail, Telegram, Discord…) w ekranie <a href="#notif">Powiadomienia</a>.</div>
            : <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>
                {cfg.enabled ? `Następny raport: ${WR_DAYS_ACC[cfg.weekday]} o ${cfg.time}` : 'Raport wyłączony'} · kanały: {info.channels}
                {lastSent && <> · ostatnio: {lastSent}{info.last_result ? ` — ${info.last_result}` : ''}</>}
              </div>}
          {error && <div role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{error}</div>}
          <div className="row" style={{ gap: 8, justifyContent: 'flex-end' }}>
            <button className="btn" disabled={!!busy || info.channels === 0} onClick={sendNow}>{busy === 'send' ? 'Wysyłanie…' : 'Wyślij teraz'}</button>
            <button className="btn primary" disabled={!dirty || !!busy} onClick={save}>{busy === 'save' ? 'Zapisywanie…' : 'Zapisz'}</button>
          </div>
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Podgląd — stan na teraz</div>
            <div className="card-sub">Tak wygląda raport, gdyby został wysłany teraz. Uśpione dyski nie są budzone do odczytu SMART.</div></div>
          <div className="card-actions"><button className="btn sm" disabled={loadingPrev} onClick={loadPreview}>{loadingPrev ? 'Sprawdzanie…' : 'Odśwież'}</button></div>
        </div>
        <div className="card-body col" style={{ gap: 14 }}>
          {!preview ? <div className="dim">Sprawdzanie stanu serwera…</div> : <>
            <div style={{ padding: '10px 12px', borderRadius: 8, background: preview.issues.length ? 'color-mix(in srgb, var(--warn) 10%, transparent)' : 'color-mix(in srgb, var(--ok) 10%, transparent)', border: '1px solid ' + (preview.issues.length ? 'var(--warn)' : 'var(--ok)') }}>
              {preview.issues.length === 0
                ? <div style={{ fontWeight: 500 }}>✅ Wszystko w porządku — nic nie wymaga uwagi.</div>
                : <><div style={{ fontWeight: 500, marginBottom: 6 }}>Wymaga uwagi ({preview.issues.length})</div>
                    <ul style={{ margin: 0, paddingLeft: 0, listStyle: 'none' }}>
                      {preview.issues.map((i, k) => <li key={k} style={{ fontSize: 'var(--fs-sm)', color: WR_COLOR[i.level], padding: '2px 0' }}>{WR_ICON[i.level]} {i.text}</li>)}
                    </ul></>}
            </div>
            {preview.sections.filter(s => s.items && s.items.length).map(s => (
              <div key={s.title}>
                <div style={{ fontWeight: 600, fontSize: 'var(--fs-sm)', marginBottom: 4 }}>{s.icon} {s.title}</div>
                <ul style={{ margin: 0, paddingLeft: 0, listStyle: 'none' }}>
                  {s.items.map((i, k) => <li key={k} style={{ fontSize: 'var(--fs-sm)', padding: '3px 0', borderBottom: '1px solid var(--line)', color: i.level === 'ok' || i.level === 'info' || i.level === 'sleep' ? 'var(--fg)' : WR_COLOR[i.level] }}>
                    <span aria-hidden="true">{WR_ICON[i.level]}</span> {i.text}</li>)}
                </ul>
              </div>
            ))}
          </>}
        </div>
      </div>
    </div>
  );
};

window.WeeklyReport = WeeklyReport;
