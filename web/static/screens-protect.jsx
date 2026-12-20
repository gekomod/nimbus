// ===== Ochrona danych: kopie zapasowe (restic) i automatyczne snapshoty ZFS =====

const Icon = window.Icon;

const dpFetch = async (url, opts = {}) => {
  const r = await fetch(url, { credentials: 'include', ...opts,
    headers: opts.body ? { 'Content-Type': 'application/json' } : undefined });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.error) throw new Error(d.error || `HTTP ${r.status}`);
  return d;
};
const dpPost = (url, body) => dpFetch(url, { method: 'POST', body: JSON.stringify(body || {}) });

const dpInput = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '6px 10px',
  color: 'var(--fg)', fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-sm)', outline: 'none', width: '100%' };

const DpField = ({ label, hint, children, style }) => (
  <label style={{ display: 'block', marginBottom: 12, ...style }}>
    <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginBottom: 4 }}>{label}</div>
    {children}
    {hint && <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginTop: 4 }}>{hint}</div>}
  </label>
);

const DpNote = ({ kind = 'info', children }) => (
  <div role={kind === 'err' ? 'alert' : 'status'} style={{ padding: '10px 12px', borderRadius: 6, fontSize: 'var(--fs-sm)', marginBottom: 12,
    border: `1px solid ${kind === 'err' ? 'var(--err)' : kind === 'warn' ? 'var(--warn)' : 'var(--line)'}`,
    background: kind === 'err' ? 'color-mix(in oklch, var(--err) 8%, var(--bg-2))' : kind === 'warn' ? 'color-mix(in oklch, var(--warn) 8%, var(--bg-2))' : 'var(--bg-2)' }}>{children}</div>
);

const dpBytes = b => {
  if (b == null) return '—';
  const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; let v = b;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return (i === 0 ? v : v.toFixed(v >= 10 ? 0 : 1)) + ' ' + u[i];
};
const dpWhen = iso => {
  if (!iso || iso.startsWith('0001')) return '—';
  const d = new Date(iso);
  return d.toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
};
const WEEKDAYS = ['poniedziałek', 'wtorek', 'środa', 'czwartek', 'piątek', 'sobota', 'niedziela'];
const WEEKDAYS_ACC = ['w każdy poniedziałek', 'w każdy wtorek', 'w każdą środę', 'w każdy czwartek', 'w każdy piątek', 'w każdą sobotę', 'w każdą niedzielę'];
const DEST_TYPES = {
  local: { label: 'Dysk lokalny / USB', short: 'dysk' },
  sftp:  { label: 'Inny serwer (SFTP)', short: 'SFTP' },
  s3:    { label: 'S3 (Backblaze, Wasabi, MinIO, AWS)', short: 'S3' },
  b2:    { label: 'Backblaze B2', short: 'B2' },
};

const destText = j => j.dest_type === 'local' ? j.dest_path
  : j.dest_type === 'sftp' ? `${j.user}@${j.host}:${j.dest_path}`
  : j.dest_type === 's3' ? `s3://${j.bucket}/${j.dest_path || ''}` : `b2://${j.bucket}/${j.dest_path || ''}`;
const scheduleText = j => j.schedule === 'manual' ? 'tylko ręcznie'
  : j.schedule === 'daily' ? `codziennie o ${j.time}` : `${WEEKDAYS_ACC[j.weekday]} o ${j.time}`;
const genPassword = () => {
  const a = new Uint8Array(18); crypto.getRandomValues(a);
  return btoa(String.fromCharCode(...a)).replace(/[+/=]/g, '').slice(0, 24);
};

// ── Formularz zadania ────────────────────────────────────────────────────────

