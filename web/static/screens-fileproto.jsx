// ===== Protokoły plików: Time Machine (SMB), serwer rsync, WebDAV =====

const Icon = window.Icon;
const Modal = window.Modal;
const useConfirm = window.useConfirm;

const fpFetch = async (url, opts = {}) => {
  const r = await fetch(url, { credentials: 'include', ...opts,
    headers: opts.body ? { 'Content-Type': 'application/json', ...(opts.headers || {}) } : opts.headers });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.error) throw new Error(d.error || `HTTP ${r.status}`);
  return d;
};
const fpPost = (url, body, method = 'POST') => fpFetch(url, { method, body: JSON.stringify(body) });

const fpInput = {
  background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5,
  padding: '6px 10px', color: 'var(--fg)', fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-sm)',
  outline: 'none', width: '100%',
};

const FpField = ({ label, hint, children }) => (
  <label style={{ display: 'block', marginBottom: 12 }}>
    <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginBottom: 4 }}>{label}</div>
    {children}
    {hint && <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginTop: 4 }}>{hint}</div>}
  </label>
);

const FpNote = ({ kind = 'info', children }) => (
  <div role={kind === 'err' ? 'alert' : 'status'} style={{
    padding: '10px 12px', borderRadius: 6, fontSize: 'var(--fs-sm)',
    border: `1px solid ${kind === 'err' ? 'var(--err)' : kind === 'warn' ? 'var(--warn)' : 'var(--line)'}`,
    background: kind === 'err' ? 'color-mix(in oklch, var(--err) 8%, var(--bg-2))'
      : kind === 'warn' ? 'color-mix(in oklch, var(--warn) 8%, var(--bg-2))' : 'var(--bg-2)',
  }}>{children}</div>
);

// Użytkownicy systemowi (uid ≥ 1000) do wyboru w udziałach.
const useSystemUsers = () => {
  const [users, setUsers] = React.useState(null);
  React.useEffect(() => {
    fpFetch('/services/samba/users-list')
      .then(d => setUsers((d.users || []).filter(u => u.uid >= 1000 && u.uid < 65534).map(u => u.username)))
      .catch(() => setUsers([]));
  }, []);
  return users;
};

const UserPicker = ({ all, value, onChange }) => {
  if (all === null) return <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>Wczytywanie użytkowników…</div>;
  if (!all.length) return <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>Brak kont użytkowników (uid ≥ 1000). Dodaj je w Administracja → Użytkownicy.</div>;
  const toggle = u => onChange(value.includes(u) ? value.filter(x => x !== u) : [...value, u]);
  return (
    <div className="row" style={{ flexWrap: 'wrap', gap: 6 }}>
      {all.map(u => (
        <button type="button" key={u} className={'btn sm' + (value.includes(u) ? ' primary' : '')}
          aria-pressed={value.includes(u)} onClick={() => toggle(u)}>{u}</button>
      ))}
    </div>
  );
};

const FpStatusCard = ({ title, sub, running, busy, onToggle, toggleLabel, extra }) => (
  <div className="card">
    <div className="card-head">
      <div><div className="card-title">{title}</div><div className="card-sub">{sub}</div></div>
      <div className="card-actions" style={{ alignItems: 'center', gap: 10 }}>
        <span className={'badge ' + (running ? 'ok' : '')}><span className={'dot' + (running ? ' pulse' : '')} />{running ? 'DZIAŁA' : 'ZATRZYMANY'}</span>
        {onToggle && (
          <button className={'btn sm' + (running ? '' : ' primary')} disabled={busy} onClick={onToggle}>
            {busy ? 'Proszę czekać…' : toggleLabel || (running ? 'Wyłącz' : 'Włącz')}
          </button>
        )}
      </div>
    </div>
    {extra && <div className="card-body col" style={{ gap: 10 }}>{extra}</div>}
  </div>
);

// ═══════════════════════════════════════════════════════════════════════════
// TIME MACHINE (SMB)
// ═══════════════════════════════════════════════════════════════════════════

