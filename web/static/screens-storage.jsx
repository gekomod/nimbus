const useStore = window.useStore;
const storeSet = window.storeSet;

const fmtMbps = (v) => {
  if (!v || v < 0.001) return '—';
  if (v >= 1024) return (v/1024).toFixed(1) + ' GB/s';
  if (v >= 1)    return Math.round(v) + ' MB/s';
  if (v >= 0.001)return Math.round(v*1024) + ' KB/s';
  return '—';
};
const fmtIops = (v) => (!v || v <= 0) ? '—' : Math.round(v).toLocaleString('pl');

const inputCss = {
  width:'100%', background:'var(--bg-1)', border:'1px solid var(--line)',
  color:'var(--fg)', padding:'8px 10px', borderRadius:5,
  fontSize:'var(--fs-sm)', fontFamily:'var(--font-mono)', outline:'none',
};

// ── Helper wyświetlania rozmiarów ZFS (wartości w TB z parseZFSSize) ────────
// parseZFSSize: T→v, G→v/1024, M→v/1024², K→v/1024³ — czyli zawsze TB
// Wyświetlaj w GB jeśli < 1 TB, w TB jeśli >= 1 TB
// fmtSize — przyjmuje GB, wyświetla czytelnie
const fmtSize = (gb) => {
  if (!gb || gb <= 0) return '—';
  if (gb < 1)    return (gb * 1024).toFixed(0) + ' MB';
  if (gb < 1000) return gb.toFixed(1) + ' GB';
  return (gb / 1024).toFixed(2) + ' TB';
};

// ── Komponenty UI ─────────────────────────────────────────────────────────────
const Modal = ({ title, sub, onClose, footer, children, width=620 }) => (
  <div style={{position:'fixed',inset:0,background:'rgba(0,0,0,0.55)',backdropFilter:'blur(4px)',
    display:'flex',alignItems:'center',justifyContent:'center',zIndex:9000}} onClick={onClose}>
    <div className="card" style={{width,maxWidth:'92vw',maxHeight:'88vh',display:'flex',flexDirection:'column'}} onClick={e=>e.stopPropagation()}>
      <div className="card-head">
        <div>
          <div className="card-title">{title}</div>
          {sub && <div className="card-sub">{sub}</div>}
        </div>
        <button className="icon-btn" onClick={onClose}><Icon name="close"/></button>
      </div>
      <div style={{padding:'18px 20px',overflow:'auto',flex:1}}>{children}</div>
      {footer && <div className="row" style={{padding:'12px 18px',borderTop:'1px solid var(--line)',justifyContent:'flex-end',gap:8}}>{footer}</div>}
    </div>
  </div>
);

const Field = ({ label, hint, children }) => (
  <div className="col" style={{gap:5,marginBottom:14}}>
    <label style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',letterSpacing:'.04em',textTransform:'uppercase',fontWeight:500}}>{label}</label>
    {children}
    {hint && <div className="dim" style={{fontSize:11}}>{hint}</div>}
  </div>
);

const KV = ({ k, v }) => (
  <div className="row" style={{justifyContent:'space-between',gap:16}}>
    <span className="dim" style={{fontSize:'var(--fs-sm)'}}>{k}</span>
    <span style={{fontSize:'var(--fs-sm)'}}>{v}</span>
  </div>
);