const BackupJobForm = ({ job, sshKey, onClose, onSaved }) => {
  const Modal = window.Modal;
  const isNew = !job.id;
  const [f, setF] = React.useState(() => ({
    ...job, sourcesText: (job.sources || []).join('\n'), excludesText: (job.excludes || []).join('\n'),
    password: '', secret_key: '', port: job.port || 22,
  }));
  const [key, setKey] = React.useState(sshKey);
  const [showPw, setShowPw] = React.useState(isNew);
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState('');
  const up = p => setF(x => ({ ...x, ...p }));

  const genKey = async () => {
    try { const d = await dpPost('/api/backup/sshkey'); setKey(d.public_key); } catch (e) { setErr(e.message); }
  };
  const save = async () => {
    setBusy(true); setErr('');
    try {
      const body = { ...f, sources: f.sourcesText.split('\n'), excludes: f.excludesText.split('\n'),
        port: Number(f.port) || 22, weekday: Number(f.weekday), keep_daily: Number(f.keep_daily), keep_weekly: Number(f.keep_weekly), keep_monthly: Number(f.keep_monthly) };
      delete body.sourcesText; delete body.excludesText;
      await dpPost('/api/backup/jobs', body);
      window.toast?.success(isNew ? 'Zadanie kopii utworzone' : 'Zadanie zapisane');
      onSaved();
    } catch (e) { setErr(e.message); }
    finally { setBusy(false); }
  };
  const pwOk = (!isNew && !f.password) || [...f.password].length >= 8;
  const canSave = f.name && f.sourcesText.trim() && pwOk && (f.dest_type !== 'sftp' || key);

  return (
    <Modal title={isNew ? 'Nowa kopia zapasowa' : 'Edytuj: ' + job.name} onClose={() => !busy && onClose()} width={640}
      footer={<><button className="btn" disabled={busy} onClick={onClose}>Anuluj</button>
        <button className="btn primary" disabled={busy || !canSave} onClick={save}>{busy ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
      <DpField label="Nazwa"><input style={dpInput} value={f.name} onChange={e => up({ name: e.target.value })} placeholder="Zdjęcia → dysk USB" /></DpField>
      <DpField label="Foldery do kopii (jeden na linię)" hint="Pełne ścieżki, np. /tank/zdjecia. Podfoldery wchodzą w kopię.">
        <textarea style={{ ...dpInput, minHeight: 64, resize: 'vertical' }} value={f.sourcesText} onChange={e => up({ sourcesText: e.target.value })} placeholder="/tank/zdjecia&#10;/tank/dokumenty" />
      </DpField>
      <DpField label="Pomiń (opcjonalnie, jeden wzorzec na linię)" hint="np. *.tmp, node_modules, /tank/zdjecia/cache">
        <textarea style={{ ...dpInput, minHeight: 40, resize: 'vertical' }} value={f.excludesText} onChange={e => up({ excludesText: e.target.value })} />
      </DpField>

      <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginBottom: 6 }}>Dokąd kopiować</div>
      <div className="segmented" role="radiogroup" aria-label="Cel kopii" style={{ marginBottom: 12, flexWrap: 'wrap' }}>
        {Object.entries(DEST_TYPES).map(([id, d]) => (
          <button key={id} type="button" role="radio" aria-checked={f.dest_type === id} className={f.dest_type === id ? 'active' : ''} onClick={() => up({ dest_type: id })}>{d.label}</button>
        ))}
      </div>
      {f.dest_type === 'local' && (
        <DpField label="Folder docelowy" hint="Np. podłączony dysk USB: /media/usb/kopie. Nie może leżeć w kopiowanym folderze.">
          <input style={dpInput} value={f.dest_path} onChange={e => up({ dest_path: e.target.value })} placeholder="/media/usb/kopie-nimbus" />
        </DpField>
      )}
      {f.dest_type === 'sftp' && (<>
        <div className="grid" style={{ gridTemplateColumns: '2fr 1fr 90px', gap: 10 }}>
          <DpField label="Serwer"><input style={dpInput} value={f.host} onChange={e => up({ host: e.target.value })} placeholder="nas-rodzice.lan" /></DpField>
          <DpField label="Użytkownik"><input style={dpInput} value={f.user} onChange={e => up({ user: e.target.value })} placeholder="kopia" /></DpField>
          <DpField label="Port"><input style={dpInput} type="number" value={f.port} onChange={e => up({ port: e.target.value })} /></DpField>
        </div>
        <DpField label="Folder na serwerze"><input style={dpInput} value={f.dest_path} onChange={e => up({ dest_path: e.target.value })} placeholder="/srv/kopie/nimbus" /></DpField>
        {key ? (
          <DpNote>Dopisz ten klucz do <span className="mono">~/.ssh/authorized_keys</span> użytkownika <b>{f.user || '…'}</b> na serwerze docelowym:
            <div className="mono" style={{ fontSize: 'var(--fs-xs)', wordBreak: 'break-all', marginTop: 6, userSelect: 'all' }}>{key}</div>
            <button className="btn sm" style={{ marginTop: 6 }} onClick={() => navigator.clipboard?.writeText(key).then(() => window.toast?.success('Skopiowano klucz'))}>Kopiuj klucz</button>
          </DpNote>
        ) : (
          <DpNote kind="warn">Kopia przez SFTP loguje się kluczem SSH (bez hasła). <button className="btn sm" onClick={genKey}>Wygeneruj klucz</button></DpNote>
        )}
      </>)}
      {(f.dest_type === 's3' || f.dest_type === 'b2') && (<>
        {f.dest_type === 's3' && <DpField label="Adres S3 (endpoint)" hint="Backblaze: s3.<region>.backblazeb2.com · Wasabi: s3.wasabisys.com · puste = AWS">
          <input style={dpInput} value={f.endpoint} onChange={e => up({ endpoint: e.target.value })} placeholder="s3.eu-central-003.backblazeb2.com" /></DpField>}
        <div className="grid" style={{ gridTemplateColumns: '1fr 1fr', gap: 10 }}>
          <DpField label="Kubełek (bucket)"><input style={dpInput} value={f.bucket} onChange={e => up({ bucket: e.target.value })} placeholder="moje-kopie" /></DpField>
          <DpField label="Folder w kubełku (opcjonalnie)"><input style={dpInput} value={f.dest_path} onChange={e => up({ dest_path: e.target.value })} placeholder="nimbus" /></DpField>
          <DpField label={f.dest_type === 'b2' ? 'keyID' : 'Access key'}><input style={dpInput} value={f.access_key} onChange={e => up({ access_key: e.target.value })} autoComplete="off" /></DpField>
          <DpField label={f.dest_type === 'b2' ? 'applicationKey' : 'Secret key'} hint={job.has_secret_key && f.dest_type === job.dest_type ? 'Puste = bez zmian' : undefined}>
            <input style={dpInput} type="password" value={f.secret_key} onChange={e => up({ secret_key: e.target.value })} autoComplete="new-password" /></DpField>
        </div>
      </>)}

      <DpField label="Hasło szyfrowania kopii" hint={isNew ? undefined : 'Puste = bez zmian. Nowe hasło albo nowy cel = nowe, puste repozytorium.'}>
        <div className="row" style={{ gap: 8 }}>
          <input style={dpInput} type={showPw ? 'text' : 'password'} value={f.password} onChange={e => up({ password: e.target.value })} autoComplete="new-password" placeholder={isNew ? 'co najmniej 8 znaków' : '••••••••'} />
          <button className="btn sm" type="button" onClick={() => setShowPw(s => !s)}>{showPw ? 'Ukryj' : 'Pokaż'}</button>
          <button className="btn sm" type="button" onClick={() => { up({ password: genPassword() }); setShowPw(true); }}>Losuj</button>
        </div>
      </DpField>
      {f.password && <DpNote kind="warn">Zapisz to hasło poza serwerem (np. w menedżerze haseł). Bez niego kopii <b>nie da się odtworzyć</b> — także gdy serwer ulegnie awarii.</DpNote>}

      <div className="grid" style={{ gridTemplateColumns: '1fr 1fr 1fr', gap: 10 }}>
        <DpField label="Harmonogram">
          <select style={dpInput} value={f.schedule} onChange={e => up({ schedule: e.target.value })}>
            <option value="daily">Codziennie</option><option value="weekly">Co tydzień</option><option value="manual">Tylko ręcznie</option>
          </select>
        </DpField>
        {f.schedule === 'weekly' && <DpField label="Dzień"><select style={dpInput} value={f.weekday} onChange={e => up({ weekday: e.target.value })}>{WEEKDAYS.map((d, i) => <option key={d} value={i}>{d}</option>)}</select></DpField>}
        {f.schedule !== 'manual' && <DpField label="Godzina"><input style={dpInput} type="time" value={f.time} onChange={e => up({ time: e.target.value })} /></DpField>}
      </div>
      <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginBottom: 6 }}>Ile kopii zachować (0 = bez limitu tego rodzaju)</div>
      <div className="grid" style={{ gridTemplateColumns: '1fr 1fr 1fr', gap: 10 }}>
        <DpField label="dziennych"><input style={dpInput} type="number" min="0" value={f.keep_daily} onChange={e => up({ keep_daily: e.target.value })} /></DpField>
        <DpField label="tygodniowych"><input style={dpInput} type="number" min="0" value={f.keep_weekly} onChange={e => up({ keep_weekly: e.target.value })} /></DpField>
        <DpField label="miesięcznych"><input style={dpInput} type="number" min="0" value={f.keep_monthly} onChange={e => up({ keep_monthly: e.target.value })} /></DpField>
      </div>
      <label className="row" style={{ gap: 8, marginBottom: 6, cursor: 'pointer' }}><input type="checkbox" checked={f.enabled} onChange={e => up({ enabled: e.target.checked })} /> Zadanie włączone</label>
      <DpField label="Automatyczny test odtwarzania" hint="W nocy (4:00–6:00) panel odtwarza z najnowszej kopii kilkanaście losowych plików, najwyżej 1 GB, bez zapisu na dysk, i porównuje je z oryginałami. Przy kopii w chmurze to niewielki transfer pobierania.">
        <select style={dpInput} value={f.restore_test || 'weekly'} onChange={e => up({ restore_test: e.target.value })}>
          <option value="weekly">Co tydzień</option><option value="monthly">Co miesiąc</option><option value="off">Wyłączony</option>
        </select>
      </DpField>
      <label className="row" style={{ gap: 8, marginBottom: 12, cursor: 'pointer' }}><input type="checkbox" checked={f.notify} onChange={e => up({ notify: e.target.checked })} /> Powiadom, gdy kopia albo test odtwarzania się nie uda (kanały z modułu Powiadomienia)</label>
      {err && <DpNote kind="err">{err}</DpNote>}
    </Modal>
  );
};