const TimeMachineService = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const users = useSystemUsers();
  const [data, setData] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [edit, setEdit] = React.useState(null); // {name,path,max_size,users,isNew}
  const [saving, setSaving] = React.useState(false);
  const [formErr, setFormErr] = React.useState('');

  const load = () => fpFetch('/services/timemachine').then(d => { setData(d); setErr(''); }).catch(e => setErr(e.message));
  React.useEffect(() => { load(); }, []);

  const save = async () => {
    setSaving(true); setFormErr('');
    try {
      await fpPost('/services/timemachine', { name: edit.name, path: edit.path, max_size: edit.max_size, users: edit.users });
      window.toast?.success('Udział Time Machine zapisany');
      setEdit(null); load();
    } catch (e) { setFormErr(e.message); }
    finally { setSaving(false); }
  };
  const remove = async sh => {
    if (!await confirmFn(`Usunąć udział ${sh.name}?`, 'Kopie zapasowe na dysku zostaną — znika tylko udział w Sambie.', true)) return;
    try { await fpFetch('/services/timemachine/' + encodeURIComponent(sh.name), { method: 'DELETE' }); window.toast?.success('Udział usunięty'); load(); }
    catch (e) { window.toast?.error(e.message); }
  };

  if (err && !data) return <FpNote kind="err">Nie udało się wczytać Time Machine: {err} <button className="btn sm" onClick={load}>Spróbuj ponownie</button></FpNote>;
  if (!data) return <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;

  const shares = data.shares || [];
  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {confirmEl}
      <FpStatusCard title="Time Machine przez SMB" sub="Kopie zapasowe Maców · Samba vfs_fruit · każdy użytkownik ma własny folder"
        running={data.samba_active && shares.length > 0}
        extra={<>
          {!data.samba_installed && <FpNote kind="err">Samba nie jest zainstalowana. Zainstaluj ją instalatorem Nimbusa (komponent samba).</FpNote>}
          {data.samba_installed && !data.samba_active && <FpNote kind="warn">Usługa Samba jest wyłączona — włącz ją w Usługach plików, inaczej Mac nie zobaczy dysku. <button className="btn sm" onClick={() => { location.hash = 'shares'; }}>Usługi plików →</button></FpNote>}
          {!data.avahi_active && <FpNote kind="warn">{data.avahi_installed ? 'avahi-daemon nie działa' : 'Brak avahi-daemon'} — Mac nie wykryje dysku sam. Połączysz się ręcznie: Finder → Idź → Połącz z serwerem → <span className="mono">smb://adres-nas/nazwa-udziału</span>.</FpNote>}
          <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>Na Macu: Ustawienia systemowe → Ogólne → Time Machine → Dodaj dysk kopii zapasowych. Zaloguj się kontem użytkownika NAS.</div>
        </>}
      />
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Udziały Time Machine</div><div className="card-sub">{shares.length} skonfigurowane</div></div>
          <div className="card-actions">
            <button className="btn sm primary" disabled={!data.samba_installed} onClick={() => { setFormErr(''); setEdit({ name: shares.length ? '' : 'TimeMachine', path: '/mnt/', max_size: '', users: [], isNew: true }); }}>
              <Icon name="plus" size={12} /> Dodaj udział
            </button>
          </div>
        </div>
        {shares.length === 0 ? (
          <div className="card-body dim" style={{ fontSize: 'var(--fs-sm)' }}>Brak udziałów. Dodaj pierwszy — wystarczy folder i użytkownicy.</div>
        ) : (
          <table className="table">
            <thead><tr><th>Nazwa</th><th>Folder</th><th>Limit na użytkownika</th><th>Użytkownicy</th><th></th></tr></thead>
            <tbody>
              {shares.map(sh => (
                <tr key={sh.name}>
                  <td style={{ fontWeight: 500 }}>{sh.name}</td>
                  <td className="mono dim">{sh.path}/&lt;użytkownik&gt;</td>
                  <td className="mono">{sh.max_size || 'bez limitu'}</td>
                  <td>{sh.users.join(', ')}</td>
                  <td>
                    <div className="row gap-sm">
                      <button className="icon-btn" aria-label={'Edytuj ' + sh.name} onClick={() => { setFormErr(''); setEdit({ ...sh, isNew: false }); }}><Icon name="edit" size={14} /></button>
                      <button className="icon-btn" aria-label={'Usuń ' + sh.name} onClick={() => remove(sh)}><Icon name="trash" size={14} /></button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      {edit && (
        <Modal title={edit.isNew ? 'Nowy udział Time Machine' : 'Udział ' + edit.name} onClose={() => !saving && setEdit(null)} width={540}
          footer={<><button className="btn" disabled={saving} onClick={() => setEdit(null)}>Anuluj</button><button className="btn primary" disabled={saving || !edit.name || !edit.path || !edit.users.length} onClick={save}>{saving ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
          <FpField label="Nazwa udziału (widoczna na Macu)">
            <input style={fpInput} value={edit.name} disabled={!edit.isNew} onChange={e => setEdit({ ...edit, name: e.target.value })} placeholder="TimeMachine" />
          </FpField>
          <FpField label="Folder na kopie" hint="Każdy użytkownik dostanie w nim własny podfolder, dostępny tylko dla niego.">
            <input style={fpInput} value={edit.path} onChange={e => setEdit({ ...edit, path: e.target.value })} placeholder="/mnt/tank/timemachine" />
          </FpField>
          <FpField label="Limit miejsca na użytkownika" hint="Np. 500G lub 2T. Puste = bez limitu (Time Machine zajmie cały dysk).">
            <input style={fpInput} value={edit.max_size} onChange={e => setEdit({ ...edit, max_size: e.target.value })} placeholder="500G" />
          </FpField>
          <FpField label="Użytkownicy, którzy mogą robić kopie">
            <UserPicker all={users} value={edit.users} onChange={v => setEdit({ ...edit, users: v })} />
          </FpField>
          {formErr && <FpNote kind="err">{formErr}</FpNote>}
        </Modal>
      )}
    </div>
  );
};

// ═══════════════════════════════════════════════════════════════════════════
// SERWER RSYNC
// ═══════════════════════════════════════════════════════════════════════════

const RsyncService = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [status, setStatus] = React.useState(null);
  const [cfg, setCfg] = React.useState(null);
  const [rsUsers, setRsUsers] = React.useState([]);
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const [edit, setEdit] = React.useState(null); // {index, module}
  const [formErr, setFormErr] = React.useState('');
  const [userForm, setUserForm] = React.useState(null); // {user,password,isNew}

  const load = async () => {
    try {
      const [st, c] = await Promise.all([fpFetch('/services/rsync/status'), fpFetch('/services/rsync/config')]);
      setStatus(st); setCfg(c.config); setRsUsers(c.users || []); setErr('');
    } catch (e) { setErr(e.message); }
  };
  React.useEffect(() => { load(); }, []);

  const toggle = async () => {
    setBusy(true);
    try { await fpPost('/services/rsync/toggle', { enable: !status.active }); }
    catch (e) { window.toast?.error(e.message); }
    finally { setBusy(false); load(); }
  };

  const saveModules = async modules => {
    const d = await fpPost('/services/rsync/config', { ...cfg, modules });
    setCfg(d.config);
  };
  const saveModule = async () => {
    setBusy(true); setFormErr('');
    const modules = [...cfg.modules];
    if (edit.index < 0) modules.push(edit.module); else modules[edit.index] = edit.module;
    try { await saveModules(modules); setEdit(null); window.toast?.success('Moduł zapisany'); }
    catch (e) { setFormErr(e.message); }
    finally { setBusy(false); }
  };
  const removeModule = async i => {
    const m = cfg.modules[i];
    if (!await confirmFn(`Usunąć moduł ${m.name}?`, 'Pliki w katalogu zostaną — znika tylko udostępnienie przez rsync.', true)) return;
    try { await saveModules(cfg.modules.filter((_, j) => j !== i)); window.toast?.success('Moduł usunięty'); }
    catch (e) { window.toast?.error(e.message); }
  };
  const saveUser = async () => {
    setBusy(true); setFormErr('');
    try { const d = await fpPost('/services/rsync/users', { user: userForm.user, password: userForm.password }); setRsUsers(d.users); setUserForm(null); window.toast?.success('Hasło zapisane'); }
    catch (e) { setFormErr(e.message); }
    finally { setBusy(false); }
  };
  const removeUser = async u => {
    if (!await confirmFn(`Usunąć użytkownika rsync ${u}?`, 'Klienci używający tego konta stracą dostęp.', true)) return;
    try { const d = await fpPost('/services/rsync/users', { user: u }, 'DELETE'); setRsUsers(d.users); }
    catch (e) { window.toast?.error(e.message); }
  };

  if (err && !cfg) return <FpNote kind="err">Nie udało się wczytać serwera rsync: {err} <button className="btn sm" onClick={load}>Spróbuj ponownie</button></FpNote>;
  if (!cfg || !status) return <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {confirmEl}
      <FpStatusCard title="Serwer rsync" sub={`rsync --daemon · port ${cfg.port} · ${cfg.modules.length} moduły`}
        running={status.active} busy={busy} onToggle={status.installed ? toggle : null}
        extra={<>
          {!status.installed && <FpNote kind="err">rsync nie jest zainstalowany (apt install rsync).</FpNote>}
          <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>Klient: <span className="mono">rsync -av folder/ rsync://użytkownik@adres-nas/moduł/</span> · hasło można podać w zmiennej <span className="mono">RSYNC_PASSWORD</span>.</div>
        </>}
      />
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Moduły</div><div className="card-sub">Udostępnione katalogi · pliki zapisywane jako właściciel katalogu</div></div>
          <div className="card-actions">
            <button className="btn sm primary" onClick={() => { setFormErr(''); setEdit({ index: -1, module: { name: '', path: '/mnt/', comment: '', read_only: true, hosts_allow: '', users: [] } }); }}><Icon name="plus" size={12} /> Dodaj moduł</button>
          </div>
        </div>
        {cfg.modules.length === 0 ? (
          <div className="card-body dim" style={{ fontSize: 'var(--fs-sm)' }}>Brak modułów. Dodaj katalog, który ma być dostępny przez rsync.</div>
        ) : (
          <table className="table">
            <thead><tr><th>Moduł</th><th>Katalog</th><th>Tryb</th><th>Dozwolone hosty</th><th>Użytkownicy</th><th></th></tr></thead>
            <tbody>
              {cfg.modules.map((m, i) => (
                <tr key={m.name}>
                  <td style={{ fontWeight: 500 }}>{m.name}{m.comment && <div className="dim" style={{ fontSize: 'var(--fs-xs)', fontWeight: 400 }}>{m.comment}</div>}</td>
                  <td className="mono dim">{m.path}</td>
                  <td>{m.read_only ? <span className="badge">tylko odczyt</span> : <span className="badge ok">odczyt i zapis</span>}</td>
                  <td className="mono dim">{m.hosts_allow || 'wszystkie'}</td>
                  <td>{m.users.length ? m.users.join(', ') : <span className="badge warn">bez hasła</span>}</td>
                  <td>
                    <div className="row gap-sm">
                      <button className="icon-btn" aria-label={'Edytuj ' + m.name} onClick={() => { setFormErr(''); setEdit({ index: i, module: { ...m } }); }}><Icon name="edit" size={14} /></button>
                      <button className="icon-btn" aria-label={'Usuń ' + m.name} onClick={() => removeModule(i)}><Icon name="trash" size={14} /></button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Użytkownicy rsync</div><div className="card-sub">Osobne hasła tylko dla rsync · przechowywane w /etc/rsyncd.secrets</div></div>
          <div className="card-actions"><button className="btn sm" onClick={() => { setFormErr(''); setUserForm({ user: '', password: '', isNew: true }); }}><Icon name="plus" size={12} /> Dodaj użytkownika</button></div>
        </div>
        <div className="card-body">
          {rsUsers.length === 0 ? <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>Brak użytkowników — moduły bez użytkowników są dostępne bez hasła (ogranicz je wtedy listą hostów).</div> : (
            <div className="row" style={{ flexWrap: 'wrap', gap: 8 }}>
              {rsUsers.map(u => (
                <span key={u} className="chip" style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                  {u}
                  <button className="icon-btn" aria-label={'Zmień hasło ' + u} onClick={() => { setFormErr(''); setUserForm({ user: u, password: '', isNew: false }); }}><Icon name="key" size={12} /></button>
                  <button className="icon-btn" aria-label={'Usuń ' + u} onClick={() => removeUser(u)}><Icon name="trash" size={12} /></button>
                </span>
              ))}
            </div>
          )}
        </div>
      </div>
      {edit && (
        <Modal title={edit.index < 0 ? 'Nowy moduł rsync' : 'Moduł ' + edit.module.name} onClose={() => !busy && setEdit(null)} width={560}
          footer={<><button className="btn" disabled={busy} onClick={() => setEdit(null)}>Anuluj</button><button className="btn primary" disabled={busy || !edit.module.name || !edit.module.path} onClick={saveModule}>{busy ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
          <FpField label="Nazwa modułu"><input style={fpInput} value={edit.module.name} onChange={e => setEdit({ ...edit, module: { ...edit.module, name: e.target.value } })} placeholder="backup" /></FpField>
          <FpField label="Katalog" hint="Katalog musi istnieć."><input style={fpInput} value={edit.module.path} onChange={e => setEdit({ ...edit, module: { ...edit.module, path: e.target.value } })} placeholder="/mnt/tank/backup" /></FpField>
          <FpField label="Opis (opcjonalnie)"><input style={fpInput} value={edit.module.comment} onChange={e => setEdit({ ...edit, module: { ...edit.module, comment: e.target.value } })} /></FpField>
          <FpField label="Dozwolone hosty" hint="Adresy lub sieci oddzielone spacją, np. 192.168.1.0/24. Puste = wszystkie."><input style={fpInput} value={edit.module.hosts_allow} onChange={e => setEdit({ ...edit, module: { ...edit.module, hosts_allow: e.target.value } })} placeholder="192.168.1.0/24" /></FpField>
          <label className="row" style={{ gap: 8, marginBottom: 12, cursor: 'pointer' }}>
            <input type="checkbox" checked={edit.module.read_only} onChange={e => setEdit({ ...edit, module: { ...edit.module, read_only: e.target.checked } })} />
            Tylko odczyt
          </label>
          <FpField label="Użytkownicy rsync" hint={rsUsers.length ? 'Bez zaznaczenia moduł działa bez hasła.' : null}>
            <UserPicker all={rsUsers} value={edit.module.users} onChange={v => setEdit({ ...edit, module: { ...edit.module, users: v } })} />
          </FpField>
          {formErr && <FpNote kind="err">{formErr}</FpNote>}
        </Modal>
      )}
      {userForm && (
        <Modal title={userForm.isNew ? 'Nowy użytkownik rsync' : 'Hasło: ' + userForm.user} onClose={() => !busy && setUserForm(null)} width={440}
          footer={<><button className="btn" disabled={busy} onClick={() => setUserForm(null)}>Anuluj</button><button className="btn primary" disabled={busy || !userForm.user || [...userForm.password].length < 8} onClick={saveUser}>{busy ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
          <FpField label="Nazwa użytkownika"><input style={fpInput} value={userForm.user} disabled={!userForm.isNew} onChange={e => setUserForm({ ...userForm, user: e.target.value })} autoComplete="off" /></FpField>
          <FpField label="Hasło" hint="Co najmniej 8 znaków."><input style={fpInput} type="password" value={userForm.password} onChange={e => setUserForm({ ...userForm, password: e.target.value })} autoComplete="new-password" /></FpField>
          {formErr && <FpNote kind="err">{formErr}</FpNote>}
        </Modal>
      )}
    </div>
  );
};

// ═══════════════════════════════════════════════════════════════════════════
// WEBDAV (wbudowany w Nimbusa)
// ═══════════════════════════════════════════════════════════════════════════

const WebDavService = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const users = useSystemUsers();
  const [status, setStatus] = React.useState(null);
  const [cfg, setCfg] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const [server, setServer] = React.useState(null); // {port,tls} w edycji
  const [edit, setEdit] = React.useState(null);
  const [formErr, setFormErr] = React.useState('');

  const load = async () => {
    try {
      const [st, c] = await Promise.all([fpFetch('/services/webdav/status'), fpFetch('/services/webdav/config')]);
      setStatus(st); setCfg(c.config); setServer({ port: c.config.port, tls: c.config.tls }); setErr('');
    } catch (e) { setErr(e.message); }
  };
  React.useEffect(() => { load(); }, []);

  const saveCfg = async next => {
    const d = await fpPost('/services/webdav/config', next);
    setCfg(d.config); setServer({ port: d.config.port, tls: d.config.tls });
    setStatus(await fpFetch('/services/webdav/status'));
  };
  const run = async (fn, okMsg) => {
    setBusy(true);
    try { await fn(); if (okMsg) window.toast?.success(okMsg); return true; }
    catch (e) { window.toast?.error(e.message); return false; }
    finally { setBusy(false); }
  };

  if (err && !cfg) return <FpNote kind="err">Nie udało się wczytać WebDAV: {err} <button className="btn sm" onClick={load}>Spróbuj ponownie</button></FpNote>;
  if (!cfg || !status || !server) return <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;

  const host = (cfg.tls && status.domain) ? status.domain : location.hostname;
  const base = `${cfg.tls ? 'https' : 'http'}://${host}:${cfg.port}`;
  const serverDirty = Number(server.port) !== cfg.port || server.tls !== cfg.tls;

  const saveShare = async () => {
    setBusy(true); setFormErr('');
    const shares = [...cfg.shares];
    if (edit.index < 0) shares.push(edit.share); else shares[edit.index] = edit.share;
    try { await saveCfg({ ...cfg, shares }); setEdit(null); window.toast?.success('Udział zapisany'); }
    catch (e) { setFormErr(e.message); }
    finally { setBusy(false); }
  };
  const removeShare = async i => {
    const sh = cfg.shares[i];
    if (!await confirmFn(`Usunąć udział ${sh.name}?`, 'Pliki zostaną — znika tylko dostęp przez WebDAV.', true)) return;
    run(() => saveCfg({ ...cfg, shares: cfg.shares.filter((_, j) => j !== i) }), 'Udział usunięty');
  };

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {confirmEl}
      <FpStatusCard title="Serwer WebDAV" sub={`Wbudowany w Nimbusa · ${cfg.tls ? 'HTTPS' : 'HTTP'} · port ${cfg.port} · logowanie kontem NAS`}
        running={status.active} busy={busy}
        onToggle={() => run(() => fpPost('/services/webdav/toggle', { enable: !status.active }).then(load), status.active ? 'WebDAV wyłączony' : 'WebDAV włączony')}
        extra={<>
          {status.error && <FpNote kind="err">Ostatni błąd: {status.error}</FpNote>}
          {cfg.tls && !status.tls_ready && <FpNote kind="warn">HTTPS wymaga domeny panelu z certyfikatem. <button className="btn sm" onClick={() => { location.hash = 'settings'; }}>Ustawienia → Domena i SSL</button> albo wyłącz HTTPS poniżej (tylko w sieci lokalnej).</FpNote>}
          {!cfg.tls && <FpNote kind="warn">Bez HTTPS hasła idą przez sieć jawnym tekstem — używaj tylko w zaufanej sieci lokalnej.</FpNote>}
          <div className="row" style={{ gap: 12, alignItems: 'flex-end', flexWrap: 'wrap' }}>
            <div style={{ width: 120 }}><FpField label="Port"><input style={fpInput} type="number" min="1" max="65535" value={server.port} onChange={e => setServer({ ...server, port: e.target.value })} /></FpField></div>
            <label className="row" style={{ gap: 8, marginBottom: 12, cursor: 'pointer' }}>
              <input type="checkbox" checked={server.tls} onChange={e => setServer({ ...server, tls: e.target.checked })} /> HTTPS (certyfikat domeny panelu)
            </label>
            <button className="btn sm primary" style={{ marginBottom: 12 }} disabled={busy || !serverDirty}
              onClick={() => run(() => saveCfg({ ...cfg, port: Number(server.port), tls: server.tls }), 'Ustawienia serwera zapisane')}>Zapisz</button>
          </div>
        </>}
      />
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Udziały WebDAV</div><div className="card-sub">Adres udziału: {base}/<i>nazwa</i>/</div></div>
          <div className="card-actions">
            <button className="btn sm primary" onClick={() => { setFormErr(''); setEdit({ index: -1, share: { name: '', path: '/mnt/', read_only: false, users: [] } }); }}><Icon name="plus" size={12} /> Dodaj udział</button>
          </div>
        </div>
        {cfg.shares.length === 0 ? (
          <div className="card-body dim" style={{ fontSize: 'var(--fs-sm)' }}>Brak udziałów. Dodaj katalog i wybierz, kto może się do niego logować.</div>
        ) : (
          <table className="table">
            <thead><tr><th>Adres</th><th>Katalog</th><th>Tryb</th><th>Użytkownicy</th><th></th></tr></thead>
            <tbody>
              {cfg.shares.map((sh, i) => (
                <tr key={sh.name}>
                  <td className="mono">{base}/<span style={{ color: 'var(--accent)' }}>{sh.name}</span>/</td>
                  <td className="mono dim">{sh.path}</td>
                  <td>{sh.read_only ? <span className="badge">tylko odczyt</span> : <span className="badge ok">odczyt i zapis</span>}</td>
                  <td>{sh.users.join(', ')}</td>
                  <td>
                    <div className="row gap-sm">
                      <button className="icon-btn" aria-label={'Edytuj ' + sh.name} onClick={() => { setFormErr(''); setEdit({ index: i, share: { ...sh } }); }}><Icon name="edit" size={14} /></button>
                      <button className="icon-btn" aria-label={'Usuń ' + sh.name} onClick={() => removeShare(i)}><Icon name="trash" size={14} /></button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      <div className="card">
        <div className="card-head"><div className="card-title">Jak podłączyć klienta</div></div>
        <div className="card-body col" style={{ gap: 8 }}>
          {[
            ['Windows', `Eksplorator → Mapuj dysk sieciowy → ${base}/nazwa/`],
            ['macOS', `Finder → Idź → Połącz z serwerem → ${base}/nazwa/`],
            ['Linux', `mount -t davfs ${base}/nazwa/ /mnt/dav`],
            ['Android / iOS', `Aplikacja z obsługą WebDAV, adres ${base}/nazwa/`],
          ].map(([l, c]) => (
            <div key={l} style={{ background: 'var(--bg-2)', border: '1px solid var(--line)', borderRadius: 6, padding: '8px 12px' }}>
              <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginBottom: 3 }}>{l}</div>
              <div className="mono" style={{ fontSize: 'var(--fs-xs)', wordBreak: 'break-all' }}>{c}</div>
            </div>
          ))}
        </div>
      </div>
      {edit && (
        <Modal title={edit.index < 0 ? 'Nowy udział WebDAV' : 'Udział ' + edit.share.name} onClose={() => !busy && setEdit(null)} width={540}
          footer={<><button className="btn" disabled={busy} onClick={() => setEdit(null)}>Anuluj</button><button className="btn primary" disabled={busy || !edit.share.name || !edit.share.path || !edit.share.users.length} onClick={saveShare}>{busy ? 'Zapisywanie…' : 'Zapisz'}</button></>}>
          <FpField label="Nazwa (część adresu)" hint={`Adres: ${base}/${edit.share.name || 'nazwa'}/`}><input style={fpInput} value={edit.share.name} onChange={e => setEdit({ ...edit, share: { ...edit.share, name: e.target.value } })} placeholder="dokumenty" /></FpField>
          <FpField label="Katalog" hint="Katalog musi istnieć."><input style={fpInput} value={edit.share.path} onChange={e => setEdit({ ...edit, share: { ...edit.share, path: e.target.value } })} placeholder="/mnt/tank/dokumenty" /></FpField>
          <label className="row" style={{ gap: 8, marginBottom: 12, cursor: 'pointer' }}>
            <input type="checkbox" checked={edit.share.read_only} onChange={e => setEdit({ ...edit, share: { ...edit.share, read_only: e.target.checked } })} /> Tylko odczyt
          </label>
          <FpField label="Kto może się logować" hint="Wybrani użytkownicy mają pełny dostęp do całego katalogu udziału.">
            <UserPicker all={users} value={edit.share.users} onChange={v => setEdit({ ...edit, share: { ...edit.share, users: v } })} />
          </FpField>
          {formErr && <FpNote kind="err">{formErr}</FpNote>}
        </Modal>
      )}
    </div>
  );
};

window.TimeMachineService = TimeMachineService;
window.RsyncService = RsyncService;
window.WebDavService = WebDavService;
