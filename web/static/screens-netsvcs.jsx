// ===== Network Services: SSH, Samba, FTP/SFTP, WebDAV =====

const Icon = window.Icon;
const Network = window.Network;
const useConfirm = window.useConfirm; // z screens-services.jsx

// Rzuca Error z komunikatem backendu ({error}) gdy odpowiedź nie jest 2xx
const ensureOk = async (r) => {
  if (r.ok) return r;
  const t = await r.text().catch(() => '');
  let d = null; try { d = JSON.parse(t); } catch {}
  throw new Error(d?.error || d?.message || t.trim().slice(0, 300) || `HTTP ${r.status}`);
};

const inputSt = {
  background:'var(--bg-2)', border:'1px solid var(--line-strong)', borderRadius:5,
  padding:'5px 10px', color:'var(--fg)', fontFamily:'var(--font-mono)', fontSize:'var(--fs-sm)',
  outline:'none', width:'100%'
};

// ---- SSH ----
const SshService = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [running, setRunning] = React.useState(false);
  const [port, setPort] = React.useState('22');
  const [passAuth, setPassAuth] = React.useState(false);
  const [rootLogin, setRootLogin] = React.useState(false);
  const [sftp, setSftp] = React.useState(true);
  const [x11, setX11] = React.useState(false);
  const [keys, setKeys] = React.useState([]);
  const [sessions, setSessions] = React.useState([]);
  const [loading, setLoading] = React.useState(true);
  const [showAddKey, setShowAddKey] = React.useState(false);
  const [newKey, setNewKey] = React.useState('');

  // Ładuj dane z API
  React.useEffect(() => {
    const load = async () => {
      try {
        const [statusR, keysR, connR] = await Promise.all([
          fetch('/services/ssh/status', {credentials:'include'}),
          fetch('/services/ssh/keys', {credentials:'include'}),
          fetch('/services/ssh/connections', {credentials:'include'}),
        ]);
        
        if (statusR.ok) {
          const d = await statusR.json();
          setRunning(d.active);
          setPort(d.port || '22');
          setPassAuth(d.password_auth);
          setRootLogin(d.root_login);
          setSftp(d.sftp_enabled);
          setX11(d.x11_forwarding);
        }
        
        if (keysR.ok) {
          const d = await keysR.json();
          setKeys(d.keys || []);
        }
        
        if (connR.ok) {
          const d = await connR.json();
          // Mapuj dane z API na format oczekiwany przez UI
          const mapped = (d.connections || []).map(conn => ({
            user: conn.user,
            ip: conn.ip,
            since: conn.since || '—',
            cmd: conn.user === 'root' ? 'bash' : 'sshd',
            pid: conn.pid
          }));
          setSessions(mapped);
        }
      } catch(e) {
        console.error('SSH load error:', e);
      } finally {
        setLoading(false);
      }
    };
    
    load();
    const id = setInterval(load, 10000);
    return () => clearInterval(id);
  }, []);

  const toggleService = async (enable) => {
    if (!enable && !await confirmFn('Zatrzymać SSH?', 'Jeśli łączysz się z serwerem przez SSH, utracisz dostęp zdalny.', true)) return;
    try {
      await ensureOk(await fetch('/services/ssh/toggle', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({enable}),
      }));
      setRunning(enable);
    } catch (e) {
      window.toast?.error('Nie udało się zmienić stanu SSH: ' + e.message);
    }
  };

  // Zwraca true przy sukcesie; przy błędzie pokazuje komunikat backendu
  const saveConfig = async (field, value) => {
    try {
      await ensureOk(await fetch('/services/ssh/config', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({[field]: value}),
      }));
      return true;
    } catch (e) {
      window.toast?.error('Błąd zapisu konfiguracji SSH: ' + e.message);
      return false;
    }
  };
  // Przełącznik: zmiana optymistyczna, cofnięta przy błędzie
  const toggleCfg = async (field, cur, setter) => {
    setter(!cur);
    if (!await saveConfig(field, !cur)) setter(cur);
  };

  const reloadKeys = async () => {
    const r = await fetch('/services/ssh/keys', {credentials:'include'});
    if (r.ok) setKeys((await r.json()).keys || []);
  };

  const addKey = async () => {
    if (!newKey.trim()) return;
    try {
      await ensureOk(await fetch('/services/ssh/keys', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({user: 'root', key: newKey.trim()}),
      }));
      setNewKey('');
      setShowAddKey(false);
      window.toast?.success('Klucz dodany');
    } catch (e) {
      window.toast?.error('Błąd dodawania klucza: ' + e.message);
    }
    reloadKeys();
  };

  const deleteKey = async (key) => {
    if (!await confirmFn('Usunąć klucz SSH?', `${key.user || ''} ${key.type || ''} ${key.fingerprint || ''}`.trim(), true)) return;
    try {
      await ensureOk(await fetch('/services/ssh/keys/delete', {
        method: 'DELETE',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({user: key.user, key: key.raw}), // pełna linia authorized_keys
      }));
      setKeys(prev => prev.filter(k => k.raw !== key.raw));
      window.toast?.success('Klucz usunięty');
    } catch (e) {
      window.toast?.error('Błąd usuwania klucza: ' + e.message);
    }
  };

  const killSession = async (pid) => {
    if (!await confirmFn('Zakończyć tę sesję SSH?', `PID ${pid}`, true)) return;
    try {
      await ensureOk(await fetch('/api/storage/exec-command', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({command: `kill ${pid}`}),
      }));
      setSessions(prev => prev.filter(s => s.pid !== pid));
    } catch (e) {
      window.toast?.error('Nie udało się zakończyć sesji: ' + e.message);
    }
  };

  if (loading) return <div className="card"><div style={{padding:40,textAlign:'center'}}>Ładowanie...</div></div>;

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}
      <div className="grid grid-4">
        <div className="kpi">
          <div className="kpi-label">STATUS</div>
          <div className="kpi-value" style={{fontSize:20,color:running?'var(--ok)':'var(--fg-dim)'}}>{running?'ONLINE':'STOPPED'}</div>
          <div className="kpi-foot"><span>port {port}/tcp</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">SESJE</div>
          <div className="kpi-value" style={{color:'var(--accent)'}}>{sessions.length}</div>
          <div className="kpi-foot"><span>aktywne połączenia</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">KLUCZE</div>
          <div className="kpi-value">{keys.length}</div>
          <div className="kpi-foot"><span>authorized_keys</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">FAIL2BAN</div>
          <div className="kpi-value" style={{fontSize:20,color:'var(--ok)'}}>OK</div>
          <div className="kpi-foot"><span>aktywny</span></div>
        </div>
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Konfiguracja SSHD</div><div className="card-sub">/etc/ssh/sshd_config</div></div>
            <div className="card-actions">
              <span className="dim" style={{fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>usługa</span>
              <div className={"toggle "+(running?'on':'')} onClick={()=>toggleService(!running)}/>
            </div>
          </div>
          <div className="card-body col" style={{gap:12}}>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Port</div>
              <input style={{...inputSt,width:120}} value={port} onChange={e=>setPort(e.target.value)} onBlur={e=>saveConfig('port', e.target.value.trim())}
                onKeyDown={e=>{ if (e.key==='Enter') e.currentTarget.blur(); }}/>
            </div>
            <hr className="div"/>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div>
                <div style={{fontWeight:500}}>Uwierzytelnianie hasłem</div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>PasswordAuthentication</div>
              </div>
              <div className={"toggle "+(passAuth?'on':'')} onClick={()=>toggleCfg('password_auth', passAuth, setPassAuth)}/>
            </div>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div>
                <div style={{fontWeight:500}}>Login jako root</div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>PermitRootLogin</div>
              </div>
              <div className={"toggle "+(rootLogin?'on':'')} onClick={()=>toggleCfg('root_login', rootLogin, setRootLogin)}/>
            </div>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div>
                <div style={{fontWeight:500}}>Podsystem SFTP</div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>Subsystem sftp</div>
              </div>
              <div className={"toggle "+(sftp?'on':'')} onClick={()=>toggleCfg('sftp_enabled', sftp, setSftp)}/>
            </div>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div>
                <div style={{fontWeight:500}}>Przekierowanie X11</div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>X11Forwarding</div>
              </div>
              <div className={"toggle "+(x11?'on':'')} onClick={()=>toggleCfg('x11_forwarding', x11, setX11)}/>
            </div>
          </div>
        </div>

        <div className="col" style={{gap:'var(--gutter)'}}>
          <div className="card">
            <div className="card-head">
              <div><div className="card-title">Klucze publiczne</div></div>
              <div className="card-actions">
                <button className="btn sm" onClick={()=>setShowAddKey(s=>!s)}><Icon name="plus" size={12}/> Dodaj klucz</button>
              </div>
            </div>
            <div className="card-body col" style={{gap:8}}>
              {showAddKey && (
                <div style={{marginBottom:4}}>
                  <textarea style={{...inputSt,height:60,resize:'vertical',fontFamily:'var(--font-mono)',fontSize:10}}
                    placeholder="ssh-ed25519 AAAA… user@host"
                    value={newKey} onChange={e=>setNewKey(e.target.value)}/>
                  <div className="row gap-sm" style={{marginTop:6}}>
                    <button className="btn sm primary" onClick={addKey}>Dodaj</button>
                    <button className="btn sm" onClick={()=>setShowAddKey(false)}>Anuluj</button>
                  </div>
                </div>
              )}
              {keys.map((k,i) => (
                <div key={k.raw || i} className="row" style={{padding:'10px 12px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:6,gap:10}}>
                  <Icon name="key" size={15} style={{color:'var(--accent)',flexShrink:0}}/>
                  <div style={{flex:1,minWidth:0}}>
                    <div style={{fontWeight:500}}>{k.user} <span className="chip" style={{marginLeft:4}}>{k.type}</span></div>
                    <div className="mono dim" style={{fontSize:'var(--fs-xs)'}}>{k.fingerprint}</div>
                  </div>
                  <button className="icon-btn" onClick={()=>deleteKey(k)}><Icon name="trash" size={13}/></button>
                </div>
              ))}
            </div>
          </div>

          <div className="card">
            <div className="card-head"><div className="card-title">Aktywne sesje SSH</div></div>
            {sessions.length === 0
              ? <div style={{padding:'20px',textAlign:'center',color:'var(--fg-dim)',fontSize:'var(--fs-sm)'}}>Brak aktywnych sesji</div>
              : <table className="table">
                  <thead><tr><th>Użytkownik</th><th>Adres</th><th>Czas</th><th>Polecenie</th><th></th></tr></thead>
                  <tbody>
                    {sessions.map((s,i) => (
                      <tr key={i}>
                        <td style={{fontWeight:500}}>{s.user}</td>
                        <td className="mono">{s.ip}</td>
                        <td className="mono dim">{s.since}</td>
                        <td className="mono dim">{s.cmd}</td>
                        <td><button className="btn sm danger" onClick={()=>killSession(s.pid)}><Icon name="close" size={11}/> Kill</button></td>
                      </tr>
                    ))}
                  </tbody>
                </table>
            }
          </div>
        </div>
      </div>
    </div>
  );
};

// ---- Samba ----
// 'wszyscy' to tylko etykieta UI — do smb.conf trafia pusty valid_users (= wszyscy uwierzytelnieni)
const sambaValidUsers = (access) =>
  (access || '').split(',').map(x => x.trim()).filter(x => x && x !== 'wszyscy').join(', ');

const SambaService = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [running, setRunning] = React.useState(false);
  const [workgroup, setWorkgroup] = React.useState('WORKGROUP');
  const [netbios, setNetbios] = React.useState('NIMBUS');
  const [guestOk, setGuestOk] = React.useState(false);
  const [shares, setShares] = React.useState([]);
  const [connections, setConnections] = React.useState([]);
  const [loading, setLoading] = React.useState(true);
  const [showAdd, setShowAdd] = React.useState(false);
  const [usersList, setUsersList] = React.useState([]);
  const [groupsList, setGroupsList] = React.useState([]);
  const [presets, setPresets] = React.useState(['wszyscy']);
  const [form, setForm] = React.useState({
    name: '', 
    path: '/mnt/', 
    access: 'wszyscy', 
    rw: true, 
    browseable: true
  });
  const [accessInput, setAccessInput] = React.useState('');
  const [showAccessDropdown, setShowAccessDropdown] = React.useState(false);

  // Ładuj dane z API
  React.useEffect(() => {
    const load = async () => {
      try {
        const [statusR, sharesR, connR, usersR] = await Promise.all([
          fetch('/services/samba/status', {credentials:'include'}),
          fetch('/services/samba/shares', {credentials:'include'}),
          fetch('/services/samba/connections', {credentials:'include'}),
          fetch('/services/samba/users-list', {credentials:'include'}),
        ]);
        
        if (statusR.ok) {
          const d = await statusR.json();
          setRunning(d.active);
          if (d.workgroup) setWorkgroup(d.workgroup);
          if (d.netbios_name) setNetbios(d.netbios_name);
          if (d.guest_ok !== undefined) setGuestOk(d.guest_ok);
        }
        
        if (sharesR.ok) {
          const d = await sharesR.json();
          if (d.shares && d.shares.length > 0) {
            setShares(d.shares.map(s => ({
              name: s.name,
              path: s.path || '/mnt/',
              access: s.valid_users || 'wszyscy',
              rw: !s.read_only,
              browseable: s.browseable !== false,
              clients: 0
            })));
          }
        }
        
        if (usersR.ok) {
          const d = await usersR.json();
          setUsersList(d.users || []);
          setGroupsList(d.groups || []);
          setPresets(d.presets || ['wszyscy']);
        }
        
        if (connR.ok) {
          const d = await connR.json();
          setConnections(d.connections || []);
        }
      } catch(e) {
        console.error('Samba load error:', e);
      } finally {
        setLoading(false);
      }
    };
    
    load();
    const id = setInterval(load, 15000);
    return () => clearInterval(id);
  }, []);

  const addAccessItem = (item) => {
    const currentAccess = form.access.split(',').map(s => s.trim()).filter(Boolean);
    if (!currentAccess.includes(item)) {
      const newAccess = [...currentAccess, item].join(', ');
      setForm(f => ({...f, access: newAccess}));
    }
    setAccessInput('');
    setShowAccessDropdown(false);
  };
  
  const removeAccessItem = (item) => {
    const currentAccess = form.access.split(',').map(s => s.trim()).filter(Boolean);
    const newAccess = currentAccess.filter(i => i !== item).join(', ');
    setForm(f => ({...f, access: newAccess}));
  };
  
  const filteredAccessItems = [
    ...presets.map(p => ({name: p, type: 'preset'})),
    ...usersList.map(u => ({name: u.username, type: 'user', fullname: u.fullname})),
    ...groupsList.map(g => ({name: '@' + g.groupname, type: 'group'})),
  ].filter(item => 
    !accessInput || 
    item.name.toLowerCase().includes(accessInput.toLowerCase())
  ).slice(0, 10);

  const toggleSamba = async () => {
    try {
      await ensureOk(await fetch('/services/samba/toggle', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({enable: !running}),
      }));
      setRunning(!running);
    } catch (e) {
      window.toast?.error('Nie udało się zmienić stanu Samby: ' + e.message);
    }
  };

  const saveSettings = async (over = {}) => {
    try {
      await ensureOk(await fetch('/services/samba/settings', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({workgroup, netbios, guest_ok: guestOk, ...over}),
      }));
      return true;
    } catch (e) {
      window.toast?.error('Błąd zapisu ustawień Samby: ' + e.message);
      return false;
    }
  };

  const toggleGuest = async () => {
    const next = !guestOk;
    setGuestOk(next);
    if (!await saveSettings({guest_ok: next})) setGuestOk(!next);
  };

  const addShare = async () => {
    if (!form.name || !form.path) return;
    try {
      await ensureOk(await fetch('/services/samba/shares/' + encodeURIComponent(form.name), {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({
          path: form.path,
          browseable: form.browseable,
          read_only: !form.rw,
          valid_users: sambaValidUsers(form.access),
          guest_ok: false,
        }),
      }));
    } catch (e) {
      window.toast?.error('Błąd tworzenia udziału: ' + e.message);
      return;
    }
    window.toast?.success('Udział utworzony: ' + form.name);
    setShowAdd(false);
    setForm({name:'', path:'/mnt/', access:'wszyscy', rw:true, browseable:true});
    // Odśwież
    const r = await fetch('/services/samba/shares', {credentials:'include'});
    if (r.ok) {
      const d = await r.json();
      if (d.shares) {
        setShares(d.shares.map(s => ({
          name: s.name, path: s.path || '/mnt/', access: s.valid_users || 'wszyscy',
          rw: !s.read_only, browseable: s.browseable !== false, clients: 0
        })));
      }
    }
  };

  const deleteShare = async (name) => {
    if (!await confirmFn('Usunąć udział ' + name + '?', 'Udział zostanie usunięty z smb.conf. Pliki na dysku pozostaną.', true)) return;
    try {
      await ensureOk(await fetch('/services/samba/shares/' + encodeURIComponent(name), {
        method: 'DELETE',
        credentials: 'include',
      }));
      setShares(prev => prev.filter(s => s.name !== name));
    } catch (e) {
      window.toast?.error('Błąd usuwania udziału: ' + e.message);
    }
  };

  if (loading) {
    return <div className="card" style={{padding:40, textAlign:'center'}}>
      <span className="dot pulse" style={{display:'inline-block',marginRight:8}}/>
      Ładowanie konfiguracji Samby...
    </div>;
  }

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}
      <div className="grid grid-4">
        <div className="kpi">
          <div className="kpi-label">STATUS</div>
          <div className="kpi-value" style={{fontSize:20,color:running?'var(--ok)':'var(--fg-dim)'}}>{running?'ONLINE':'STOPPED'}</div>
          <div className="kpi-foot"><span>SMB · port 445</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">UDZIAŁY</div>
          <div className="kpi-value">{shares.length}</div>
          <div className="kpi-foot"><span>skonfigurowane</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">KLIENCI</div>
          <div className="kpi-value" style={{color:'var(--accent)'}}>{connections.length}</div>
          <div className="kpi-foot"><span>aktywne połączenia</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">PROTOKÓŁ</div>
          <div className="kpi-value" style={{fontSize:18}}>SMB3</div>
          <div className="kpi-foot"><span>szyfrowanie AES-128</span></div>
        </div>
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Konfiguracja globalna</div><div className="card-sub">/etc/samba/smb.conf · [global]</div></div>
            <div className="card-actions">
              <span className="dim" style={{fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>usługa</span>
              <div className={"toggle "+(running?'on':'')} onClick={toggleSamba}/>
            </div>
          </div>
          <div className="card-body col" style={{gap:12}}>
            <div className="grid" style={{gridTemplateColumns:'1fr 1fr',gap:10}}>
              <div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Workgroup</div>
                <input style={inputSt} value={workgroup} onChange={e=>setWorkgroup(e.target.value)} onBlur={()=>saveSettings()}/>
              </div>
              <div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>NetBIOS name</div>
                <input style={inputSt} value={netbios} onChange={e=>setNetbios(e.target.value)} onBlur={()=>saveSettings()}/>
              </div>
            </div>
            <hr className="div"/>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div>
                <div style={{fontWeight:500}}>Dostęp gościa</div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>map to guest = bad user</div>
              </div>
              <div className={"toggle "+(guestOk?'on':'')} onClick={toggleGuest}/>
            </div>
            <hr className="div"/>
            <div style={{background:'var(--bg-2)',borderRadius:6,padding:'10px 12px',fontFamily:'var(--font-mono)',fontSize:'var(--fs-xs)',color:'var(--fg-muted)',lineHeight:1.7}}>
              <div>server min protocol = <span style={{color:'var(--fg)'}}>SMB2</span></div>
              <div>server signing = <span style={{color:'var(--ok)'}}>mandatory</span></div>
              <div>smb encrypt = <span style={{color:'var(--ok)'}}>required</span></div>
              <div>log level = <span style={{color:'var(--fg)'}}>1</span></div>
            </div>
          </div>
        </div>

        <div className="card">
          <div className="card-head"><div className="card-title">Aktywne połączenia</div></div>
          {connections.length === 0
            ? <div style={{padding:'20px',textAlign:'center',color:'var(--fg-dim)',fontSize:'var(--fs-sm)'}}>Brak aktywnych połączeń</div>
            : <table className="table">
                <thead><tr><th>Użytkownik</th><th>Udział</th><th>Adres</th><th>PID</th></tr></thead>
                <tbody>
                  {connections.map((c,i) => (
                    <tr key={i}>
                      <td style={{fontWeight:500}}>{c.user}</td>
                      <td className="mono">{c.share}</td>
                      <td className="mono">{c.client}</td>
                      <td className="mono dim">{c.pid}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
          }
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Udziały SMB</div><div className="card-sub">{shares.length} skonfigurowanych</div></div>
          <div className="card-actions">
            <button className="btn sm primary" onClick={()=>setShowAdd(s=>!s)}>
              <Icon name="plus" size={12}/> Nowy udział
            </button>
          </div>
        </div>
        
        {showAdd && (
          <div style={{padding:'12px var(--pad-card)',borderBottom:'1px solid var(--line)',background:'var(--bg-2)'}}>
            <div style={{display:'grid',gridTemplateColumns:'1fr 1fr 1fr auto auto auto',gap:10,alignItems:'end'}}>
              <div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Nazwa</div>
                <input style={inputSt} value={form.name} onChange={e=>setForm(f=>({...f,name:e.target.value}))} placeholder="np. photos"/>
              </div>
              <div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Ścieżka</div>
                <input style={inputSt} value={form.path} onChange={e=>setForm(f=>({...f,path:e.target.value}))}/>
              </div>
              <div style={{position:'relative'}}>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Dostęp</div>
                <div style={{position:'relative'}}>
                  <input 
                    style={inputSt} 
                    value={accessInput} 
                    onChange={e=>{
                      setAccessInput(e.target.value);
                      setShowAccessDropdown(true);
                    }}
                    onFocus={()=>setShowAccessDropdown(true)}
                    placeholder="Szukaj użytkownika..."
                  />
                  {showAccessDropdown && (
                    <div style={{
                      position:'absolute',top:'100%',left:0,right:0,
                      background:'var(--bg-1)',border:'1px solid var(--line)',
                      borderRadius:5,maxHeight:200,overflowY:'auto',zIndex:100,
                      boxShadow:'0 4px 12px rgba(0,0,0,0.3)'
                    }}>
                      {filteredAccessItems.map((item, i) => (
                        <div 
                          key={i}
                          onClick={() => addAccessItem(item.name)}
                          style={{
                            padding:'6px 10px',cursor:'pointer',fontSize:'var(--fs-sm)',
                            display:'flex',justifyContent:'space-between',alignItems:'center',
                            borderBottom:'1px solid var(--line)',
                            background:'var(--bg-2)'
                          }}
                          onMouseEnter={e=>e.currentTarget.style.background='var(--bg-3)'}
                          onMouseLeave={e=>e.currentTarget.style.background='var(--bg-2)'}
                        >
                          <span>
                            {item.type === 'group' && '👥 '}
                            {item.type === 'user' && '👤 '}
                            {item.type === 'preset' && '⭐ '}
                            {item.name}
                          </span>
                          <span className="dim" style={{fontSize:10}}>
                            {item.type === 'user' && item.fullname}
                            {item.type === 'group' && 'grupa'}
                            {item.type === 'preset' && 'predefiniowany'}
                          </span>
                        </div>
                      ))}
                      {filteredAccessItems.length === 0 && (
                        <div style={{padding:'10px',textAlign:'center',color:'var(--fg-dim)',fontSize:'var(--fs-sm)'}}>
                          Brak wyników
                        </div>
                      )}
                    </div>
                  )}
                </div>
                <div style={{display:'flex',flexWrap:'wrap',gap:4,marginTop:4}}>
                  {form.access.split(',').map(s => s.trim()).filter(Boolean).map((item, i) => (
                    <span key={i} className="chip accent" style={{cursor:'pointer',fontSize:10}}
                      onClick={() => removeAccessItem(item)}>
                      {item} ✕
                    </span>
                  ))}
                </div>
              </div>
              <div style={{textAlign:'center'}}>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:6}}>Zapis</div>
                <div className={"toggle "+(form.rw?'on':'')} onClick={()=>setForm(f=>({...f,rw:!f.rw}))}/>
              </div>
              <div style={{textAlign:'center'}}>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:6}}>Widoczny</div>
                <div className={"toggle "+(form.browseable?'on':'')} onClick={()=>setForm(f=>({...f,browseable:!f.browseable}))}/>
              </div>
              <div className="row gap-sm">
                <button className="btn sm primary" onClick={addShare}>Dodaj</button>
                <button className="btn sm" onClick={()=>{setShowAdd(false);setShowAccessDropdown(false);}}>✕</button>
              </div>
            </div>
          </div>
        )}
        <table className="table">
          <thead><tr><th>Nazwa</th><th>Ścieżka</th><th>Dostęp</th><th>Zapis</th><th>Widoczny</th><th>Klienci</th><th></th></tr></thead>
          <tbody>
            {shares.map((s,i) => (
              <tr key={i}>
                <td><span style={{fontWeight:500}}>{s.name}</span></td>
                <td className="mono dim">{s.path}</td>
                <td className="dim">{s.access}</td>
                <td>{s.rw ? <span className="badge ok">rw</span> : <span className="badge">ro</span>}</td>
                <td>{s.browseable ? <span className="badge ok">tak</span> : <span className="badge">ukryty</span>}</td>
                <td className="mono">{s.clients > 0 ? <span style={{color:'var(--accent)'}}>{s.clients}</span> : <span className="dim">0</span>}</td>
                <td>
                  <div className="row gap-sm">
                    <button className="icon-btn"><Icon name="edit" size={14}/></button>
                    <button className="icon-btn" onClick={()=>deleteShare(s.name)}><Icon name="trash" size={14}/></button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
};

// ---- FTP / SFTP ----
const FtpAddUserDialog = ({ onClose, onAdd }) => {
  const [form, setForm] = React.useState({ name:'', password:'', root:'/mnt/tank', upload:true, download:true, del:false });
  const [saving, setSaving] = React.useState(false);
  
  const set = (k,v) => setForm(f=>({...f,[k]:v}));
  const valid = form.name.trim().length > 0 && form.password.length > 0;
  const permStr = [form.upload&&'upload', form.download&&'download', form.del&&'delete'].filter(Boolean).join(',');

  const handleAdd = async () => {
    if (!valid) return;
    setSaving(true);
    
    try {
      const resp = await fetch('/api/services/ftp-sftp/create-user', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify(form),
      });
      
      await ensureOk(resp);
      onAdd({
        name: form.name,
        root: form.root,
        perm: permStr,
        last: 'nigdy',
      });
      window.toast?.success('Użytkownik FTP utworzony: ' + form.name);
      onClose();
    } catch(e) {
      window.toast?.error('Błąd tworzenia użytkownika: ' + e.message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="modal-back" onClick={e => e.target===e.currentTarget && onClose()}>
      <div className="modal" style={{width:480}} onClick={e=>e.stopPropagation()}>
        <div className="modal-head">
          <div style={{flex:1}}>
            <div style={{fontWeight:600}}>Nowy użytkownik FTP</div>
            <div className="dim" style={{fontSize:'var(--fs-xs)',marginTop:2}}>vsftpd · local_users</div>
          </div>
          <button className="icon-btn" onClick={onClose}><Icon name="close"/></button>
        </div>
        
        <div className="modal-body col" style={{gap:14}}>
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Nazwa użytkownika</div>
            <input style={inputSt} value={form.name} onChange={e=>set('name',e.target.value)} placeholder="np. jan"/>
          </div>
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Hasło</div>
            <input style={inputSt} type="password" value={form.password} onChange={e=>set('password',e.target.value)} placeholder="••••••••"/>
          </div>
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Katalog główny (chroot)</div>
            <input style={inputSt} value={form.root} onChange={e=>set('root',e.target.value)} placeholder="/mnt/tank"/>
          </div>
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:6}}>Uprawnienia</div>
            <div className="col" style={{gap:8}}>
              {[
                ['upload','Wgrywanie plików (upload)'],
                ['download','Pobieranie plików (download)'],
                ['del','Usuwanie plików (delete)']
              ].map(([k,label])=>(
                <label key={k} style={{display:'flex',alignItems:'center',gap:10,cursor:'pointer',fontSize:'var(--fs-sm)'}}>
                  <input type="checkbox" checked={form[k]} onChange={e=>set(k,e.target.checked)}
                    style={{accentColor:'var(--accent)',width:15,height:15}}/>
                  {label}
                </label>
              ))}
            </div>
          </div>
        </div>
        
        <div className="modal-foot">
          <button className="btn sm ghost" onClick={onClose}>Anuluj</button>
          <button className="btn sm primary" disabled={!valid || saving} onClick={handleAdd}>
            <Icon name="plus" size={11}/> {saving ? 'Dodawanie...' : 'Dodaj użytkownika'}
          </button>
        </div>
      </div>
    </div>
  );
};

// Zaktualizowany FtpService
const FtpService = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [running, setRunning] = React.useState(false);
  const [installed, setInstalled] = React.useState(true);
  const [ftps, setFtps] = React.useState(true);
  const [anonOk, setAnonOk] = React.useState(false);
  const [passMin, setPassMin] = React.useState('40000');
  const [passMax, setPassMax] = React.useState('40100');
  const [users, setUsers] = React.useState([]);
  const [sessions, setSessions] = React.useState([]);
  const [loading, setLoading] = React.useState(true);
  const [installing, setInstalling] = React.useState(false);
  const [showAddUser, setShowAddUser] = React.useState(false);

  React.useEffect(() => {
    const load = async () => {
      try {
        const [statusR, usersR, connR] = await Promise.all([
          fetch('/api/services/ftp-sftp/status', {credentials:'include'}),
          fetch('/api/services/ftp-sftp/users', {credentials:'include'}),
          fetch('/api/services/ftp-sftp/connections', {credentials:'include'}),
        ]);
        
        if (statusR.ok) {
          const d = await statusR.json();
          setRunning(d.active);
          setInstalled(d.installed);
          setFtps(d.ftps_enabled);
          setAnonOk(d.anon_ok);
          if (d.passive_min) setPassMin(d.passive_min);
          if (d.passive_max) setPassMax(d.passive_max);
        }
        
        if (usersR.ok) {
          const d = await usersR.json();
          setUsers(d.users || []);
        }
        
        if (connR.ok) {
          const d = await connR.json();
          setSessions(d.connections || []);
        }
      } catch(e) {
        console.error('FTP load error:', e);
      } finally {
        setLoading(false);
      }
    };
    
    load();
    const id = setInterval(load, 15000);
    return () => clearInterval(id);
  }, []);

  const installFTP = async () => {
    setInstalling(true);
    try {
      await ensureOk(await fetch('/api/services/ftp-sftp/install', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({service: 'vsftpd'}),
      }));
      setInstalled(true);
    } catch (e) {
      window.toast?.error('Błąd instalacji FTP: ' + e.message);
    } finally {
      setInstalling(false);
    }
  };

  const toggleService = async () => {
    try {
      await ensureOk(await fetch('/api/services/ftp-sftp/toggle', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({enable: !running}),
      }));
      setRunning(!running);
    } catch (e) {
      window.toast?.error('Nie udało się zmienić stanu FTP: ' + e.message);
    }
  };

  const saveConfig = async (field, value) => {
    try {
      await ensureOk(await fetch('/api/services/ftp-sftp/config', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({[field]: value}),
      }));
      return true;
    } catch (e) {
      window.toast?.error('Błąd zapisu konfiguracji FTP: ' + e.message);
      return false;
    }
  };
  const toggleCfg = async (field, cur, setter) => {
    setter(!cur);
    if (!await saveConfig(field, !cur)) setter(cur);
  };

  const killSession = async (pid) => {
    if (!await confirmFn('Zakończyć sesję FTP?', `PID ${pid}`, true)) return;
    try {
      await ensureOk(await fetch('/api/services/ftp-sftp/kill-connection', {
        method: 'POST',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({pid}),
      }));
      setSessions(prev => prev.filter(s => s.pid !== pid));
    } catch (e) {
      window.toast?.error('Nie udało się zakończyć sesji: ' + e.message);
    }
  };

  const handleAddUser = (newUser) => {
    setUsers(prev => [...prev, newUser]);
  };

  if (loading) return <div className="card" style={{padding:40,textAlign:'center'}}>Ładowanie...</div>;

  if (!installed) {
    return (
      <div className="col" style={{gap:'var(--gutter)'}}>
        <div className="card" style={{padding:40, textAlign:'center'}}>
          <div style={{fontSize:48, marginBottom:16, opacity:0.3}}>📁</div>
          <div className="card-title" style={{marginBottom:8}}>FTP / FTPS nie jest zainstalowany</div>
          <div className="card-sub" style={{marginBottom:20}}>
            Zainstaluj serwer FTP (vsftpd) aby udostępniać pliki przez FTP/FTPS
          </div>
          <button className="btn primary" onClick={installFTP} disabled={installing}>
            <Icon name="download" size={14}/> {installing ? 'Instalowanie...' : 'Zainstaluj vsftpd'}
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}
      {/* KPI */}
      <div className="grid grid-4">
        <div className="kpi">
          <div className="kpi-label">STATUS</div>
          <div className="kpi-value" style={{fontSize:20,color:running?'var(--ok)':'var(--fg-dim)'}}>{running?'ONLINE':'STOPPED'}</div>
          <div className="kpi-foot"><span>FTP/FTPS · port 21</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">TRYB</div>
          <div className="kpi-value" style={{fontSize:18,color:ftps?'var(--ok)':'var(--warn)'}}>{ftps?'FTPS':'FTP'}</div>
          <div className="kpi-foot"><span>{ftps?'TLS':'plain'}</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">UŻYTKOWNICY</div>
          <div className="kpi-value">{users.length}</div>
          <div className="kpi-foot"><span>skonfigurowanych</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">SESJE</div>
          <div className="kpi-value">{sessions.length}</div>
          <div className="kpi-foot"><span>aktywne</span></div>
        </div>
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Konfiguracja vsftpd</div><div className="card-sub">/etc/vsftpd.conf</div></div>
            <div className="card-actions">
              <span className="dim" style={{fontSize:'var(--fs-xs)'}}>usługa</span>
              <div className={"toggle "+(running?'on':'')} onClick={toggleService}/>
            </div>
          </div>
          <div className="card-body col" style={{gap:12}}>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div>
                <div style={{fontWeight:500}}>SSL/TLS (FTPS)</div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>ssl_enable</div>
              </div>
              <div className={"toggle "+(ftps?'on':'')} onClick={()=>toggleCfg('ftps_enabled', ftps, setFtps)}/>
            </div>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div>
                <div style={{fontWeight:500}}>Dostęp anonimowy</div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>anonymous_enable</div>
              </div>
              <div className={"toggle "+(anonOk?'on':'')} onClick={()=>toggleCfg('anon_ok', anonOk, setAnonOk)}/>
            </div>
            <hr className="div"/>
            <div className="grid" style={{gridTemplateColumns:'1fr 1fr',gap:10}}>
              <div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Port pasywny min</div>
                <input style={inputSt} value={passMin} onChange={e=>setPassMin(e.target.value)} onBlur={e=>saveConfig('passive_min', e.target.value.trim())}/>
              </div>
              <div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Port pasywny max</div>
                <input style={inputSt} value={passMax} onChange={e=>setPassMax(e.target.value)} onBlur={e=>saveConfig('passive_max', e.target.value.trim())}/>
              </div>
            </div>
          </div>
        </div>

        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Użytkownicy FTP</div></div>
            <div className="card-actions">
              <button className="btn sm primary" onClick={()=>setShowAddUser(true)}>
                <Icon name="plus" size={12}/> Dodaj
              </button>
            </div>
          </div>
          <table className="table">
            <thead><tr><th>Użytkownik</th><th>Katalog główny</th><th>Uprawnienia</th><th>Ostatnie logowanie</th></tr></thead>
            <tbody>
              {users.length === 0 && (
                <tr><td colSpan={4} style={{textAlign:'center',padding:20,color:'var(--fg-dim)'}}>Brak użytkowników FTP</td></tr>
              )}
              {users.map((u,i) => (
                <tr key={i}>
                  <td style={{fontWeight:500}}>{u.name}</td>
                  <td className="mono dim">{u.root}</td>
                  <td style={{fontSize:'var(--fs-xs)'}}>{u.perm}</td>
                  <td className="mono dim">{u.last}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {sessions.length > 0 && (
            <div style={{padding:'var(--pad-card)',borderTop:'1px solid var(--line)'}}>
              <div style={{fontWeight:500,marginBottom:8}}>Aktywne sesje</div>
              <table className="table">
                <thead><tr><th>Użytkownik</th><th>IP</th><th></th></tr></thead>
                <tbody>
                  {sessions.map((s,i) => (
                    <tr key={i}>
                      <td>{s.user}</td>
                      <td className="mono">{s.ip}</td>
                      <td><button className="btn sm danger" onClick={()=>killSession(s.pid)}>Kill</button></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </div>

      {showAddUser && (
        <FtpAddUserDialog 
          onClose={()=>setShowAddUser(false)} 
          onAdd={handleAddUser}
        />
      )}
    </div>
  );
};

// ---- WebDAV ----
// ─── InstallBanner (copy for netsvcs context) ───────────────────────────────
const InstallBannerNetSvc = ({ name, icon='download', desc, packages=[], installEndpoint, onInstalled, docsUrl }) => {
  const [installing, setInstalling] = React.useState(false);
  const [log, setLog] = React.useState([]);
  const [err, setErr] = React.useState('');
  const doInstall = async () => {
    setInstalling(true); setErr('');
    setLog([`apt install ${packages.join(' ')}…`]);
    try {
      const r = await fetch(installEndpoint, {method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({packages})});
      if (r.ok) { setLog(l=>[...l,'✓ Instalacja zakończona']); setTimeout(()=>onInstalled&&onInstalled(),800); }
      else { const t = await r.text().catch(()=>''); setErr('Błąd: '+(t||r.status)); }
    } catch(e) { setErr('Błąd: '+e.message); }
    finally { setInstalling(false); }
  };
  return (
    <div className="card" style={{padding:40,textAlign:'center'}}>
      <Icon name={icon} size={48} style={{opacity:.2,display:'block',margin:'0 auto 20px'}}/>
      <div style={{fontWeight:700,fontSize:'var(--fs-lg)',marginBottom:10}}>{name} nie jest zainstalowany</div>
      <div style={{color:'var(--fg-muted)',fontSize:'var(--fs-sm)',maxWidth:560,margin:'0 auto 24px',lineHeight:1.7}}>{desc}</div>
      <div style={{display:'flex',gap:10,flexWrap:'wrap',justifyContent:'center',marginBottom:20}}>
        {packages.map(p=><span key={p} className="chip mono" style={{fontSize:13,padding:'4px 12px'}}>{p}</span>)}
      </div>
      {log.length>0&&<div style={{background:'var(--bg)',borderRadius:7,padding:'10px 14px',fontFamily:'var(--font-mono)',fontSize:'var(--fs-xs)',lineHeight:1.7,maxHeight:80,overflowY:'auto',border:'1px solid var(--line)',textAlign:'left',maxWidth:480,margin:'0 auto 16px'}}>{log.map((l,i)=><div key={i} style={{color:l.startsWith('✓')?'var(--ok)':l.startsWith('✗')?'var(--err)':'var(--fg-muted)'}}>{l}</div>)}</div>}
      {err&&<div style={{color:'var(--err)',fontSize:'var(--fs-sm)',marginBottom:12}}>{err}</div>}
      <div className="row gap-sm" style={{justifyContent:'center'}}>
        <button className="btn primary" onClick={doInstall} disabled={installing} style={{padding:'9px 24px',fontSize:'var(--fs-base)'}}>
          <Icon name="download" size={14}/> {installing?'Instalowanie…':'Zainstaluj '+name}
        </button>
        {docsUrl&&<a href={docsUrl} target="_blank" rel="noopener noreferrer" className="btn" style={{padding:'9px 16px'}}>Dokumentacja ↗</a>}
      </div>
      <div style={{marginTop:12,fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>Wymaga uprawnień root · instalacja przez apt</div>
    </div>
  );
};

const WebDavNotInstalled = ({ onInstall }) => {
  const [installing, setInstalling] = React.useState(false);
  const [log, setLog] = React.useState([]);
  const [err, setErr] = React.useState('');
  const logRef = React.useRef(null);

  const packages = ['apache2', 'apache2-utils', 'libapache2-mod-dav', 'certbot', 'python3-certbot-apache'];

  const runInstall = async () => {
    setInstalling(true);
    setErr('');
    setLog(['Rozpoczynanie instalacji WebDAV...']);
    
    try {
      // Brak dedykowanego endpointu instalacji WebDAV — pakiety instalowane po kolei
      // przez /api/packages/install (strumień tekstu kończący się [OK] lub [ERROR]).
      for (const name of packages) {
        setLog(prev => [...prev, `apt-get install ${name}…`]);
        const res = await fetch('/api/packages/install', {
          method: 'POST',
          credentials: 'include',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name })
        });
        const out = await res.text().catch(() => '');
        if (!res.ok || !out.includes('[OK]')) {
          let d = null; try { d = JSON.parse(out); } catch {}
          throw new Error(`${name}: ` + (d?.error || out.trim().split('\n').slice(-3).join(' ') || `HTTP ${res.status}`));
        }
        setLog(prev => [...prev, `✓ ${name}`]);
      }
      setLog(prev => [...prev, '✓ Instalacja pakietów WebDAV zakończona pomyślnie']);
      setTimeout(() => onInstall?.(), 800);
    } catch (e) {
      setErr(`Błąd: ${e.message}`);
    } finally {
      setInstalling(false);
    }
  };

  if (installing) {
    return (
      <div className="col" style={{ gap: 'var(--gutter)' }}>
        <div className="card">
          <div className="card-head">
            <div>
              <div className="card-title">apt install apache2 libapache2-mod-dav</div>
              <div className="card-sub">apache2 · mod_dav · mod_ssl · certbot</div>
            </div>
            <div className="card-actions">
              <span className="badge warn">
                <span className="dot pulse" /> Instalowanie…
              </span>
            </div>
          </div>
          <div
            ref={logRef}
            style={{
              padding: '14px 18px',
              fontFamily: 'var(--font-mono)',
              fontSize: 'var(--fs-xs)',
              lineHeight: 1.8,
              background: 'var(--bg)',
              minHeight: 320,
              maxHeight: 460,
              overflowY: 'auto',
              color: 'var(--fg-muted)'
            }}
          >
            {log.map((line, i) => (
              <div key={i} style={{ color: line.startsWith('✓') ? 'var(--ok)' : 'var(--fg-muted)' }}>
                {line}
              </div>
            ))}
            <span style={{ color: 'var(--accent)' }}>█</span>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {/* Hero section z gradientem */}
      <div
        style={{
          borderRadius: 12,
          overflow: 'hidden',
          position: 'relative',
          background: 'linear-gradient(135deg, oklch(0.18 0.04 170) 0%, oklch(0.13 0.03 190) 100%)',
          border: '1px solid oklch(0.65 0.15 170 / 0.2)',
          padding: '36px 40px'
        }}
      >
        <svg
          style={{ position: 'absolute', inset: 0, width: '100%', height: '100%', opacity: 0.04, pointerEvents: 'none' }}
          viewBox="0 0 400 200"
          preserveAspectRatio="xMidYMid slice"
        >
          {[0, 50, 100, 150, 200, 250, 300, 350, 400].map(x => (
            <line key={x} x1={x} y1="0" x2={x} y2="200" stroke="white" strokeWidth="1" />
          ))}
          {[0, 40, 80, 120, 160, 200].map(y => (
            <line key={y} x1="0" y1={y} x2="400" y2={y} stroke="white" strokeWidth="1" />
          ))}
        </svg>
        <div style={{ position: 'relative', display: 'flex', alignItems: 'center', gap: 32, flexWrap: 'wrap' }}>
          <div
            style={{
              width: 72,
              height: 72,
              borderRadius: 18,
              flexShrink: 0,
              background: 'oklch(0.55 0.18 170 / 0.25)',
              border: '1px solid oklch(0.65 0.15 170 / 0.4)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center'
            }}
          >
            <Icon name="network" size={32} style={{ color: 'oklch(0.75 0.15 170)' }} />
          </div>
          <div style={{ flex: 1, minWidth: 220 }}>
            <div style={{ fontSize: 22, fontWeight: 700, color: 'var(--fg)', marginBottom: 6 }}>
              WebDAV nie jest zainstalowany
            </div>
            <div style={{ fontSize: 'var(--fs-sm)', color: 'var(--fg-muted)', lineHeight: 1.7, maxWidth: 520 }}>
              WebDAV (Apache <span style={{ color: 'oklch(0.75 0.15 170)', fontFamily: 'var(--font-mono)' }}>mod_dav</span>) umożliwia dostęp do plików przez przeglądarkę i klientów DAV — kompatybilny z Windows, macOS, Android i aplikacjami chmurowymi.
            </div>
          </div>
          <button
            className="btn primary"
            style={{ padding: '10px 24px', fontSize: 'var(--fs-sm)', flexShrink: 0 }}
            onClick={runInstall}
          >
            <Icon name="download" size={14} /> Zainstaluj WebDAV
          </button>
        </div>
      </div>

      {/* Karty informacyjne */}
      <div className="grid grid-3">
        {[
          { icon: 'network', title: 'Dostęp przez HTTP/HTTPS', desc: 'Montuj foldery jak dysk sieciowy w Windows, macOS i Linux bez dodatkowego oprogramowania.' },
          { icon: 'shield', title: 'SSL/TLS + Let\'s Encrypt', desc: 'Automatyczny certyfikat HTTPS przez certbot — szyfrowana transmisja danych out-of-the-box.' },
          { icon: 'key', title: 'Basic i Digest auth', desc: 'Uwierzytelnianie per ścieżka URL — kontroluj dostęp dla poszczególnych użytkowników.' }
        ].map(({ icon, title, desc }) => (
          <div key={title} className="card" style={{ padding: '18px 20px' }}>
            <div
              style={{
                width: 36,
                height: 36,
                borderRadius: 9,
                marginBottom: 12,
                background: 'oklch(0.55 0.15 170 / 0.12)',
                border: '1px solid oklch(0.55 0.15 170 / 0.2)',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center'
              }}
            >
              <Icon name={icon} size={17} style={{ color: 'oklch(0.72 0.15 170)' }} />
            </div>
            <div style={{ fontWeight: 600, fontSize: 'var(--fs-sm)', marginBottom: 5 }}>{title}</div>
            <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-muted)', lineHeight: 1.65 }}>{desc}</div>
          </div>
        ))}
      </div>

      {/* Tabela pakietów i funkcje */}
      <div className="grid grid-2">
        <div className="card">
          <div className="card-head">
            <div>
              <div className="card-title">Pakiety do instalacji</div>
              <div className="card-sub">apt install apache2 libapache2-mod-dav · 5 pakietów · ~4.8 MB</div>
            </div>
          </div>
          <table className="table">
            <thead>
              <tr>
                <th>Pakiet</th>
                <th>Wersja</th>
                <th>Rozmiar</th>
                <th>Opis</th>
              </tr>
            </thead>
            <tbody>
              {[
                { name: 'apache2', ver: '2.4.58-1ubuntu1', size: '1.9 MB', desc: 'Serwer HTTP Apache2' },
                { name: 'apache2-utils', ver: '2.4.58-1ubuntu1', size: '0.4 MB', desc: 'Narzędzia (htpasswd, ab)' },
                { name: 'libapache2-mod-dav', ver: '2.4.58-1ubuntu1', size: '0.3 MB', desc: 'Moduł WebDAV (mod_dav)' },
                { name: 'certbot', ver: '2.10.0-1', size: '1.2 MB', desc: 'Klient Let\'s Encrypt' },
                { name: 'python3-certbot-apache', ver: '2.10.0-1', size: '1.0 MB', desc: 'Plugin certbot dla Apache' }
              ].map(p => (
                <tr key={p.name}>
                  <td><span className="mono" style={{ fontWeight: 600 }}>{p.name}</span></td>
                  <td className="mono dim" style={{ fontSize: 'var(--fs-xs)' }}>{p.ver}</td>
                  <td className="mono dim">{p.size}</td>
                  <td style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-muted)' }}>{p.desc}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        <div className="card">
          <div className="card-head">
            <div>
              <div className="card-title">Po instalacji dostępne będą</div>
              <div className="card-sub">funkcje panelu WebDAV</div>
            </div>
          </div>
          <div className="card-body col" style={{ gap: 9 }}>
            {[
              ['Ścieżki WebDAV', 'Twórz i zarządzaj udziałami DAV w panelu graficznym'],
              ['HTTPS / Let\'s Encrypt', 'Automatyczne certyfikaty SSL z auto-odnowieniem'],
              ['Autoryzacja per ścieżka', 'Basic lub Digest auth dla każdego udziału osobno'],
              ['Instrukcje klientów', 'Gotowe polecenia dla Windows, macOS, Linux i Android'],
              ['Blokowanie DAV (locks)', 'Zarządzanie blokadami plików /var/lock/dav'],
              ['Integracja z mod_ssl', 'TLS 1.2/1.3, HSTS i przekierowanie HTTP→HTTPS']
            ].map(([k, v]) => (
              <div key={k} className="row" style={{ gap: 10, alignItems: 'flex-start', fontSize: 'var(--fs-sm)' }}>
                <span style={{ color: 'var(--ok)', flexShrink: 0, marginTop: 2 }}>
                  <Icon name="check" size={13} />
                </span>
                <div>
                  <span style={{ fontWeight: 500 }}>{k}</span>
                  <span style={{ color: 'var(--fg-muted)' }}> — {v}</span>
                </div>
              </div>
            ))}
          </div>
        </div>
      </div>

      {/* Błąd instalacji */}
      {err && (
        <div className="card" style={{ borderColor: 'var(--err)', background: 'oklch(0.25 0.12 20 / 0.15)' }}>
          <div className="card-head">
            <div className="card-title" style={{ color: 'var(--err)' }}>Błąd instalacji</div>
          </div>
          <div style={{ padding: '0 20px 16px', color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{err}</div>
        </div>
      )}

      {/* Główny przycisk instalacji */}
      <div style={{ display: 'flex', justifyContent: 'center', padding: '4px 0' }}>
        <button className="btn primary" style={{ padding: '11px 36px', fontSize: 'var(--fs-base)' }} onClick={runInstall}>
          <Icon name="download" size={14} /> apt install apache2 libapache2-mod-dav certbot
        </button>
      </div>
    </div>
  );
};

const WebDavService = () => {
  const [webdavInstalled, setWebdavInstalled] = React.useState(null); // null = checking
  const [running, setRunning] = React.useState(false);
  const [ssl, setSsl] = React.useState(true);
  const [digest, setDigest] = React.useState(false);
  const [shares, setShares] = React.useState([
    { path:'/dav/media',  local:'/mnt/tank/media',   auth:'basic', rw:false, users:'wszyscy' },
    { path:'/dav/docs',   local:'/mnt/tank/docs',    auth:'basic', rw:true,  users:'kuba, ania' },
    { path:'/dav/cloud',  local:'/mnt/fast/nextcloud',auth:'digest',rw:true,  users:'nextcloud' },
  ]);
  const [showAdd, setShowAdd] = React.useState(false);
  const [form, setForm] = React.useState({path:'/dav/', local:'/mnt/', auth:'basic', rw:true, users:'wszyscy'});

  const addShare = () => {
    if (!form.path || !form.local) return;
    setShares(s => [...s, {...form}]);
    setShowAdd(false);
  };

  const baseUrl = ssl ? 'https://nimbus.lan' : 'http://nimbus.lan';

  React.useEffect(()=>{
    // Sprawdź czy apache2 + mod_dav jest zainstalowany
    fetch('/services/webdav/status',{credentials:'include'})
      .then(r=>{
        if(!r.ok) { setWebdavInstalled(false); return null; }
        return r.json();
      })
      .then(d=>{
        if(!d) return;
        // installed: false oznacza brak apache2
        const installed = d.installed !== false;
        setWebdavInstalled(installed);
        if(d.active !== undefined) setRunning(d.active);
      })
      .catch(()=>{
        // Brak endpointu = serwis nie istnieje w backendzie = nie zainstalowany
        setWebdavInstalled(false);
      });
  },[]);

  // Pokaż spinner podczas sprawdzania
  if (webdavInstalled === null) return (
    <div style={{padding:60,textAlign:'center',color:'var(--fg-dim)'}}>
      <div style={{width:18,height:18,border:'2px solid var(--line-strong)',borderTopColor:'var(--accent)',
        borderRadius:'50%',animation:'_spin .6s linear infinite',margin:'0 auto 12px'}}/>
      <div style={{fontFamily:'var(--font-mono)',fontSize:'var(--fs-sm)'}}>Sprawdzanie WebDAV…</div>
    </div>
  );
  
  if (webdavInstalled === false) {
    return <WebDavNotInstalled onInstall={() => setWebdavInstalled(true)} />;
  }

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      <div className="grid grid-4">
        <div className="kpi">
          <div className="kpi-label">STATUS</div>
          <div className="kpi-value" style={{fontSize:20,color:running?'var(--ok)':'var(--fg-dim)'}}>{running?'ONLINE':'STOPPED'}</div>
          <div className="kpi-foot"><span>Apache mod_dav · port {ssl?'443':'80'}</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">SSL/TLS</div>
          <div className="kpi-value" style={{fontSize:20,color:ssl?'var(--ok)':'var(--warn)'}}>{ssl?'HTTPS':'HTTP'}</div>
          <div className="kpi-foot"><span>{ssl?'Let\'s Encrypt · 78d':'niezaszyfrowane'}</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">ŚCIEŻKI</div>
          <div className="kpi-value">{shares.length}</div>
          <div className="kpi-foot"><span>skonfigurowane</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">AUTORYZACJA</div>
          <div className="kpi-value" style={{fontSize:18}}>{digest?'Digest':'Basic'}</div>
          <div className="kpi-foot"><span>HTTP auth</span></div>
        </div>
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Konfiguracja serwera</div><div className="card-sub">Apache mod_dav + mod_ssl</div></div>
            <div className="card-actions">
              <span className="dim" style={{fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>usługa</span>
              <div className={"toggle "+(running?'on':'')} onClick={()=>setRunning(r=>!r)}/>
            </div>
          </div>
          <div className="card-body col" style={{gap:12}}>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div>
                <div style={{fontWeight:500}}>HTTPS / SSL</div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>mod_ssl · certbot Let's Encrypt</div>
              </div>
              <div className={"toggle "+(ssl?'on':'')} onClick={()=>setSsl(v=>!v)}/>
            </div>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div>
                <div style={{fontWeight:500}}>Digest auth (zamiast Basic)</div>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>mod_auth_digest</div>
              </div>
              <div className={"toggle "+(digest?'on':'')} onClick={()=>setDigest(v=>!v)}/>
            </div>
            <hr className="div"/>
            <div style={{background:'var(--bg-2)',borderRadius:6,padding:'10px 12px',fontFamily:'var(--font-mono)',fontSize:'var(--fs-xs)',color:'var(--fg-muted)',lineHeight:1.7}}>
              <div>ServerName <span style={{color:'var(--fg)'}}>nimbus.lan</span></div>
              <div>DavLockDB <span style={{color:'var(--fg)'}}>/var/lock/dav</span></div>
              <div>LimitXMLRequestBody <span style={{color:'var(--fg)'}}>10M</span></div>
            </div>
          </div>
        </div>

        <div className="card">
          <div className="card-head"><div className="card-title">Jak podłączyć klienta</div></div>
          <div className="card-body col" style={{gap:10}}>
            {[
              {label:'Windows (File Explorer)',  cmd:`\\\\nimbus.lan\\dav\\docs`},
              {label:'macOS (Finder → Połącz)', cmd:`${baseUrl}/dav/docs`},
              {label:'Linux (davfs2)',            cmd:`mount -t davfs ${baseUrl}/dav/docs /mnt/dav`},
              {label:'Android (DAVx5)',           cmd:`${baseUrl}/dav/`},
            ].map((x,i) => (
              <div key={i} style={{background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:6,padding:'8px 12px'}}>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:3}}>{x.label}</div>
                <div className="mono" style={{fontSize:'var(--fs-xs)',wordBreak:'break-all'}}>{x.cmd}</div>
              </div>
            ))}
          </div>
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Ścieżki WebDAV</div></div>
          <div className="card-actions">
            <button className="btn sm primary" onClick={()=>setShowAdd(s=>!s)}><Icon name="plus" size={12}/> Dodaj ścieżkę</button>
          </div>
        </div>
        {showAdd && (
          <div style={{padding:'12px var(--pad-card)',borderBottom:'1px solid var(--line)',background:'var(--bg-2)',display:'grid',gridTemplateColumns:'1fr 1fr 1fr auto auto auto',gap:10,alignItems:'end'}}>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Ścieżka URL</div>
              <input style={inputSt} value={form.path} onChange={e=>setForm(f=>({...f,path:e.target.value}))} placeholder="/dav/..."/>
            </div>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Katalog lokalny</div>
              <input style={inputSt} value={form.local} onChange={e=>setForm(f=>({...f,local:e.target.value}))}/>
            </div>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Użytkownicy</div>
              <input style={inputSt} value={form.users} onChange={e=>setForm(f=>({...f,users:e.target.value}))}/>
            </div>
            <div style={{textAlign:'center'}}>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:6}}>Zapis</div>
              <div className={"toggle "+(form.rw?'on':'')} onClick={()=>setForm(f=>({...f,rw:!f.rw}))}/>
            </div>
            <div className="row gap-sm">
              <button className="btn sm primary" onClick={addShare}>Dodaj</button>
              <button className="btn sm" onClick={()=>setShowAdd(false)}>✕</button>
            </div>
          </div>
        )}
        <table className="table">
          <thead><tr><th>URL</th><th>Katalog</th><th>Auth</th><th>Dostęp</th><th>Tryb</th><th></th></tr></thead>
          <tbody>
            {shares.map((s,i) => (
              <tr key={i}>
                <td className="mono">{baseUrl}<span style={{color:'var(--accent)'}}>{s.path}</span></td>
                <td className="mono dim">{s.local}</td>
                <td><span className="chip">{s.auth}</span></td>
                <td className="dim">{s.users}</td>
                <td>{s.rw ? <span className="badge ok">rw</span> : <span className="badge">ro</span>}</td>
                <td>
                  <div className="row gap-sm">
                    <button className="icon-btn"><Icon name="edit" size={14}/></button>
                    <button className="icon-btn" onClick={()=>setShares(sh=>sh.filter((_,j)=>j!==i))}><Icon name="trash" size={14}/></button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
};

window.SshService = SshService;
window.SambaService = SambaService;
window.FtpService = FtpService;
window.WebDavService = WebDavService;