// ── Test odtwarzania ─────────────────────────────────────────────────────────

const RT_RESULT = {
  same: ['ok', 'zgodny'], changed: ['', 'zmieniony'], gone: ['', 'usunięty'],
  differs: ['warn', 'różni się'], failed: ['err', 'BŁĄD'],
};
const rtWhen = j => j.restore_test === 'off' ? 'wyłączony' : j.restore_test === 'monthly' ? 'co miesiąc' : 'co tydzień';

const RestoreTestLine = ({ job, rt, hasBackup, disabled, onRun, onCancel, onDetails }) => {
  rt = rt || {};
  const running = rt.status === 'running';
  const badge = running ? ['warn', 'TRWA'] : rt.status === 'ok' ? ['ok', 'OK'] : rt.status === 'warn' ? ['warn', 'UWAGA'] : rt.status === 'error' ? ['err', 'BŁĄD'] : rt.status === 'cancelled' ? ['', 'PRZERWANY'] : null;
  const done = rt.finished && !rt.finished.startsWith('0001');
  return (
    <div className="row" style={{ gap: 8, marginTop: 8, padding: '8px 10px', borderRadius: 6, background: 'var(--bg-2)', flexWrap: 'wrap', alignItems: 'center', fontSize: 'var(--fs-sm)' }}>
      <span style={{ color: 'var(--fg-muted)' }}>Test odtwarzania ({rtWhen(job)}):</span>
      {badge && <span className={'badge ' + badge[0]}>{badge[1]}</span>}
      <span style={{ color: rt.status === 'error' ? 'var(--err)' : 'var(--fg)', flex: '1 1 260px', minWidth: 0 }}>
        {running ? <><span className="dot pulse" style={{ display: 'inline-block', marginRight: 6 }} />{rt.message}</>
          : rt.message || (hasBackup ? 'Jeszcze nie testowano — kopia nie była ani razu odtwarzana.' : 'Ruszy po pierwszej udanej kopii.')}
        {!running && done && <span className="dim"> · {dpWhen(rt.finished)}</span>}
        {!running && rt.status === 'error' && rt.last_ok && !rt.last_ok.startsWith('0001') && <span className="dim"> · ostatni udany: {dpWhen(rt.last_ok)}</span>}
      </span>
      <div className="row" style={{ gap: 6 }}>
        {(rt.files || []).length > 0 && !running && <button className="btn sm" onClick={onDetails}>Szczegóły</button>}
        {running
          ? <button className="btn sm" onClick={onCancel}>Przerwij test</button>
          : <button className="btn sm" disabled={disabled || !hasBackup} title={hasBackup ? '' : 'Najpierw musi się udać choć jedna kopia'} onClick={onRun}>Testuj odtwarzanie</button>}
      </div>
    </div>
  );
};

