// ===== Szyfrowane foldery (natywne szyfrowanie ZFS) =====

const encInput = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '7px 10px', color: 'var(--fg)', fontSize: 'var(--fs-sm)', width: '100%', boxSizing: 'border-box' };
const encBytes = b => { const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']; let i = 0; b = b || 0; while (b >= 1024 && i < 5) { b /= 1024; i++; } return (i ? b.toFixed(b >= 10 ? 0 : 1).replace('.', ',') : b) + ' ' + u[i]; };
const encPost = async (path, body) => {
  const r = await fetch('/api/encryption/' + path, { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || (d.error && d.status !== 'busy')) throw new Error(d.error || 'HTTP ' + r.status);
  return d;
};
const encStrength = p => {
  if (!p) return null;
  let s = 0;
  if (p.length >= 12) s++;
  if (p.length >= 16) s++;
  if (/[a-ząćęłńóśźż]/.test(p) && /[A-ZĄĆĘŁŃÓŚŹŻ]/.test(p)) s++;
  if (/\d/.test(p)) s++;
  if (/[^A-Za-z0-9ąćęłńóśźżĄĆĘŁŃÓŚŹŻ]/.test(p)) s++;
  if (p.length < 8) return { t: 'za krótkie (min. 8 znaków)', c: 'var(--err)' };
  return s <= 1 ? { t: 'słabe', c: 'var(--err)' } : s <= 3 ? { t: 'średnie', c: 'var(--warn, #c80)' } : { t: 'mocne', c: 'var(--ok)' };
};

const EncPassFields = ({ pass, setPass, pass2, setPass2, label = 'Hasło' }) => {
  const [show, setShow] = React.useState(false);
  const st = encStrength(pass);
  return (
    <div className="col" style={{ gap: 10 }}>
      <label className="col" style={{ gap: 4, fontSize: 'var(--fs-sm)' }}>
        <span style={{ fontWeight: 500 }}>{label}</span>
        <input type={show ? 'text' : 'password'} style={encInput} value={pass} onChange={e => setPass(e.target.value)} autoComplete="new-password" />
        {st && <span style={{ fontSize: 'var(--fs-xs)', color: st.c }}>Siła hasła: {st.t}</span>}
      </label>
      <label className="col" style={{ gap: 4, fontSize: 'var(--fs-sm)' }}>
        <span style={{ fontWeight: 500 }}>Powtórz hasło</span>
        <input type={show ? 'text' : 'password'} style={encInput} value={pass2} onChange={e => setPass2(e.target.value)} autoComplete="new-password" />
        {pass2 && pass !== pass2 && <span style={{ fontSize: 'var(--fs-xs)', color: 'var(--err)' }}>Hasła się różnią</span>}
      </label>
      <label className="row" style={{ gap: 6, alignItems: 'center', fontSize: 'var(--fs-xs)' }}>
        <input type="checkbox" checked={show} onChange={e => setShow(e.target.checked)} /> pokaż hasło</label>
    </div>
  );
};

const EncCreateDialog = ({ parents, onClose, onDone }) => {
  const usable = parents.filter(p => !p.no_feature);
  const [parent, setParent] = React.useState(usable[0]?.name || '');
  const [name, setName] = React.useState('');
  const [pass, setPass] = React.useState('');
  const [pass2, setPass2] = React.useState('');
  const [ack, setAck] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState('');
  const p = parents.find(x => x.name === parent);
  const nameOk = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(name);
  const ok = p && nameOk && pass.length >= 8 && pass === pass2 && ack && !busy;
  const create = async () => {
    setBusy(true); setErr('');
    try {
      const d = await encPost('create', { parent, name, passphrase: pass });
      window.toast?.success('Utworzono szyfrowany folder ' + (d.mountpoint || d.dataset));
      onDone();
    } catch (e) { setErr(e.message); setBusy(false); }
  };
  return (
    <window.Modal title="Nowy szyfrowany folder" sub="Szyfrowanie ZFS (AES-256), klucz z hasła" onClose={onClose} width={560}
      footer={<><button className="btn sm" onClick={onClose}>Anuluj</button><button className="btn sm primary" disabled={!ok} onClick={create}>{busy ? 'Tworzenie…' : 'Utwórz'}</button></>}>
      <div className="col" style={{ gap: 14 }}>
        <label className="col" style={{ gap: 4, fontSize: 'var(--fs-sm)' }}>
          <span style={{ fontWeight: 500 }}>Gdzie</span>
          <select style={encInput} value={parent} onChange={e => setParent(e.target.value)}>
            {parents.map(x => <option key={x.name} value={x.name} disabled={x.no_feature}>{x.name} ({x.mountpoint}) · wolne {encBytes(x.avail)}{x.no_feature ? ' — pula bez funkcji szyfrowania' : ''}</option>)}
          </select>
        </label>
        <label className="col" style={{ gap: 4, fontSize: 'var(--fs-sm)' }}>
          <span style={{ fontWeight: 500 }}>Nazwa folderu</span>
          <input style={encInput} value={name} onChange={e => setName(e.target.value.trim())} placeholder="np. dokumenty" autoFocus />
          {name && !nameOk
            ? <span style={{ fontSize: 'var(--fs-xs)', color: 'var(--err)' }}>Tylko litery bez polskich znaków, cyfry, kropka, myślnik i podkreślenie.</span>
            : p && name && <span className="dim mono" style={{ fontSize: 'var(--fs-xs)' }}>Ścieżka: {p.mountpoint}/{name}</span>}
        </label>
        <EncPassFields pass={pass} setPass={setPass} pass2={pass2} setPass2={setPass2} />
        <div style={{ padding: '10px 12px', borderRadius: 6, background: 'color-mix(in srgb, var(--err) 8%, transparent)', border: '1px solid color-mix(in srgb, var(--err) 30%, transparent)', fontSize: 'var(--fs-xs)' }}>
          <b>Hasła nie da się odzyskać ani zresetować.</b> Jeśli je zapomnisz, dane w tym folderze przepadną — nikt ich nie odczyta, także administrator. Zapisz hasło w menedżerze haseł.
          <label className="row" style={{ gap: 6, alignItems: 'center', marginTop: 8, fontSize: 'var(--fs-sm)' }}>
            <input type="checkbox" checked={ack} onChange={e => setAck(e.target.checked)} /> Rozumiem, hasło mam zapisane</label>
        </div>
        {err && <div role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{err}</div>}
      </div>
    </window.Modal>
  );
};

const EncUnlockDialog = ({ folder, onClose, onDone }) => {
  const [pass, setPass] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState('');
  const unlock = async e => {
    e?.preventDefault();
    if (!pass) return;
    setBusy(true); setErr('');
    try {
      const d = await encPost('unlock', { dataset: folder.name, passphrase: pass });
      if (d.warning) window.toast?.info(d.warning); else window.toast?.success('Odblokowano ' + (folder.mountpoint || folder.name));
      onDone();
    } catch (e2) { setErr(e2.message); setBusy(false); setPass(''); }
  };
  return (
    <window.Modal title="Odblokuj folder" sub={folder.mountpoint || folder.name} onClose={onClose} width={440}
      footer={<><button className="btn sm" onClick={onClose}>Anuluj</button><button className="btn sm primary" disabled={!pass || busy} onClick={unlock}>{busy ? 'Odblokowywanie…' : 'Odblokuj'}</button></>}>
      <form onSubmit={unlock} className="col" style={{ gap: 8 }}>
        <label className="col" style={{ gap: 4, fontSize: 'var(--fs-sm)' }}>
          <span style={{ fontWeight: 500 }}>Hasło folderu</span>
          <input type="password" style={encInput} value={pass} onChange={e => setPass(e.target.value)} autoFocus autoComplete="current-password" />
        </label>
        {err && <div role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{err}</div>}
        <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>Po odblokowaniu folder jest dostępny w udziałach i menedżerze plików aż do zablokowania albo restartu serwera.</span>
      </form>
    </window.Modal>
  );
};

const EncChangeDialog = ({ folder, onClose, onDone }) => {
  const [pass, setPass] = React.useState('');
  const [pass2, setPass2] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState('');
  const save = async () => {
    setBusy(true); setErr('');
    try { await encPost('change', { dataset: folder.name, passphrase: pass }); window.toast?.success('Zmieniono hasło'); onDone(); }
    catch (e) { setErr(e.message); setBusy(false); }
  };
  return (
    <window.Modal title="Zmień hasło" sub={folder.mountpoint || folder.name} onClose={onClose} width={460}
      footer={<><button className="btn sm" onClick={onClose}>Anuluj</button><button className="btn sm primary" disabled={pass.length < 8 || pass !== pass2 || busy} onClick={save}>{busy ? 'Zapisywanie…' : 'Zmień hasło'}</button></>}>
      <div className="col" style={{ gap: 12 }}>
        <EncPassFields pass={pass} setPass={setPass} pass2={pass2} setPass2={setPass2} label="Nowe hasło" />
        <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>Dane nie są szyfrowane od nowa — zmiana trwa chwilę. Stare hasło przestaje działać od razu.</span>
        {err && <div role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{err}</div>}
      </div>
    </window.Modal>
  );
};

const EncryptedFolders = () => {
  const [confirmEl, confirm] = window.useConfirm();
  const [data, setData] = React.useState(null);
  const [error, setError] = React.useState('');
  const [dlg, setDlg] = React.useState(null); // {kind, folder}
  const load = React.useCallback(async () => {
    try {
      const r = await fetch('/api/encryption', { credentials: 'include' });
      const d = await r.json();
      if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
      setData(d); setError('');
    } catch (e) { setError(e.message); }
  }, []);
  React.useEffect(() => { load(); }, [load]);
  const done = () => { setDlg(null); load(); };

  const lock = async (f, force) => {
    if (!force && !await confirm(`Zablokować ${f.mountpoint || f.name}?`, 'Folder zniknie z udziałów i menedżera plików, dopóki nie podasz hasła.', false, 'Zablokuj')) return;
    try {
      const d = await encPost('lock', { dataset: f.name, force: !!force });
      if (d.status === 'busy') {
        if (await confirm('Folder jest w użyciu', d.error + ' Zablokować mimo to? Programy, które mają otwarte pliki, mogą zgłosić błąd, a niezapisane zmiany w nich przepadną.', true, 'Zablokuj mimo to')) return lock(f, true);
        return;
      }
      window.toast?.success('Zablokowano ' + (f.mountpoint || f.name));
      load();
    } catch (e) { window.toast?.error(e.message); }
  };

  if (!data) return error ? <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div></div> : <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  if (!data.zfs) return <div className="card"><div className="card-body dim">Szyfrowane foldery wymagają ZFS — na tym serwerze nie ma ZFS.</div></div>;
  const locked = data.folders.filter(f => f.keystatus === 'unavailable');
  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {confirmEl}
      {locked.length > 0 && (
        <div role="status" style={{ padding: '12px 16px', borderRadius: 8, background: 'color-mix(in srgb, var(--warn, #c80) 10%, transparent)', border: '1px solid color-mix(in srgb, var(--warn, #c80) 35%, transparent)', fontSize: 'var(--fs-sm)' }}>
          🔒 <b>{locked.length === 1 ? 'Jeden folder jest zablokowany' : `Zablokowane foldery: ${locked.length}`}.</b> Ich dane są niedostępne w udziałach, dopóki ich nie odblokujesz. Po każdym restarcie serwera trzeba podać hasło.
        </div>)}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Szyfrowane foldery</div>
            <div className="card-sub">Dane zapisane na dysku są zaszyfrowane (AES-256). Wyjęty albo skradziony dysk jest bezużyteczny bez hasła. Folder odblokowujesz hasłem w panelu — potem działa jak każdy inny.</div></div>
          <div className="card-actions"><button className="btn primary" disabled={!data.parents.some(p => !p.no_feature)} onClick={() => setDlg({ kind: 'create' })}>Nowy szyfrowany folder</button></div>
        </div>
        {!data.folders.length
          ? <div className="card-body dim">Nie masz jeszcze szyfrowanych folderów.</div>
          : <table className="table">
              <thead><tr><th>Folder</th><th>Zajęte</th><th>Stan</th><th></th></tr></thead>
              <tbody>{data.folders.map(f => {
                const open = f.keystatus === 'available';
                const fileKey = f.keyformat !== 'passphrase' || f.keylocation !== 'prompt';
                return (
                  <tr key={f.name}>
                    <td><div className="mono" style={{ fontWeight: 500 }}>{f.mountpoint || f.name}</div>
                      <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>{f.name}{f.children ? ` · podfoldery: ${f.children}` : ''}{fileKey ? ' · klucz z pliku' : ''}</div></td>
                    <td style={{ fontSize: 'var(--fs-sm)' }}>{open ? encBytes(f.used) : '—'}</td>
                    <td>{open
                      ? <span className="badge ok">🔓 odblokowany</span>
                      : <span className="badge err">🔒 zablokowany</span>}
                      {open && !f.mounted && <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--err)', marginTop: 2 }}>niezamontowany</div>}</td>
                    <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                      {open
                        ? <>
                            {!fileKey && <button className="btn sm" onClick={() => setDlg({ kind: 'change', folder: f })}>Zmień hasło</button>}
                            {!f.mounted && <button className="btn sm" style={{ marginLeft: 6 }} onClick={() => encPost('unlock', { dataset: f.name }).then(load, e => window.toast?.error(e.message))}>Zamontuj</button>}
                            <button className="btn sm" style={{ marginLeft: 6 }} onClick={() => lock(f)}>Zablokuj</button>
                          </>
                        : !fileKey && <button className="btn sm primary" onClick={() => setDlg({ kind: 'unlock', folder: f })}>Odblokuj</button>}
                    </td>
                  </tr>);
              })}</tbody>
            </table>}
        <div className="card-body dim" style={{ fontSize: 'var(--fs-xs)', paddingTop: data.folders.length ? 12 : 0, lineHeight: 1.6 }}>
          Istniejących danych nie da się zaszyfrować na miejscu: utwórz szyfrowany folder i przenieś do niego pliki w menedżerze plików, a udział SMB/NFS skieruj na nową ścieżkę.
          Gdy folder jest zablokowany, nikt nie zapisze nic do jego pustego katalogu — pliki nie trafią przez pomyłkę na niezaszyfrowany dysk.
          Replikacja ZFS wysyła szyfrowane foldery w postaci zaszyfrowanej: drugi serwer przechowuje kopię, ale bez hasła jej nie odczyta.
          {data.parents.some(p => p.no_feature) && <> Pule z wyłączoną funkcją szyfrowania: {[...new Set(data.parents.filter(p => p.no_feature).map(p => p.name.split('/')[0]))].join(', ')} — włączysz ją poleceniem <span className="mono">zpool set feature@encryption=enabled pula</span>.</>}
        </div>
      </div>
      {dlg?.kind === 'create' && <EncCreateDialog parents={data.parents} onClose={() => setDlg(null)} onDone={done} />}
      {dlg?.kind === 'unlock' && <EncUnlockDialog folder={dlg.folder} onClose={() => setDlg(null)} onDone={done} />}
      {dlg?.kind === 'change' && <EncChangeDialog folder={dlg.folder} onClose={() => setDlg(null)} onDone={done} />}
    </div>
  );
};

window.EncryptedFolders = EncryptedFolders;