const Mini = ({ label, v }) => (
  <div style={{padding:'8px 10px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5}}>
    <div style={{fontSize:9,letterSpacing:'0.08em',color:'var(--fg-dim)',textTransform:'uppercase',fontWeight:500}}>{label}</div>
    <div className="mono" style={{fontSize:13,marginTop:2}}>{v}</div>
  </div>
);

// ── Storage root ──────────────────────────────────────────────────────────────
const Storage = () => {
  const [tab,           setTab]           = React.useState(()=>{const target=window.__nimbusStorageTab;delete window.__nimbusStorageTab;return ['jobs','pools','disks','mounts'].includes(target)?target:'overview'});
  const [selectedPool,  setSelectedPool]  = React.useState(null);
  const [selectedDisk,  setSelectedDisk]  = React.useState(null);
  const [formatTarget,  setFormatTarget]  = React.useState(null);
  const [mountTarget,   setMountTarget]   = React.useState(null);
  const [showFstab,     setShowFstab]     = React.useState(false);
  const [showAddMount,  setShowAddMount]  = React.useState(false);
  const [unmountTarget, setUnmountTarget] = React.useState(null);

  const [showCreatePool,setShowCreatePool]=React.useState(false);
  const [ssacliDisk,setSsacliDisk]=React.useState(null);
  React.useEffect(()=>{const h=e=>setSsacliDisk(e.detail);window.addEventListener('nimbus-ssacli-open',h);return()=>window.removeEventListener('nimbus-ssacli-open',h)},[]);

  // Ładuj dane przy mount i co 10s
  const [devices, setDevices] = React.useState([]);
  const [storageError,setStorageError]=React.useState('');
  React.useEffect(() => {
    const load = () => (window.nimbusStorageFetch||fetch)('/api/storage/devices',{credentials:'include'})
      .then(async r=>{const d=await r.json();if(!r.ok)throw new Error(d.error||'Nie można odczytać magazynu');return d;})
      .then(data => {
        if (!data || !data.devices) return;setStorageError('');

        // Niezamontowany dysk z istniejącym FS też musi trafić tutaj — aby dało się go zamontować.
        // has_mounted_parts pochodzi z backendu (storage.go sprawdza children lsblk)
        const isUnassigned = (d) =>
          d.type === 'disk' &&
          !d.pool &&
          !d.has_mounted_parts &&
          !d.mount;

        const allDisks   = data.devices.filter(d => d.type === 'disk');
        const unassigned = allDisks.filter(d => isUnassigned(d));
        storeSet('DISKS', allDisks.map(d => ({
          bay:    d.bay,
          model:  d.model  || '—',
          serial: d.serial || '—',
          size:   d.size   || '—',
          pool:   d.pool   || '—',
          pool_health: d.pool_health || '',
          pool_suspended: !!d.pool_suspended,
          pool_suspended_disk: !!d.pool_suspended_disk,
          type:   d.tran === 'nvme' ? 'NVMe' : d.rota ? 'HDD' : 'SSD',
          temp:   d.temp   || 0,
          hours:  d.hours  || 0,
          smart:  d.smart  || 'unknown',
          io:     d.io     || 0,
          read:   d.read_mbps  || 0,
          write:  d.write_mbps || 0,
          iops:   d.iops   || 0,
          fs:     d.fs     || '—',
          mount:d.mount||'', device:d.mount_device||'/dev/'+d.bay,
        })));
        storeSet('UNASSIGNED_DISKS', unassigned.map(d => ({
          bay:      d.bay,
          model:    d.model  || '—',
          serial:   d.serial || '—',
          size:     d.size   || '—',
          type:     d.tran === 'nvme' ? 'NVMe' : d.rota ? 'HDD' : 'SSD',
          state:    d.fs ? 'foreign' : 'unformatted',
          fs:       d.fs     || '—',
          device:   d.mount_device || '/dev/'+d.bay,
          hours:    d.hours  || 0,
          detected: 'przed chwilą',
          smart:    d.smart  || 'unknown',
        })));
        setDevices(data.devices);
      }).catch(e=>setStorageError(e.message));
    load();
    window.addEventListener('nimbus-storage-changed',load);
    const id = setInterval(()=>{if(!document.hidden)load();}, 30000);
    return () => {clearInterval(id);window.removeEventListener('nimbus-storage-changed',load);};
  }, []);

  const UNASSIGNED_DISKS = useStore('UNASSIGNED_DISKS') || [];
  const newCount = UNASSIGNED_DISKS.length;

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {storageError&&<div className="storage-alert" role="alert">{storageError}</div>}
      {newCount > 0 && tab !== 'unassigned' && tab !== 'overview' && (
        <div className="card" style={{borderColor:'color-mix(in oklch, var(--accent) 40%, var(--line))', background:'color-mix(in oklch, var(--accent) 6%, var(--bg-2))'}}>
          <div className="row" style={{padding:'10px 16px',justifyContent:'space-between',gap:12}}>
            <div className="row gap-sm">
              <span className="dot pulse" style={{color:'var(--accent)'}}/>
              <span style={{fontSize:'var(--fs-sm)'}}>Wykryto <b className="mono">{newCount}</b> niezamontowanych urządzeń pamięci masowej.</span>
            </div>
            <button className="btn sm primary" onClick={() => setTab('unassigned')}>Pokaż niezamontowane <Icon name="chevron" size={11}/></button>
          </div>
        </div>
      )}

      <div className="tabs" style={{flexWrap:'wrap'}} >
        <button className={"tab "+(tab==='overview'?'active':'')} onClick={()=>setTab('overview')}>Przegląd magazynu</button>
        <div className={"tab " + (tab==='pools'      ? 'active':'')} onClick={()=>setTab('pools')}>Pule</div>
        <div className={"tab " + (tab==='disks'      ? 'active':'')} onClick={()=>setTab('disks')}>Dyski fizyczne</div>
        <div className={"tab " + (tab==='mounts'     ? 'active':'')} onClick={()=>setTab('mounts')}>Punkty montowania</div>
        <div className={"tab " + (tab==='unassigned' ? 'active':'')} onClick={()=>setTab('unassigned')}>
          Niezamontowane {newCount > 0 && <span className="badge accent" style={{marginLeft:6}}>{newCount}</span>}
        </div>
        <div className={"tab " + (tab==='snap'  ? 'active':'')} onClick={()=>setTab('snap')}>Migawki</div>
        <div className={"tab " + (tab==='smart'      ? 'active':'')} onClick={()=>setTab('smart')}>S.M.A.R.T.</div>
        <button className={"tab "+(tab==='jobs'?'active':'')} onClick={()=>setTab('jobs')}>Zadania</button>
        <div className={"tab " + (tab==='leds'       ? 'active':'')} onClick={()=>setTab('leds')}>Zatoki (LED)</div>
      </div>

      {tab==='overview' && <window.StorageWorkspace selected={selectedDisk} onDisk={d=>setSelectedDisk(d?.bay||null)} onNavigate={setTab} onPool={p=>{setSelectedPool(p);setTab('pools')}} onCreate={()=>setShowCreatePool(true)} onMount={()=>setShowAddMount(true)} onFstab={()=>setShowFstab(true)} onFormat={setFormatTarget}/>}
      {showCreatePool && <CreatePoolModal onClose={()=>setShowCreatePool(false)}/>}
      {tab==='pools'      && (selectedPool ? <PoolDetail pool={selectedPool} onBack={()=>setSelectedPool(null)} onViewSnapshots={()=>setTab('snap')}/> : <PoolsList onSelect={setSelectedPool} onOpenMounts={()=>setTab('mounts')}/>)}
      {tab==='disks'      && <DisksList onSelect={setSelectedDisk} selected={selectedDisk}/>}
      {tab==='mounts'     && <MountsView onEditFstab={()=>setShowFstab(true)} onAdd={()=>setShowAddMount(true)} onUnmount={setUnmountTarget}/>}
      {tab==='unassigned' && <UnassignedView onFormat={setFormatTarget} onMount={setMountTarget}/>}
      {tab==='snap'  && <Snapshots/>}
      {tab==='smart' && <SmartView/>}
      {tab==='leds'  && <BayLedsView/>}
      {tab==='jobs' && <window.StorageJobs/>}

      {formatTarget  && <FormatModal   disk={formatTarget}   onClose={()=>setFormatTarget(null)}/>}
      {mountTarget   && <MountModal    disk={mountTarget}    onClose={()=>setMountTarget(null)}/>}
      {showFstab     && <FstabModal                          onClose={()=>setShowFstab(false)}/>}
      {showAddMount  && <AddMountModal                       onClose={()=>setShowAddMount(false)}/>}
      {unmountTarget && <UnmountConfirm mount={unmountTarget} onClose={()=>setUnmountTarget(null)}/>} 
      {ssacliDisk && <SsacliDialog disk={ssacliDisk} onClose={()=>setSsacliDisk(null)}/>} 
    </div>
  );
};

// ── Pools list ────────────────────────────────────────────────────────────────
const PoolsList = ({ onSelect, onOpenMounts }) => {
  const POOLS = useStore('POOLS') || [];
  const [showCreate, setShowCreate] = React.useState(false);

  React.useEffect(() => {
    const load = () => (window.nimbusStorageFetch||fetch)('/api/storage/pools',{credentials:'include'})
      .then(r=>r.ok?r.json():null)
      .then(raw=>{ if(raw) storeSet('POOLS', window._parsePools(raw)); })
      .catch(()=>{});
    load();
    window.addEventListener('nimbus-storage-changed',load);
    const id = setInterval(load, 20000);
    return () => {clearInterval(id);window.removeEventListener('nimbus-storage-changed',load);};
  }, []);

  return (
    <>
    <div className="grid grid-3">
      {POOLS.length === 0 && (
        <div className="card" style={{gridColumn:'1/-1',padding:40,textAlign:'center',color:'var(--fg-dim)'}}>
          Brak pul ZFS i zamontowanych dysków danych
        </div>
      )}
      {POOLS.map(p => {
        const pct = p.total > 0 ? (p.used / p.total) * 100 : 0;
        const cls = pct > 90 ? 'err' : pct > 75 ? 'warn' : 'ok';
        return (
          <div key={p.id || p.name} className="card" style={{cursor:'pointer'}} onClick={() => p.kind==='mount' ? onOpenMounts() : onSelect(p)}>
            <div className="card-head">
              <div>
                <div className="card-title">{p.name}</div>
                <div className="card-sub">{p.kind==='mount' ? `${p.type} · ${p.device}` : `${p.type || 'ZFS'} · ${p.drives || '—'} dysków · parytet ${p.parity || 0}`}</div>
              </div>
              <span className={"badge " + (p.health==='ok'?'ok':'warn')}>
                <span className="dot pulse"/>{p.health==='ok'?'OK':'UWAGA'}
              </span>
            </div>
            <div className="card-body col" style={{gap:14}}>
              <div className="row" style={{gap:16,alignItems:'center'}}>
                <Donut value={pct} size={90} thickness={8} color={pct>90?'var(--err)':pct>75?'var(--warn)':'var(--accent)'}/>
                <div className="col" style={{gap:4,flex:1}}>
                  <div className="mono" style={{fontSize:22,fontWeight:500}}>
                    {fmtSize(p.used)} <span className="dim" style={{fontSize:13}}>/ {fmtSize(p.total)}</span>
                  </div>
                  <div className="mono dim" style={{fontSize:'var(--fs-xs)'}}>{fmtSize(p.avail ?? (p.total - p.used))} wolne</div>
                </div>
              </div>
              <div className="grid" style={{gridTemplateColumns:'repeat(3,1fr)',gap:10}}>
                <Mini label="IOPS"    v={fmtIops(p.iops)}/>
                <Mini label="ODCZYT"  v={fmtMbps(p.read_mbps)}/>
                <Mini label="ZAPIS"   v={fmtMbps(p.write_mbps)}/>
              </div>
			  {p.kind==='mount' && <div className="mono dim" style={{fontSize:11}}><Icon name="folder" size={11}/> {p.mount}</div>}
              <div className={"bar " + cls}><i style={{width:pct+'%'}}/></div>
            </div>
          </div>
        );
      })}
      <div className="card" style={{display:'flex',alignItems:'center',justifyContent:'center',minHeight:280,borderStyle:'dashed',cursor:'pointer'}} onClick={()=>setShowCreate(true)}>
        <div className="col" style={{alignItems:'center',gap:6,color:'var(--fg-muted)'}}>
          <Icon name="plus" size={24}/>
          <div style={{fontSize:'var(--fs-sm)'}}>Utwórz nową pulę</div>
          <div className="dim" style={{fontSize:'var(--fs-xs)'}}>RAIDZ · MIRROR · STRIPE</div>
        </div>
      </div>
    </div>
    {showCreate && <CreatePoolModal onClose={()=>setShowCreate(false)}/>}
    </>
  );
};

// ── Pool detail ────────────────────────────────────────────────────────────────
const PoolDetail = ({ pool, onBack, onViewSnapshots }) => {
  const DISKS_ALL = useStore('DISKS') || [];
  const disks = DISKS_ALL.filter(d => d.pool === pool.name);
  const pct    = pool.total > 0 ? (pool.used / pool.total) * 100 : 0;
  const blocks = 32;
  const used   = Math.round((pct / 100) * blocks);

  const [scrubRunning, setScrubRunning] = React.useState(false);
  const [scrubOutput,  setScrubOutput]  = React.useState('');
  const [autoSnap,     setAutoSnap]     = React.useState(null);
  const [poolProps,    setPoolProps]     = React.useState({});

  React.useEffect(() => {
    // Prawdziwe właściwości ZFS
    (window.nimbusStorageFetch||fetch)('/api/storage/exec-command', {method:'POST', credentials:'include',
      headers:{'Content-Type':'application/json'},
      body: JSON.stringify({command: 'zfs get -H -o property,value compression,dedup,encryption '+pool.name})})
      .then(r=>r.ok?r.json():null)
      .then(d=>{
        if(!d?.output) return;
        const props = {};
        d.output.split('\n').forEach(line=>{
          const parts = line.split('\t');
          if(parts.length>=2) props[parts[0].trim()] = parts[1].trim();
        });
        setPoolProps(props);
      }).catch(()=>{});

    // Auto-migawki = zasada dla zbioru głównego puli w module „Kopie i snapshoty”.
    fetch('/api/zfs/auto', {credentials:'include'}).then(r=>r.ok?r.json():null)
      .then(d=>{ const p=(d?.policies||[]).find(x=>x.dataset===pool.name); setAutoSnap(!!(p&&p.enabled&&p.hourly>0)); })
      .catch(()=>setAutoSnap(false));
  }, [pool.name]);
  const [autoSnapBusy, setAutoSnapBusy] = React.useState(false);
  const toggleAutoSnap = async () => {
    if (autoSnap === null || autoSnapBusy) return;
    const enable = !autoSnap;
    setAutoSnapBusy(true);
    try {
      const cur = await fetch('/api/zfs/auto', {credentials:'include'}).then(r=>r.json());
      if (cur.error) throw new Error(cur.error);
      const policies = (cur.policies||[]).slice();
      const i = policies.findIndex(x=>x.dataset===pool.name);
      if (i >= 0) policies[i] = {...policies[i], enabled: enable, hourly: enable && !policies[i].hourly ? 24 : policies[i].hourly};
      else if (enable) policies.push({dataset: pool.name, enabled: true, recursive: true, hourly: 24, daily: 14, weekly: 8, monthly: 12});
      const r = await fetch('/api/zfs/auto', {method:'POST', credentials:'include', headers:{'Content-Type':'application/json'}, body: JSON.stringify({policies})});
      const d = await r.json().catch(()=>({}));
      if (!r.ok || d.error) throw new Error(d.error || 'HTTP '+r.status);
      setAutoSnap(enable);
      window.toast?.success(enable ? 'Auto-migawki włączone — pierwsza powstanie w ciągu minuty' : 'Auto-migawki wyłączone');
    } catch (e) { window.toast?.error('Nie udało się zapisać: '+e.message); }
    finally { setAutoSnapBusy(false); }
  };
  const parity = (pool.parity || 0) * 4;

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      <div className="row" style={{justifyContent:'space-between'}}>
        <div className="row" style={{gap:10}}>
          <button className="btn ghost sm" onClick={onBack}>
            <Icon name="chevron" size={14} style={{transform:'rotate(180deg)'}}/> Wszystkie pule
          </button>
          <span className="dim mono" style={{fontSize:'var(--fs-xs)'}}>/{pool.name}</span>
        </div>
        <div className="row gap-sm">
          <button className="btn sm" onClick={onViewSnapshots}>Migawki</button>
          <button className="btn sm" disabled={scrubRunning} onClick={async()=>{
            setScrubRunning(true);
            try { const r = await (window.nimbusStorageFetch||fetch)('/api/storage/jobs',{method:'POST',credentials:'include',
              headers:{'Content-Type':'application/json'},
              body:JSON.stringify({operation:'zfs.scrub',name:pool.name})});
            const d = await r.json();
            setScrubOutput(d.error||d.output||(d.ok?'Scrub uruchomiony; jego postęp sprawdzisz w stanie puli.':'Nie udało się uruchomić scrub'));
            } catch(e) {setScrubOutput(e.message);} finally {setScrubRunning(false);}
          }}>{scrubRunning ? 'Scrub…' : 'Scrub'}</button>
          <button className="btn sm primary" onClick={async()=>{
            if(!confirm('Eksportować pulę '+pool.name+'? Zostanie odmontowana.')) return;
            const r = await (window.nimbusStorageFetch||fetch)('/api/storage/jobs',{method:'POST',credentials:'include',
              headers:{'Content-Type':'application/json'},
              body:JSON.stringify({operation:'zfs.export',name:pool.name})});
            const d = await r.json();
            alert(d.ok ? 'Pula wyeksportowana' : 'Błąd: '+(d.error||d.output));
            if(d.ok) onBack();
          }}>Eksportuj</button>
        </div>
      </div>

      <div className="grid grid-2-1">
        <div className="card">
          <div className="card-head">
            <div>
              <div className="card-title">Mapa pojemności · {pool.name}</div>
              <div className="card-sub">{pool.type || 'ZFS'} · alokacja: {fmtSize(pool.used)} · wolne: {fmtSize(pool.avail ?? (pool.total - pool.used))}</div>
            </div>
          </div>
          <div className="card-body">
            <div className="pool-vis">
              {Array.from({length:blocks}).map((_,i) => (
                <div key={i} className={"pool-block " + (i < parity ? 'parity' : i >= used + parity ? 'free' : '')}/>
              ))}
            </div>
            <div className="row" style={{gap:18,marginTop:14,fontSize:'var(--fs-xs)',fontFamily:'var(--font-mono)',color:'var(--fg-muted)'}}>
              <span><span style={{display:'inline-block',width:10,height:10,background:'var(--accent)',borderRadius:2,marginRight:6,verticalAlign:'middle'}}/>Dane ({fmtSize(pool.used)})</span>
              <span><span style={{display:'inline-block',width:10,height:10,background:'oklch(0.6 0.16 280)',borderRadius:2,marginRight:6,verticalAlign:'middle'}}/>Parytet</span>
              <span><span style={{display:'inline-block',width:10,height:10,background:'var(--bg-3)',borderRadius:2,marginRight:6,verticalAlign:'middle'}}/>Wolne ({fmtSize(pool.avail ?? (pool.total - pool.used))})</span>
            </div>
          </div>
        </div>

        <div className="card">
          <div className="card-head"><div className="card-title">Stan i akcje</div></div>
          <div className="card-body col" style={{gap:10}}>
            <KV k="Stan"         v={<span className="badge ok"><span className="dot"/>ONLINE</span>}/>
            <KV k="Typ"          v={<span className="mono">{pool.type || 'ZFS'}</span>}/>
            <KV k="Suma kontrolna" v="SHA-256"/>
            <hr className="div"/>
            <KV k="Kompresja"     v={<span className="mono">{poolProps.compression||'—'}</span>}/>
            <KV k="Deduplikacja"  v={<span className="mono">{poolProps.dedup||'—'}</span>}/>
            <KV k="Szyfrowanie"   v={<span className={poolProps.encryption&&poolProps.encryption!=='off'?'badge ok':'mono dim'}>{poolProps.encryption||'—'}</span>}/>
            <hr className="div"/>
            <div className="row" style={{justifyContent:'space-between',alignItems:'center'}}>
              <span style={{fontSize:'var(--fs-sm)'}}>Auto-migawki co godzinę
                <span className="dim" style={{display:'block',fontSize:'var(--fs-xs)'}}>całej puli · 24 godz., 14 dni, 8 tyg., 12 mies. · zmiana w „Kopie i snapshoty”</span></span>
              <div className={'toggle'+(autoSnap?' on':'')} role="switch" aria-checked={!!autoSnap} aria-label="Auto-migawki co godzinę" tabIndex={0}
                style={{cursor: autoSnap===null||autoSnapBusy ? 'wait' : 'pointer', opacity: autoSnapBusy ? .6 : 1}}
                onClick={toggleAutoSnap} onKeyDown={e=>{ if(e.key===' '||e.key==='Enter'){ e.preventDefault(); toggleAutoSnap(); } }}/>
            </div>
            {scrubOutput && (
              <div style={{fontSize:'var(--fs-xs)',fontFamily:'var(--font-mono)',color:'var(--ok)',
                padding:'6px 8px',background:'color-mix(in oklch,var(--ok) 8%,transparent)',
                borderRadius:5,marginTop:4}}>
                {scrubOutput}
              </div>
            )}
          </div>
        </div>
      </div>

      {disks.length > 0 && (
        <div className="card">
          <div className="card-head">
            <div className="card-title">Dyski w puli</div>
            <div className="card-actions"><span className="badge">{disks.length} aktywnych</span></div>
          </div>
          <table className="table">
            <thead><tr><th>Zatoka</th><th>Model</th><th>Numer seryjny</th><th>Pojemność</th><th>Temp.</th><th>Godziny</th><th>I/O</th><th>S.M.A.R.T.</th></tr></thead>
            <tbody>
              {disks.map(d => (
                <tr key={d.bay}>
                  <td><span className="row gap-sm"><span className={"disk-led " + (d.smart==='warn'?'warn':'')}/><span className="mono">{d.bay}</span></span></td>
                  <td>{d.model}</td>
                  <td className="mono dim">{d.serial}</td>
                  <td className="mono">{d.size}</td>
                  <td><span className="mono" style={d.temp > 42 ? {color:'var(--warn)'} : {}}>{d.temp?d.temp+'°C':'—'}</span></td>
                  <td className="mono dim">{d.hours?d.hours.toLocaleString('pl'):'—'}</td>
                  <td style={{width:120}}><div className="bar"><i style={{width:(d.io||0)+'%'}}/></div></td>
                  <td><window.StorageHealth status={d.smart}/></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
};

// ── Disk icon ─────────────────────────────────────────────────────────────────
const DiskIcon = ({ type, size=32 }) => {
  const s = size;
  if (type === 'NVMe' || type === 'SSD') return (
    <svg width={s} height={s} viewBox="0 0 36 36" fill="none">
      <rect x="2" y="10" width="32" height="16" rx="3" fill="var(--bg-3)" stroke="var(--line)" strokeWidth="1.5"/>
      <rect x="6" y="14" width="18" height="8" rx="1.5" fill="var(--accent)" opacity="0.9"/>
      <rect x="26" y="14" width="4" height="3" rx="1" fill="var(--fg-dim)"/>
      <rect x="26" y="19" width="4" height="3" rx="1" fill="var(--fg-dim)"/>
    </svg>
  );
  return (
    <svg width={s} height={s} viewBox="0 0 36 36" fill="none">
      <rect x="3" y="5" width="30" height="26" rx="3" fill="var(--bg-3)" stroke="var(--line)" strokeWidth="1.5"/>
      <circle cx="18" cy="18" r="8" fill="var(--bg-2)" stroke="var(--line)" strokeWidth="1"/>
      <circle cx="18" cy="18" r="3" fill="var(--fg-dim)"/>
      <circle cx="18" cy="18" r="1.5" fill="var(--bg-1)"/>
      <rect x="5" y="7" width="6" height="2" rx="1" fill="var(--accent)" opacity="0.8"/>
      <rect x="5" y="27" width="26" height="2" rx="1" fill="var(--line)"/>
    </svg>
  );
};

// ── Partition colours ──────────────────────────────────────────────────────────
const PART_COLORS = {
  zfs:'oklch(0.58 0.18 220)', ext4:'oklch(0.58 0.18 140)', xfs:'oklch(0.60 0.17 80)',
  btrfs:'oklch(0.60 0.17 50)', ntfs:'oklch(0.58 0.17 290)', exfat:'oklch(0.60 0.17 20)',
  swap:'oklch(0.55 0.16 350)', efi:'oklch(0.65 0.12 60)', free:'var(--bg-3)',
};
const PART_LABELS = { zfs:'ZFS', ext4:'EXT4', xfs:'XFS', btrfs:'Btrfs', ntfs:'NTFS', exfat:'exFAT', swap:'SWAP', efi:'EFI', free:'Wolne' };

const DiskGparted = ({disk,onClose}) => <window.StorageDiskDetail disk={disk} onBack={onClose}/>;

const SsacliDialog = ({disk,onClose}) => {
  const [busy,setBusy]=React.useState(true);
  const [data,setData]=React.useState(null);
  const [error,setError]=React.useState('');
  const load=React.useCallback(async()=>{
    setBusy(true);setError('');
    try{
      const r=await (window.nimbusStorageFetch||fetch)('/api/storage/jobs',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({operation:'ssacli.inspect',bay:disk.bay})});
      const x=await r.json();
      if(!r.ok) throw new Error(x.error||'Nie udało się odczytać stanu kontrolera');
      setData(x.result||x);
    }catch(e){setError(e.message)}finally{setBusy(false)}
  },[disk.bay]);
  React.useEffect(()=>{load()},[load]);
  const repair=async()=>{
    if(!confirm('Wykonać nieinwazyjne przywrócenie Logical Drive dla '+(data?.bay||disk.bay)+'? Zostaną użyte wyłącznie ssacli modify reenable oraz udevadm trigger. Dane nie będą formatowane ani usuwane.')) return;
    setBusy(true);setError('');
    try{
      const r=await (window.nimbusStorageFetch||fetch)('/api/storage/jobs',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({operation:'ssacli.reenable',bay:disk.bay})});
      const x=await r.json();
      if(!r.ok) throw new Error(x.error||'Nie udało się przywrócić Logical Drive');
      setData(x.result||x);
      window.dispatchEvent(new Event('nimbus-storage-changed'));
    }catch(e){setError(e.message)}finally{setBusy(false)}
  };
  return <div role="dialog" aria-modal="true" aria-labelledby="ssacli-dialog-title" style={{position:'fixed',inset:0,zIndex:1000,background:'color-mix(in oklch,var(--bg) 70%,transparent)',display:'grid',placeItems:'center',padding:24}}>
    <div className="card" style={{width:'min(1000px,96vw)',maxHeight:'90vh',overflow:'auto'}}>
      <div className="card-head">
        <div><div className="card-title" id="ssacli-dialog-title">Diagnostyka kontrolera HP — {data?.bay||disk.bay}</div><div className="card-sub">Odczyt bez zmian na dysku. Wykonano: ssacli ctrl slot=2 pd {disk.bay} show detail oraz ssacli ctrl slot=2 ld all show detail.</div></div>
        <button className="btn sm" onClick={onClose}>Zamknij</button>
      </div>
      {error&&<div className="storage-alert" role="alert">{error}</div>}
      {busy&&!data?<div style={{padding:24}}>Odczytywanie stanu kontrolera…</div>:<>
        {data&&<div style={{padding:'0 16px 16px'}}>
          <div className="row gap-sm" style={{marginBottom:12}}>
            <span className="badge info">Logical Drive: {(data.logical_drives||[]).join(', ')||'nie wykryto'}</span>
            <span className="badge">Tryb: tylko odczyt</span>
          </div>
          <div className="card" style={{marginBottom:12}}><div className="card-head"><div><div className="card-title">Physical Drive {disk.controller_bay||disk.bay}</div><div className="card-sub">Pełny wynik ssacli</div></div></div><pre style={{whiteSpace:'pre-wrap',fontSize:12,overflow:'auto',maxHeight:300,padding:16}}>{data.physical||'brak danych'}</pre></div>
          <div className="card"><div className="card-head"><div><div className="card-title">Logical Drives</div><div className="card-sub">Pełny wynik ssacli ctrl slot=2 ld all show detail</div></div></div><pre style={{whiteSpace:'pre-wrap',fontSize:12,overflow:'auto',maxHeight:380,padding:16}}>{data.logical_detail||'brak danych'}</pre></div>
        </div>}
        <div className="card-foot" style={{display:'flex',justifyContent:'space-between',gap:8,padding:16,borderTop:'1px solid var(--line)'}}>
          <button className="btn sm" disabled={busy} onClick={load}>Odśwież</button>
          <button className="btn sm primary" disabled={busy||!data||(data.logical_drives||[]).length===0} onClick={repair}>Przywróć dostępność dysku</button>
        </div>
      </>}
    </div>
  </div>
};

// ── Disks list ────────────────────────────────────────────────────────────────
const useStorageRescan=()=>{
  const [scanError,setScanError]=React.useState(''),[scanning,setScanning]=React.useState(false);
  const rescan=async()=>{setScanning(true);setScanError('');try{const r=await (window.nimbusStorageFetch||fetch)('/api/storage/rescan',{method:'POST',credentials:'include'});const d=await r.json();if(!r.ok||d.error)throw new Error(d.error||'Skanowanie nie powiodło się');window.dispatchEvent(new Event('nimbus-storage-changed'));}catch(e){setScanError(e.message);}finally{setScanning(false);}};
  return {scanError,scanning,rescan};
};
const DisksList = ({ onSelect, selected }) => {
  const [ssacliDisk,setSsacliDisk]=React.useState(null);
  React.useEffect(()=>{const h=e=>setSsacliDisk(e.detail);window.addEventListener('nimbus-ssacli-open',h);return()=>window.removeEventListener('nimbus-ssacli-open',h)},[]);
  const {scanError,scanning,rescan}=useStorageRescan();
  const DISKS = useStore('DISKS') || [];
  const [filter, setFilter] = React.useState('');
  const visible  = DISKS.filter(d => !filter || d.model.toLowerCase().includes(filter.toLowerCase()) || d.bay.includes(filter) || (d.pool||'').includes(filter));
  const selDisk  = DISKS.find(d => d.bay === selected);
  if(selDisk)return <DiskGparted disk={selDisk} onClose={()=>onSelect(null)}/>;

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      <>{scanError&&<div className="storage-alert" role="alert">{scanError}</div>}<div className="card">
        <div className="card-head">
          <div><div className="card-title">Dyski i urządzenia blokowe</div><div className="card-sub">Urządzenia widoczne w systemie. Stan odczytasz w szczegółach S.M.A.R.T.</div></div>
          <div className="card-actions">
            <div className="topbar-search" style={{flex:'none',width:240}}>
              <Icon name="search" size={12}/>
              <input placeholder="Filtruj..." value={filter} onChange={e=>setFilter(e.target.value)}/>
            </div>
            <button className="btn sm" disabled={scanning} onClick={rescan}><Icon name="refresh" size={12}/> Skanuj</button>
          </div>
        </div>
        <div style={{overflow:'auto'}}>
          <table className="table">
            <thead><tr>
              <th style={{width:30}}><div className="checkbox"/></th>
              <th></th>
              <th>Zatoka</th><th>Typ</th><th>Model</th><th>S/N</th><th>Pojemność</th><th>Pula</th>
              <th>Temp.</th><th>Pracy [h]</th><th>S.M.A.R.T.</th><th>ZFS</th><th>I/O</th><th></th>
            </tr></thead>
            <tbody>
              {visible.length === 0 && (
                <tr><td colSpan={13} style={{textAlign:'center',padding:30,color:'var(--fg-dim)'}}>
                  {DISKS.length === 0 ? 'Brak odczytanych dysków' : 'Brak dysków pasujących do filtra'}
                </td></tr>
              )}
              {visible.map(d => (
                <tr key={d.bay} className={selected===d.bay?'selected':''} onClick={()=>onSelect(selected===d.bay?null:d.bay)} style={{cursor:'pointer'}}>
                  <td><div className="checkbox"/></td>
                  <td style={{width:28,paddingRight:0}}><DiskIcon type={d.type} size={22}/></td>
                  <td><span className="row gap-sm"><span className={"disk-led "+(d.smart==='warn'?'warn':'')}/><span className="mono">{d.bay}</span>{d.pool_suspended_disk&&<span className="badge err" title="ZFS zgłosił SUSPENDED dla tego vdevu">SUSPENDED</span>}</span></td>
                  <td><span className="chip">{d.type}</span></td>
                  <td>{d.model}</td>
                  <td className="mono dim">{d.serial}</td>
                  <td className="mono">{d.size}</td>
                  <td>{d.pool && d.pool !== '—' ? <span className="chip accent">{d.pool}</span> : <span className="dim">—</span>}</td>
                  <td><span className="mono" style={d.temp>42?{color:'var(--warn)'}:{}}>{d.temp?d.temp+'°C':'—'}</span></td>
                  <td className="mono dim">{d.hours?d.hours.toLocaleString('pl'):'—'}</td>
                  <td><window.StorageHealth status={d.smart}/></td>
                  <td>
                    {d.pool_suspended ? <button className="btn sm" style={{color:'var(--err)',borderColor:'color-mix(in oklch,var(--err) 45%,var(--line))'}} onClick={async e=>{
                      e.stopPropagation();
                      const target=d.pool;
                      if(!confirm("Pula "+target+" ma stan SUSPENDED. Wyczyścić go poleceniem zpool clear "+target+"? Operacja nie naprawia awarii sprzętu.")) return;
                      try {
                        const r=await (window.nimbusStorageFetch||fetch)('/api/storage/jobs',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({operation:'zfs.clear',name:target})});
                        const x=await r.json();
                        if(!r.ok) throw new Error(x.error||'Nie udało się zlecić zpool clear');
                        alert(r.status===202?'zpool clear zlecone. Sprawdź zakładkę Zadania.':(x.output||'Operacja zlecona'));
                        window.dispatchEvent(new Event('nimbus-storage-changed'));
                      } catch(err) { alert(err.message); }
                    }}>zpool clear</button> : <span className="dim">—</span>}
                  </td>
                  <td style={{width:90}}><div className="bar"><i style={{width:Math.min(100,d.io||0)+'%'}}/></div></td>
                  <td><button className="btn ghost sm" onClick={e=>{e.stopPropagation();window.dispatchEvent(new CustomEvent("nimbus-ssacli-open",{detail:d}))}}>Sprawdź</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      </>{selDisk && <DiskGparted disk={selDisk} onClose={()=>onSelect(null)}/>}
      {ssacliDisk&&<SsacliDialog disk={ssacliDisk} onClose={()=>setSsacliDisk(null)}/>} 
    </div>
  );
};

// ── Mounts ────────────────────────────────────────────────────────────────────
const MountsView = ({ onEditFstab, onAdd, onUnmount }) => {
  const MOUNTS = useStore('MOUNTS') || [];
  const [mounts, setMounts] = React.useState(MOUNTS);
  const [fstabBusy, setFstabBusy] = React.useState({});
  const [error, setError] = React.useState('');
  React.useEffect(() => { setMounts(MOUNTS); }, [MOUNTS]);

  const loadMounts = React.useCallback(() => (window.nimbusStorageFetch||fetch)('/api/storage/mounts',{credentials:'include'})
      .then(async r=>{const d=await r.json();if(!r.ok)throw new Error(d.error||'Nie udało się odczytać montowań');return d;})
      .then(raw => {
        if (!Array.isArray(raw)) return;
        const skip = new Set(['tmpfs','devtmpfs','sysfs','proc','cgroup','cgroup2','pstore','securityfs','debugfs','hugetlbfs','mqueue','fusectl','bpf','tracefs']);
        const parsed = raw.filter(m=>m.mount&&!skip.has(m.fs)&&m.mount!=='none').map(m=>({
          mp:      m.mount   || '/',
          device:  m.device  || '—',
          fs:      m.fs      || 'ext4',
          opts:    m.options || 'rw',
          size:    (m.total_gb||0).toFixed(1) + ' GB',
          used:    m.used_gb || 0,
          pct:     m.percent || 0,
          auto:    !!m.in_fstab,
          type:    (m.fs||'').toLowerCase()==='zfs'?'ZFS':(m.fs||'').toUpperCase().slice(0,5),
          inFstab: !!m.in_fstab,
        }));
        setMounts(parsed);
        storeSet('MOUNTS', parsed);
      }).catch(e=>setError(e.message)), []);

  // Odśwież z API co 20s
  React.useEffect(() => {
    loadMounts();
    window.addEventListener('nimbus-storage-changed',loadMounts);
    const id = setInterval(loadMounts, 20000);
    return () => {clearInterval(id);window.removeEventListener('nimbus-storage-changed',loadMounts);};
  }, [loadMounts]);

  const toggleFstab = async (mount) => {
	const protectedMounts=new Set(['/','/boot','/boot/efi','/efi','/usr','/var','/home','/tmp','/opt']);
    if (mount.fs.toLowerCase()==='zfs' || protectedMounts.has(mount.mp) || fstabBusy[mount.mp]) return;
    setError('');
    setFstabBusy(prev=>({...prev,[mount.mp]:true}));
    try {
      const r = await (window.nimbusStorageFetch||fetch)('/api/storage/fstab',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({device:mount.device,target:mount.mp,enable:!mount.inFstab})});
      const data = await r.json().catch(()=>({}));
      if(!r.ok) throw new Error(data.error||'Nie udało się zmienić wpisu /etc/fstab');
      await loadMounts();window.dispatchEvent(new Event('nimbus-storage-changed'));
    } catch(e) {
      setError(e.message);
    } finally {
      setFstabBusy(prev=>({...prev,[mount.mp]:false}));
    }
  };

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">Aktywne punkty montowania</div>
            <div className="card-sub">{mounts.length} montowań · {mounts.filter(m=>m.inFstab).length} we /etc/fstab · {mounts.filter(m=>!m.inFstab).length} tymczasowych</div>
          </div>
          <div className="card-actions">
            <button className="btn sm" onClick={onEditFstab}><Icon name="terminal" size={12}/> Edytuj /etc/fstab</button>
            <button className="btn sm primary" onClick={onAdd}><Icon name="plus" size={12}/> Dodaj montowanie</button>
          </div>
        </div>
		{error && <div style={{margin:'10px 16px 0',padding:'9px 11px',border:'1px solid color-mix(in oklch,var(--err) 35%,var(--line))',color:'var(--err)',borderRadius:5,fontSize:'var(--fs-sm)'}}>{error}</div>}
        <table className="table">
          <thead><tr>
            <th>Punkt montowania</th><th>Urządzenie</th><th>Typ</th><th>System plików</th><th>Opcje</th><th>Wykorzystanie</th><th>Auto</th><th>fstab</th><th></th>
          </tr></thead>
          <tbody>
            {mounts.length === 0 && <tr><td colSpan={9} style={{textAlign:'center',padding:30,color:'var(--fg-dim)'}}>Ładowanie punktów montowania…</td></tr>}
            {mounts.map((m,i) => {
              const pct = m.pct || (m.used / parseFloat(m.size)) * 100 || 0;
			  const toggleDisabled=m.fs.toLowerCase()==='zfs'||['/','/boot','/boot/efi','/efi','/usr','/var','/home','/tmp','/opt'].includes(m.mp);
              return (
                <tr key={i}>
                  <td><span className="row gap-sm"><Icon name="folder" size={12} style={{color:'var(--fg-dim)'}}/><span className="mono">{m.mp}</span></span></td>
                  <td className="mono">{m.device}</td>
                  <td><span className={"chip "+(m.type==='ZFS'?'accent':'')}>{m.type}</span></td>
                  <td className="mono dim">{m.fs}</td>
                  <td className="mono dim" style={{fontSize:11,maxWidth:240,overflow:'hidden',textOverflow:'ellipsis',whiteSpace:'nowrap'}}>{m.opts}</td>
                  <td style={{width:200}}>
                    <div className="row gap-sm">
                      <div className="bar" style={{flex:1}}><i style={{width:Math.min(100,pct)+'%'}}/></div>
                      <span className="mono dim" style={{fontSize:11,minWidth:78,textAlign:'right'}}>{m.used.toFixed?m.used.toFixed(1):m.used}/{m.size}</span>
                    </div>
                  </td>
                  <td><div className={"toggle "+(m.auto?'on':'')+(fstabBusy[m.mp]?' disabled':'')}
					title={toggleDisabled?'Montowanie systemowe jest chronione':'Zmień wpis w /etc/fstab'}
					onClick={()=>toggleFstab(m)} style={toggleDisabled?{opacity:.45,cursor:'not-allowed'}:{}}/></td>
                  <td>{m.inFstab?<span className="badge ok">tak</span>:<span className="badge warn">nie</span>}</td>
                  <td>
                    <button className="btn ghost sm" onClick={()=>onUnmount(m)}>Odmontuj</button>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
};

// ── Unassigned ────────────────────────────────────────────────────────────────
const stateLabel = {
  unformatted: { txt:'Niesformatowany',    cls:'warn' },
  foreign:     { txt:'Obcy system plików', cls:'info' },
  'mounted-ro':{ txt:'Tylko do odczytu',   cls:'' },
};

const UnassignedView = ({ onFormat, onMount }) => {
  const {scanError,scanning,rescan}=useStorageRescan();
  const UNASSIGNED = useStore('UNASSIGNED_DISKS') || [];
  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {scanError&&<div className="storage-alert" role="alert">{scanError}</div>}
      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title row gap-sm"><span className="dot pulse" style={{color:'var(--accent)'}}/> Wykryte urządzenia</div>
            <div className="card-sub">Urządzenia bez aktywnego montowania · skanowanie na żądanie</div>
          </div>
          <div className="card-actions">
            <button className="btn sm" disabled={scanning} onClick={rescan}><Icon name="refresh" size={12}/> Skanuj teraz</button>
          </div>
        </div>
        <div className="card-body" style={{padding:0}}>
          {UNASSIGNED.length === 0 && (
            <div style={{padding:30,textAlign:'center',color:'var(--fg-dim)'}}>
              <Icon name="check" size={20} style={{opacity:.4,display:'block',margin:'0 auto 8px'}}/> Brak niezamontowanych urządzeń
            </div>
          )}
          {UNASSIGNED.map((d,i) => {
            const s = stateLabel[d.state] || {txt:d.state, cls:''};
            return (
              <div key={i} style={{padding:'14px 18px',borderTop:i>0?'1px solid var(--line)':'none',display:'grid',gridTemplateColumns:'auto 1fr auto',gap:16,alignItems:'center'}}>
                <div className="row gap-sm">
                  <span className="disk-led warn"/>
                  <div className="col" style={{gap:2}}>
                    <span className="mono" style={{fontSize:'var(--fs-sm)',fontWeight:500}}>{d.bay}</span>
                    <span className="chip" style={{fontSize:9,alignSelf:'flex-start'}}>{d.type}</span>
                  </div>
                </div>
                <div className="col" style={{gap:4}}>
                  <div className="row gap-sm" style={{flexWrap:'wrap'}}>
                    <span style={{fontSize:'var(--fs-sm)',fontWeight:500}}>{d.model}</span>
                    <span className="mono dim" style={{fontSize:11}}>· {d.serial}</span>
                    <span className={"badge "+s.cls}>{s.txt}</span>
                  </div>
                  <div className="row gap-sm" style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',fontFamily:'var(--font-mono)'}}>
                    <span>Pojemność: <span style={{color:'var(--fg-muted)'}}>{d.size}</span></span>
                    <span>·</span>
                    <span>FS: <span style={{color:'var(--fg-muted)'}}>{d.fs}</span></span>
                    <span>·</span>
                    <span>Wykryto: <span style={{color:'var(--fg-muted)'}}>{d.detected}</span></span>
                  </div>
                </div>
                <div className="row gap-sm">
                  <button className="btn sm" onClick={()=>onMount(d)}><Icon name="folder" size={12}/> Zamontuj</button>
                  <button className="btn sm primary" onClick={()=>onFormat(d)}><Icon name="settings" size={12}/> Formatuj</button>
                  <button className="icon-btn"><Icon name="more"/></button>
                </div>
              </div>
            );
          })}
        </div>
      </div>

      <div className="card">
        <div className="card-head"><div className="card-title">Wskazówki</div></div>
        <div className="card-body" style={{display:'grid',gridTemplateColumns:'1fr 1fr 1fr',gap:14,fontSize:'var(--fs-sm)'}}>
          <div className="col" style={{gap:6}}><div className="mono" style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',letterSpacing:'.06em',textTransform:'uppercase'}}>ZFS</div><div>Najlepsze dla pul z parytetem (RAIDZ1/Z2), migawkami i kompresją lz4. Wymaga ≥3 dysków dla RAIDZ.</div></div>
          <div className="col" style={{gap:6}}><div className="mono" style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',letterSpacing:'.06em',textTransform:'uppercase'}}>RAID (mdadm)</div><div>Klasyczny RAID 0/1/5/6/10. Tworzy /dev/md* sformatowane EXT4 lub XFS.</div></div>
          <div className="col" style={{gap:6}}><div className="mono" style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',letterSpacing:'.06em',textTransform:'uppercase'}}>EXT4 / XFS / Btrfs</div><div>Pojedynczy dysk lub partycja USB. Btrfs — migawki; XFS — duże pliki; EXT4 — uniwersalny.</div></div>
        </div>
      </div>
    </div>
  );
};

// ── Snapshots ─────────────────────────────────────────────────────────────────
const SNAP_INIT = [
  { name:'tank/media@auto-08-30',      size:'12.4 GB', date:'dzisiaj 08:31',  auto:true  },
  { name:'tank/media@auto-07-30',      size:'12.1 GB', date:'dzisiaj 07:31',  auto:true  },
  { name:'tank/docs@manual-pre-mig',   size:'412 MB',  date:'wczoraj 22:00',  auto:false },
  { name:'fast-nvme/work@auto-daily',  size:'84 MB',   date:'wczoraj 00:00',  auto:true  },
  { name:'backup-cold/archive@weekly', size:'118 GB',  date:'23.04 03:00',    auto:true  },
  { name:'tank/media@manual-vacation', size:'9.8 GB',  date:'20.04 18:42',    auto:false },
];

const Snapshots = () => {
  const [snaps,         setSnaps]         = React.useState([]);
  const [loading,       setLoading]       = React.useState(true);
  const [showCreate,    setShowCreate]    = React.useState(false);
  const [restoreTarget, setRestoreTarget] = React.useState(null);
  const [deleteTarget,  setDeleteTarget]  = React.useState(null);
  const [showPolicy,    setShowPolicy]    = React.useState(false);

  // Załaduj migawki z API
  const loadSnaps = () => {
    (window.nimbusStorageFetch||fetch)('/api/zfs/snapshots', {credentials:'include'})
      .then(r => r.ok ? r.json() : null)
      .then(data => {
        if (data && data.snapshots) {
          setSnaps(data.snapshots);
        }
        setLoading(false);
      })
      .catch(() => setLoading(false));
  };

  React.useEffect(() => {
    loadSnaps();
    const id = setInterval(loadSnaps, 30000); // Odświeżaj co 30s
    return () => clearInterval(id);
  }, []);

  const doDelete = async (snap) => {
    try {
      const r=await (window.nimbusStorageFetch||fetch)('/api/zfs/snapshots/'+encodeURIComponent(snap.name),{method:'DELETE',credentials:'include'});
      const d=await r.json();if(!r.ok||d.error)throw new Error(d.error||'Nie udało się usunąć migawki');
      loadSnaps();setDeleteTarget(null);
    }catch(e){alert(e.message);}
  };
  const doRestore = async (snap, mode) => {
    try {
      const r=await (window.nimbusStorageFetch||fetch)('/api/zfs/snapshots/'+encodeURIComponent(snap.name),{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({action:mode})});
      const d=await r.json();if(!r.ok||d.error)throw new Error(d.error||'Nie udało się przywrócić migawki');
      setRestoreTarget(null);loadSnaps();
    }catch(e){alert(e.message);}
  };

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">Migawki ZFS</div>
            <div className="card-sub">{snaps.length} migawek · {snaps.filter(s=>s.auto).length} automatycznych · {snaps.filter(s=>!s.auto).length} ręcznych</div>
          </div>
          <div className="card-actions">
            <button className="btn sm" onClick={()=>setShowCreate(true)}><Icon name="plus" size={12}/> Utwórz migawkę</button>
            <button className="btn sm primary" onClick={()=>setShowPolicy(true)}>Polityka retencji</button>
          </div>
        </div>
        <table className="table">
          <thead><tr>
            <th style={{width:30}}><div className="checkbox"/></th>
            <th>Dataset@migawka</th><th>Rozmiar</th><th>Utworzono</th><th>Typ</th><th></th>
          </tr></thead>
          <tbody>
            {snaps.map((s,i) => (
              <tr key={i}>
                <td><div className="checkbox"/></td>
                <td>
                  <div className="col" style={{gap:2}}>
                    <span className="mono" style={{fontSize:'var(--fs-sm)'}}>
                      {s.name.split('@')[0]}<span style={{color:'var(--fg-dim)'}}>@</span>{s.name.split('@')[1]}
                    </span>
                  </div>
                </td>
                <td className="mono">{s.size}</td>
                <td className="dim">{s.date}</td>
                <td>{s.auto ? <span className="badge" style={{color:'var(--info)'}}>auto</span> : <span className="badge accent">manual</span>}</td>
                <td>
                  <div className="row gap-sm">
                    <button className="btn ghost sm" onClick={()=>setRestoreTarget(s)}>Przywróć</button>
                    <button className="btn ghost sm" style={{color:'var(--fg-dim)'}}>Klonuj</button>
                    <button className="btn ghost sm" onClick={()=>setDeleteTarget(s)} style={{color:'var(--err)'}}>Usuń</button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {showCreate    && <SnapCreateModal  onClose={()=>setShowCreate(false)}  onCreate={()=>{loadSnaps();setShowCreate(false);}}/>}
      {restoreTarget && <SnapRestoreModal snap={restoreTarget} onClose={()=>setRestoreTarget(null)}/>}
      {deleteTarget  && <SnapDeleteModal  snap={deleteTarget}  onClose={()=>setDeleteTarget(null)} onConfirm={()=>doDelete(deleteTarget)}/>}
      {showPolicy    && <SnapPolicyModal  onClose={()=>setShowPolicy(false)}/>}
    </div>
  );
};

const SnapCreateModal = ({ onClose, onCreate }) => {
  const POOLS_RAW = useStore('POOLS') || [];
  const [datasets,setDatasets] = React.useState([]);
  React.useEffect(()=>{(window.nimbusStorageFetch||fetch)('/api/zfs/datasets',{credentials:'include'}).then(r=>r.json()).then(d=>{setDatasets(d.datasets||[]);setDs(d.datasets?.[0]||'');}).catch(()=>{});},[]);
  const [ds,        setDs]        = React.useState(datasets[0]);
  const [label,     setLabel]     = React.useState('manual-'+new Date().toISOString().slice(0,10));
  const [recursive, setRecursive] = React.useState(false);
  const snapName = `${ds}@${label}`;
  const create = async () => {
    try {
      const r=await (window.nimbusStorageFetch||fetch)('/api/zfs/snapshots',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({dataset:ds,name:label,recursive})});
      const d=await r.json();if(!r.ok||d.error)throw new Error(d.error||'Nie udało się utworzyć migawki');
      onCreate();
    } catch(e) {alert(e.message);}
  };
  return (
    <Modal title="Utwórz migawkę ZFS" sub="zfs snapshot" onClose={onClose} width={560}
      footer={<><button className="btn sm ghost" onClick={onClose}>Anuluj</button><button className="btn sm primary" onClick={create}>Utwórz migawkę</button></>}>
      <Field label="Dataset">
        <select style={{...inputCss,fontFamily:'var(--font-mono)'}} value={ds} onChange={e=>setDs(e.target.value)}>
          {datasets.map(d=><option key={d}>{d}</option>)}
        </select>
      </Field>
      <Field label="Nazwa migawki" hint="Dozwolone: litery, cyfry, myślnik, podkreślenie">
        <input style={inputCss} value={label} onChange={e=>setLabel(e.target.value)}/>
      </Field>
      <div style={{padding:'8px 12px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5,marginBottom:14}}>
        <div className="row" style={{justifyContent:'space-between'}}>
          <div className="col" style={{gap:2}}>
            <span style={{fontSize:'var(--fs-sm)'}}>Rekurencyjnie <span className="mono dim">(-r)</span></span>
            <span className="dim" style={{fontSize:11}}>Obejmie wszystkie pod-datasety</span>
          </div>
          <div className={"toggle "+(recursive?'on':'')} onClick={()=>setRecursive(!recursive)}/>
        </div>
      </div>
      <Field label="Polecenie">
        <pre className="mono" style={{margin:0,padding:'10px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontSize:12,color:'var(--fg-muted)'}}>
          {`zfs snapshot${recursive?' -r':''} ${snapName}`}
        </pre>
      </Field>
    </Modal>
  );
};

const SnapRestoreModal = ({ snap, onClose }) => {
  const [mode, setMode] = React.useState('rollback');
  const doRestore = async () => {
    try {
      const r=await (window.nimbusStorageFetch||fetch)('/api/zfs/snapshots/'+encodeURIComponent(snap.name),{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({action:mode})});
      const d=await r.json();if(!r.ok||d.error)throw new Error(d.error||'Przywracanie nie powiodło się');
      onClose();
    } catch(e) {alert(e.message);}
  };
  return (
    <Modal title="Przywróć migawkę" sub={snap.name} onClose={onClose} width={620}
      footer={<><button className="btn sm ghost" onClick={onClose}>Anuluj</button><button className="btn sm primary" style={{background:'var(--warn)',borderColor:'var(--warn)'}} onClick={doRestore}>Przywróć</button></>}>
      <div style={{padding:'10px 12px',background:'color-mix(in oklch,var(--warn) 8%,var(--bg-2))',border:'1px solid color-mix(in oklch,var(--warn) 35%,var(--line))',borderRadius:5,marginBottom:16,fontSize:'var(--fs-sm)'}}>
        <b style={{color:'var(--warn)'}}>Uwaga:</b> przywrócenie nadpisze bieżący stan datasetu. Operacja jest nieodwracalna.
      </div>
      <Field label="Tryb przywracania">
        <div style={{display:'flex',gap:8}}>
          {[{v:'rollback',t:'Rollback',d:'Przywróć dataset (usuwa nowsze migawki)'},{v:'clone',t:'Klonuj',d:'Utwórz nowy dataset (bezpieczne)'}].map(o => (
            <div key={o.v} onClick={()=>setMode(o.v)} style={{flex:1,padding:'10px 12px',border:'1px solid '+(mode===o.v?'var(--accent)':'var(--line)'),background:mode===o.v?'color-mix(in oklch,var(--accent) 10%,transparent)':'var(--bg-1)',borderRadius:5,cursor:'pointer'}}>
              <div className="mono" style={{fontWeight:600,fontSize:'var(--fs-sm)',marginBottom:3}}>{o.t}</div>
              <div className="dim" style={{fontSize:11}}>{o.d}</div>
            </div>
          ))}
        </div>
      </Field>
      <Field label="Polecenie">
        <pre className="mono" style={{margin:0,padding:'10px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontSize:12,color:'var(--fg-muted)'}}>
          {mode==='rollback' ? `zfs rollback -r ${snap.name}` : `zfs clone ${snap.name} ${snap.name.split('@')[0]}-clone`}
        </pre>
      </Field>
    </Modal>
  );
};

const SnapDeleteModal = ({ snap, onClose, onConfirm }) => (
  <Modal title="Usuń migawkę" sub={snap.name} onClose={onClose} width={480}
    footer={<><button className="btn sm ghost" onClick={onClose}>Anuluj</button><button className="btn sm primary" style={{background:'var(--err)',borderColor:'var(--err)'}} onClick={onConfirm}>Usuń na stałe</button></>}>
    <div style={{fontSize:'var(--fs-sm)',marginBottom:14}}>Migawka <span className="mono">{snap.name}</span> ({snap.size}) zostanie trwale usunięta.</div>
    <Field label="Polecenie">
      <pre className="mono" style={{margin:0,padding:'10px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontSize:12,color:'var(--fg-muted)'}}>{`zfs destroy ${snap.name}`}</pre>
    </Field>
  </Modal>
);

const SnapPolicyModal = ({ onClose }) => {
  const [hourly, setHourly] = React.useState(24);
  const [daily,  setDaily]  = React.useState(7);
  const [weekly, setWeekly] = React.useState(4);
  const [monthly,setMonthly]= React.useState(3);
  const Row = ({label,v,set}) => (
    <div className="row" style={{justifyContent:'space-between',alignItems:'center',padding:'8px 0',borderBottom:'1px solid var(--line)'}}>
      <span style={{fontSize:'var(--fs-sm)'}}>{label}</span>
      <div className="row gap-sm">
        <button className="icon-btn" style={{width:26,height:26}} onClick={()=>set(x=>Math.max(0,x-1))}>−</button>
        <span className="mono" style={{minWidth:28,textAlign:'center',fontSize:'var(--fs-sm)'}}>{v}</span>
        <button className="icon-btn" style={{width:26,height:26}} onClick={()=>set(x=>x+1)}>+</button>
        <span className="dim" style={{fontSize:11,minWidth:50}}>{v===0?'wyłączone':v===1?'1 kopia':v+' kopii'}</span>
      </div>
    </div>
  );
  return (
    <Modal title="Polityka retencji migawek" sub="Automatyczne tworzenie i usuwanie migawek ZFS" onClose={onClose} width={520}
      footer={<><button className="btn sm ghost" onClick={onClose}>Anuluj</button><button className="btn sm primary" onClick={onClose}>Zapisz politykę</button></>}>
      <Row label="Godzinowe (co 1h)"         v={hourly}  set={setHourly}/>
      <Row label="Dzienne (co 24h)"           v={daily}   set={setDaily}/>
      <Row label="Tygodniowe (w niedzielę)"   v={weekly}  set={setWeekly}/>
      <Row label="Miesięczne (1. dnia)"       v={monthly} set={setMonthly}/>
      <div style={{marginTop:14,padding:'10px 12px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5,fontSize:11,color:'var(--fg-muted)',fontFamily:'var(--font-mono)'}}>
        Łącznie retencja: ~{hourly+daily*24+weekly*168+monthly*720}h · {hourly+daily+weekly+monthly} migawek max
      </div>
    </Modal>
  );
};

// ── SMART view ────────────────────────────────────────────────────────────────
const SmartView = () => {
  const scanning=React.useRef(false);
  const [disks, setDisks] = React.useState([]);
  const [details, setDetails] = React.useState({});
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState('');

  const loadDisks = React.useCallback(() => {
    if(scanning.current)return;scanning.current=true;
	setLoading(true);setError('');
    return (window.nimbusStorageFetch||fetch)('/api/storage/smart',{credentials:'include'})
      .then(async r=>{ const d=await r.json(); if(!r.ok) throw new Error(d.error||'Nie można pobrać danych S.M.A.R.T.'); return d; })
      .then(data=>setDisks((data.devices||[]).map(d=>({
        bay:d.bay||(d.name||'').replace('/dev/',''), name:d.name, model:d.model||'—', serial:d.serial||'—',
        size:d.size||'—', type:d.type||d.protocol||'—', protocol:d.protocol||'—',
        temp:Number(d.temp)||0, hours:Number(d.hours)||0, smart:(d.smart||'unknown').toLowerCase(), source:d.source||'smartctl'
      }))))
      .catch(e=>setError(e.message))
      .finally(()=>{scanning.current=false;setLoading(false);});
  }, []);

  React.useEffect(() => {
    loadDisks();
    const id=setInterval(()=>{if(!document.hidden)loadDisks();},30000);
    return()=>clearInterval(id);
  }, [loadDisks]);

  const loadDetails = async (bay) => {
    setError('');
    try {
      const r = await (window.nimbusStorageFetch||fetch)('/api/storage/smart/details/'+encodeURIComponent(bay),{credentials:'include'});
      const d = await r.json();
      if(!r.ok) throw new Error(d.error||'Nie można pobrać szczegółów S.M.A.R.T.');
      setDetails(prev => ({...prev, [bay]: d}));
    } catch(e) { setError(e.message); }
  };

  return (
    <div className="grid grid-2">
      <div style={{gridColumn:'1/-1',display:'flex',justifyContent:'space-between',alignItems:'center'}}>
		<div className="dim" style={{fontSize:'var(--fs-sm)'}}>{disks.length} dysków obsługiwanych przez smartctl lub HP Smart Array</div>
		<button className="btn sm" onClick={loadDisks} disabled={loading}><Icon name="refresh" size={11}/> Odśwież</button>
	  </div>
      {error && <div className="card" style={{gridColumn:'1/-1',padding:14,color:'var(--err)'}}>{error}</div>}
      {loading && disks.length === 0 && <div className="card" style={{gridColumn:'1/-1',padding:40,textAlign:'center',color:'var(--fg-dim)'}}>Ładowanie danych S.M.A.R.T.…</div>}
      {!loading && disks.length === 0 && !error && <div className="card" style={{gridColumn:'1/-1',padding:40,textAlign:'center',color:'var(--fg-dim)'}}>Nie wykryto dysków dostępnych przez smartctl ani HP Smart Array.</div>}
      {disks.map(d => {
        const det = details[d.bay];
        const attrs = det && det.ata_smart_attributes && det.ata_smart_attributes.table;
        const getAttr = (id) => attrs ? (attrs.find(a=>a.id===id)||{}).raw?.value ?? '—' : '—';
		const passed = d.smart==='passed'||d.smart==='ok';
		const warned = d.smart==='warn'||d.smart==='failed';
        return (
          <div key={d.bay} className="card">
            <div className="card-head">
              <div>
                <div className="card-title">{d.bay} · {d.model}</div>
				<div className="card-sub">{d.serial} · {d.type} · {d.size}</div>
              </div>
              <div className="row gap-sm">
				{passed ? <span className="badge ok">PASSED</span> : warned ? <span className="badge warn">UWAGA</span> : <span className="badge">BRAK DANYCH</span>}
                <button className="btn sm" onClick={()=>loadDetails(d.bay)}><Icon name="refresh" size={11}/></button>
              </div>
            </div>
            <div className="card-body">
              <table className="table" style={{fontSize:11}}>
                <tbody>
				  <tr><td className="dim">Źródło</td><td className="mono">{d.source==='ssacli'?'HP Smart Array':'smartctl'}</td></tr>
                  <tr><td className="dim">Temperatura</td><td className="mono" style={d.temp>42?{color:'var(--warn)'}:{}}>{d.temp?d.temp+'°C':'—'}</td></tr>
                  <tr><td className="dim">Godziny pracy</td><td className="mono">{d.hours?d.hours.toLocaleString('pl'):'—'}</td></tr>
                  <tr><td className="dim">5 Reallocated Sectors</td><td className="mono">{getAttr(5)}</td></tr>
                  <tr><td className="dim">197 Current Pending</td><td className="mono">{getAttr(197)}</td></tr>
                  <tr><td className="dim">198 Offline Uncorrectable</td><td className="mono">{getAttr(198)}</td></tr>
                  {attrs && <tr><td className="dim">I/O Utilization</td><td className="mono">{Math.round(d.io||0)}%</td></tr>}
                </tbody>
              </table>
              {!det && <button className="btn sm" style={{marginTop:8,width:'100%'}} onClick={()=>loadDetails(d.bay)}>Załaduj szczegóły S.M.A.R.T.</button>}
            </div>
          </div>
        );
      })}
    </div>
  );
};

// ── Format modal ──────────────────────────────────────────────────────────────
const FormatModal = ({ disk, onClose }) => {
  const [fs,      setFs]      = React.useState('zfs');
  const [label,   setLabel]   = React.useState((disk.bay||'').replace('-','_'));
  const [mp,      setMp]      = React.useState(`/mnt/${(disk.bay||'').replace('-','_')}`);
  const [trim,    setTrim]    = React.useState(disk.type==='NVMe'||disk.type==='SSD');
  const [encrypt, setEncrypt] = React.useState(false);
  const [confirm, setConfirm] = React.useState('');
  const [busy,setBusy]=React.useState(false),[error,setError]=React.useState('');

  const fsOptions = [
    {v:'zfs',   t:'ZFS',   d:'Migawki, kompresja, parytet (jako pula)'},
    {v:'ext4',  t:'EXT4',  d:'Uniwersalny, dobry dla pojedynczych dysków'},
    {v:'ext3',  t:'EXT3',  d:'Zgodność ze starszymi systemami Linux'},
    {v:'xfs',   t:'XFS',   d:'Duże pliki, wysoka wydajność I/O'},
    {v:'btrfs', t:'Btrfs', d:'Migawki, kompresja, sumy kontrolne'},
    {v:'exfat', t:'exFAT', d:'Wymienne, kompatybilność z Windows/macOS'},
  ];
  const ok = confirm === disk.bay;

  const doFormat = async () => {
    if (!ok) return;
    setBusy(true);setError('');
    try {
      let r=await (window.nimbusStorageFetch||fetch)('/api/storage/format',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({device:'/dev/'+disk.bay, fs, label})});
      let d=await r.json();if(!r.ok)throw new Error(d.error||'Formatowanie nie powiodło się');
      if(fs!=='zfs'&&mp){r=await (window.nimbusStorageFetch||fetch)('/api/storage/mount',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({device:'/dev/'+disk.bay,target:mp,fs,options:trim?'rw,relatime,discard':'rw,relatime',persist:true})});d=await r.json();if(!r.ok)throw new Error(d.error||'Dysk sformatowano, ale montowanie nie powiodło się')}
      onClose();
    } catch(e){setError(e.message)} finally{setBusy(false)}
  };

  return (
    <Modal title={`Formatuj ${disk.bay}`} sub={`${disk.model} · ${disk.size} · ${disk.serial} · obecnie: ${disk.fs}`} onClose={onClose} width={680}
      footer={<><button className="btn sm ghost" onClick={onClose}>Anuluj</button><button className="btn sm primary" disabled={!ok||busy} style={!ok?{opacity:0.4,cursor:'not-allowed'}:{}} onClick={doFormat}>{busy?'Przetwarzanie…':'Sformatuj i zamontuj'}</button></>}>
      <div style={{padding:'10px 12px',background:'color-mix(in oklch,var(--err) 8%,var(--bg-2))',border:'1px solid color-mix(in oklch,var(--err) 35%,var(--line))',borderRadius:5,marginBottom:16,fontSize:'var(--fs-sm)'}}>
        <b style={{color:'var(--err)'}}>Uwaga:</b> wszystkie dane na dysku zostaną nieodwracalnie usunięte.
      </div>
      <Field label="System plików">
        <div className="grid" style={{gridTemplateColumns:'repeat(auto-fit,minmax(88px,1fr))',gap:6}}>
          {fsOptions.map(o => (
            <div key={o.v} onClick={()=>setFs(o.v)} style={{padding:'10px 8px',border:'1px solid '+(fs===o.v?'var(--accent)':'var(--line)'),background:fs===o.v?'color-mix(in oklch,var(--accent) 10%,transparent)':'var(--bg-1)',borderRadius:5,cursor:'pointer',textAlign:'center'}}>
              <div className="mono" style={{fontWeight:500,fontSize:'var(--fs-sm)'}}>{o.t}</div>
            </div>
          ))}
        </div>
        <div className="dim" style={{fontSize:11,marginTop:6}}>{fsOptions.find(o=>o.v===fs).d}</div>
      </Field>
      {error&&<div style={{padding:'9px 11px',border:'1px solid color-mix(in oklch,var(--err) 35%,var(--line))',color:'var(--err)',borderRadius:5,marginBottom:12}}>{error}</div>}
      <div className="grid" style={{gridTemplateColumns:'1fr 1fr',gap:12}}>
        <Field label="Etykieta"><input style={inputCss} value={label} onChange={e=>setLabel(e.target.value)}/></Field>
        <Field label="Punkt montowania"><input style={inputCss} value={mp} onChange={e=>setMp(e.target.value)}/></Field>
      </div>
      <Field label="Opcje">
        <div className="col" style={{gap:8,padding:'8px 10px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5}}>
          <div className="row" style={{justifyContent:'space-between'}}><span style={{fontSize:'var(--fs-sm)'}}>TRIM/discard (zalecane dla SSD/NVMe)</span><div className={"toggle "+(trim?'on':'')} onClick={()=>setTrim(!trim)}/></div>
          <div className="row" style={{justifyContent:'space-between'}}><span style={{fontSize:'var(--fs-sm)'}}>Szyfrowanie LUKS</span><div className={"toggle "+(encrypt?'on':'')} onClick={()=>setEncrypt(!encrypt)}/></div>
          <div className="row" style={{justifyContent:'space-between'}}><span style={{fontSize:'var(--fs-sm)'}}>Dodaj wpis do /etc/fstab (auto-mount)</span><div className="toggle on"/></div>
        </div>
      </Field>
      <Field label="Polecenie shell">
        <pre className="mono" style={{margin:0,padding:'10px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontSize:11,color:'var(--fg-muted)',whiteSpace:'pre-wrap'}}>
{fs==='zfs' ? `zpool create -f -o ashift=12 ${label} /dev/${disk.bay}` :
 fs==='exfat' ? `mkfs.exfat -n "${label}" /dev/${disk.bay}` :
 `mkfs.${fs} -L "${label}" /dev/${disk.bay}`}
{fs==='zfs' ? '' : `\nmkdir -p ${mp}\nmount /dev/${disk.bay} ${mp}`}
        </pre>
      </Field>
      <Field label={`Aby potwierdzić, wpisz nazwę zatoki: ${disk.bay}`}>
        <input style={{...inputCss,borderColor:confirm===disk.bay?'var(--ok)':''}} value={confirm} onChange={e=>setConfirm(e.target.value)} placeholder={disk.bay}/>
      </Field>
    </Modal>
  );
};

// ── Mount modal ───────────────────────────────────────────────────────────────
const MountModal = ({ disk, onClose }) => {
  const [mp,   setMp]   = React.useState(`/mnt/${(disk.bay||'').replace('-','_')}`);
  const [opts, setOpts] = React.useState(disk.fs==='ntfs'?'rw,uid=1000,gid=1000,umask=000':'rw,relatime');
  const [auto, setAuto] = React.useState(true);
  const [busy, setBusy] = React.useState(false);
  const [error,setError]= React.useState('');

  const device = disk.device || '/dev/'+disk.bay;

  const doMount = async () => {
    setBusy(true);setError('');
    try {
      const r=await (window.nimbusStorageFetch||fetch)('/api/storage/mount',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({device, target:mp, fs:disk.fs&&disk.fs!=='—'?disk.fs:'', options:opts, persist:auto})});
      const d=await r.json();if(!r.ok)throw new Error(d.error||'Montowanie nie powiodło się');
      window.dispatchEvent(new Event('nimbus-storage-changed'));onClose();
    } catch(e) { setError(e.message); } finally { setBusy(false); }
  };

  return (
    <Modal title={`Zamontuj ${disk.bay}`} sub={`${disk.model} · ${disk.size} · system plików: ${disk.fs}`} onClose={onClose}
      footer={<><button className="btn sm ghost" onClick={onClose}>Anuluj</button><button className="btn sm primary" disabled={busy||!mp.startsWith('/mnt/')} onClick={doMount}>{busy?'Montowanie…':'Zamontuj'}</button></>}>
      <Field label="Wykryte urządzenie"><input style={inputCss} value={device} readOnly/></Field>
      <Field label="Punkt montowania"><input style={inputCss} value={mp} onChange={e=>setMp(e.target.value)}/></Field>
      <Field label="Opcje montowania" hint="Oddziel przecinkami. Dla NTFS dodaj uid/gid by uzyskać zapis."><input style={inputCss} value={opts} onChange={e=>setOpts(e.target.value)}/></Field>
      <Field label="">
        <div className="row" style={{justifyContent:'space-between',padding:'8px 10px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5}}>
          <span style={{fontSize:'var(--fs-sm)'}}>Dodaj do /etc/fstab (auto-mount po starcie)</span>
          <div className={"toggle "+(auto?'on':'')} onClick={()=>setAuto(!auto)}/>
        </div>
      </Field>
      {error&&<div style={{padding:'9px 11px',border:'1px solid color-mix(in oklch,var(--err) 35%,var(--line))',background:'color-mix(in oklch,var(--err) 8%,var(--bg-2))',color:'var(--err)',borderRadius:5,marginBottom:12}}>{error}</div>}
      <Field label="Wpis fstab">
        <pre className="mono" style={{margin:0,padding:'10px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontSize:11,color:'var(--fg-muted)'}}>
{`UUID=<automatycznie>   ${mp}   ${disk.fs||'auto'}   ${opts}   0   2`}
        </pre>
      </Field>
    </Modal>
  );
};

// ── Fstab modal ───────────────────────────────────────────────────────────────
const FstabModal = ({ onClose }) => {
  const FSTAB_TEXT = useStore('FSTAB_TEXT') || '';
  const [text, setText] = React.useState(FSTAB_TEXT);
  const [original,setOriginal]=React.useState(null);
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState(false);
  const [message, setMessage] = React.useState('');
  const [error, setError] = React.useState('');

  React.useEffect(() => {
    (window.nimbusStorageFetch||fetch)('/api/storage/fstab-content',{credentials:'include'})
      .then(async r=>{ const d=await r.json(); if(!r.ok) throw new Error(d.error||'Nie można odczytać /etc/fstab'); return d; })
      .then(d=>{ const content=d.content||''; setText(content);setOriginal(content); storeSet('FSTAB_TEXT',content); })
      .catch(e=>setError(e.message))
      .finally(()=>setLoading(false));
  }, []);

  const check = async () => {
    setBusy(true);setError('');setMessage('');
    try {
      const response = await (window.nimbusStorageFetch||fetch)('/api/storage/fstab-check',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({content:text})});
      const data = await response.json();
      if(!response.ok) throw new Error(data.error||'Nie można sprawdzić fstab');
      if(!data.ok) throw new Error(data.output||'Wykryto błędy w fstab');
      setMessage(data.output||'Składnia poprawna — brak błędów.');
    } catch(e) { setError(e.message); } finally { setBusy(false); }
  };

  const save = async (apply=false) => {
    setBusy(true);setError('');setMessage('');
    try {
      const response = await (window.nimbusStorageFetch||fetch)('/api/storage/save-fstab',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({content:text,original,apply})});
      const data = await response.json().catch(()=>({}));
      if(data.saved){storeSet('FSTAB_TEXT', text);setOriginal(text.endsWith('\n')?text:text+'\n');window.dispatchEvent(new Event('nimbus-storage-changed'));}
      if(!response.ok) throw new Error(data.error||'Nie udało się zapisać /etc/fstab');
      storeSet('FSTAB_TEXT', text);
      onClose();
    } catch(e) { setError(e.message); } finally { setBusy(false); }
  };

  return (
    <Modal title="Edytor /etc/fstab" sub="Zmiany aktywują się po wykonaniu mount -a lub po restarcie" onClose={onClose} width={920}
      footer={<>
        <button className="btn sm ghost" disabled={busy||loading} onClick={check}>Sprawdź składnię</button>
        <button className="btn sm" disabled={loading} onClick={async()=>{try{await navigator.clipboard.writeText(text);setMessage('Skopiowano zawartość do schowka.')}catch(e){setError('Nie można skopiować do schowka.')}}}>Kopiuj</button>
        <div style={{flex:1}}/>
        <button className="btn sm ghost" onClick={onClose}>Anuluj</button>
        <button className="btn sm primary" disabled={busy||loading||original===null} onClick={()=>save(false)}>Zapisz</button><button className="btn sm primary" disabled={busy||loading||original===null} onClick={()=>save(true)}>{busy?'Przetwarzanie…':'Zapisz i zamontuj'}</button>
      </>}>
      {error&&<div style={{padding:'9px 11px',border:'1px solid color-mix(in oklch,var(--err) 35%,var(--line))',color:'var(--err)',borderRadius:5,marginBottom:10,whiteSpace:'pre-wrap'}}>{error}</div>}
      {message&&<div style={{padding:'9px 11px',border:'1px solid color-mix(in oklch,var(--ok) 35%,var(--line))',color:'var(--ok)',borderRadius:5,marginBottom:10,whiteSpace:'pre-wrap'}}>{message}</div>}
      <textarea value={loading?'Ładowanie /etc/fstab…':text} onChange={e=>setText(e.target.value)} disabled={loading||busy} spellCheck={false}
        style={{width:'100%',minHeight:360,background:'var(--bg-1)',border:'1px solid var(--line)',color:'var(--fg)',padding:'12px 14px',borderRadius:5,fontSize:12,fontFamily:'var(--font-mono)',lineHeight:1.55,outline:'none',resize:'vertical'}}/>
      <div className="dim" style={{fontSize:11,marginTop:8}}>Format: <span className="mono">device · mount point · fs · opcje · dump · pass</span></div>
    </Modal>
  );
};

// ── Add mount modal ───────────────────────────────────────────────────────────
const AddMountModal = ({ onClose }) => {
  const [device, setDevice] = React.useState('');
  const [mp,     setMp]     = React.useState('/mnt/');
  const [fs,     setFs]     = React.useState('ext4');
  const [opts,   setOpts]   = React.useState('rw,relatime');
  const [auto,   setAuto]   = React.useState(true);
  const [fstab,  setFstab]  = React.useState(true);
  const [busy,   setBusy]   = React.useState(false);
  const [error,  setError]  = React.useState('');

  const fsOpts = ['auto','ext4','ext3','ext2','xfs','btrfs','zfs','ntfs','exfat','vfat','nfs','cifs'];
  const ok = device.trim().length > 2 && mp.trim().length > 1;
  const fstabLine = `${device||'<urządzenie>'}   ${mp}   ${fs}   ${opts}   0   2`;

  const testMount = async () => {
    const r = await (window.nimbusStorageFetch||fetch)('/api/storage/check-device?device='+encodeURIComponent(device),{credentials:'include'}).then(r=>r.json()).catch(()=>null);
    alert(r?.exists ? 'Urządzenie dostępne' : 'Urządzenie niedostępne'+(r?.error?' — '+r.error:''));
  };

  const doMount = async () => {
    setBusy(true);setError('');
    try {
      const r = await (window.nimbusStorageFetch||fetch)('/api/storage/mount',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({device, target:mp, fs:fs==='auto'?'':fs, options:opts, persist:auto&&fstab})});
      const d = await r.json().catch(()=>({}));
      if(!r.ok) throw new Error(d.error||'Montowanie nie powiodło się');
      onClose();
    } catch(e) { setError(e.message); } finally { setBusy(false); }
  };

  return (
    <Modal title="Dodaj punkt montowania" sub="Ręczna konfiguracja montowania urządzenia lub zasobu sieciowego" onClose={onClose} width={700}
      footer={<><button className="btn sm ghost" onClick={onClose}>Anuluj</button><button className="btn sm" disabled={!ok||busy} onClick={testMount}>Testuj połączenie</button><button className="btn sm primary" disabled={!ok||busy} onClick={doMount}>{busy?'Montowanie…':'Zamontuj'}</button></>}>
	  {error&&<div style={{padding:'9px 11px',border:'1px solid color-mix(in oklch,var(--err) 35%,var(--line))',color:'var(--err)',borderRadius:5,marginBottom:12}}>{error}</div>}
      <div className="grid" style={{gridTemplateColumns:'1fr 1fr',gap:12}}>
        <Field label="Urządzenie / źródło" hint="np. /dev/sdb1, UUID=…, 192.168.1.5:/share">
          <input style={inputCss} value={device} onChange={e=>setDevice(e.target.value)} placeholder="/dev/sdb1"/>
        </Field>
        <Field label="Punkt montowania">
          <input style={inputCss} value={mp} onChange={e=>setMp(e.target.value)} placeholder="/mnt/dysk"/>
        </Field>
      </div>
      <Field label="System plików">
        <div style={{display:'flex',flexWrap:'wrap',gap:6}}>
          {fsOpts.map(f => (
            <div key={f} onClick={()=>setFs(f)} style={{padding:'6px 12px',border:'1px solid '+(fs===f?'var(--accent)':'var(--line)'),background:fs===f?'color-mix(in oklch,var(--accent) 12%,transparent)':'var(--bg-1)',borderRadius:5,cursor:'pointer',fontFamily:'var(--font-mono)',fontSize:'var(--fs-sm)',fontWeight:fs===f?600:400}}>
              {f}
            </div>
          ))}
        </div>
      </Field>
      <Field label="Opcje montowania" hint="Oddziel przecinkami">
        <input style={inputCss} value={opts} onChange={e=>setOpts(e.target.value)}/>
      </Field>
      <div style={{display:'grid',gridTemplateColumns:'1fr 1fr',gap:8,padding:'10px 12px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5,marginBottom:14}}>
        <div className="row" style={{justifyContent:'space-between'}}><span style={{fontSize:'var(--fs-sm)'}}>Auto-mount po starcie</span><div className={"toggle "+(auto?'on':'')} onClick={()=>setAuto(!auto)}/></div>
        <div className="row" style={{justifyContent:'space-between'}}><span style={{fontSize:'var(--fs-sm)'}}>Dodaj do /etc/fstab</span><div className={"toggle "+(fstab?'on':'')} onClick={()=>setFstab(!fstab)}/></div>
      </div>
      {fstab && (
        <Field label="Wpis fstab (podgląd)">
          <pre className="mono" style={{margin:0,padding:'10px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontSize:11,color:'var(--fg-muted)',whiteSpace:'pre-wrap',wordBreak:'break-all'}}>{fstabLine}</pre>
        </Field>
      )}
    </Modal>
  );
};

// ── Unmount confirm ───────────────────────────────────────────────────────────
const UnmountConfirm = ({ mount, onClose }) => {
  const [lazy,  setLazy]  = React.useState(false);
  const [busy,setBusy]=React.useState(false),[error,setError]=React.useState('');
  const [force, setForce] = React.useState(false);
  const cmd = `umount${lazy?' -l':''}${force?' -f':''} ${mount.mp}`;

  const doUnmount = async () => {
    setBusy(true);setError('');
    try{const r=await (window.nimbusStorageFetch||fetch)('/api/storage/unmount',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({target:mount.mp,force,lazy})});const d=await r.json();if(!r.ok||d.error)throw new Error(d.error||'Odmontowanie nie powiodło się');window.dispatchEvent(new Event('nimbus-storage-changed'));onClose();}catch(e){setError(e.message);}finally{setBusy(false);}
  };

  return (
    <Modal title={`Odmontuj ${mount.mp}`} sub={`${mount.device} · ${mount.fs} · ${mount.type}`} onClose={onClose} width={520}
      footer={<><button className="btn sm ghost" onClick={onClose}>Anuluj</button><button className="btn sm primary" style={{background:'var(--err)',borderColor:'var(--err)'}} disabled={busy} onClick={doUnmount}>{busy?'Odmontowywanie…':'Odmontuj'}</button></>}>
      {error&&<div className="storage-alert" role="alert">{error}</div>}
      {mount.inFstab && (
        <div style={{padding:'10px 12px',background:'color-mix(in oklch,var(--warn) 8%,var(--bg-2))',border:'1px solid color-mix(in oklch,var(--warn) 35%,var(--line))',borderRadius:5,marginBottom:14,fontSize:'var(--fs-sm)'}}>
          <b style={{color:'var(--warn)'}}>Uwaga:</b> ten punkt jest w /etc/fstab — zostanie odmontowany tylko do restartu.
        </div>
      )}
      <div className="col" style={{gap:8,padding:'10px 12px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5,marginBottom:14}}>
        <div className="row" style={{justifyContent:'space-between'}}>
          <div className="col" style={{gap:2}}><span style={{fontSize:'var(--fs-sm)'}}>Leniwe odmontowanie <span className="mono dim">(-l)</span></span><span className="dim" style={{fontSize:11}}>Odłącz od drzewa; zwolnij gdy zajęty</span></div>
          <div className={"toggle "+(lazy?'on':'')} onClick={()=>setLazy(!lazy)}/>
        </div>
        <div className="row" style={{justifyContent:'space-between'}}>
          <div className="col" style={{gap:2}}><span style={{fontSize:'var(--fs-sm)'}}>Wymuś odmontowanie <span className="mono dim">(-f)</span></span><span className="dim" style={{fontSize:11}}>Tylko NFS — może spowodować utratę danych</span></div>
          <div className={"toggle "+(force?'on':'')} onClick={()=>setForce(!force)}/>
        </div>
      </div>
      <Field label="Polecenie">
        <pre className="mono" style={{margin:0,padding:'10px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontSize:12,color:'var(--fg-muted)'}}>{cmd}</pre>
      </Field>
    </Modal>
  );
};

// ── CreatePoolModal (z oryginału, dostosowane do API) ─────────────────────────

const POOL_TYPES = {
  zfs: [
    { v:'stripe',  t:'Single / Stripe', d:'Brak redundancji, pełna pojemność. Utrata dysku = utrata danych.', min:1, parity:0 },
    { v:'mirror',  t:'Mirror',          d:'Pełne lustro — 50% pojemności, przeżywa utratę 1 dysku (≥2 dysków).', min:2, parity:1 },
    { v:'raidz1',  t:'RAIDZ-1',         d:'Parytet 1 — przeżywa utratę 1 dysku. Minimum 3 dyski.', min:3, parity:1 },
    { v:'raidz2',  t:'RAIDZ-2',         d:'Parytet 2 — przeżywa utratę 2 dysków. Minimum 4 dyski.', min:4, parity:2 },
    { v:'raidz3',  t:'RAIDZ-3',         d:'Parytet 3 — przeżywa utratę 3 dysków. Minimum 5 dysków.', min:5, parity:3 },
  ],
  mdadm: [
    { v:'raid0',  t:'RAID 0 (Stripe)',  d:'Brak redundancji, pełna pojemność + prędkość.', min:2, parity:0 },
    { v:'raid1',  t:'RAID 1 (Mirror)',  d:'Lustro, 50% pojemności, przeżywa utratę 1 dysku.', min:2, parity:1 },
    { v:'raid5',  t:'RAID 5',           d:'Parytet rozproszony, 1 dysk parity. Min. 3 dyski.', min:3, parity:1 },
    { v:'raid6',  t:'RAID 6',           d:'Podwójny parytet, przeżywa 2 awarie. Min. 4 dyski.', min:4, parity:2 },
    { v:'raid10', t:'RAID 10',          d:'Mirror + Stripe. Min. 4 dyski, przeżywa 1 awarię na grupę.', min:4, parity:2 },
  ],
  lvm: [
    { v:'linear',  t:'Linear (LVM)',  d:'Woluminy logiczne bez redundancji.', min:1, parity:0 },
    { v:'lvmraid1',t:'LVM RAID1',     d:'Lustro przez LVM. Min. 2 dyski.', min:2, parity:1 },
  ],
};

const CreatePoolModal = ({ onClose }) => {
  const Modal    = window.Modal;
  const Field    = window.Field;
  const inputCss = window.inputCss;
  const DISKS_ALL = useStore('DISKS') || [];

  const [backend,       setBackend]       = React.useState('zfs');
  const [raidType,      setRaidType]      = React.useState('raidz2');
  const [name,          setName]          = React.useState('');
  const [compress,      setCompress]      = React.useState('lz4');
  const [dedup,         setDedup]         = React.useState(false);
  const [encrypt,       setEncrypt]       = React.useState(false);
  const [ashift,        setAshift]        = React.useState('12');
  const [selectedDisks, setSelectedDisks] = React.useState([]);
  const [busy,          setBusy]          = React.useState(false);
  const [log,           setLog]           = React.useState('');

  const types = POOL_TYPES[backend];
  const rt    = types.find(t => t.v === raidType) || types[0];

  const setBackendAndReset = (b) => { setBackend(b); setRaidType(POOL_TYPES[b][0].v); setSelectedDisks([]); };
  const toggleDisk = (bay) => setSelectedDisks(prev => prev.includes(bay) ? prev.filter(x=>x!==bay) : [...prev, bay]);

  const enough = selectedDisks.length >= rt.min;
  const ok     = enough && name.trim().length > 0;

  const diskGb = selectedDisks.length > 0
    ? parseFloat(DISKS_ALL.find(d=>d.bay===selectedDisks[0])?.size || '8') * 1000
    : 8000;
  const usable = backend === 'zfs'
    ? (rt.v==='stripe' ? selectedDisks.length : rt.v==='mirror' ? 1 : selectedDisks.length - rt.parity) * diskGb
    : rt.v==='raid0' ? selectedDisks.length*diskGb : rt.v==='raid1' ? diskGb
    : rt.v==='raid10' ? Math.floor(selectedDisks.length/2)*diskGb
    : (selectedDisks.length - rt.parity)*diskGb;
  const usableTb = usable >= 1000 ? (usable/1000).toFixed(1)+' TB' : usable.toFixed(0)+' GB';

  const cmd = backend === 'zfs'
    ? `zpool create -f -o ashift=${ashift} -O compression=${compress} ${name||'<nazwa>'} ${rt.v==='stripe'?'':rt.v} ${selectedDisks.join(' ')}`
    : backend === 'mdadm'
    ? `mdadm --create /dev/md0 --level=${rt.v.replace('raid','')} --raid-devices=${selectedDisks.length} ${selectedDisks.map(b=>'/dev/'+b).join(' ')}`
    : `vgcreate ${name||'<nazwa>'} ${selectedDisks.map(b=>'/dev/'+b).join(' ')}`;

  const doCreate = async () => {
    if (!ok) return;
    setBusy(true); setLog('');
    try {
      const r = await (window.nimbusStorageFetch||fetch)('/api/zfs/pool/create', {
        method: 'POST', credentials: 'include',
        headers: {'Content-Type':'application/json'},
        body: JSON.stringify({ backend, raid_type: raidType, name: name.trim(), disks: selectedDisks, ashift: parseInt(ashift), compress, dedup, encrypt }),
      });
      const data = await r.json();
      if (data.ok) { setLog('[OK] Pula została utworzona.'); setTimeout(onClose, 1200); }
      else          { setLog('[BŁĄD] ' + (data.error || 'Nieznany błąd')); }
    } catch(e) { setLog('[BŁĄD] ' + e.message); }
    setBusy(false);
  };

  return (
    <Modal title="Utwórz nową pulę" sub="Konfiguracja macierzy dyskowej" onClose={onClose} width={780}
      footer={<>
        <button className="btn sm ghost" onClick={onClose}>Anuluj</button>
        <button className="btn sm" disabled={!ok||busy} style={(!ok||busy)?{opacity:0.4,cursor:'not-allowed'}:{}}>Sprawdź konfigurację</button>
        <button className="btn sm primary" disabled={!ok||busy} style={(!ok||busy)?{opacity:0.4,cursor:'not-allowed'}: {}} onClick={doCreate}>
          {busy ? <><span className="dot pulse" style={{marginRight:6}}/> Tworzę…</> : 'Utwórz pulę'}
        </button>
      </>}
    >
      {/* Backend */}
      <Field label="Technologia">
        <div style={{display:'flex',gap:8}}>
          {[{v:'zfs',t:'ZFS',d:'Migawki, kompresja, sumy kontrolne'},{v:'mdadm',t:'mdadm RAID',d:'Klasyczny RAID kernela'},{v:'lvm',t:'LVM',d:'Woluminy logiczne'}].map(b=>(
            <div key={b.v} onClick={()=>setBackendAndReset(b.v)} style={{flex:1,padding:'10px 12px',border:'1px solid '+(backend===b.v?'var(--accent)':'var(--line)'),background:backend===b.v?'color-mix(in oklch,var(--accent) 10%,transparent)':'var(--bg-1)',borderRadius:5,cursor:'pointer'}}>
              <div className="mono" style={{fontWeight:700,fontSize:'var(--fs-sm)',marginBottom:2}}>{b.t}</div>
              <div className="dim" style={{fontSize:10}}>{b.d}</div>
            </div>
          ))}
        </div>
      </Field>

      {/* RAID type */}
      <Field label="Typ macierzy">
        <div style={{display:'flex',flexWrap:'wrap',gap:6,marginBottom:6}}>
          {types.map(t=>(
            <div key={t.v} onClick={()=>setRaidType(t.v)} style={{padding:'7px 14px',border:'1px solid '+(raidType===t.v?'var(--accent)':'var(--line)'),background:raidType===t.v?'color-mix(in oklch,var(--accent) 10%,transparent)':'var(--bg-1)',borderRadius:5,cursor:'pointer',fontFamily:'var(--font-mono)',fontSize:'var(--fs-sm)',fontWeight:raidType===t.v?600:400}}>
              {t.t}
            </div>
          ))}
        </div>
        <div style={{padding:'8px 12px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5,fontSize:'var(--fs-sm)',color:'var(--fg-muted)'}}>
          {rt.d} <span className="mono" style={{marginLeft:8}}>Min. dysków: {rt.min}</span>
        </div>
      </Field>

      {/* Disk picker */}
      <Field label={`Wybierz dyski (zaznaczono: ${selectedDisks.length} / min. ${rt.min})`}>
        {DISKS_ALL.length === 0 ? (
          <div style={{padding:12,color:'var(--fg-dim)',fontSize:'var(--fs-sm)'}}>Ładowanie dysków…</div>
        ) : (
          <div style={{display:'grid',gridTemplateColumns:'repeat(4,1fr)',gap:6}}>
            {DISKS_ALL.map(d=>{
              const sel = selectedDisks.includes(d.bay);
              return (
                <div key={d.bay} onClick={()=>toggleDisk(d.bay)} style={{padding:'8px 10px',border:'1px solid '+(sel?'var(--accent)':'var(--line)'),background:sel?'color-mix(in oklch,var(--accent) 10%,transparent)':'var(--bg-1)',borderRadius:5,cursor:'pointer',display:'flex',alignItems:'center',gap:8}}>
                  <div className="col" style={{gap:1,minWidth:0}}>
                    <span className="mono" style={{fontSize:11,fontWeight:600}}>{d.bay}</span>
                    <span className="dim" style={{fontSize:10,overflow:'hidden',textOverflow:'ellipsis',whiteSpace:'nowrap'}}>{d.size} · {d.type}</span>
                  </div>
                  {sel && <span style={{marginLeft:'auto',color:'var(--accent)',fontSize:12}}>✓</span>}
                </div>
              );
            })}
          </div>
        )}
        {selectedDisks.length > 0 && (
          <div style={{marginTop:8,padding:'6px 10px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5,fontSize:11,fontFamily:'var(--font-mono)',color:'var(--fg-muted)'}}>
            Szacowana pojemność użytkowa: <span style={{color:'var(--fg)',fontWeight:600}}>{usableTb}</span>
            {rt.parity>0 && <span> · parytet: {rt.parity} {rt.parity===1?'dysk':'dyski'}</span>}
          </div>
        )}
      </Field>

      <div className="grid" style={{gridTemplateColumns:'1fr 1fr',gap:12}}>
        <Field label="Nazwa puli">
          <input style={inputCss} value={name} onChange={e=>setName(e.target.value)} placeholder="np. tank, fast-nvme, backup"/>
        </Field>
        {backend === 'zfs' && (
          <Field label="ashift (rozmiar sektora)">
            <select style={{...inputCss,fontFamily:'var(--font-mono)'}} value={ashift} onChange={e=>setAshift(e.target.value)}>
              <option value="9">9 — 512B (starsze HDD)</option>
              <option value="12">12 — 4K (nowoczesne HDD/SSD)</option>
              <option value="13">13 — 8K (niektóre SSD)</option>
            </select>
          </Field>
        )}
      </div>

      {backend === 'zfs' && (
        <div style={{display:'grid',gridTemplateColumns:'repeat(3,1fr)',gap:8,padding:'10px 12px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:5,marginBottom:14}}>
          <div className="row" style={{justifyContent:'space-between',alignItems:'center'}}>
            <div className="col" style={{gap:1}}>
              <span style={{fontSize:'var(--fs-sm)'}}>Kompresja</span>
              <select style={{fontSize:11,background:'transparent',border:'none',color:'var(--fg-muted)',fontFamily:'var(--font-mono)',outline:'none',cursor:'pointer'}} value={compress} onChange={e=>setCompress(e.target.value)}>
                {['lz4','zstd','gzip','off'].map(c=><option key={c}>{c}</option>)}
              </select>
            </div>
          </div>
          <div className="row" style={{justifyContent:'space-between',alignItems:'center'}}>
            <span style={{fontSize:'var(--fs-sm)'}}>Deduplikacja</span>
            <div className={"toggle "+(dedup?'on':'')} onClick={()=>setDedup(!dedup)}/>
          </div>
          <div className="row" style={{justifyContent:'space-between',alignItems:'center'}}>
            <span style={{fontSize:'var(--fs-sm)'}}>Szyfrowanie</span>
            <div className={"toggle "+(encrypt?'on':'')} onClick={()=>setEncrypt(!encrypt)}/>
          </div>
        </div>
      )}

      <Field label="Polecenie (podgląd)">
        <pre className="mono" style={{margin:0,padding:'10px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontSize:11,color:'var(--fg-muted)',whiteSpace:'pre-wrap',wordBreak:'break-all'}}>
          {cmd}
        </pre>
      </Field>

      {log && (
        <div style={{padding:'8px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontFamily:'var(--font-mono)',fontSize:12,color:log.includes('[OK]')?'var(--ok)':'var(--err)'}}>
          {log}
        </div>
      )}
    </Modal>
  );
};

// ===== Zatoki (LED) — pełne API =====
// GET  /api/bays/info     — enclosure info + lista narzędzi
// GET  /api/bays          — lista slotów: urządzenie, model, SMART, stan LED
// POST /api/bays/scan     — wymuś reskan
// POST /api/bays/all-off  — wyłącz wszystkie LED
// POST /api/bays/{slot}/led  {action:"locate-on"|"locate-off"|"fault-on"|"fault-off", tool:"ledctl"|...}

const BayLedsView = () => {
  const [enclosure,  setEnclosure] = React.useState(null);   // dane z /api/bays/info
  const [slots,      setSlots]     = React.useState([]);       // dane z /api/bays
  const [tool,       setTool]      = React.useState('');       // aktualnie wybrany tool
  const [selected,   setSelected]  = React.useState(null);    // wybrany numer slotu
  const [loading,    setLoading]   = React.useState(true);
  const [scanning,   setScanning]  = React.useState(false);
  const [ledBusy,    setLedBusy]   = React.useState(false);
  const [lastResult, setLastResult]= React.useState(null);    // wynik ostatniej komendy LED
  const [removeBusy, setRemoveBusy] = React.useState(false);
  const [removeResult, setRemoveResult] = React.useState(null);

  // ── Ładowanie ──────────────────────────────────────────────────────────────
  const loadAll = async () => {
    setLoading(true);
    try {
      const baysRes = await (window.nimbusStorageFetch||fetch)('/api/bays', { credentials: 'include' }).then(r => r.json());
      const infoRes = baysRes.enclosure || {tool:baysRes.tool,tools:[]};
      setEnclosure(infoRes);
      // Ustaw tool z serwera jeśli jeszcze nie ustawiony przez użytkownika
      setTool(prev => prev || infoRes.tool || '');
      const list = baysRes.slots || [];
      setSlots(list);
      // Wybierz pierwszy zajęty slot domyślnie
      if (selected === null && list.length > 0) {
        setSelected((list.find(s => s.occupied) || list[0]).slot);
      }
    } catch (e) {
      console.error('BayLedsView load error:', e);
    }
    setLoading(false);
  };

  React.useEffect(() => { loadAll(); }, []);

  // ── Rescan ────────────────────────────────────────────────────────────────
  const rescan = async () => {
    setScanning(true);
    try {
      await (window.nimbusStorageFetch||fetch)('/api/bays/scan', { method: 'POST', credentials: 'include' });
      await loadAll();
    } catch {}
    setScanning(false);
  };

  // ── Sterowanie LED ────────────────────────────────────────────────────────
  const applyLed = async (action) => {
    if (selected === null) return;
    setLedBusy(true);
    setLastResult(null);
    try {
      const r = await (window.nimbusStorageFetch||fetch)(`/api/bays/${selected}/led`, {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ action, tool }),
      });
      const res = await r.json();
      setLastResult(res);
      // Zaktualizuj stan LED lokalnie bez ponownego ładowania
      if (res.new_led !== undefined) {
        setSlots(ss => ss.map(s =>
          s.slot === selected ? { ...s, led: res.new_led, led_color: res.new_led === 'off' ? 'off' : res.new_led === 'locate' ? 'blue' : 'amber' } : s
        ));
      }
    } catch (e) {
      setLastResult({ ok: false, error: e.message, command: '' });
    }
    setLedBusy(false);
  };

  // ── Wszystkie OFF ─────────────────────────────────────────────────────────
  const prepareRemove = async () => {
    if (!bay || !bay.occupied || removeBusy) return;
    setRemoveBusy(true);
    setRemoveResult(null);
    try {
      const r = await (window.nimbusStorageFetch||fetch)(`/api/bays/${bay.slot}/prepare-remove`, {
        method:'POST', credentials:'include'
      });
      const res = await r.json();
      setRemoveResult(res);
      if (res.ready) {
        setSlots(ss => ss.map(s => s.slot === bay.slot
          ? {...s, occupied:false, device:'', bay:'', led:'off', led_color:'off'} : s));
      }
    } catch(e) {
      setRemoveResult({ok:false,ready:false,error:e.message,message:'Nie udało się wykonać procedury odłączenia.'});
    }
    setRemoveBusy(false);
  };

  const allOff = async () => {
    setLedBusy(true);
    try {
      await (window.nimbusStorageFetch||fetch)('/api/bays/all-off', { method: 'POST', credentials: 'include' });
      setSlots(ss => ss.map(s => ({ ...s, led: 'off', led_color: 'off' })));
    } catch {}
    setLedBusy(false);
  };

  // ── Dane wybranej zatoki ──────────────────────────────────────────────────
  const bay = slots.find(s => s.slot === selected) || null;
  const occupied   = slots.filter(s => s.occupied).length;
  const activeLEDs = slots.filter(s => s.led && s.led !== 'off').length;
  const faultOK    = ['ledctl', 'ledmon', 'sg_ses'].includes(tool);

  // Kolory LED
  const ledColor = led => led === 'locate' ? 'var(--accent)' : led === 'fault' ? 'var(--err)' : 'var(--line-strong)';
  const ledGlow  = led => led === 'locate' ? '0 0 8px var(--accent)' : led === 'fault' ? '0 0 8px var(--err)' : 'none';

  if (loading) return (
    <div style={{ textAlign: 'center', padding: '64px 0', color: 'var(--fg-dim)' }}>
      <div style={{ width: 20, height: 20, border: '2px solid var(--line)', borderTopColor: 'var(--accent)',
        borderRadius: '50%', animation: '_spin .7s linear infinite', margin: '0 auto 14px' }}/>
      Wykrywanie enclosure i zatok…
    </div>
  );

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>

      {/* ── Info o enclosure + wybór narzędzia ── */}
      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">Sterownik obudowy</div>
            <div className="card-sub">
              {enclosure
                ? `${enclosure.name} · sterownik: ${enclosure.driver}${enclosure.ses_device ? ' · SES: ' + enclosure.ses_device : ''}`
                : 'Wykrywanie…'}
            </div>
          </div>
          <div className="row gap-sm">
            {activeLEDs > 0 && (
              <button className="btn sm" onClick={allOff} disabled={ledBusy}>
                Wszystkie LED OFF
              </button>
            )}
            <button className="btn sm" onClick={rescan} disabled={scanning}>
              <Icon name="refresh" size={11}/> {scanning ? 'Skanowanie…' : 'Rescan'}
            </button>
          </div>
        </div>

        <div className="card-body col" style={{ gap: 14 }}>
          {/* Statsy */}
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill,minmax(120px,1fr))', gap: 10 }}>
            {[
              ['ZATOKI',        enclosure?.total_slots || slots.length],
              ['ZAJĘTE',        occupied],
              ['PUSTE',         slots.length - occupied],
              ['LED AKTYWNYCH', activeLEDs],
            ].map(([k, v]) => <Mini key={k} label={k} v={v}/>)}
          </div>

          {/* Wybór narzędzia */}
          <Field label="Narzędzie sterowania LED">
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill,minmax(190px,1fr))', gap: 6 }}>
              {(enclosure?.tools || []).map(t => (
                <div key={t.name}
                  onClick={() => t.available && setTool(t.name)}
                  style={{
                    padding: '8px 10px', borderRadius: 5, cursor: t.available ? 'pointer' : 'default',
                    opacity: t.available ? 1 : 0.4,
                    border: '1px solid ' + (tool === t.name ? 'var(--accent)' : 'var(--line)'),
                    background: tool === t.name ? 'color-mix(in oklch, var(--accent) 10%, transparent)' : 'var(--bg-1)',
                  }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 2 }}>
                    <span className="mono" style={{ fontWeight: 500, fontSize: 'var(--fs-sm)' }}>{t.name}</span>
                    {t.available
                      ? <span className="badge ok" style={{ fontSize: 9 }}>dostępny</span>
                      : <span className="badge"    style={{ fontSize: 9 }}>brak</span>}
                  </div>
                  <div className="dim" style={{ fontSize: 10, lineHeight: 1.4 }}>{t.note}</div>
                </div>
              ))}
            </div>
          </Field>

          {!tool && <div style={{padding:'9px 11px',border:'1px solid color-mix(in oklch,var(--warn) 35%,var(--line))',color:'var(--warn)',borderRadius:5}}>Nie wykryto narzędzia do sterowania LED. Dla HP Smart Array zainstaluj <span className="mono">ssacli</span>.</div>}

          {!faultOK && (
            <div style={{ padding: '8px 10px', background: 'color-mix(in oklch, var(--warn) 8%, var(--bg-2))',
              border: '1px solid color-mix(in oklch, var(--warn) 35%, var(--line))',
              borderRadius: 5, fontSize: 'var(--fs-xs)', color: 'var(--fg-muted)' }}>
              ⚠ Narzędzie <span className="mono">{tool}</span> nie obsługuje ręcznego LED awarii (fault) — dostępny tylko locate/identify.
            </div>
          )}
        </div>
      </div>

      {/* ── Mapa zatok + panel szczegółów ── */}
      <div className="grid grid-2-1">

        {/* Mapa */}
        <div className="card">
          <div className="card-head">
            <div>
              <div className="card-title">Mapa zatok</div>
              <div className="card-sub">Kliknij zatokę, aby zobaczyć szczegóły i sterować LED</div>
            </div>
            <div className="row gap-sm" style={{ fontSize: 10, fontFamily: 'var(--font-mono)', color: 'var(--fg-dim)' }}>
              {[['off', 'brak'], ['locate', 'locate'], ['fault', 'fault']].map(([led, lbl]) => (
                <span key={led} className="row gap-sm">
                  <span style={{
                    display: 'inline-block', width: 8, height: 8, borderRadius: '50%',
                    background: ledColor(led), boxShadow: ledGlow(led), flexShrink: 0,
                  }}/>
                  {lbl}
                </span>
              ))}
            </div>
          </div>
          <div className="card-body">
            {slots.length === 0 ? (
              <div style={{ textAlign: 'center', padding: '40px 0', color: 'var(--fg-dim)', fontSize: 'var(--fs-sm)' }}>
                Brak wykrytych zatok — kliknij <strong>Rescan</strong>
              </div>
            ) : (
              <>
                {/* Chassis render — układ siatki n×5 jak oryginał */}
                <div className="bay-chassis">
                  <div className="bay-chassis-cap" style={{ flexDirection: 'column' }}>
                    <span className="bay-chassis-btn"/>
                    <span className="bay-chassis-brand" style={{ writingMode: 'vertical-rl' }}>
                      {enclosure?.name || 'Enclosure'}
                    </span>
                    <span className="bay-chassis-btn uid" title="UID"/>
                  </div>
                  <div className="bay-rows">
                    {Array.from({ length: Math.ceil(slots.length / 5) }).map((_, row) => (
                      <div className="bay-row" key={row}>
                        {slots.slice(row * 5, row * 5 + 5).map(b => (
                          <div key={b.slot}
                            className={"bay-tray" + (!b.occupied ? " empty" : "") + (selected === b.slot ? " selected" : "")}
                            onClick={() => setSelected(b.slot)}
                            title={b.occupied ? `${b.slot}: ${b.device || b.bay}` : `Zatoka ${b.slot} — pusta`}>
                            <div className="bay-tray-leds">
                              <span className={"bay-tray-led " + (b.occupied ? "act" : "")}/>
                              <span className={"bay-tray-led " + (b.led === 'locate' ? 'locate' : b.led === 'fault' ? 'fault' : '')}/>
                            </div>
                            <div className="bay-tray-handle"/>
                            <span className="bay-tray-num">{String(b.slot).padStart(2, '0')}</span>
                          </div>
                        ))}
                      </div>
                    ))}
                  </div>
                  <div className="bay-chassis-cap" style={{ flexDirection: 'column' }}>
                    <span className="bay-chassis-btn"/>
                    <span className="bay-chassis-brand" style={{ writingMode: 'vertical-rl' }}>
                      {slots.length}× SFF
                    </span>
                    <span className="bay-chassis-btn"/>
                  </div>
                </div>
                <div className="row gap-sm" style={{ marginTop: 10, fontSize: 10, fontFamily: 'var(--font-mono)', color: 'var(--fg-dim)' }}>
                  <span className="row gap-sm"><span className="bay-tray-led act" style={{ position: 'static' }}/>aktywność</span>
                  <span className="row gap-sm"><span className="bay-tray-led locate" style={{ position: 'static' }}/>locate</span>
                  <span className="row gap-sm"><span className="bay-tray-led fault" style={{ position: 'static' }}/>fault</span>
                </div>
              </>
            )}
          </div>
        </div>

        {/* Panel szczegółów wybranego slotu */}
        <div className="card">
          <div className="card-head">
            <div className="card-title">
              {bay ? `Zatoka ${String(bay.slot).padStart(2, '0')}` : 'Szczegóły'}
            </div>
          </div>
          <div className="card-body col" style={{ gap: 10 }}>
            {!bay && (
              <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>Wybierz zatokę z mapy</div>
            )}
            {bay && (<>
              {/* Adres / urządzenie */}
              <KV k="Urządzenie" v={<span className="mono">{bay.device || bay.bay || '—'}</span>}/>
              <KV k="Adres SAS"  v={<span className="mono">{bay.sas_addr || '—'}</span>}/>
              <KV k="Stan LED"   v={
                bay.led === 'fault'  ? <span className="badge err"><span className="dot pulse"/>FAULT</span>  :
                bay.led === 'locate' ? <span className="badge info"><span className="dot pulse"/>LOCATE</span> :
                                       <span className="badge">wyłączony</span>
              }/>

              <hr className="div"/>

              {/* Dane dysku */}
              {bay.occupied && bay.model ? (<>
                <KV k="Model"     v={bay.model}/>
                <KV k="S/N"       v={<span className="mono dim">{bay.serial || '—'}</span>}/>
                <KV k="Pojemność" v={<span className="mono">{bay.size || '—'}</span>}/>
                <KV k="Temp."     v={
                  <span className="mono" style={bay.temp > 42 ? { color: 'var(--warn)' } : {}}>
                    {bay.temp ? `${bay.temp}°C` : '—'}
                  </span>
                }/>
                <KV k="S.M.A.R.T." v={
                  bay.smart === 'warn'
                    ? <span className="badge warn">WARN</span>
                    : <span className="badge ok">PASSED</span>
                }/>
              </>) : bay.occupied ? (
                <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>Dysk obecny — kliknij Rescan po danych</div>
              ) : (
                <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>Pusta zatoka — brak nośnika</div>
              )}

              <hr className="div"/>

              {/* Przyciski sterowania */}
              <div className="row gap-sm" style={{ flexWrap: 'wrap' }}>
                <button className="btn sm" disabled={!bay.occupied || removeBusy || ledBusy}
                  style={{borderColor:'color-mix(in oklch,var(--warn) 45%,var(--line))'}}
                  onClick={prepareRemove}>{removeBusy ? 'Odłączanie…' : 'Bezpiecznie wyjmij'}</button>
                <button className="btn sm"
                  disabled={!bay.occupied || !tool || ledBusy}
                  style={!bay.occupied ? { opacity: 0.4, cursor: 'not-allowed' } : {}}
                  onClick={() => applyLed('locate-on')}>Lokalizuj (ON)</button>
                <button className="btn sm"
                  disabled={!bay.occupied || !tool || ledBusy}
                  style={!bay.occupied ? { opacity: 0.4, cursor: 'not-allowed' } : {}}
                  onClick={() => applyLed('locate-off')}>Locate OFF</button>
                <button className="btn sm"
                  disabled={!bay.occupied || !faultOK || ledBusy}
                  style={(!bay.occupied || !faultOK) ? { opacity: 0.4, cursor: 'not-allowed' } : {}}
                  onClick={() => applyLed('fault-on')}>Ustaw fault</button>
                <button className="btn sm"
                  disabled={!bay.occupied || !faultOK || ledBusy}
                  style={(!bay.occupied || !faultOK) ? { opacity: 0.4, cursor: 'not-allowed' } : {}}
                  onClick={() => applyLed('fault-off')}>Wyczyść fault</button>
              </div>

              {removeResult && (
                <div style={{padding:'10px 12px',border:'1px solid '+(removeResult.ready?'color-mix(in oklch,var(--ok) 40%,var(--line))':'color-mix(in oklch,var(--warn) 40%,var(--line))'),borderRadius:5,background:'var(--bg-1)'}}>
                  <div style={{fontSize:'var(--fs-sm)',fontWeight:500,color:removeResult.ready?'var(--ok)':'var(--warn)'}}>
                    {removeResult.ready ? '✓ Można wyjąć ramkę' : '⚠ Nie odłączono dysku'}
                  </div>
                  <div className="dim" style={{fontSize:'var(--fs-xs)',marginTop:4}}>{removeResult.message || removeResult.error}</div>
                  {removeResult.error && <div style={{fontSize:'var(--fs-xs)',color:'var(--err)',marginTop:4}}>{removeResult.error}</div>}
                </div>
              )}

              {/* Wynik ostatniej komendy */}
              {lastResult && (
                <Field label="Wykonane polecenie">
                  <pre className="mono" style={{
                    margin: 0, padding: '8px 10px',
                    background: 'var(--bg-1)', border: '1px solid var(--line)',
                    borderRadius: 5, fontSize: 11, color: 'var(--fg-muted)', whiteSpace: 'pre-wrap',
                  }}>{lastResult.command || '—'}</pre>
                  {lastResult.output && (
                    <pre className="mono" style={{
                      margin: '4px 0 0', padding: '6px 10px',
                      background: 'var(--bg)', border: '1px solid var(--line)',
                      borderRadius: 5, fontSize: 10, color: 'var(--fg-dim)', whiteSpace: 'pre-wrap',
                    }}>{lastResult.output}</pre>
                  )}
                  {lastResult.error && (
                    <div style={{ marginTop: 4, fontSize: 'var(--fs-xs)', color: 'var(--warn)' }}>
                      ⚠ {lastResult.error}
                    </div>
                  )}
                  <div style={{ marginTop: 4, fontSize: 'var(--fs-xs)', color: lastResult.ok ? 'var(--ok)' : 'var(--err)' }}>
                    {lastResult.ok ? '✓ Sukces' : '✗ Błąd'}
                  </div>
                </Field>
              )}
            </>)}
          </div>
        </div>
      </div>
    </div>
  );
};

window.Storage = Storage;
window.KV      = KV;
window.Mini    = Mini;
window.Field   = Field;
window.Modal   = Modal;

window.StorageMountDialog=MountModal;
window.StorageUnmountDialog=UnmountConfirm;
window.StorageFstabDialog=FstabModal;