const RestoreTestDetails = ({ job, rt, onLog, onClose }) => {
  const Modal = window.Modal;
  rt = rt || {};
  return (
    <Modal title={'Test odtwarzania: ' + job.name} onClose={onClose} width={820}
      footer={<><button className="btn" onClick={onLog}>Log</button><button className="btn primary" onClick={onClose}>Zamknij</button></>}>
      <DpNote kind={rt.status === 'error' ? 'err' : rt.status === 'warn' ? 'warn' : 'info'}>
        {rt.message}
        <div className="dim" style={{ marginTop: 4, fontSize: 'var(--fs-xs)' }}>
          Kopia {rt.snapshot} z {dpWhen(rt.snapshot_time)} · w kopii {Number(rt.files_in_snapshot || 0).toLocaleString('pl-PL')} plików · test {dpWhen(rt.finished)} ({rt.trigger})
        </div>
      </DpNote>
      <div style={{ fontSize: 'var(--fs-sm)', color: 'var(--fg-muted)', marginBottom: 8 }}>
        Każdy plik został odszyfrowany i odtworzony z kopii, a jego rozmiar sprawdzony. „Zgodny” — treść identyczna z plikiem na serwerze (suma SHA-256). „Zmieniony” i „usunięty” — oryginał zmienił się albo zniknął od czasu kopii, więc nie ma z czym porównać; plik z kopii i tak odtworzył się poprawnie.
      </div>
      <div style={{ maxHeight: 380, overflow: 'auto' }}>
        <table className="table">
          <thead><tr><th>Plik</th><th style={{ textAlign: 'right' }}>Rozmiar</th><th>Wynik</th></tr></thead>
          <tbody>{(rt.files || []).map(f => (
            <tr key={f.path}>
              <td className="mono" style={{ fontSize: 'var(--fs-xs)', overflowWrap: 'anywhere' }}>{f.path}</td>
              <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>{dpBytes(f.size)}</td>
              <td><span className={'badge ' + (RT_RESULT[f.result]?.[0] || '')}>{RT_RESULT[f.result]?.[1] || f.result}</span> <span style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-muted)' }}>{f.note}</span></td>
            </tr>
          ))}</tbody>
        </table>
      </div>
    </Modal>
  );
};

// ── Lista kopii i przywracanie ───────────────────────────────────────────────

const BackupSnapshots = ({ job, onClose }) => {
  const Modal = window.Modal;
  const [snaps, setSnaps] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [restore, setRestore] = React.useState(null);
  const [busy, setBusy] = React.useState(false);
  const [done, setDone] = React.useState('');
  React.useEffect(() => {
    dpFetch(`/api/backup/jobs/${job.id}/snapshots`).then(d => setSnaps((d.snapshots || []).slice().reverse())).catch(e => { setErr(e.message); setSnaps([]); });
  }, []);
  const defTarget = () => {
    const src = (job.sources || ['/srv'])[0];
    return src.replace(/\/[^/]+$/, '') + '/przywrocone-' + new Date().toISOString().slice(0, 10);
  };
  const doRestore = async () => {
    setBusy(true); setErr('');
    try {
      const d = await dpPost(`/api/backup/jobs/${job.id}/restore`, restore);
      setDone(d.target); setRestore(null);
    } catch (e) { setErr(e.message); }
    finally { setBusy(false); }
  };
  return (
    <Modal title={'Kopie: ' + job.name} sub={destText(job)} onClose={() => !busy && onClose()} width={680}
      footer={restore
        ? <><button className="btn" disabled={busy} onClick={() => setRestore(null)}>Wstecz</button>
            <button className="btn primary" disabled={busy || !restore.target} onClick={doRestore}>{busy ? 'Przywracanie… (może potrwać)' : 'Przywróć'}</button></>
        : <button className="btn" onClick={onClose}>Zamknij</button>}>
      {done && <DpNote>✓ Przywrócono do <span className="mono">{done}</span>. Sprawdź pliki i przenieś je na miejsce w Menedżerze plików.</DpNote>}
      {err && <DpNote kind="err">{err}</DpNote>}
      {restore ? (<>
        <DpNote>Pliki trafią do <b>nowego, pustego folderu</b> — nic nie zostanie nadpisane.</DpNote>
        <DpField label="Co przywrócić (opcjonalnie)" hint="Puste = cała kopia. Albo konkretny folder lub plik, np. /tank/zdjecia/2024">
          <input style={dpInput} value={restore.include} onChange={e => setRestore({ ...restore, include: e.target.value })} placeholder={(job.sources || [])[0]} />
        </DpField>
        <DpField label="Folder docelowy"><input style={dpInput} value={restore.target} onChange={e => setRestore({ ...restore, target: e.target.value })} /></DpField>
      </>) : snaps === null ? <div className="dim">Wczytywanie listy kopii…</div>
        : snaps.length === 0 ? <div className="dim">Brak kopii — uruchom zadanie.</div>
        : <table className="table">
            <thead><tr><th>Data</th><th>ID</th><th>Foldery</th><th></th></tr></thead>
            <tbody>{snaps.map(s => (
              <tr key={s.id}>
                <td>{new Date(s.time).toLocaleString('pl-PL')}</td>
                <td className="mono dim">{s.short_id || s.id.slice(0, 8)}</td>
                <td className="mono" style={{ fontSize: 'var(--fs-xs)' }}>{(s.paths || []).join(', ')}</td>
                <td style={{ textAlign: 'right' }}><button className="btn sm" onClick={() => { setDone(''); setRestore({ snapshot: s.id, include: '', target: defTarget() }); }}>Przywróć…</button></td>
              </tr>))}
            </tbody>
          </table>}
    </Modal>
  );
};

// ── Zakładka: kopie zapasowe ─────────────────────────────────────────────────

const BackupTab = () => {
  const Modal = window.Modal;
  const [confirmEl, confirmFn] = window.useConfirm();
  const [data, setData] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [form, setForm] = React.useState(null);
  const [snaps, setSnaps] = React.useState(null);
  const [log, setLog] = React.useState(null);
  const [rtDetail, setRtDetail] = React.useState(null);
  const [busy, setBusy] = React.useState({});
  const [installing, setInstalling] = React.useState(false);

  const load = React.useCallback(async () => {
    try { setData(await dpFetch('/api/backup/jobs')); setErr(''); } catch (e) { setErr(e.message); }
  }, []);
  const anyRunning = data && [...Object.values(data.state || {}), ...Object.values(data.restore_tests || {})].some(s => s.status === 'running');
  React.useEffect(() => { load(); const id = setInterval(load, anyRunning ? 3000 : 20000); return () => clearInterval(id); }, [load, anyRunning]);

  const act = async (j, action, label) => {
    setBusy(b => ({ ...b, [j.id]: action }));
    try {
      const d = await dpPost(`/api/backup/jobs/${j.id}/${action}`);
      if (action === 'check') window.toast?.success(d.output); else if (label) window.toast?.success(label);
      if (action === 'restore-test') window.toast?.info('Test odtwarzania uruchomiony — wynik pojawi się przy zadaniu');
    } catch (e) { window.toast?.error(e.message); }
    finally { setBusy(b => { const n = { ...b }; delete n[j.id]; return n; }); load(); }
  };
  const remove = async j => {
    if (!await confirmFn(`Usunąć zadanie „${j.name}”?`, 'Zadanie zniknie z panelu. Same kopie zostaną tam, gdzie są (' + destText(j) + ') — możesz je usunąć ręcznie.', true)) return;
    try { await dpFetch(`/api/backup/jobs/${j.id}`, { method: 'DELETE' }); load(); } catch (e) { window.toast?.error(e.message); }
  };
  const showLog = async (j, kind = 'log') => {
    try { const d = await dpFetch(`/api/backup/jobs/${j.id}/${kind}`); setLog({ name: j.name, text: d.log || 'Brak logu — zadanie jeszcze się nie uruchomiło.' }); } catch (e) { window.toast?.error(e.message); }
  };
  const install = async () => {
    setInstalling(true);
    try { await dpPost('/api/backup/install'); window.toast?.success('restic zainstalowany'); load(); } catch (e) { window.toast?.error(e.message); }
    finally { setInstalling(false); }
  };

  if (err && !data) return <DpNote kind="err">Nie udało się wczytać kopii: {err}</DpNote>;
  if (!data) return <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  const jobs = data.jobs || [];
  const newJob = () => setForm({ name: '', enabled: true, sources: [], excludes: [], dest_type: 'local', dest_path: '', host: '', user: '', port: 22,
    endpoint: '', bucket: '', access_key: '', schedule: 'daily', time: '02:30', weekday: 0, keep_daily: 7, keep_weekly: 4, keep_monthly: 12, notify: true, restore_test: 'weekly' });

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {confirmEl}
      {!data.installed && (
        <div className="card"><div className="card-body">
          <DpNote kind="warn">Kopie robi program <b>restic</b> (szyfrowanie, deduplikacja), który nie jest zainstalowany.</DpNote>
          <button className="btn primary" disabled={installing} onClick={install}>{installing ? 'Instalowanie…' : 'Zainstaluj restic'}</button>
        </div></div>
      )}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Kopie zapasowe</div><div className="card-sub">Szyfrowane kopie folderów poza serwer — na dysk USB, inny NAS albo do chmury</div></div>
          <div className="card-actions"><button className="btn sm primary" onClick={newJob}><Icon name="plus" size={12} /> Nowa kopia</button></div>
        </div>
        {jobs.length === 0 ? (
          <div className="card-body dim" style={{ fontSize: 'var(--fs-sm)' }}>
            Brak zadań. Zasada 3-2-1: trzy kopie danych, na dwóch rodzajach nośników, jedna poza domem. Snapshoty ZFS chronią przed skasowaniem plików, ale nie przed awarią całego serwera — do tego potrzebna jest kopia tutaj.
          </div>
        ) : jobs.map(j => {
          const st = data.state?.[j.id] || {};
          const running = st.status === 'running';
          const badge = running ? ['warn', 'TRWA'] : st.status === 'ok' ? ['ok', 'OK'] : st.status === 'error' ? ['err', 'BŁĄD'] : st.status === 'cancelled' ? ['', 'PRZERWANA'] : ['', 'NIE URUCHAMIANA'];
          return (
            <div key={j.id} style={{ borderTop: '1px solid var(--line)', padding: '12px 16px' }}>
              <div className="row" style={{ gap: 10, flexWrap: 'wrap', alignItems: 'center' }}>
                <span className={'badge ' + badge[0]}>{badge[1]}</span>
                <span style={{ fontWeight: 600 }}>{j.name}</span>
                {!j.enabled && <span className="badge">wyłączone</span>}
                <span className="dim" style={{ fontSize: 'var(--fs-sm)' }}>{scheduleText(j)}</span>
                <div className="row" style={{ gap: 6, marginLeft: 'auto', flexWrap: 'wrap' }}>
                  {running
                    ? <button className="btn sm" onClick={() => act(j, 'cancel', 'Przerywanie…')}>Przerwij</button>
                    : <button className="btn sm primary" disabled={!data.installed || !!busy[j.id]} onClick={() => act(j, 'run', 'Kopia uruchomiona')}>Uruchom teraz</button>}
                  <button className="btn sm" disabled={!data.installed} onClick={() => setSnaps(j)}>Kopie i przywracanie</button>
                  <button className="btn sm" disabled={!data.installed || running || !!busy[j.id]} onClick={() => act(j, 'check')}>{busy[j.id] === 'check' ? 'Sprawdzanie…' : 'Sprawdź'}</button>
                  <button className="btn sm" onClick={() => showLog(j)}>Log</button>
                  <button className="icon-btn" aria-label={'Edytuj ' + j.name} onClick={() => setForm(j)}><Icon name="edit" size={13} /></button>
                  <button className="icon-btn" aria-label={'Usuń ' + j.name} onClick={() => remove(j)}><Icon name="trash" size={13} /></button>
                </div>
              </div>
              <div className="mono dim" style={{ fontSize: 'var(--fs-xs)', marginTop: 6 }}>{(j.sources || []).join(', ')} → {DEST_TYPES[j.dest_type]?.short} {destText(j)}</div>
              <div style={{ fontSize: 'var(--fs-sm)', marginTop: 4, color: st.status === 'error' ? 'var(--err)' : 'var(--fg-muted)' }}>
                {running ? <><span className="dot pulse" style={{ display: 'inline-block', marginRight: 6 }} />{st.message}</> : st.message || 'Jeszcze nie uruchamiano.'}
                {!running && st.finished && !st.finished.startsWith('0001') && <span className="dim"> · {dpWhen(st.finished)}</span>}
                {st.last_ok && !st.last_ok.startsWith('0001') && st.status !== 'ok' && <span className="dim"> · ostatnia udana: {dpWhen(st.last_ok)}</span>}
              </div>
              <RestoreTestLine job={j} rt={data.restore_tests?.[j.id]} hasBackup={!!st.last_ok && !st.last_ok.startsWith('0001')} disabled={!data.installed || running || !!busy[j.id]}
                onRun={() => act(j, 'restore-test')} onCancel={() => act(j, 'restore-test-cancel', 'Przerywanie testu…')} onDetails={() => setRtDetail(j)} />
            </div>
          );
        })}
      </div>
      {form && <BackupJobForm job={form} sshKey={data.ssh_key} onClose={() => setForm(null)} onSaved={() => { setForm(null); load(); }} />}
      {snaps && <BackupSnapshots job={snaps} onClose={() => setSnaps(null)} />}
      {rtDetail && <RestoreTestDetails job={rtDetail} rt={data.restore_tests?.[rtDetail.id]} onLog={() => showLog(rtDetail, 'restore-test-log')} onClose={() => setRtDetail(null)} />}
      {log && (
        <Modal title={'Log: ' + log.name} onClose={() => setLog(null)} width={760} footer={<button className="btn" onClick={() => setLog(null)}>Zamknij</button>}>
          <pre className="mono" style={{ margin: 0, maxHeight: 420, overflow: 'auto', whiteSpace: 'pre-wrap', fontSize: 'var(--fs-xs)', background: 'var(--bg-2)', padding: 10, borderRadius: 6 }}>{log.text}</pre>
        </Modal>
      )}
    </div>
  );
};

// ── Zakładka: snapshoty ZFS ──────────────────────────────────────────────────

const KIND_LABELS = [['hourly', 'Godzinowe'], ['daily', 'Dzienne'], ['weekly', 'Tygodniowe'], ['monthly', 'Miesięczne']];

const SnapshotsTab = () => {
  const [data, setData] = React.useState(null);
  const [policies, setPolicies] = React.useState([]);
  const [pools, setPools] = React.useState([]);
  const [dirty, setDirty] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [err, setErr] = React.useState('');
  const [addDs, setAddDs] = React.useState('');

  const load = React.useCallback(async () => {
    try {
      const [d, p] = await Promise.all([dpFetch('/api/zfs/auto'), dpFetch('/api/zfs/scrub')]);
      setData(d); setPools(p.pools || []);
      setPolicies(cur => dirty ? cur : d.policies || []);
    } catch (e) { setErr(e.message); }
  }, [dirty]);
  React.useEffect(() => { load(); const id = setInterval(load, 30000); return () => clearInterval(id); }, [load]);

  const upd = (i, patch) => { setPolicies(ps => ps.map((p, j) => j === i ? { ...p, ...patch } : p)); setDirty(true); };
  const save = async () => {
    setSaving(true); setErr('');
    try {
      await dpPost('/api/zfs/auto', { policies: policies.map(p => ({ ...p, hourly: +p.hourly || 0, daily: +p.daily || 0, weekly: +p.weekly || 0, monthly: +p.monthly || 0 })) });
      setDirty(false); window.toast?.success('Zasady snapshotów zapisane');
      setTimeout(load, 1500);
    } catch (e) { setErr(e.message); }
    finally { setSaving(false); }
  };
  const scrub = async pool => {
    try { await dpPost('/api/zfs/scrub', { pool }); window.toast?.success('Sprawdzanie puli ' + pool + ' uruchomione'); setTimeout(load, 1500); }
    catch (e) { window.toast?.error(e.message); }
  };

  if (!data) return err ? <DpNote kind="err">{err}</DpNote> : <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  if (!data.zfs) return <DpNote kind="warn">ZFS nie jest zainstalowany. Snapshoty automatyczne działają na pulach ZFS — doinstaluj komponent instalatorem: <span className="mono">sudo bash install.sh --update --packages zfs</span></DpNote>;
  const free = (data.datasets || []).filter(d => !policies.some(p => p.dataset === d.name));

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Automatyczne snapshoty</div><div className="card-sub">Migawki stanu plików — chronią przed skasowaniem, nadpisaniem i ransomware. Zajmują miejsce tylko na zmiany.</div></div>
        </div>
        <div className="card-body">
          {policies.length === 0 && <div className="dim" style={{ fontSize: 'var(--fs-sm)', marginBottom: 12 }}>Brak zasad. Dodaj zbiór danych poniżej — domyślnie 24 godzinowe, 14 dziennych, 8 tygodniowych i 12 miesięcznych.</div>}
          {policies.length > 0 && (
            <table className="table" style={{ marginBottom: 12 }}>
              <thead><tr><th>Zbiór danych</th>{KIND_LABELS.map(([k, l]) => <th key={k} style={{ width: 90 }}>{l}</th>)}<th>Podzbiory</th><th>Stan</th><th></th></tr></thead>
              <tbody>{policies.map((p, i) => {
                const st = data.state?.[p.dataset]; const c = data.counts?.[p.dataset] || {};
                return (
                  <tr key={p.dataset}>
                    <td><label className="row" style={{ gap: 6, cursor: 'pointer' }}><input type="checkbox" checked={p.enabled} onChange={e => upd(i, { enabled: e.target.checked })} aria-label={'Włącz ' + p.dataset} /><span className="mono" style={{ fontWeight: 500 }}>{p.dataset}</span></label></td>
                    {KIND_LABELS.map(([k, l]) => (
                      <td key={k}><input style={{ ...dpInput, width: 64, padding: '4px 6px' }} type="number" min="0" value={p[k]} aria-label={l + ' — ile zachować'} onChange={e => upd(i, { [k]: e.target.value })} />
                        <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>jest {c[k] || 0}</div></td>
                    ))}
                    <td><label className="row" style={{ gap: 6, cursor: 'pointer', fontSize: 'var(--fs-sm)' }}><input type="checkbox" checked={p.recursive} onChange={e => upd(i, { recursive: e.target.checked })} /> obejmij</label></td>
                    <td style={{ fontSize: 'var(--fs-xs)', maxWidth: 220 }}>{st?.last_error ? <span style={{ color: 'var(--err)' }}>{st.last_error}</span> : st ? <span className="dim">ostatnio {dpWhen(st.last_run)}</span> : <span className="dim">—</span>}</td>
                    <td><button className="icon-btn" aria-label={'Usuń zasadę ' + p.dataset} onClick={() => { setPolicies(ps => ps.filter((_, j) => j !== i)); setDirty(true); }}><Icon name="trash" size={13} /></button></td>
                  </tr>);
              })}</tbody>
            </table>
          )}
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            <select style={{ ...dpInput, width: 280 }} value={addDs} onChange={e => setAddDs(e.target.value)} aria-label="Zbiór danych do dodania">
              <option value="">— wybierz zbiór danych —</option>
              {free.map(d => <option key={d.name} value={d.name}>{d.name} · {dpBytes(d.used)}{d.type === 'volume' ? ' · zvol' : ''}</option>)}
            </select>
            <button className="btn sm" disabled={!addDs} onClick={() => { setPolicies(ps => [...ps, { dataset: addDs, enabled: true, recursive: true, hourly: 24, daily: 14, weekly: 8, monthly: 12 }]); setAddDs(''); setDirty(true); }}><Icon name="plus" size={12} /> Dodaj</button>
            <div style={{ flex: 1 }} />
            {dirty && <button className="btn sm" disabled={saving} onClick={() => { setPolicies(data.policies || []); setDirty(false); setErr(''); }}>Odrzuć</button>}
            <button className="btn sm primary" disabled={saving || !dirty} onClick={save}>{saving ? 'Zapisywanie…' : 'Zapisz zasady'}</button>
          </div>
          {err && <div style={{ marginTop: 12 }}><DpNote kind="err">{err}</DpNote></div>}
          <div className="dim" style={{ fontSize: 'var(--fs-xs)', marginTop: 12 }}>
            Odzyskanie pliku: w każdym zbiorze jest ukryty folder <span className="mono">.zfs/snapshot/</span> (np. <span className="mono">/tank/dane/.zfs/snapshot/nimbus-auto-daily-…/</span>) — otwórz go w Menedżerze plików i skopiuj plik z powrotem. Panel usuwa tylko własne snapshoty (nimbus-auto-…); ręczne zostają.
          </div>
        </div>
      </div>
      <div className="card">
        <div className="card-head"><div><div className="card-title">Sprawdzanie pul (scrub)</div><div className="card-sub">Odczytuje wszystkie dane i naprawia błędy z kopii nadmiarowej. Harmonogram i powiadomienia: Magazyn → Konserwacja dysków.</div></div></div>
        {pools.length === 0 ? <div className="card-body dim">Brak pul ZFS.</div> : (
          <table className="table">
            <thead><tr><th>Pula</th><th>Stan</th><th>Ostatnie sprawdzenie</th><th></th></tr></thead>
            <tbody>{pools.map(p => (
              <tr key={p.name}>
                <td className="mono" style={{ fontWeight: 500 }}>{p.name}</td>
                <td><span className={'badge ' + (p.health === 'ONLINE' ? 'ok' : 'err')}>{p.health}</span></td>
                <td style={{ fontSize: 'var(--fs-xs)' }}>{p.scan}</td>
                <td style={{ textAlign: 'right' }}><button className="btn sm" disabled={/in progress/.test(p.scan)} onClick={() => scrub(p.name)}>{/in progress/.test(p.scan) ? 'Trwa…' : 'Sprawdź teraz'}</button></td>
              </tr>))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  );
};

const DataProtection = () => {
  const [tab, setTab] = React.useState(() => location.hash.includes('repl') ? 'replication' : location.hash.includes('snap') ? 'snapshots' : 'backup');
  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      <div className="segmented" role="tablist" aria-label="Ochrona danych">
        {[['backup', 'Kopie zapasowe'], ['snapshots', 'Snapshoty ZFS'], ['replication', 'Replikacja ZFS']].map(([id, l]) => (
          <button key={id} role="tab" aria-selected={tab === id} className={tab === id ? 'active' : ''} onClick={() => setTab(id)}>{l}</button>
        ))}
      </div>
      {tab === 'backup' ? <BackupTab /> : tab === 'snapshots' ? <SnapshotsTab /> : <window.ReplicationTab />}
    </div>
  );
};

window.DataProtection = DataProtection;
