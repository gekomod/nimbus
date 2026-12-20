// ===== Services: Docker, Network, Shares, Media =====
// Połączony plik: nowy wygląd (_new) + prawdziwe API (data.jsx / services.go)

// ─── Shared helpers ────────────────────────────────────────────────────────

const useStore = window.useStore;
const storeSet = window.storeSet;
const Icon = window.Icon;
const Modal = window.Modal;
const Field = window.Field;
const LineChart = window.LineChart;
const genSeries = window.genSeries;
const Logs = window.Logs;
const Terminal = window.Terminal;

const StateBadge = ({s}) => {
  const st = (s||'').toLowerCase();
  if (st==='running')    return <span className="badge ok"><span className="dot pulse"/>RUNNING</span>;
  if (st==='stopped')    return <span className="badge"><span className="dot"/>STOPPED</span>;
  if (st==='restarting') return <span className="badge warn"><span className="dot pulse"/>RESTART</span>;
  if (st==='paused')     return <span className="badge warn"><span className="dot"/>PAUSED</span>;
  return <span className="badge dim">{st||'—'}</span>;
};

const KV = ({k,v}) => (
  <div className="row" style={{justifyContent:'space-between',gap:16}}>
    <span className="dim" style={{fontSize:'var(--fs-sm)'}}>{k}</span>
    <span style={{fontSize:'var(--fs-sm)'}}>{v}</span>
  </div>
);

// ─── Mini KPI card ─────────────────────────────────────────────────────────
const Mini2 = ({label, v, sub, color}) => (
  <div className="kpi">
    <div className="kpi-label">{label}</div>
    <div className="kpi-value" style={{color: color || 'var(--fg)'}}>{v}</div>
    <div className="kpi-foot"><span>{sub}</span></div>
  </div>
);

// ═══════════════════════════════════════════════════════════════════════════
// DOCKER
// ═══════════════════════════════════════════════════════════════════════════

// ── Dialogi ─────────────────────────────────────────────────────────────────

const LogsDialog = ({ c, onClose }) => {
  const [lines, setLines] = React.useState([]);
  const [filter, setFilter] = React.useState('');
  const [tail, setTail] = React.useState(100);
  const logRef = React.useRef(null);

  React.useEffect(() => {
    fetch(`/services/docker/container/logs/${encodeURIComponent(c.name)}?tail=${tail}`, {credentials:'include'})
      .then(r => r.ok ? r.text() : null)
      .then(txt => {
        if (!txt) return;
        setLines(txt.split('\n').filter(Boolean));
        setTimeout(() => { if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight; }, 50);
      })
      .catch(() => setLines(['[błąd ładowania logów]']));
  }, [c.name, tail]);

  const shown = lines.filter(l => !filter || l.toLowerCase().includes(filter.toLowerCase()));
  return (
    <Modal title={`Logi · ${c.name}`} sub={`${c.image} · tail ${tail}`} onClose={onClose} width={780}
      footer={<div className="row gap-sm">
        <div className="segmented">
          {[50,100,500].map(n=><button key={n} className={tail===n?'active':''} onClick={()=>setTail(n)}>tail {n}</button>)}
        </div>
        <button className="btn sm primary" onClick={onClose}>Zamknij</button>
      </div>}
    >
      <div className="row gap-sm" style={{marginBottom:10}}>
        <Icon name="search" size={13} style={{color:'var(--fg-dim)'}}/>
        <input value={filter} onChange={e=>setFilter(e.target.value)} placeholder="Filtruj logi…"
          style={{flex:1,background:'var(--bg-2)',border:'1px solid var(--line-strong)',borderRadius:5,
            padding:'5px 10px',color:'var(--fg)',fontFamily:'var(--font-mono)',fontSize:'var(--fs-xs)',outline:'none'}}/>
      </div>
      <div ref={logRef} style={{background:'var(--bg)',borderRadius:6,padding:'12px 14px',fontFamily:'var(--font-mono)',
        fontSize:'var(--fs-xs)',lineHeight:1.8,maxHeight:380,overflowY:'auto',color:'var(--fg-muted)'}}>
        {shown.length === 0
          ? <span className="dim">Ładowanie…</span>
          : shown.map((l,i)=>{
              const color = l.includes('WARN') ? 'var(--warn)' : l.includes('ERROR')||l.includes('ERR') ? 'var(--err)' : 'var(--fg-muted)';
              const bold = filter && l.toLowerCase().includes(filter.toLowerCase());
              return <div key={i} style={{color, fontWeight: bold?600:'normal'}}>{l}</div>;
            })}
      </div>
    </Modal>
  );
};

const TerminalDialog = ({ c, onClose }) => {
  const Modal = window.Modal;
  const [history, setHistory] = React.useState([
    { type:'system', text:`Łączenie z kontenerem: ${c.name} (docker exec -it ${c.name} /bin/sh)` },
  ]);
  const [input, setInput]           = React.useState('');
  const [cwd, setCwd]               = React.useState('/');
  const [cmdHistory, setCmdHistory] = React.useState([]);
  const [cmdIdx, setCmdIdx]         = React.useState(-1);
  const [busy, setBusy]             = React.useState(false);
  const bottomRef = React.useRef(null);
  const inputRef  = React.useRef(null);

  React.useEffect(() => {
    if (bottomRef.current) bottomRef.current.parentNode.scrollTop = bottomRef.current.offsetTop;
  }, [history]);
  React.useEffect(() => { inputRef.current?.focus(); }, []);

  const prompt = `root@${c.name}:${cwd}#`;

  const addLine = (type, text) => setHistory(h => [...h, { type, text }]);

  const execCmd = async (cmd) => {
    setBusy(true);
    try {
      const r = await fetch(`/api/docker/exec/${encodeURIComponent(c.id || c.name)}`, {
        method: 'POST', credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ cmd }),
      });
      const data = await r.json();
      const out  = (data.output || '').replace(/\n$/, '');
      // Aktualizuj cwd po cd
      if (cmd.trim().startsWith('cd ') && data.exit_code === 0) {
        const pwdR = await fetch(`/api/docker/exec/${encodeURIComponent(c.id || c.name)}`, {
          method: 'POST', credentials: 'include',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ cmd: 'pwd' }),
        });
        const pwdD = await pwdR.json();
        setCwd((pwdD.output || '').trim() || '/');
      }
      return { out, exitCode: data.exit_code };
    } catch(e) {
      return { out: 'Błąd połączenia: ' + e.message, exitCode: 1 };
    } finally {
      setBusy(false);
    }
  };

  const submit = async () => {
    const cmd = input.trim();
    if (!cmd || busy) return;
    setInput('');
    setCmdHistory(h => [cmd, ...h]);
    setCmdIdx(-1);
    addLine('input', `${prompt} ${cmd}`);
    if (cmd === 'clear') { setHistory([]); return; }
    if (cmd === 'exit')  { onClose(); return; }
    const { out, exitCode } = await execCmd(cmd);
    if (out) addLine(exitCode === 0 ? 'output' : 'error', out);
  };

  const onKeyDown = (e) => {
    if (e.key === 'Enter') { submit(); }
    else if (e.key === 'ArrowUp') {
      e.preventDefault();
      const next = Math.min(cmdIdx + 1, cmdHistory.length - 1);
      setCmdIdx(next); setInput(cmdHistory[next] || '');
    }
    else if (e.key === 'ArrowDown') {
      e.preventDefault();
      const next = Math.max(cmdIdx - 1, -1);
      setCmdIdx(next); setInput(next === -1 ? '' : cmdHistory[next]);
    }
    else if (e.key === 'l' && e.ctrlKey) { e.preventDefault(); setHistory([]); }
  };

  return (
    <Modal title={`Terminal · ${c.name}`} sub={`docker exec -it ${c.name} /bin/sh`} onClose={onClose} width={820}
      footer={<div className="row gap-sm" style={{marginLeft:'auto'}}>
        <span style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',fontFamily:'var(--font-mono)'}}>{cwd}</span>
        <button className="btn sm" onClick={()=>setHistory([])}>Wyczyść</button>
        <button className="btn sm primary" onClick={onClose}>Rozłącz</button>
      </div>}
    >
      <div
        onClick={()=>inputRef.current?.focus()}
        style={{background:'oklch(0.12 0.01 260)',borderRadius:8,padding:'14px 16px',
          fontFamily:'var(--font-mono)',fontSize:13,lineHeight:1.7,minHeight:380,maxHeight:420,
          overflowY:'auto',cursor:'text',color:'oklch(0.88 0.04 260)'}}>
        {history.map((l,i) => {
          const color = l.type==='system' ? 'oklch(0.55 0.1 260)'
            : l.type==='error'  ? 'oklch(0.65 0.2 25)'
            : l.type==='input'  ? 'oklch(0.88 0.04 260)'
            : 'oklch(0.82 0.06 145)';
          return (
            <div key={i} style={{color, whiteSpace:'pre-wrap', wordBreak:'break-all'}}>
              {l.type==='system' && <span style={{color:'oklch(0.45 0.1 260)',marginRight:6}}>›</span>}
              {l.text}
            </div>
          );
        })}
        <div style={{display:'flex',alignItems:'center',gap:6,marginTop:2,opacity:busy?0.5:1}}>
          <span style={{color:'oklch(0.65 0.18 145)',userSelect:'none',whiteSpace:'nowrap'}}>{prompt}</span>
          <input
            ref={inputRef}
            value={input}
            onChange={e=>setInput(e.target.value)}
            onKeyDown={onKeyDown}
            disabled={busy}
            style={{flex:1,background:'none',border:'none',outline:'none',
              color:'oklch(0.88 0.04 260)',fontFamily:'var(--font-mono)',fontSize:13,
              caretColor:'oklch(0.88 0.04 260)',cursor:busy?'wait':'text'}}
            spellCheck={false} autoCorrect="off" autoCapitalize="off"
          />
          {busy && <span style={{color:'oklch(0.65 0.18 145)',fontSize:11}}>⏳</span>}
        </div>
        <div ref={bottomRef}/>
      </div>
    </Modal>
  );
};



// ── ConfirmDialog — modal zamiast window.confirm() ──────────────────────────
// Użycie: const [confirmEl, confirmFn] = useConfirm();
// W JSX: {confirmEl}
// W handlerze: if (!await confirmFn('Tytuł', 'Opis', true)) return;
const useConfirm = () => {
  const [state, setState] = React.useState(null);
  const resolve = React.useRef(null);

  const confirm = React.useCallback((title, msg='', danger=false, label='') =>
    new Promise(r => { resolve.current = r; setState({title, msg, danger, label}); }), []);

  const handle = (result) => {
    setState(null);
    resolve.current && resolve.current(result);
  };

  const el = state ? (
    <div style={{position:'fixed',inset:0,zIndex:2000,display:'flex',alignItems:'center',
      justifyContent:'center',background:'rgba(0,0,0,0.6)',backdropFilter:'blur(4px)'}}
      onClick={()=>handle(false)}>
      <div style={{background:'var(--bg-1)',border:'1px solid var(--line-strong)',borderRadius:12,
        width:400,maxWidth:'90vw',boxShadow:'0 24px 64px rgba(0,0,0,0.4)',overflow:'hidden'}}
        onClick={e=>e.stopPropagation()}>
        <div style={{padding:'22px 22px 12px'}}>
          <div style={{fontWeight:600,fontSize:'var(--fs-md)',color:state.danger?'var(--err)':'var(--fg)',marginBottom:6}}>
            {state.title}
          </div>
          {state.msg && <div style={{fontSize:'var(--fs-sm)',color:'var(--fg-dim)',lineHeight:1.6}}>{state.msg}</div>}
        </div>
        <div style={{display:'flex',gap:8,justifyContent:'flex-end',padding:'12px 22px',borderTop:'1px solid var(--line)'}}>
          <button className="btn" onClick={()=>handle(false)}>Anuluj</button>
          <button className={'btn '+(state.danger?'danger':'primary')} onClick={()=>handle(true)}>
            {state.label || (state.danger?'Usuń':'Potwierdź')}
          </button>
        </div>
      </div>
    </div>
  ) : null;

  return [el, confirm];
};

// ── DockerLoadingSplash — z nowego szablonu ─────────────────────────────────
const DOCKER_LOAD_STEPS = [
  { text: 'Łączenie z Docker daemon…',        pct: 8  },
  { text: 'Pobieranie listy kontenerów…',      pct: 22 },
  { text: 'Odczyt metadanych obrazów…',        pct: 38 },
  { text: 'Skanowanie wolumenów…',             pct: 52 },
  { text: 'Sprawdzanie sieci Docker…',         pct: 65 },
  { text: 'Wczytywanie statystyk CPU/RAM…',    pct: 78 },
  { text: 'Ładowanie stosów Compose…',         pct: 90 },
  { text: 'Gotowe.',                           pct: 100 },
];

const DockerLoadingSplash = ({ onDone }) => {
  const [step, setStep] = React.useState(0);
  const [pct, setPct]   = React.useState(0);
  const [finished, setFinished] = React.useState(false);

  React.useEffect(() => {
    let s = 0;
    const advance = () => {
      if (s >= DOCKER_LOAD_STEPS.length) {
        setFinished(true);
        setTimeout(onDone, 600);
        return;
      }
      setStep(s);
      setPct(DOCKER_LOAD_STEPS[s].pct);
      s++;
      const delay = s === DOCKER_LOAD_STEPS.length ? 400 : 260 + Math.random() * 160;
      setTimeout(advance, delay);
    };
    const tid = setTimeout(advance, 180);
    return () => clearTimeout(tid);
  }, []);

  const current = DOCKER_LOAD_STEPS[Math.min(step, DOCKER_LOAD_STEPS.length - 1)];

  return (
    <div style={{
      display:'flex', flexDirection:'column', alignItems:'center', justifyContent:'center',
      minHeight:420, gap:0,
    }}>
      <div style={{
        width:80, height:80, borderRadius:20, marginBottom:28,
        background:'oklch(0.18 0.04 245)',
        border:'1px solid oklch(0.55 0.2 245 / 0.35)',
        display:'flex', alignItems:'center', justifyContent:'center',
        boxShadow:'0 0 40px oklch(0.55 0.2 245 / 0.15)',
        position:'relative',
      }}>
        <svg width="46" height="38" viewBox="0 0 46 38" fill="none">
          <rect x="4"  y="18" width="30" height="14" rx="5" fill="oklch(0.72 0.18 245)"/>
          <rect x="8"  y="10" width="7"  height="10" rx="2" fill="oklch(0.72 0.18 245)"/>
          <rect x="17" y="6"  width="7"  height="14" rx="2" fill="oklch(0.72 0.18 245)"/>
          <rect x="26" y="10" width="7"  height="10" rx="2" fill="oklch(0.72 0.18 245)"/>
          <rect x="8"  y="14" width="25" height="2"  rx="1" fill="oklch(0.55 0.18 245)"/>
          <path d="M34 25 Q42 22 40 32 Q36 36 34 32Z" fill="oklch(0.72 0.18 245)"/>
          <circle cx="10" cy="23" r="1.5" fill="white" opacity="0.8"/>
        </svg>
        {!finished && (
          <div style={{
            position:'absolute', inset:-6, borderRadius:26,
            border:'1px solid oklch(0.55 0.2 245 / 0.4)',
            animation:'docker-pulse 1.6s ease-out infinite',
          }}/>
        )}
      </div>
      <div style={{fontSize:18, fontWeight:600, color:'var(--fg)', marginBottom:6}}>
        {finished ? 'Docker gotowy' : 'Ładowanie Docker…'}
      </div>
      <div style={{
        fontSize:'var(--fs-sm)', color:'var(--fg-dim)', marginBottom:28,
        fontFamily:'var(--font-mono)', minHeight:20, transition:'opacity 0.2s',
      }}>
        {current.text}
      </div>
      <div style={{width:320, height:5, background:'var(--bg-2)', borderRadius:3, overflow:'hidden', marginBottom:10}}>
        <div style={{
          height:'100%', borderRadius:3,
          width: pct + '%',
          background: finished ? 'var(--ok)' : 'linear-gradient(90deg, oklch(0.55 0.2 245), oklch(0.72 0.18 245))',
          transition:'width 0.28s cubic-bezier(0.4,0,0.2,1), background 0.4s',
          boxShadow: finished ? 'none' : '0 0 10px oklch(0.65 0.2 245 / 0.6)',
        }}/>
      </div>
      <div style={{display:'flex', gap:6, marginBottom:28}}>
        {DOCKER_LOAD_STEPS.map((_, i) => (
          <div key={i} style={{
            width:  i <= step ? 18 : 6,
            height: 6, borderRadius:3,
            background: i < step ? 'var(--ok)' : i === step ? 'oklch(0.72 0.18 245)' : 'var(--bg-2)',
            transition:'width 0.25s, background 0.25s',
          }}/>
        ))}
      </div>
      <div style={{fontSize:'var(--fs-xs)', color:'var(--fg-muted)', fontFamily:'var(--font-mono)'}}>
        {pct}% — kontenerów: {window.storeGet ? (window.storeGet('CONTAINERS')||[]).length : 0}
      </div>
      <style>{`
        @keyframes docker-pulse {
          0%   { opacity:0.8; transform:scale(1); }
          100% { opacity:0;   transform:scale(1.5); }
        }
      `}</style>
    </div>
  );
};

// ── ContainerEditDialog — edycja działającego kontenera ─────────────────────
// Zasada: edytuj TYLKO to co użytkownik zmienił.
// docker update → restart/memory/cpus (bez restartu kontenera)
// docker stop + rm + run → tylko gdy ENV lub mounts się zmieniły (porty zawsze z oryginału)
const ContainerEditDialog = ({ c, onClose, onSaved }) => {
  const [inspect,  setInspect]  = React.useState(null);
  const [loading,  setLoading]  = React.useState(true);
  const [saving,   setSaving]   = React.useState(false);
  const [err,      setErr]      = React.useState('');
  const [tab,      setTab]      = React.useState('resources');

  const [envVars,  setEnvVars]  = React.useState([]);
  const [memory,   setMemory]   = React.useState('');
  const [cpus,     setCpus]     = React.useState('');
  const [restart,  setRestart]  = React.useState('no');
  const [mounts,   setMounts]   = React.useState([]);
  const [networks, setNetworks] = React.useState([]);
  const [allNets,  setAllNets]  = React.useState([]);

  React.useEffect(() => {
    fetch(`/api/docker/inspect/${c.id}`, {credentials:'include'})
      .then(r => r.ok ? r.json() : null)
      .then(d => {
        if (!d) { setErr('Nie można pobrać danych kontenera'); return; }
        setInspect(d);

        // Restart policy
        setRestart(d.restart_policy || d.HostConfig?.RestartPolicy?.Name || 'no');

        // Memory
        const memBytes = d.memory_limit || d.HostConfig?.Memory || 0;
        setMemory(memBytes > 0 ? Math.round(memBytes/1024/1024)+'m' : '');

        // CPUs
        const nc = d.nano_cpus || d.HostConfig?.NanoCpus || 0;
        setCpus(nc > 0 ? (nc/1e9).toFixed(2) : '');

        // ENV
        const envArr = d.env || d.Config?.Env || [];
        setEnvVars(envArr.map(e => {
          const idx = e.indexOf('=');
          return idx >= 0 ? {key:e.slice(0,idx), val:e.slice(idx+1)} : {key:e, val:''};
        }));

        // Mounts
        const binds = d.binds || d.HostConfig?.Binds || [];
        if (binds.length > 0) {
          setMounts(binds.map(b => {
            const p = b.split(':');
            return {src:p[0]||'', dst:p[1]||'', mode:p[2]||'rw'};
          }));
        } else {
          setMounts((d.mounts||[]).map(m => ({
            src: m.Source||m.source||'',
            dst: m.Destination||m.destination||'',
            mode: m.Mode||m.mode||'rw',
          })));
        }

        // Networks
        const nets = d.network_names || Object.keys(d.NetworkSettings?.Networks || {});
        setNetworks(nets);
      })
      .catch(e => setErr(e.message))
      .finally(() => setLoading(false));

    // Dostępne sieci
    fetch('/api/docker/networks', {credentials:'include'})
      .then(r=>r.ok?r.json():null)
      .then(d=>{ if(d?.networks) setAllNets(d.networks.map(n=>n.name||n.Name).filter(Boolean)); })
      .catch(()=>{});
  }, [c.id]);

  const dockerExec = async (cmd) => {
    const r = await fetch('/api/storage/exec-command', {
      method:'POST', credentials:'include',
      headers:{'Content-Type':'application/json'},
      body: JSON.stringify({command: cmd}),
    });
    const d = await r.json().catch(() => ({}));
    if (!r.ok || d.ok === false || d.error) throw new Error(d.error || d.output || `Błąd wykonania (HTTP ${r.status})`);
    return d;
  };

  const save = async () => {
    setSaving(true); setErr('');
    try {
      // ── 1. docker update — tylko zasoby i restart, BEZ restartu kontenera ──
      const updArgs = [];
      if (memory)  updArgs.push('--memory', memory);
      if (cpus)    updArgs.push('--cpus', cpus);
      if (restart) updArgs.push('--restart', restart);

      if (updArgs.length > 0) {
        await dockerExec(`docker update ${updArgs.join(' ')} ${c.id}`);
      }

      // ── 2. Sprawdź czy zmieniły się ENV lub mounts ──
      const origEnv  = (inspect?.Config?.Env || inspect?.env || []).slice().sort();
      const currEnv  = envVars.filter(e=>e.key).map(e=>e.key+'='+e.val).sort();
      const envChanged = JSON.stringify(origEnv) !== JSON.stringify(currEnv);

      const origBinds = (inspect?.HostConfig?.Binds || inspect?.binds || []).slice().sort();
      const currBinds = mounts.filter(m=>m.src&&m.dst).map(m=>m.src+':'+m.dst+(m.mode&&m.mode!=='rw'?':'+m.mode:'')).sort();
      const mntChanged = JSON.stringify(origBinds) !== JSON.stringify(currBinds);

      // ── 3. Jeśli ENV/mounts zmienione: stop → rm → run (z oryginalnymi portami) ──
      if (envChanged || mntChanged) {
        const name = c.name.replace(/^\//, '');
        const img  = inspect?.Config?.Image || inspect?.image || c.image;

        // Porty — ZAWSZE z oryginału, nie dotykamy
        const portBindings = inspect?.HostConfig?.PortBindings || {};
        const portArgs = Object.entries(portBindings)
          .flatMap(([containerPort, binds]) =>
            (binds||[]).map(b => {
              const host = b.HostIp && b.HostIp !== '0.0.0.0' && b.HostIp !== ''
                ? `${b.HostIp}:${b.HostPort}` : b.HostPort;
              return `-p ${host}:${containerPort}`;
            })
          ).join(' ');

        // Restart z formularza
        const rstArg = restart ? `--restart ${restart}` : '';

        // Memory/CPU
        const memArg = memory ? `--memory ${memory}` : '';
        const cpuArg = cpus   ? `--cpus ${cpus}` : '';

        // ENV
        const envArgs = envVars.filter(e=>e.key)
          .map(e=>`-e ${JSON.stringify(e.key+'='+e.val)}`)
          .join(' ');

        // Mounts
        const mntArgs = mounts.filter(m=>m.src&&m.dst)
          .map(m=>`-v ${JSON.stringify(m.src+':'+m.dst+(m.mode&&m.mode!=='rw'?':'+m.mode:''))}`)
          .join(' ');

        // Sieci — pierwsza do docker run, reszta przez network connect
        const origNets = Object.keys(inspect?.NetworkSettings?.Networks || {});
        const addNets  = networks.filter(n=>!origNets.includes(n));
        const rmNets   = origNets.filter(n=>!networks.includes(n) && n !== 'bridge');
        const firstNet = networks[0] ? `--network ${networks[0]}` : '';

        await dockerExec(`docker stop ${c.id}`);
        await dockerExec(`docker rm ${c.id}`);
        await dockerExec(`docker run -d --name ${name} ${rstArg} ${memArg} ${cpuArg} ${portArgs} ${firstNet} ${envArgs} ${mntArgs} ${img}`);

        for (const n of addNets.slice(1)) {
          await dockerExec(`docker network connect ${n} ${name}`).catch(e=>window.toast?.warn(`Nie udało się podłączyć do sieci ${n}: ${e.message}`));
        }
        for (const n of rmNets) {
          await dockerExec(`docker network disconnect ${n} ${name}`).catch(e=>window.toast?.warn(`Nie udało się odłączyć od sieci ${n}: ${e.message}`));
        }
      }

      // ── 4. Sieci — bez rekreacji kontenera (jeśli tylko sieci się zmieniły) ──
      if (!envChanged && !mntChanged) {
        const origNets = Object.keys(inspect?.NetworkSettings?.Networks || {});
        const addNets  = networks.filter(n=>!origNets.includes(n));
        const rmNets   = origNets.filter(n=>!networks.includes(n) && n !== 'bridge');
        for (const n of addNets) {
          await dockerExec(`docker network connect ${n} ${c.id}`).catch(e=>window.toast?.warn(`Nie udało się podłączyć do sieci ${n}: ${e.message}`));
        }
        for (const n of rmNets) {
          await dockerExec(`docker network disconnect ${n} ${c.id}`).catch(e=>window.toast?.warn(`Nie udało się odłączyć od sieci ${n}: ${e.message}`));
        }
      }

      onSaved();
    } catch(e) {
      setErr(e.message);
    } finally { setSaving(false); }
  };

  const inpSt = {
    background:'var(--bg-2)', border:'1px solid var(--line-strong)',
    borderRadius:5, padding:'5px 8px', color:'var(--fg)',
    fontFamily:'var(--font-mono)', fontSize:'var(--fs-xs)', outline:'none',
  };

  const TABS = [
    {id:'resources', label:'Zasoby'},
    {id:'restart',   label:'Restart'},
    {id:'env',       label:'ENV'},
    {id:'mounts',    label:'Wolumeny'},
    {id:'network',   label:'Sieć'},
  ];

  return (
    <Modal title={`Edytuj · ${c.name}`} sub={`${c.image} · ${c.id?.slice(0,12)}`} onClose={onClose} width={640}
      footer={<>
        <button className="btn" onClick={onClose}>Anuluj</button>
        <button className="btn primary" onClick={save} disabled={saving||loading}>
          {saving ? 'Zapisywanie…' : 'Zapisz'}
        </button>
      </>}
    >
      {loading && <div style={{padding:40,textAlign:'center',color:'var(--fg-dim)'}}>Ładowanie…</div>}
      {err && (
        <div style={{padding:'8px 12px',background:'color-mix(in oklch,var(--err) 10%,transparent)',
          borderRadius:6,color:'var(--err)',fontSize:'var(--fs-sm)',marginBottom:12}}>
          {err}
        </div>
      )}

      {!loading && (<>
        {/* Info o portach */}
        {inspect?.HostConfig?.PortBindings && Object.keys(inspect.HostConfig.PortBindings).length > 0 && (
          <div style={{padding:'6px 10px',background:'color-mix(in oklch,var(--accent) 8%,transparent)',
            borderRadius:6,fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:12,
            fontFamily:'var(--font-mono)'}}>
            🔒 Porty zachowane z oryginału (nie edytowalne): {
              Object.entries(inspect.HostConfig.PortBindings)
                .flatMap(([cp,b])=>(b||[]).map(x=>`${x.HostPort}→${cp}`)).join('  ')
            }
          </div>
        )}

        {/* Tabs */}
        <div style={{display:'flex',gap:4,borderBottom:'1px solid var(--line)',marginBottom:16}}>
          {TABS.map(t=>(
            <button key={t.id} onClick={()=>setTab(t.id)}
              style={{padding:'6px 14px',background:'none',border:'none',cursor:'pointer',
                color:tab===t.id?'var(--fg)':'var(--fg-dim)',
                borderBottom:tab===t.id?'2px solid var(--accent)':'2px solid transparent',
                fontSize:'var(--fs-sm)',marginBottom:-1}}>
              {t.label}
            </button>
          ))}
        </div>

        {/* ZASOBY */}
        {tab==='resources' && (
          <div style={{display:'grid',gridTemplateColumns:'1fr 1fr',gap:14}}>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>
                Pamięć (np. 512m, 2g) — puste = brak limitu
              </div>
              <input style={{...inpSt,width:'100%'}} value={memory}
                onChange={e=>setMemory(e.target.value)} placeholder="512m"/>
            </div>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>
                CPU (np. 0.5, 2) — puste = brak limitu
              </div>
              <input style={{...inpSt,width:'100%'}} value={cpus}
                onChange={e=>setCpus(e.target.value)} placeholder="0.5"/>
            </div>
            <div style={{gridColumn:'1/-1',fontSize:'var(--fs-xs)',color:'var(--fg-dim)',
              padding:'8px 10px',background:'var(--bg-2)',borderRadius:6}}>
              ✅ docker update — nie restartuje kontenera
            </div>
          </div>
        )}

        {/* RESTART */}
        {tab==='restart' && (
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:8}}>Polityka restartu</div>
            <div style={{display:'grid',gridTemplateColumns:'repeat(4,1fr)',gap:8}}>
              {['no','always','unless-stopped','on-failure'].map(v=>(
                <button key={v} onClick={()=>setRestart(v)}
                  style={{padding:'8px 4px',borderRadius:6,border:'1px solid',cursor:'pointer',
                    fontSize:'var(--fs-xs)',fontFamily:'var(--font-mono)',
                    borderColor:restart===v?'var(--accent)':'var(--line-strong)',
                    background:restart===v?'color-mix(in oklch,var(--accent) 12%,var(--bg-2))':'var(--bg-2)',
                    color:restart===v?'var(--accent)':'var(--fg)'}}>
                  {v}
                </button>
              ))}
            </div>
            <div style={{marginTop:10,fontSize:'var(--fs-xs)',color:'var(--fg-dim)',
              padding:'8px 10px',background:'var(--bg-2)',borderRadius:6}}>
              ✅ docker update — nie restartuje kontenera
            </div>
          </div>
        )}

        {/* ENV */}
        {tab==='env' && (
          <div>
            <div style={{display:'flex',justifyContent:'space-between',alignItems:'center',marginBottom:8}}>
              <span style={{fontSize:'var(--fs-xs)',color:'var(--warn)'}}>
                ⚠ Zmiana ENV wymaga restartu kontenera (stop → rm → run)
              </span>
              <button className="btn sm" onClick={()=>setEnvVars(e=>[...e,{key:'',val:''}])}>
                + Dodaj zmienną
              </button>
            </div>
            <div style={{maxHeight:340,overflowY:'auto',display:'flex',flexDirection:'column',gap:6}}>
              {envVars.map((e,i)=>(
                <div key={i} style={{display:'grid',gridTemplateColumns:'1fr 1fr auto',gap:6,alignItems:'center'}}>
                  <input style={{...inpSt,width:'100%'}} value={e.key} placeholder="KLUCZ"
                    onChange={ev=>setEnvVars(a=>a.map((x,j)=>j===i?{...x,key:ev.target.value}:x))}/>
                  <input style={{...inpSt,width:'100%'}} value={e.val} placeholder="wartość"
                    onChange={ev=>setEnvVars(a=>a.map((x,j)=>j===i?{...x,val:ev.target.value}:x))}/>
                  <button className="btn sm ghost" style={{color:'var(--err)'}}
                    onClick={()=>setEnvVars(a=>a.filter((_,j)=>j!==i))}>✕</button>
                </div>
              ))}
              {envVars.length===0 && (
                <div style={{textAlign:'center',padding:16,color:'var(--fg-dim)'}}>Brak zmiennych ENV</div>
              )}
            </div>
          </div>
        )}

        {/* MOUNTS */}
        {tab==='mounts' && (
          <div>
            <div style={{display:'flex',justifyContent:'space-between',alignItems:'center',marginBottom:8}}>
              <span style={{fontSize:'var(--fs-xs)',color:'var(--warn)'}}>
                ⚠ Zmiana wolumenów wymaga restartu kontenera
              </span>
              <button className="btn sm" onClick={()=>setMounts(m=>[...m,{src:'',dst:'',mode:'rw'}])}>
                + Dodaj wolumin
              </button>
            </div>
            <div style={{display:'flex',flexDirection:'column',gap:6}}>
              {mounts.map((m,i)=>(
                <div key={i} style={{display:'grid',gridTemplateColumns:'1fr 1fr 80px auto',gap:6,alignItems:'center'}}>
                  <input style={{...inpSt,width:'100%'}} value={m.src} placeholder="/host/path"
                    onChange={ev=>setMounts(a=>a.map((x,j)=>j===i?{...x,src:ev.target.value}:x))}/>
                  <input style={{...inpSt,width:'100%'}} value={m.dst} placeholder="/container/path"
                    onChange={ev=>setMounts(a=>a.map((x,j)=>j===i?{...x,dst:ev.target.value}:x))}/>
                  <select style={{...inpSt}} value={m.mode}
                    onChange={ev=>setMounts(a=>a.map((x,j)=>j===i?{...x,mode:ev.target.value}:x))}>
                    <option value="rw">rw</option>
                    <option value="ro">ro</option>
                  </select>
                  <button className="btn sm ghost" style={{color:'var(--err)'}}
                    onClick={()=>setMounts(a=>a.filter((_,j)=>j!==i))}>✕</button>
                </div>
              ))}
              {mounts.length===0 && (
                <div style={{textAlign:'center',padding:16,color:'var(--fg-dim)'}}>Brak wolumenów</div>
              )}
            </div>
          </div>
        )}

        {/* NETWORK */}
        {tab==='network' && (
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:8}}>
              Aktywne sieci kontenera (bridge zawsze zachowany)
            </div>
            <div style={{display:'flex',flexDirection:'column',gap:6}}>
              {allNets.filter(n=>n!=='none'&&n!=='host').map(n=>(
                <label key={n} style={{display:'flex',alignItems:'center',gap:10,padding:'8px 12px',
                  background:networks.includes(n)?'color-mix(in oklch,var(--accent) 8%,var(--bg-2))':'var(--bg-2)',
                  borderRadius:6,border:'1px solid',cursor:'pointer',
                  borderColor:networks.includes(n)?'color-mix(in oklch,var(--accent) 35%,var(--line))':'var(--line)'}}>
                  <input type="checkbox" checked={networks.includes(n)}
                    onChange={()=>setNetworks(ns=>ns.includes(n)?ns.filter(x=>x!==n):[...ns,n])}/>
                  <span className="mono" style={{fontSize:'var(--fs-sm)'}}>{n}</span>
                  {n==='bridge'&&<span style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>(domyślna)</span>}
                </label>
              ))}
              {allNets.length===0 && (
                <div style={{textAlign:'center',padding:16,color:'var(--fg-dim)'}}>
                  Ładowanie sieci…
                </div>
              )}
            </div>
          </div>
        )}
      </>)}
    </Modal>
  );
};

// ── NewContainerDialog — formularz tworzenia nowego kontenera ───────────────
const NewContainerDialog = ({ onClose, onAdd }) => {
  const [image,    setImage]    = React.useState('');
  const [name,     setName]     = React.useState('');
  const [ports,    setPorts]    = React.useState('');
  const [volumes,  setVolumes]  = React.useState('');
  const [env,      setEnv]      = React.useState('');
  const [network,  setNetwork]  = React.useState('');
  const [restart,  setRestart]  = React.useState('unless-stopped');
  const [creating, setCreating] = React.useState(false);
  const [err,      setErr]      = React.useState('');

  const parseLines = (s) => s.split('\n').map(l => l.trim()).filter(Boolean);

  const submit = async () => {
    if (!image.trim()) { setErr('Podaj obraz (np. nginx:latest)'); return; }
    setCreating(true);
    setErr('');
    try {
      const body = {
        Image:   image.trim(),
        Name:    name.trim(),
        Network: network.trim(),
        Restart: restart,
        Ports:   parseLines(ports),
        Volumes: parseLines(volumes),
        Env:     parseLines(env),
      };
      const r = await fetch('/services/docker/container/create', {
        method: 'POST', credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || d.error) {
        setErr(d.error || d.output || `Błąd tworzenia kontenera (HTTP ${r.status})`);
        return;
      }
      window.toast?.success('Kontener utworzony');
      onAdd && onAdd({ name: name.trim() || image.trim(), image: image.trim(), ports: ports.trim() });
      onClose();
    } catch (e) {
      setErr(e.message || 'Błąd sieci');
    } finally {
      setCreating(false);
    }
  };

  const fieldStyle = {
    width: '100%', background: 'var(--bg-2)', border: '1px solid var(--line-strong)',
    borderRadius: 6, padding: '7px 10px', color: 'var(--fg)',
    fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-xs)', outline: 'none',
  };
  const labelStyle = { fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginBottom: 4, display: 'block' };

  return (
    <Modal title="Nowy kontener" sub="docker run" onClose={onClose} width={520}
      footer={<div className="row gap-sm" style={{ justifyContent: 'flex-end' }}>
        <button className="btn sm" onClick={onClose} disabled={creating}>Anuluj</button>
        <button className="btn sm primary" onClick={submit} disabled={creating || !image.trim()}>
          {creating ? 'Tworzenie…' : 'Utwórz i uruchom'}
        </button>
      </div>}
    >
      <div className="col" style={{ gap: 12 }}>
        {err && (
          <div style={{ background: 'color-mix(in oklch, var(--err) 12%, var(--bg-2))',
            border: '1px solid var(--err)', borderRadius: 6, padding: '8px 10px',
            fontSize: 'var(--fs-xs)', color: 'var(--err)' }}>
            {err}
          </div>
        )}

        <div>
          <label style={labelStyle}>Obraz *</label>
          <input style={fieldStyle} value={image} onChange={e => setImage(e.target.value)}
            placeholder="np. nginx:latest" autoFocus />
        </div>

        <div>
          <label style={labelStyle}>Nazwa kontenera</label>
          <input style={fieldStyle} value={name} onChange={e => setName(e.target.value)}
            placeholder="opcjonalnie — auto jeśli puste" />
        </div>

        <div className="row gap-sm">
          <div style={{ flex: 1 }}>
            <label style={labelStyle}>Sieć</label>
            <input style={fieldStyle} value={network} onChange={e => setNetwork(e.target.value)}
              placeholder="bridge (domyślnie)" />
          </div>
          <div style={{ flex: 1 }}>
            <label style={labelStyle}>Restart policy</label>
            <select style={fieldStyle} value={restart} onChange={e => setRestart(e.target.value)}>
              <option value="no">no</option>
              <option value="on-failure">on-failure</option>
              <option value="unless-stopped">unless-stopped</option>
              <option value="always">always</option>
            </select>
          </div>
        </div>

        <div>
          <label style={labelStyle}>Porty (jeden na linię, np. 8080:80)</label>
          <textarea style={{ ...fieldStyle, resize: 'vertical', minHeight: 50 }} rows={2}
            value={ports} onChange={e => setPorts(e.target.value)} placeholder={'8080:80\n443:443'} />
        </div>

        <div>
          <label style={labelStyle}>Woluminy (jeden na linię, np. /dane:/data)</label>
          <textarea style={{ ...fieldStyle, resize: 'vertical', minHeight: 50 }} rows={2}
            value={volumes} onChange={e => setVolumes(e.target.value)} placeholder={'/mnt/dane:/data\nnazwa_woluminu:/config'} />
        </div>

        <div>
          <label style={labelStyle}>Zmienne środowiskowe (jedna na linię, np. KEY=value)</label>
          <textarea style={{ ...fieldStyle, resize: 'vertical', minHeight: 50 }} rows={2}
            value={env} onChange={e => setEnv(e.target.value)} placeholder={'PUID=1000\nTZ=Europe/Warsaw'} />
        </div>
      </div>
    </Modal>
  );
};

// ── MoreMenu — dodatkowe akcje kontenera ("...") ────────────────────────────
const MoreMenu = ({ c, onAction, onClose }) => {
  const ref = React.useRef(null);
  React.useEffect(() => {
    const onDoc = (e) => { if (ref.current && !ref.current.contains(e.target)) onClose(); };
    document.addEventListener('mousedown', onDoc);
    return () => document.removeEventListener('mousedown', onDoc);
  }, [onClose]);

  const copyId = () => {
    navigator.clipboard?.writeText(c.id).then(() => window.toast?.success('ID skopiowane'));
    onClose();
  };

  const items = [
    { label: 'Edytuj',        icon: 'edit',   action: () => onAction(c.id, 'edit') },
    c.state === 'running'
      ? { label: 'Pauza',      icon: 'pause',  action: () => onAction(c.id, 'pause') }
      : null,
    { label: 'Kopiuj ID',     icon: null,     action: copyId },
    { label: '─' },
    { label: 'Usuń',          icon: 'trash',  danger: true, action: () => onAction(c.id, 'remove') },
  ].filter(Boolean);

  return (
    <div ref={ref} style={{ position:'absolute', right:0, top:'100%', zIndex:500, marginTop:4,
      background:'var(--bg-2)', border:'1px solid var(--line)', borderRadius:7,
      boxShadow:'0 8px 28px rgba(0,0,0,0.35)', minWidth:180, padding:'4px 0' }}>
      {items.map((it, i) => it.label === '─'
        ? <div key={i} style={{ height:1, background:'var(--line)', margin:'3px 0' }}/>
        : <div key={i}
            onClick={e => { e.stopPropagation(); onClose(); it.action && it.action(); }}
            style={{ display:'flex', alignItems:'center', gap:9, padding:'7px 14px', cursor:'pointer',
              fontSize:'var(--fs-sm)', color: it.danger ? 'var(--err)' : 'var(--fg)' }}
            onMouseEnter={e => e.currentTarget.style.background = 'var(--bg-3)'}
            onMouseLeave={e => e.currentTarget.style.background = 'transparent'}>
            <Icon name={it.icon} size={13}/> {it.label}
          </div>
      )}
    </div>
  );
};

// ── InspectDialog — pełny podgląd "docker inspect" dla kontenera ───────────
const InspectDialog = ({ c, onClose }) => {
  const [data,    setData]    = React.useState(null);
  const [loading, setLoading] = React.useState(true);
  const [err,     setErr]     = React.useState('');
  const [filter,  setFilter]  = React.useState('');

  React.useEffect(() => {
    fetch(`/api/docker/inspect/${encodeURIComponent(c.id)}`, { credentials:'include' })
      .then(r => r.ok ? r.json() : Promise.reject(new Error('HTTP ' + r.status)))
      .then(d => setData(d))
      .catch(e => setErr(e.message || 'Nie można pobrać danych kontenera'))
      .finally(() => setLoading(false));
  }, [c.id]);

  const pretty = data ? JSON.stringify(data, null, 2) : '';
  const lines = pretty.split('\n');
  const shown = filter ? lines.filter(l => l.toLowerCase().includes(filter.toLowerCase())) : lines;

  const copyAll = () => {
    navigator.clipboard?.writeText(pretty).then(() => window.toast?.success('Skopiowano JSON'));
  };

  return (
    <Modal title={`Inspekcja · ${c.name}`} sub={c.image} onClose={onClose} width={820}
      footer={<div className="row gap-sm" style={{ justifyContent:'flex-end' }}>
        <button className="btn sm" onClick={copyAll} disabled={!data}>
          Kopiuj JSON
        </button>
        <button className="btn sm primary" onClick={onClose}>Zamknij</button>
      </div>}
    >
      {loading ? (
        <div className="dim" style={{ padding:20, textAlign:'center' }}>Ładowanie…</div>
      ) : err ? (
        <div style={{ color:'var(--err)', padding:20, textAlign:'center' }}>{err}</div>
      ) : (
        <>
          <div className="row gap-sm" style={{ marginBottom:10 }}>
            <Icon name="search" size={13} style={{ color:'var(--fg-dim)' }}/>
            <input value={filter} onChange={e => setFilter(e.target.value)} placeholder="Filtruj…"
              style={{ flex:1, background:'var(--bg-2)', border:'1px solid var(--line-strong)', borderRadius:5,
                padding:'5px 10px', color:'var(--fg)', fontFamily:'var(--font-mono)', fontSize:'var(--fs-xs)', outline:'none' }}/>
          </div>
          <div style={{ background:'var(--bg)', borderRadius:6, padding:'12px 14px', fontFamily:'var(--font-mono)',
            fontSize:'var(--fs-xs)', lineHeight:1.6, maxHeight:480, overflowY:'auto', color:'var(--fg-muted)',
            whiteSpace:'pre' }}>
            {shown.length === 0
              ? <span className="dim">Brak wyników dla „{filter}”</span>
              : shown.join('\n')}
          </div>
        </>
      )}
    </Modal>
  );
};

// ── ContSkeleton — skeleton karty podczas ładowania ─────────────────────────
const ContSkeleton = () => (
  <div className="cont-card" style={{opacity:0.5}}>
    <div className="row" style={{justifyContent:'space-between'}}>
      <div className="row gap-md">
        <div className="cont-icon" style={{background:'var(--bg-3)',color:'transparent'}}>?</div>
        <div>
          <div style={{width:100,height:12,background:'var(--bg-3)',borderRadius:4,marginBottom:6}}/>
          <div style={{width:140,height:10,background:'var(--bg-3)',borderRadius:4}}/>
        </div>
      </div>
      <div style={{width:60,height:20,background:'var(--bg-3)',borderRadius:4}}/>
    </div>
    <div className="grid" style={{gridTemplateColumns:'1fr 1fr',gap:8,marginTop:12}}>
      {[0,1].map(i=>(
        <div key={i}>
          <div style={{width:30,height:9,background:'var(--bg-3)',borderRadius:3,marginBottom:6}}/>
          <div style={{width:50,height:13,background:'var(--bg-3)',borderRadius:3,marginBottom:6}}/>
          <div className="bar"><i style={{width:'0%'}}/></div>
        </div>
      ))}
    </div>
    <div className="row" style={{justifyContent:'space-between',marginTop:10}}>
      <div style={{width:80,height:10,background:'var(--bg-3)',borderRadius:3}}/>
      <div style={{width:50,height:10,background:'var(--bg-3)',borderRadius:3}}/>
    </div>
    <div className="row gap-sm" style={{borderTop:'1px solid var(--line)',paddingTop:10,marginTop:10}}>
      {[80,70,55].map((w,i)=>(
        <div key={i} style={{width:w,height:26,background:'var(--bg-3)',borderRadius:5}}/>
      ))}
    </div>
  </div>
);

const ContCard = ({c, onAction, moreFor, setMoreFor}) => (
  <div className="cont-card">
    <div className="row" style={{justifyContent:'space-between'}}>
      <div className="row gap-md">
        <div className="cont-icon">{(c.name||'?')[0].toUpperCase()}</div>
        <div>
          <div style={{fontWeight:600,fontSize:14}}>{c.name}</div>
          <div className="mono dim" style={{fontSize:'var(--fs-xs)'}}>{(c.image||'').split('/').pop()}</div>
        </div>
      </div>
      <StateBadge s={c.state}/>
    </div>
    <div className="grid" style={{gridTemplateColumns:'1fr 1fr',gap:8,fontSize:'var(--fs-xs)'}}>
      <div>
        <div className="dim" style={{fontSize:10,letterSpacing:'.06em',textTransform:'uppercase'}}>CPU</div>
        <div className="mono" style={{fontSize:13,marginTop:2}}>{c.cpu}%</div>
        <div className="bar" style={{marginTop:4}}><i style={{width:Math.min(100,(c.cpu||0)*4)+'%'}}/></div>
      </div>
      <div>
        <div className="dim" style={{fontSize:10,letterSpacing:'.06em',textTransform:'uppercase'}}>RAM</div>
        <div className="mono" style={{fontSize:13,marginTop:2}}>{c.mem} MB</div>
        <div className="bar" style={{marginTop:4}}><i style={{width:Math.min(100,(c.mem||0)/20)+'%'}}/></div>
      </div>
    </div>
    <div className="row" style={{justifyContent:'space-between',fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>
      <span className="mono">{c.ports||'—'}</span>
      <span className="mono">↑ {c.uptime||'—'}</span>
    </div>
    <div className="row gap-sm" style={{borderTop:'1px solid var(--line)',paddingTop:10}}>
      {c.state!=='running'
        ? <button className="btn sm" onClick={()=>onAction(c.id,'start')}><Icon name="play" size={11}/> Start</button>
        : <button className="btn sm" onClick={()=>onAction(c.id,'stop')}><Icon name="stop" size={11}/> Stop</button>}
      <button className="btn sm" onClick={()=>onAction(c.id,'restart')}><Icon name="restart" size={11}/> Restart</button>
      <button className="btn sm ghost" style={{marginLeft:'auto'}} onClick={()=>onAction(c.id,'logs')}>
        <Icon name="log" size={11}/> Logs
      </button>
      {c.state==='running' && <button className="btn sm ghost icon-only" onClick={()=>onAction(c.id,'shell')} title="Terminal"><Icon name="terminal" size={13}/></button>}
      <button className="btn sm ghost icon-only" onClick={()=>onAction(c.id,'inspect')} title="Inspekcja"><Icon name="search" size={13}/></button>
      <div style={{position:'relative'}}>
        <button className="btn sm ghost icon-only" onClick={e=>{e.stopPropagation();setMoreFor(moreFor===c.id?null:c.id);}}>
          <Icon name="more" size={14}/>
        </button>
        {moreFor===c.id && <MoreMenu c={c} onAction={onAction} onClose={()=>setMoreFor(null)}/>}
      </div>
    </div>
  </div>
);

// ── Docker: tab Kontenery ─────────────────────────────────────────────────────
// ── Docker: tab Obrazy ────────────────────────────────────────────────────────
const DockerImages = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [images, setImages] = React.useState([]);
  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState('');
  const [pullImg, setPullImg] = React.useState('');
  const [pulling, setPulling] = React.useState(false);
  const [busy, setBusy] = React.useState({});
  const [cleaning, setCleaning] = React.useState(false);

  const loadImages = React.useCallback(async () => {
    setLoading(true);
    try {
      const r = await fetch('/services/docker/images', {credentials:'include'});
      const data = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(data.error || `HTTP ${r.status}`);
      setImages((data.images || []).map(im => ({
        key:        im.id + '|' + im.ref,
        repo:       im.repo && im.repo !== '<none>' ? im.repo : '<none>',
        tag:        im.tag && im.tag !== '<none>' ? im.tag : '<none>',
        ref:        im.ref || im.id,
        id:         im.short_id || (im.id || '').replace(/^sha256:/, '').slice(0, 12) || '—',
        size:       im.size || '—',
        created:    im.created || '—',
        used:       !!im.used,
        containers: im.containers || 0,
      })));
      setLoadError('');
    } catch (e) {
      setLoadError(e.message);
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => { loadImages(); }, [loadImages]);

  // Okno „docker pull”: działa dla obrazu z listy i dla nazwy wpisanej w polu.
  // Zamknięcie okna nie przerywa pobierania — wynik przyjdzie jako powiadomienie.
  const [pullJob, setPullJob] = React.useState(null); // {image, status, output, started, finished}
  const pullOpen = React.useRef(false);
  const [, setTick] = React.useState(0);
  React.useEffect(() => {
    if (pullJob?.status !== 'running') return;
    const t = setInterval(() => setTick(n => n + 1), 1000);
    return () => clearInterval(t);
  }, [pullJob?.status]);

  const startPull = async (image) => {
    const name = (image || '').trim();
    if (!name || pulling) return;
    setPulling(true);
    pullOpen.current = true;
    const started = Date.now();
    setPullJob({ image: name, status: 'running', output: '', containers: [], started });
    let job;
    try {
      const r = await fetch('/services/docker/images/pull', {
        method:'POST', credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify({image: name}),
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(d.error || `HTTP ${r.status}`);
      job = { image: name, status: 'ok', output: d.output || '', containers: d.containers || [], started, finished: Date.now() };
      if (name === pullImg.trim()) setPullImg('');
    } catch (e) {
      job = { image: name, status: 'error', output: e.message, started, finished: Date.now() };
    }
    setPulling(false);
    setPullJob(pullOpen.current ? job : null);
    if (!pullOpen.current) {
      const failed = (job.containers || []).filter(c => c.status === 'failed');
      const upd = (job.containers || []).filter(c => c.status === 'updated');
      if (job.status === 'ok' && failed.length) window.toast?.error(`Pobrano ${name}, ale nie zaktualizowano: ${failed.map(c => c.name).join(', ')}`);
      else if (job.status === 'ok') window.toast?.success('Pobrano obraz: ' + name + (upd.length ? ` · zaktualizowano ${upd.map(c => c.name).join(', ')}` : ''));
      else window.toast?.error('Błąd pobierania obrazu ' + name + ': ' + job.output);
    }
    loadImages();
  };
  const closePull = () => { pullOpen.current = false; setPullJob(j => j && j.status === 'running' ? { ...j, hidden: true } : null); };
  const doPull = () => startPull(pullImg);

  const callRemove = async (ref, force) => {
    const r = await fetch('/services/docker/images/remove', {
      method:'DELETE', credentials:'include',
      headers:{'Content-Type':'application/json'},
      body: JSON.stringify({image: ref, force}),
    });
    const d = await r.json().catch(() => ({}));
    return {ok: r.ok, status: r.status, error: d.error || `HTTP ${r.status}`};
  };

  const removeImage = async (im) => {
    const label = im.repo !== '<none>' ? `${im.repo}:${im.tag}` : im.id;
    const warn = im.used ? ` Obraz jest używany przez ${im.containers} kontener(y) — najpierw je usuń.` : '';
    if (!await confirmFn('Usunąć obraz?', `${label} zostanie trwale usunięty.${warn}`, true)) return;
    setBusy(b => ({...b, [im.key]: true}));
    try {
      let res = await callRemove(im.ref, false);
      if (!res.ok && res.status === 409 && !im.used) {
        // np. obraz ma kilka tagów albo zależne obrazy — zapytaj o wymuszenie
        if (await confirmFn('Wymusić usunięcie?', `Docker odmówił: ${res.error}`, true)) res = await callRemove(im.ref, true);
        else return;
      }
      if (!res.ok) window.toast?.error('Błąd usuwania obrazu: ' + res.error);
      else window.toast?.success('Obraz usunięty: ' + label);
    } catch (e) {
      window.toast?.error('Błąd: ' + e.message);
    } finally {
      setBusy(b => { const n = {...b}; delete n[im.key]; return n; });
      loadImages();
    }
  };

  const pruneImages = async () => {
    if (!await confirmFn('Usunąć nieużywane obrazy?', 'Zostaną usunięte obrazy bez tagu (<none>), do których nie odwołuje się żaden kontener.', true)) return;
    setCleaning(true);
    try {
      const r = await fetch('/services/docker/images/cleanup', {method:'POST', credentials:'include'});
      const d = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(d.error || `HTTP ${r.status}`);
      window.toast?.success('Wyczyszczono nieużywane obrazy');
    } catch (e) {
      window.toast?.error('Błąd czyszczenia: ' + e.message);
    } finally {
      setCleaning(false);
      loadImages();
    }
  };

  const inpSt = {background:'var(--bg-2)',border:'1px solid var(--line-strong)',borderRadius:5,
    padding:'5px 10px',color:'var(--fg)',fontFamily:'var(--font-mono)',fontSize:'var(--fs-sm)',outline:'none'};
  return (
    <div className="card">
      {confirmEl}
      {pullJob && !pullJob.hidden && (() => {
        const secs = Math.round(((pullJob.finished || Date.now()) - pullJob.started) / 1000);
        const time = secs >= 60 ? `${Math.floor(secs/60)} min ${secs%60} s` : `${secs} s`;
        return (
          <Modal title={`docker pull ${pullJob.image}`} onClose={closePull} width={680}
            sub={pullJob.status === 'running' ? `Pobieranie… ${time}` : pullJob.status === 'ok' ? `Gotowe w ${time}` : `Błąd po ${time}`}
            footer={<button className={'btn' + (pullJob.status === 'running' ? '' : ' primary')} onClick={closePull}>
              {pullJob.status === 'running' ? 'Zamknij — pobieraj w tle' : 'Zamknij'}</button>}>
            <div role="status" style={{display:'flex',alignItems:'center',gap:10,marginBottom:12,fontWeight:500,
              color: pullJob.status === 'error' ? 'var(--err)' : pullJob.status === 'ok' ? 'var(--ok)' : 'var(--fg)'}}>
              {pullJob.status === 'running' && <><span className="dot pulse" style={{display:'inline-block'}}/> Docker pobiera obraz, a potem odtwarza kontenery, które go używają…</>}
              {pullJob.status === 'ok' && <>✓ Obraz {pullJob.image} jest aktualny na serwerze</>}
              {pullJob.status === 'error' && <>✗ Nie udało się pobrać obrazu</>}
            </div>
            {pullJob.status === 'ok' && (
              <div style={{marginBottom:12}}>
                <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:6}}>Kontenery z tego obrazu</div>
                {(pullJob.containers || []).length === 0
                  ? <div className="dim" style={{fontSize:'var(--fs-sm)'}}>Żaden kontener nie wymagał aktualizacji (brak kontenerów z tego obrazu albo już działają na najnowszej wersji).</div>
                  : pullJob.containers.map(c => (
                    <div key={c.name} className="row" style={{gap:8,alignItems:'center',flexWrap:'wrap',padding:'4px 0',fontSize:'var(--fs-sm)'}}>
                      <span className={'badge ' + (c.status === 'updated' ? 'ok' : 'err')}>{c.status === 'updated' ? 'zaktualizowany' : 'błąd'}</span>
                      <span className="mono" style={{fontWeight:500,whiteSpace:'nowrap'}}>{c.name}</span>
                      <span className="dim">{c.method === 'compose' ? 'stos Compose' : 'odtworzony z tymi samymi ustawieniami'}</span>
                      {c.error && <div role="alert" style={{color:'var(--err)',flexBasis:'100%'}}>{c.error}</div>}
                    </div>))}
              </div>
            )}
            {pullJob.output && (
              <pre className="mono" style={{margin:0,padding:'10px 12px',maxHeight:320,overflow:'auto',whiteSpace:'pre-wrap',overflowWrap:'anywhere',
                fontSize:'var(--fs-xs)',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:6}}>{pullJob.output}</pre>
            )}
          </Modal>
        );
      })()}
      <div className="card-head">
        <div><div className="card-title">Obrazy Docker</div><div className="card-sub">{images.length} obrazów</div></div>
        <div className="card-actions">
          <input style={{...inpSt,width:240}} value={pullImg} onChange={e=>setPullImg(e.target.value)}
            placeholder="nginx:alpine" onKeyDown={e=>e.key==='Enter'&&doPull()} disabled={pulling}/>
          <button className="btn sm primary" onClick={doPull} disabled={pulling||!pullImg.trim()}>
            {pulling ? <><span className="dot pulse" style={{display:'inline-block',marginRight:6}}/>Pobieranie…</> : <><Icon name="download" size={11}/> Pull</>}
          </button>
          <button className="btn sm ghost" onClick={pruneImages} disabled={cleaning} title="docker image prune">
            <Icon name="trash" size={11}/> {cleaning ? 'Czyszczenie…' : 'Wyczyść nieużywane'}
          </button>
          <button className="btn sm ghost icon-only" onClick={loadImages} disabled={loading} aria-label="Odśwież"><Icon name="refresh" size={12}/></button>
        </div>
      </div>
      {loadError && <div style={{padding:'10px 16px',color:'var(--bad, #e5534b)'}}>Nie udało się odczytać obrazów: {loadError}</div>}
      {images.length === 0
        ? <div style={{padding:32,textAlign:'center',color:'var(--fg-dim)'}}>{loading ? 'Ładowanie obrazów…' : loadError ? '' : 'Brak obrazów.'}</div>
        : <table className="table">
            <thead><tr><th>Repozytorium</th><th>Tag</th><th>Image ID</th><th>Rozmiar</th><th>Utworzony</th><th>Użyty</th><th></th></tr></thead>
            <tbody>
              {images.map(im=>(
                <tr key={im.key}>
                  <td className="mono" style={{fontWeight:500}}>{im.repo}</td>
                  <td><span className="chip">{im.tag}</span></td>
                  <td className="mono dim" style={{fontSize:'var(--fs-xs)'}}>{im.id}</td>
                  <td className="mono">{im.size}</td>
                  <td className="dim">{im.created}</td>
                  <td>{im.used?<span className="badge ok" title={`${im.containers} kontener(y)`}>tak ({im.containers})</span>:<span className="badge dim">nie</span>}</td>
                  <td style={{whiteSpace:'nowrap'}}>
                    <button className="icon-btn" disabled={pulling || im.repo === '<none>'}
                      aria-label={`docker pull ${im.repo}:${im.tag}`}
                      title={im.repo === '<none>' ? 'Obraz bez nazwy — nie da się go pobrać ponownie' : `docker pull ${im.repo}:${im.tag}`}
                      onClick={()=>startPull(im.tag === '<none>' ? im.repo : `${im.repo}:${im.tag}`)}><Icon name="download" size={13}/></button>
                    <button className="icon-btn" disabled={!!busy[im.key]} aria-label={`Usuń obraz ${im.repo}:${im.tag}`}
                      title={im.used ? 'Obraz jest używany przez kontener' : 'Usuń obraz'}
                      onClick={()=>removeImage(im)}><Icon name="trash" size={13}/></button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
      }
    </div>
  );
};

// ── Docker: prosty dialog tworzenia sieci / wolumenu ─────────────────────────
const DockerCreateDialog = ({ title, sub, drivers, endpoint, onClose, onCreated }) => {
  const [name, setName]     = React.useState('');
  const [driver, setDriver] = React.useState(drivers[0]);
  const [busy, setBusy]     = React.useState(false);
  const [err, setErr]       = React.useState('');
  const submit = async () => {
    if (!name.trim()) { setErr('Podaj nazwę'); return; }
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/.test(name.trim())) { setErr('Dozwolone znaki: litery, cyfry, _ . - (na początku litera lub cyfra)'); return; }
    setBusy(true); setErr('');
    try {
      const r = await fetch(endpoint, {method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},
        body: JSON.stringify({name: name.trim(), driver})});
      const d = await r.json().catch(()=>({}));
      if (!r.ok) throw new Error(d.error || `HTTP ${r.status}`);
      onCreated(name.trim());
    } catch (e) { setErr(e.message); }
    finally { setBusy(false); }
  };
  const fieldStyle = { width:'100%', padding:'6px 10px', background:'var(--bg-2)', border:'1px solid var(--line)',
    borderRadius:6, color:'var(--fg)', fontFamily:'var(--font-mono)', fontSize:'var(--fs-xs)', outline:'none' };
  return (
    <Modal title={title} sub={sub} onClose={onClose} width={420}
      footer={<div className="row gap-sm" style={{justifyContent:'flex-end'}}>
        <button className="btn sm" onClick={onClose} disabled={busy}>Anuluj</button>
        <button className="btn sm primary" onClick={submit} disabled={busy || !name.trim()}>{busy ? 'Tworzenie…' : 'Utwórz'}</button>
      </div>}>
      <div className="col" style={{gap:12}}>
        {err && <div style={{color:'var(--err)',fontSize:'var(--fs-xs)'}}>{err}</div>}
        <div>
          <label style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4,display:'block'}}>Nazwa *</label>
          <input style={fieldStyle} value={name} autoFocus onChange={e=>setName(e.target.value)}
            onKeyDown={e=>{ if (e.key==='Enter') submit(); }}/>
        </div>
        <div>
          <label style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4,display:'block'}}>Driver</label>
          <select style={fieldStyle} value={driver} onChange={e=>setDriver(e.target.value)}>
            {drivers.map(d=><option key={d} value={d}>{d}</option>)}
          </select>
        </div>
      </div>
    </Modal>
  );
};

// ── Docker: tab Sieci ─────────────────────────────────────────────────────────
const DockerNetworks = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [nets, setNets] = React.useState(null); // null = ładowanie
  const [loadErr, setLoadErr] = React.useState('');
  const [showCreate, setShowCreate] = React.useState(false);

  const load = React.useCallback(() => {
    setLoadErr('');
    fetch('/services/docker/networks', {credentials:'include'})
      .then(async r => { const d = await r.json().catch(()=>null); if (!r.ok || !d) throw new Error(d?.error || `HTTP ${r.status}`); return d; })
      .then(data => {
        const list = data.networks||[];
        setNets(list.map(n=>({
          name:   n.name||n.Name||'—',
          driver: n.driver||n.Driver||'bridge',
          scope:  n.scope||n.Scope||'local',
        })));
      })
      .catch(e => { setNets([]); setLoadErr(e.message); });
  }, []);
  React.useEffect(() => { load(); }, [load]);

  const removeNet = async (name) => {
    if (['bridge','host','none'].includes(name)) { window.toast?.error('Wbudowanej sieci „'+name+'” nie można usunąć'); return; }
    try {
      const r = await fetch('/services/docker/networks/'+encodeURIComponent(name), {method:'DELETE',credentials:'include'});
      const d = await r.json().catch(()=>({}));
      if (!r.ok) throw new Error(d.error || `HTTP ${r.status}`);
      setNets(ns=>ns.filter(n=>n.name!==name));
      window.toast?.success('Sieć usunięta: '+name);
    } catch (e) {
      window.toast?.error('Błąd usuwania sieci: '+e.message);
    }
  };

  const askRemove = async (name) => {
    if (!await confirmFn(`Usunąć sieć "${name}"?`, 'Kontenery podłączone do tej sieci muszą zostać najpierw odłączone.', true)) return;
    await removeNet(name);
  };

  return (
    <div className="card">
      {confirmEl}
      {showCreate && <DockerCreateDialog title="Utwórz sieć" sub="docker network create"
        drivers={['bridge','overlay','macvlan','ipvlan']} endpoint="/services/docker/networks"
        onClose={()=>setShowCreate(false)}
        onCreated={n=>{ setShowCreate(false); window.toast?.success('Sieć utworzona: '+n); load(); }}/>}
      <div className="card-head">
        <div><div className="card-title">Sieci Docker</div><div className="card-sub">{nets ? `${nets.length} sieci` : '…'}</div></div>
        <div className="card-actions">
          <button className="btn sm" onClick={load}><Icon name="refresh" size={12}/></button>
          <button className="btn sm primary" onClick={()=>setShowCreate(true)}><Icon name="plus" size={12}/> Utwórz sieć</button>
        </div>
      </div>
      {nets === null
        ? <div style={{padding:32,textAlign:'center',color:'var(--fg-dim)'}}>Ładowanie sieci…</div>
        : loadErr
        ? <div style={{padding:32,textAlign:'center',color:'var(--err)'}}>Błąd pobierania sieci: {loadErr}</div>
        : nets.length === 0
        ? <div style={{padding:32,textAlign:'center',color:'var(--fg-dim)'}}>Brak sieci</div>
        : <table className="table">
            <thead><tr><th>Nazwa</th><th>Driver</th><th>Zakres</th><th></th></tr></thead>
            <tbody>
              {nets.map(n=>(
                <tr key={n.name}>
                  <td style={{fontWeight:500}}>{n.name}</td>
                  <td><span className="chip">{n.driver}</span></td>
                  <td className="mono dim">{n.scope}</td>
                  <td>
                    {!['bridge','host','none'].includes(n.name) &&
                      <button className="icon-btn" title="Usuń sieć" onClick={()=>askRemove(n.name)}><Icon name="trash" size={13}/></button>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
      }
    </div>
  );
};

// ── Docker: tab Wolumeny ──────────────────────────────────────────────────────
const DockerVolumes = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [vols, setVols] = React.useState(null); // null = ładowanie
  const [loadErr, setLoadErr] = React.useState('');
  const [showCreate, setShowCreate] = React.useState(false);
  const [pruning, setPruning] = React.useState(false);

  const load = React.useCallback(() => {
    setLoadErr('');
    fetch('/services/docker/volumes', {credentials:'include'})
      .then(async r => { const d = await r.json().catch(()=>null); if (!r.ok || !d) throw new Error(d?.error || `HTTP ${r.status}`); return d; })
      .then(data => {
        const list = data.volumes||[];
        setVols(list.map(v=>({
          name:       v.name||v.Name||'—',
          driver:     v.driver||v.Driver||'local',
          mountpoint: v.mountpoint||v.Mountpoint||'—',
        })));
      })
      .catch(e => { setVols([]); setLoadErr(e.message); });
  }, []);
  React.useEffect(() => { load(); }, [load]);

  const pruneUnused = async () => {
    if (!await confirmFn('Usunąć nieużywane wolumeny?',
      'Zostaną trwale usunięte wszystkie wolumeny, których nie używa żaden kontener (docker volume prune). Dane w nich zostaną utracone.', true)) return;
    setPruning(true);
    try {
      const r = await fetch('/services/docker/volumes/prune', {method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:'{}'});
      const d = await r.json().catch(()=>({}));
      if (!r.ok) throw new Error(d.error || `HTTP ${r.status}`);
      window.toast?.success('Nieużywane wolumeny usunięte');
    } catch (e) {
      window.toast?.error('Błąd czyszczenia wolumenów: '+e.message);
    } finally {
      setPruning(false);
      load();
    }
  };

  const removeVol = async (v) => {
    if(!await confirmFn(`Usunąć wolumin "${v.name}"?`, `Tej operacji nie można cofnąć.`, true)) return;
    const doDelete = async (force=false) => {
      const url = '/services/docker/volumes/'+encodeURIComponent(v.name)+(force?'?force=true':'');
      const rr = await fetch(url,{method:'DELETE',credentials:'include'}).catch(()=>null);
      if(!rr || !rr.ok) {
        const d = await rr?.json().catch(()=>({}));
        const errMsg = d?.error||'Błąd usuwania woluminu';
        if(!force && rr?.status===409) {
          const ok = await confirmFn(
            'Wolumin używany przez kontener',
            errMsg+' Czy wymusić usunięcie? Zatrzymane kontenery używające tego woluminu zostaną usunięte. Jeśli korzysta z niego działający kontener, operacja zostanie odrzucona.',
            true
          );
          if(ok) await doDelete(true);
        } else {
          window.toast?.error(errMsg);
        }
      } else {
        setVols(vs=>(vs||[]).filter(x=>x.name!==v.name));
        window.toast?.success('Wolumin usunięty: '+v.name);
      }
    };
    await doDelete(false);
  };

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}
      {showCreate && <DockerCreateDialog title="Utwórz wolumen" sub="docker volume create"
        drivers={['local']} endpoint="/services/docker/volumes"
        onClose={()=>setShowCreate(false)}
        onCreated={n=>{ setShowCreate(false); window.toast?.success('Wolumen utworzony: '+n); load(); }}/>}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Wolumeny Docker</div><div className="card-sub">{vols ? `${vols.length} wolumenów` : '…'}</div></div>
          <div className="card-actions">
            <button className="btn sm" onClick={load}><Icon name="refresh" size={12}/></button>
            <button className="btn sm danger" onClick={pruneUnused} disabled={pruning || !vols || vols.length===0}
              title="docker volume prune — usuwa wolumeny nieużywane przez żaden kontener">
              <Icon name="trash" size={11}/> {pruning ? 'Czyszczenie…' : 'Usuń nieużywane'}
            </button>
            <button className="btn sm primary" onClick={()=>setShowCreate(true)}><Icon name="plus" size={12}/> Utwórz wolumen</button>
          </div>
        </div>
        {vols === null
          ? <div style={{padding:32,textAlign:'center',color:'var(--fg-dim)'}}>Ładowanie wolumenów…</div>
          : loadErr
          ? <div style={{padding:32,textAlign:'center',color:'var(--err)'}}>Błąd pobierania wolumenów: {loadErr}</div>
          : vols.length === 0
          ? <div style={{padding:32,textAlign:'center',color:'var(--fg-dim)'}}>Brak wolumenów</div>
          : <table className="table">
              <thead><tr><th>Nazwa</th><th>Driver</th><th>Punkt montowania</th><th></th></tr></thead>
              <tbody>
                {vols.map(v=>(
                  <tr key={v.name}>
                    <td style={{fontWeight:500}}>{v.name}</td>
                    <td><span className="chip">{v.driver}</span></td>
                    <td className="mono dim" style={{fontSize:'var(--fs-xs)',maxWidth:280,overflow:'hidden',textOverflow:'ellipsis',whiteSpace:'nowrap'}}>{v.mountpoint}</td>
                    <td>
                      <button className="icon-btn" title="Usuń wolumin" onClick={()=>removeVol(v)}><Icon name="trash" size={13}/></button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
        }
      </div>
    </div>
  );
};

// ── Docker: tab Compose ───────────────────────────────────────────────────────
// ── ComposeStackDialog — tworzenie/edycja stosu docker-compose ─────────────
// Uwaga: celowo NIE nazwane "ComposeDialog" — ta nazwa jest już zajęta przez
// dialog pisania e-maili w screens-webmail.jsx.
const ComposeStackDialog = ({ stack, onClose, onDeploy }) => {
  const isEdit = !!stack;
  const [name,     setName]     = React.useState(stack?.name || '');
  const [yaml,     setYaml]     = React.useState(
    stack?.yaml || 'services:\n  app:\n    image: nginx:alpine\n    restart: unless-stopped\n    ports:\n      - "8080:80"\n'
  );
  const [deployNow, setDeployNow] = React.useState(true);
  const [saving,    setSaving]    = React.useState(false);
  const [err,       setErr]       = React.useState('');

  const submit = async () => {
    if (!name.trim()) { setErr('Podaj nazwę stosu'); return; }
    if (!yaml.trim()) { setErr('Treść docker-compose.yml nie może być pusta'); return; }
    setSaving(true);
    setErr('');
    try {
      const r = await fetch('/api/docker/compose/create', {
        method: 'POST', credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: name.trim(), content: yaml, deploy: deployNow }),
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || d.error) {
        setErr(d.error || d.output || `Błąd zapisu stosu (HTTP ${r.status})`);
        return;
      }
      window.toast?.success(isEdit ? 'Stos zaktualizowany' : 'Stos utworzony');
      onDeploy && onDeploy({
        name: name.trim(),
        file: d.file || `/opt/stacks/${name.trim()}/docker-compose.yml`,
        status: deployNow ? 'running' : 'stopped',
      });
      onClose();
    } catch (e) {
      setErr(e.message || 'Błąd sieci');
    } finally {
      setSaving(false);
    }
  };

  const fieldStyle = {
    width: '100%', background: 'var(--bg-2)', border: '1px solid var(--line-strong)',
    borderRadius: 6, padding: '7px 10px', color: 'var(--fg)',
    fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-xs)', outline: 'none',
  };
  const labelStyle = { fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginBottom: 4, display: 'block' };

  return (
    <Modal title={isEdit ? `Edytuj stos · ${stack.name}` : 'Nowy stos Compose'}
      sub={isEdit ? stack.file : 'docker-compose up -d'} onClose={onClose} width={680}
      footer={<div className="row gap-sm" style={{ justifyContent: 'flex-end' }}>
        <label className="row gap-sm" style={{ marginRight: 'auto', fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', cursor: 'pointer' }}>
          <input type="checkbox" checked={deployNow} onChange={e => setDeployNow(e.target.checked)} />
          Uruchom od razu (docker compose up -d)
        </label>
        <button className="btn sm" onClick={onClose} disabled={saving}>Anuluj</button>
        <button className="btn sm primary" onClick={submit} disabled={saving || !name.trim() || !yaml.trim()}>
          {saving ? 'Zapisywanie…' : isEdit ? 'Zapisz i wdróż' : 'Utwórz stos'}
        </button>
      </div>}
    >
      <div className="col" style={{ gap: 12 }}>
        {err && (
          <div style={{ background: 'color-mix(in oklch, var(--err) 12%, var(--bg-2))',
            border: '1px solid var(--err)', borderRadius: 6, padding: '8px 10px',
            fontSize: 'var(--fs-xs)', color: 'var(--err)' }}>
            {err}
          </div>
        )}

        <div>
          <label style={labelStyle}>Nazwa stosu</label>
          <input style={fieldStyle} value={name} onChange={e => setName(e.target.value)}
            placeholder="np. jellyfin" disabled={isEdit} autoFocus={!isEdit} />
          {!isEdit && (
            <div style={{ fontSize: 9, color: 'var(--fg-dim)', marginTop: 3 }}>
              Zostanie zapisany jako /opt/stacks/{name.trim() || '<nazwa>'}/docker-compose.yml
            </div>
          )}
        </div>

        <div>
          <label style={labelStyle}>docker-compose.yml</label>
          <textarea style={{ ...fieldStyle, resize: 'vertical', minHeight: 280, lineHeight: 1.5 }}
            rows={14} spellCheck={false}
            value={yaml} onChange={e => setYaml(e.target.value)} />
        </div>
      </div>
    </Modal>
  );
};

// ── Docker: tab Szablony (App Store) ─────────────────────────────────────────
// Instalacja gotowych aplikacji jednym kliknięciem — backend renderuje
// docker-compose.yml z szablonu (podstawiając porty/ścieżki) i wdraża go
// dokładnie tą samą drogą co "Nowy stos" w zakładce Compose.

const TemplateInstallDialog = ({ tpl, onClose, onInstalled }) => {
  const [name, setName]     = React.useState(tpl.id);
  const [vars, setVars]     = React.useState(() => {
    const init = {};
    (tpl.vars || []).forEach(v => { init[v.key] = v.default || ''; });
    return init;
  });
  const [deployNow, setDeployNow] = React.useState(true);
  const [saving, setSaving] = React.useState(false);
  const [err, setErr]       = React.useState('');

  const setVar = (key, val) => setVars(v => ({ ...v, [key]: val }));

  const submit = async () => {
    if (!name.trim()) { setErr('Podaj nazwę stosu'); return; }
    setSaving(true);
    setErr('');
    try {
      const r = await fetch('/services/docker/templates/install', {
        method: 'POST', credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ id: tpl.id, name: name.trim(), vars, deploy: deployNow }),
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || d.error) {
        setErr(d.error || d.output || `Błąd instalacji (HTTP ${r.status})`);
        return;
      }
      window.toast?.success(`${tpl.name} zainstalowany`);
      onInstalled && onInstalled({
        name: d.name || name.trim(),
        file: d.file || `/opt/stacks/${name.trim()}/docker-compose.yml`,
        status: deployNow ? 'running' : 'stopped',
        services: [tpl.id],
      });
      onClose();
    } catch (e) {
      setErr(e.message || 'Błąd sieci');
    } finally {
      setSaving(false);
    }
  };

  const fieldStyle = {
    width: '100%', background: 'var(--bg-2)', border: '1px solid var(--line-strong)',
    borderRadius: 6, padding: '7px 10px', color: 'var(--fg)',
    fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-xs)', outline: 'none',
  };
  const labelStyle = { fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginBottom: 4, display: 'block' };

  return (
    <Modal title={`Instaluj · ${tpl.name}`} sub={tpl.description} onClose={onClose} width={560}
      footer={<div className="row gap-sm" style={{ justifyContent: 'flex-end' }}>
        <label className="row gap-sm" style={{ marginRight: 'auto', fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', cursor: 'pointer' }}>
          <input type="checkbox" checked={deployNow} onChange={e => setDeployNow(e.target.checked)} />
          Uruchom od razu (docker compose up -d)
        </label>
        <button className="btn sm" onClick={onClose} disabled={saving}>Anuluj</button>
        <button className="btn sm primary" onClick={submit} disabled={saving || !name.trim()}>
          {saving ? 'Instalowanie…' : 'Zainstaluj'}
        </button>
      </div>}
    >
      <div className="col" style={{ gap: 12 }}>
        {err && (
          <div style={{ background: 'color-mix(in oklch, var(--err) 12%, var(--bg-2))',
            border: '1px solid var(--err)', borderRadius: 6, padding: '8px 10px',
            fontSize: 'var(--fs-xs)', color: 'var(--err)' }}>
            {err}
          </div>
        )}

        <div>
          <label style={labelStyle}>Nazwa stosu</label>
          <input style={fieldStyle} value={name} onChange={e => setName(e.target.value)}
            placeholder={tpl.id} autoFocus />
          <div style={{ fontSize: 9, color: 'var(--fg-dim)', marginTop: 3 }}>
            Zostanie zapisany jako /opt/stacks/{name.trim() || tpl.id}/docker-compose.yml
          </div>
        </div>

        {(tpl.vars || []).map(v => (
          <div key={v.key}>
            <label style={labelStyle}>{v.label}</label>
            <input style={fieldStyle} value={vars[v.key] ?? ''} onChange={e => setVar(v.key, e.target.value)}
              placeholder={v.default} />
          </div>
        ))}
        {(tpl.vars || []).length === 0 && (
          <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>Ten szablon nie wymaga dodatkowej konfiguracji.</div>
        )}
      </div>
    </Modal>
  );
};

const DockerTemplates = ({ onInstalled }) => {
  const [templates, setTemplates] = React.useState([]);
  const [loading, setLoading]     = React.useState(true);
  const [loadErr, setLoadErr]     = React.useState('');
  const [q, setQ]                 = React.useState('');
  const [category, setCategory]   = React.useState('all');
  const [installTpl, setInstallTpl] = React.useState(null);

  React.useEffect(() => {
    fetch('/services/docker/templates', { credentials: 'include' })
      .then(async r => { const d = await r.json().catch(() => null); if (!r.ok || !d) throw new Error(d?.error || `HTTP ${r.status}`); return d; })
      .then(data => setTemplates(Array.isArray(data?.templates) ? data.templates : []))
      .catch(e => { setTemplates([]); setLoadErr(e.message); })
      .finally(() => setLoading(false));
  }, []);

  const categories = ['all', ...Array.from(new Set(templates.map(t => t.category).filter(Boolean)))];

  const shown = templates.filter(t => {
    if (category !== 'all' && t.category !== category) return false;
    if (!q) return true;
    const s = q.toLowerCase();
    return t.name.toLowerCase().includes(s) || (t.description || '').toLowerCase().includes(s);
  });

  const handleInstalled = (stack) => {
    // Komunikat o sukcesie pokazuje już TemplateInstallDialog
    onInstalled && onInstalled(stack);
  };

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {installTpl && (
        <TemplateInstallDialog tpl={installTpl} onClose={() => setInstallTpl(null)} onInstalled={handleInstalled} />
      )}

      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">Szablony aplikacji</div>
            <div className="card-sub">{templates.length} dostępnych — instalacja jednym kliknięciem</div>
          </div>
          <div className="card-actions" style={{ gap: 8 }}>
            <div className="row gap-sm">
              <Icon name="search" size={13} style={{ color: 'var(--fg-dim)' }} />
              <input value={q} onChange={e => setQ(e.target.value)} placeholder="Szukaj aplikacji…"
                style={{ background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5,
                  padding: '5px 10px', color: 'var(--fg)', fontSize: 'var(--fs-sm)', outline: 'none', width: 200 }} />
            </div>
          </div>
        </div>
        <div style={{ padding: '0 16px 14px', display: 'flex', gap: 6, flexWrap: 'wrap' }}>
          {categories.map(c => (
            <button key={c} className={'chip' + (category === c ? ' active' : '')}
              style={{ cursor: 'pointer', border: category === c ? '1px solid var(--accent)' : undefined,
                color: category === c ? 'var(--accent)' : undefined }}
              onClick={() => setCategory(c)}>
              {c === 'all' ? 'Wszystkie' : c}
            </button>
          ))}
        </div>
      </div>

      {loading ? (
        <div className="card" style={{ padding: 40, textAlign: 'center', color: 'var(--fg-dim)' }}>
          Ładowanie szablonów…
        </div>
      ) : loadErr ? (
        <div className="card" style={{ padding: 40, textAlign: 'center', color: 'var(--err)' }}>
          Nie udało się pobrać szablonów: {loadErr}
        </div>
      ) : shown.length === 0 ? (
        <div className="card" style={{ padding: 40, textAlign: 'center', color: 'var(--fg-dim)' }}>
          <Icon name="search" size={32} style={{ color: 'var(--line-strong)', display: 'block', margin: '0 auto 12px' }} />
          Brak szablonów pasujących do wyszukiwania
        </div>
      ) : (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(240px, 1fr))', gap: 12 }}>
          {shown.map(t => (
            <div key={t.id} className="card" style={{ padding: 16, display: 'flex', flexDirection: 'column', gap: 10 }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                <div style={{ width: 36, height: 36, borderRadius: 8, flexShrink: 0, display: 'grid', placeItems: 'center',
                  background: 'color-mix(in oklch, var(--accent) 15%, transparent)' }}>
                  <Icon name={t.icon || 'download'} size={17} style={{ color: 'var(--accent)' }} />
                </div>
                <div style={{ flex: 1, minWidth: 0 }}>
                  <div style={{ fontWeight: 600, fontSize: 'var(--fs-sm)' }}>{t.name}</div>
                  <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>{t.category}</div>
                </div>
              </div>
              <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-muted)', flex: 1, lineHeight: 1.5 }}>
                {t.description}
              </div>
              <button className="btn sm primary" style={{ width: '100%' }}
                onClick={() => setInstallTpl(t)}>
                <Icon name="plus" size={11} /> Zainstaluj
              </button>
            </div>
          ))}
        </div>
      )}
    </div>
  );
};

const DockerCompose = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [stacks, setStacks] = React.useState([]);
  const [showNew, setShowNew] = React.useState(false);
  const [editStack, setEditStack] = React.useState(null);

  React.useEffect(() => {
    fetch('/services/docker/compose', {credentials:'include'})
      .then(r => r.ok ? r.json() : null)
      .then(data => {
        if (!data) return;
        const list = Array.isArray(data.stacks) ? data.stacks : [];
        console.log('[compose] stacks from API:', list);
        setStacks(list.map(s=>({
          name:     s.name || '—',
          file:     s.file || s.path || '—',
          services: s.services || [],
          status:   s.status || 'stopped',
          updated:  s.updated || '—',
          yaml:     s.yaml || s.content || '',
        })));
      })
      .catch(() => setStacks([]));
  }, []);

  // Pobierz zawartość pliku compose gdy użytkownik klika Edytuj
  const openEdit = async (stack) => {
    // Walidacja — stack.file musi być prawdziwą ścieżką
    const filePath = stack.file;
    if (!filePath || filePath === '—' || !filePath.startsWith('/')) {
      // Brak ścieżki — otwórz dialog bez zawartości
      setEditStack(stack);
      return;
    }
    try {
      const url = '/api/docker/compose-file?path=' + encodeURIComponent(filePath);
      const r = await fetch(url, {credentials:'include'});
      if (r.ok) {
        const d = await r.json();
        setEditStack({...stack, yaml: d.content || ''});
        return;
      }
    } catch(e) {
      console.error('openEdit error:', e);
    }
    setEditStack(stack);
  };

  const deploy = (data) => {
    setStacks(ss=>{
      const idx = ss.findIndex(s=>s.name===data.name);
      const entry = {
        name:    data.name || 'new-stack',
        file:    data.file || `/opt/stacks/${data.name}/docker-compose.yml`,
        services: data.services || [],
        status:  data.status || 'running',
        updated: new Date().toISOString().slice(0,10),
      };
      if (idx >= 0) return ss.map((s,i) => i===idx ? {...s,...entry} : s);
      return [...ss, entry];
    });
    // Odśwież dane z serwera po chwili
    setTimeout(() => {
      fetch('/services/docker/compose', {credentials:'include'})
        .then(r=>r.ok?r.json():null)
        .then(d=>{
          if (!d?.stacks) return;
          setStacks(d.stacks.map(s=>({
            name:s.name||'—', file:s.file||'—',
            services:s.services||[], status:s.status||'stopped', updated:s.updated||'—',
          })));
        }).catch(()=>{});
    }, 2000);
  };

  const toggleStack = async (name) => {
    const s = stacks.find(s=>s.name===name);
    const action = s?.status==='running' ? 'down' : 'up';
    try {
      const r = await fetch(`/services/docker/compose/${encodeURIComponent(name)}`, {
        method:'POST', credentials:'include',
        headers:{'Content-Type':'application/json'}, body:JSON.stringify({action}),
      });
      if (!r.ok) { const d = await r.json().catch(()=>({})); throw new Error(d.error || `HTTP ${r.status}`); }
      setStacks(ss=>ss.map(s=>s.name===name?{...s,status:action==='up'?'running':'stopped'}:s));
    } catch (e) {
      window.toast?.error(`Błąd ${action === 'up' ? 'uruchamiania' : 'zatrzymywania'} stosu: ${e.message}`);
    }
  };

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}
      {showNew    && <ComposeStackDialog onClose={()=>setShowNew(false)} onDeploy={deploy}/>}
      {editStack  && <ComposeStackDialog stack={editStack} onClose={()=>setEditStack(null)} onDeploy={deploy}/>}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Stosy Compose</div><div className="card-sub">{stacks.length} stosów</div></div>
          <div className="card-actions">
            <button className="btn sm primary" onClick={()=>setShowNew(true)}><Icon name="plus" size={12}/> Nowy stos</button>
          </div>
        </div>
        {stacks.length === 0
          ? <div style={{padding:40,textAlign:'center',color:'var(--fg-dim)'}}>
              <Icon name="plus" size={32} style={{color:'var(--line-strong)',display:'block',margin:'0 auto 12px'}}/>
              <div style={{fontSize:'var(--fs-sm)',marginBottom:6}}>Brak stosów Compose</div>
              <div style={{fontSize:'var(--fs-xs)',marginBottom:16}}>Nie znaleziono plików docker-compose.yml w <span className="mono">/opt/stacks</span>, <span className="mono">/srv</span> ani <span className="mono">/home</span></div>
              <button className="btn sm primary" onClick={()=>setShowNew(true)}><Icon name="plus" size={11}/> Utwórz pierwszy stos</button>
            </div>
          : <table className="table">
              <thead><tr><th>Nazwa</th><th>Status</th><th>Usługi</th><th>Plik</th><th>Aktualizacja</th><th></th></tr></thead>
              <tbody>
                {stacks.map((s,i)=>(
                  <tr key={i}>
                    <td style={{fontWeight:600}}>{s.name}</td>
                    <td>
                      {s.status==='running'?<span className="badge ok"><span className="dot pulse"/>UP</span>
                        :s.status==='partial'?<span className="badge warn"><span className="dot pulse"/>PARTIAL</span>
                        :<span className="badge">DOWN</span>}
                    </td>
                    <td><div className="row gap-sm" style={{flexWrap:'wrap'}}>{(s.services||[]).map(sv=><span key={sv} className="chip">{sv}</span>)}</div></td>
                    <td className="mono dim" style={{fontSize:'var(--fs-xs)'}}>{s.file}</td>
                    <td className="mono dim">{s.updated}</td>
                    <td>
                      <div className="row gap-sm">
                        <button className="btn sm" onClick={()=>openEdit(s)}><Icon name="edit" size={11}/> Edit</button>
                        <button className="btn sm" onClick={()=>toggleStack(s.name)}>
                          {s.status==='running'?<><Icon name="stop" size={11}/> Down</>:<><Icon name="play" size={11}/> Up</>}
                        </button>
                        <button className="icon-btn" onClick={async()=>{
                          if(!await confirmFn(`Usunąć stos "${s.name}"?`, `docker compose down + usunięcie katalogu ${s.file}`, true)) return;
                          try {
                            const r = await fetch('/services/docker/compose/'+encodeURIComponent(s.file||s.name),{method:'DELETE',credentials:'include'});
                            if(!r.ok) {
                              const d = await r.json().catch(()=>({}));
                              window.toast?.error('Błąd: '+(d.error||r.status));
                            } else {
                              setStacks(ss=>ss.filter(x=>x.name!==s.name));
                              window.toast?.success('Stos usunięty: '+s.name);
                            }
                          } catch(e) {
                            window.toast?.error('Błąd: '+e.message);
                          }
                        }}><Icon name="trash" size={13}/></button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
        }
      </div>
    </div>
  );
};

// ── Docker root ───────────────────────────────────────────────────────────────
// ═══════════════════════════════════════════════════════════════════════════
// NETWORK
// ═══════════════════════════════════════════════════════════════════════════

// ═══════════════════════════════════════════════════════════════════════════
// DYNAMIC DNS
// ═══════════════════════════════════════════════════════════════════════════

const DDNS_PROVIDERS = [
  { id:'noip',       label:'No-IP',              color:'oklch(0.65 0.18 145)', fields:['hostname','username','password','email'], desc:'dynupdate.no-ip.com' },
  { id:'duckdns',    label:'DuckDNS',             color:'oklch(0.65 0.18 220)', fields:['hostname','token'],                       desc:'duckdns.org' },
  { id:'freedns',    label:'FreeDNS (afraid.org)',color:'oklch(0.65 0.2 25)',   fields:['hostname','updateUrl'],                   desc:'freedns.afraid.org' },
  { id:'cloudflare', label:'Cloudflare',          color:'oklch(0.65 0.15 50)',  fields:['hostname','api_key','zone_id','record_id'],desc:'api.cloudflare.com' },
  { id:'dynu',       label:'Dynu',                color:'oklch(0.65 0.18 300)', fields:['hostname','username','password'],         desc:'api.dynu.com' },
  { id:'he',         label:'Hurricane Electric',  color:'oklch(0.65 0.15 200)', fields:['hostname','password'],                   desc:'dyn.dns.he.net' },
  { id:'ovh',        label:'OVH DynHost',         color:'oklch(0.65 0.18 260)', fields:['hostname','username','password'],         desc:'ovh.com' },
];

const DDNS_FIELD_META = {
  hostname:  { label:'Hostname',              ph:'np. mojnas.ddns.net',                                    mono:true  },
  username:  { label:'Nazwa użytkownika',     ph:'login@example.com',                                      mono:false },
  password:  { label:'Hasło',                 ph:'••••••••',                                               mono:true, type:'password' },
  email:     { label:'E-mail (User-Agent)',   ph:'email@example.com',                                      mono:false },
  token:     { label:'Token',                 ph:'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',                   mono:true, type:'password' },
  updateUrl: { label:'Update URL (z tokenem)',ph:'https://freedns.afraid.org/dynamic/update.php?TOKEN=',   mono:true,
               hint:'afraid.org → Dynamic DNS → (ikona) → Direct URL' },
  api_key:   { label:'API Token',             ph:'Bearer token z Cloudflare',                              mono:true, type:'password' },
  zone_id:   { label:'Zone ID',              ph:'np. abc123def456...',                                     mono:true },
  record_id: { label:'Record ID',            ph:'np. xyz789...',                                           mono:true },
};

const AddDDNSDialog = ({ onClose, onAdd, editEntry }) => {
  const [provider, setProvider] = React.useState(editEntry?.provider || 'noip');
  const [fields,   setFields]   = React.useState({
    hostname: '', username: '', password: '', email: '',
    token: '', updateUrl: '', api_key: '', zone_id: '', record_id: '',
    ...(editEntry || {}),
  });
  const [enabled, setEnabled] = React.useState(editEntry ? editEntry.enabled : true);
  const [saving,  setSaving]  = React.useState(false);
  const [err,     setErr]     = React.useState('');

  const prov  = DDNS_PROVIDERS.find(p => p.id === provider) || DDNS_PROVIDERS[0];
  const inpSt = { background:'var(--bg-2)', border:'1px solid var(--line-strong)', borderRadius:5,
    padding:'7px 10px', color:'var(--fg)', fontSize:'var(--fs-sm)', outline:'none', width:'100%' };

  const save = async () => {
    if (!fields.hostname.trim()) { setErr('Podaj hostname.'); return; }
    setSaving(true); setErr('');
    const payload = { provider, enabled, ...fields };
    if (editEntry?.id) payload.id = editEntry.id;
    try {
      const url    = editEntry?.id ? `/network/dynamic-dns/${editEntry.id}` : '/network/dynamic-dns';
      const method = editEntry?.id ? 'PUT' : 'POST';
      const r = await fetch(url, { method, credentials:'include',
        headers:{'Content-Type':'application/json'}, body: JSON.stringify(payload) });
      const d = await r.json();
      if (!r.ok) { setErr(d.error || 'Błąd zapisu'); setSaving(false); return; }
      onAdd(d); onClose();
    } catch(e) { setErr(e.message); }
    setSaving(false);
  };

  return (
    <Modal title={editEntry ? `Edytuj · ${editEntry.hostname}` : 'Nowy wpis Dynamic DNS'}
      sub="Konfiguracja usługi aktualizacji DNS" onClose={onClose} width={540}
      footer={<div className="row gap-sm" style={{marginLeft:'auto'}}>
        <button className="btn sm" onClick={onClose}>Anuluj</button>
        <button className="btn sm primary" onClick={save} disabled={saving}>
          {saving ? <><span className="dot pulse" style={{marginRight:6}}/>Zapisuję…</> : <><Icon name="check" size={11}/> Zapisz</>}
        </button>
      </div>}
    >
      <div className="col" style={{gap:16}}>
        {!editEntry && (
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:8,fontWeight:600,textTransform:'uppercase',letterSpacing:'.06em'}}>Dostawca</div>
            <div style={{display:'grid',gridTemplateColumns:'repeat(4,1fr)',gap:6}}>
              {DDNS_PROVIDERS.map(p => (
                <div key={p.id} onClick={()=>setProvider(p.id)}
                  style={{padding:'8px 6px',borderRadius:7,cursor:'pointer',textAlign:'center',transition:'all .12s',
                    border:'1px solid '+(provider===p.id?p.color:'var(--line-strong)'),
                    background:provider===p.id?p.color+'18':'var(--bg-2)'}}>
                  <div style={{fontSize:11,fontWeight:provider===p.id?600:400,color:provider===p.id?p.color:'var(--fg)',lineHeight:1.3}}>{p.label}</div>
                  <div style={{fontSize:9,color:'var(--fg-dim)',marginTop:2}}>{p.desc}</div>
                </div>
              ))}
            </div>
          </div>
        )}

        {prov.fields.map(key => {
          const fd = DDNS_FIELD_META[key] || { label:key, ph:'', mono:true };
          return (
            <div key={key}>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4,fontWeight:500}}>{fd.label}</div>
              <input type={fd.type||'text'}
                style={{...inpSt, fontFamily: fd.mono ? 'var(--font-mono)' : 'inherit'}}
                value={fields[key]||''} onChange={e=>setFields(f=>({...f,[key]:e.target.value}))}
                placeholder={fd.ph}/>
              {fd.hint && <div style={{marginTop:4,padding:'5px 9px',background:'var(--bg-2)',border:'1px solid var(--line)',
                borderRadius:5,fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>{fd.hint}</div>}
            </div>
          );
        })}

        <div style={{display:'flex',alignItems:'center',justifyContent:'space-between',
          padding:'10px 12px',background:'var(--bg-2)',borderRadius:7,border:'1px solid var(--line-strong)'}}>
          <div>
            <div style={{fontSize:'var(--fs-sm)',fontWeight:500}}>Aktywny</div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>Czy aktualizować IP dla tego wpisu</div>
          </div>
          <div className={"toggle "+(enabled?'on':'')} onClick={()=>setEnabled(v=>!v)}/>
        </div>

        {err && <div style={{padding:'7px 10px',background:'oklch(0.65 0.2 25 / 0.08)',
          border:'1px solid oklch(0.65 0.2 25 / 0.3)',borderRadius:5,fontSize:'var(--fs-xs)',color:'var(--err)'}}>{err}</div>}
      </div>
    </Modal>
  );
};

const CronDialog = ({ current, onClose, onInstalled }) => {
  const [interval, setInterval_] = React.useState(current?.interval || 5);
  const [busy, setBusy] = React.useState(false);
  const [log,  setLog]  = React.useState('');

  const install = async () => {
    setBusy(true); setLog('');
    let r, d;
    try {
      r = await fetch('/network/dynamic-dns/install-cron', {
        method:'POST', credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify({ interval: interval }),
      });
      d = await r.json().catch(() => ({}));
    } catch (e) {
      setBusy(false);
      setLog('[BŁĄD] '+e.message);
      return;
    }
    setBusy(false);
    if (!r.ok || d.error) { setLog('[BŁĄD] '+(d.error||`HTTP ${r.status}`)); return; }
    setLog(`[OK] Harmonogram aktywny · co ${d.interval} min`);
    // Odpowiedź: {installed, interval, line} — ujednolicamy z kształtem cron-status ({installed, interval, content})
    const status = { installed: !!d.installed, interval: d.interval, content: d.line || '' };
    setTimeout(() => { onInstalled(status); onClose(); }, 1500);
  };

  return (
    <Modal title="Harmonogram aktualizacji DNS" sub="Harmonogram wewnętrzny Nimbus" onClose={onClose} width={440}
      footer={<div className="row gap-sm" style={{marginLeft:'auto'}}>
        <button className="btn sm" onClick={onClose}>Anuluj</button>
        <button className="btn sm primary" onClick={install} disabled={busy}>
          {busy ? <><span className="dot pulse" style={{marginRight:6}}/>Instaluję…</> : <><Icon name="check" size={11}/> Zainstaluj</>}
        </button>
      </div>}
    >
      <div className="col" style={{gap:16}}>
        <div style={{padding:'10px 14px',borderRadius:8,border:'1px solid var(--line-strong)',
          background:current?.installed?'oklch(0.55 0.18 145 / 0.08)':'var(--bg-2)'}}>
          <span className={"badge "+(current?.installed?'ok':'')}>
            {current?.installed ? `AKTYWNY · co ${current.interval} min` : 'NIEAKTYWNY'}
          </span>
          {current?.content && <pre style={{marginTop:8,fontSize:10,fontFamily:'var(--font-mono)',
            color:'var(--fg-dim)',whiteSpace:'pre-wrap',margin:'8px 0 0'}}>{current.content.trim()}</pre>}
        </div>
        <div>
          <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:8,fontWeight:600,
            textTransform:'uppercase',letterSpacing:'.06em'}}>Częstotliwość</div>
          <div style={{display:'grid',gridTemplateColumns:'repeat(4,1fr)',gap:6}}>
            {[5,15,30,60].map(n => (
              <div key={n} onClick={()=>setInterval_(n)}
                style={{padding:'10px 8px',borderRadius:7,cursor:'pointer',textAlign:'center',transition:'all .12s',
                  border:'1px solid '+(interval===n?'var(--accent)':'var(--line-strong)'),
                  background:interval===n?'oklch(0.55 0.2 260 / 0.12)':'var(--bg-2)'}}>
                <div style={{fontWeight:600,fontSize:'var(--fs-sm)',color:interval===n?'var(--accent)':'var(--fg)'}}>{n===60?'1h':`${n} min`}</div>
                <div style={{fontSize:9,color:'var(--fg-dim)',marginTop:2}}>{n===5?'zalecane':n===15?'umiarkowane':n===30?'rzadkie':'co godzinę'}</div>
              </div>
            ))}
          </div>
        </div>
        {log && <div style={{padding:'8px 12px',background:'var(--bg)',borderRadius:5,fontFamily:'var(--font-mono)',
          fontSize:11,color:log.includes('[OK]')?'var(--ok)':'var(--err)',whiteSpace:'pre-wrap'}}>{log}</div>}
      </div>
    </Modal>
  );
};

const DynamicDNS = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [entries,   setEntries]   = React.useState([]);
  const [cron,      setCron]      = React.useState(null);
  const [publicIP,  setPublicIP]  = React.useState('');
  const [loading,   setLoading]   = React.useState(true);
  const [showAdd,   setShowAdd]   = React.useState(false);
  const [editEntry, setEditEntry] = React.useState(null);
  const [showCron,  setShowCron]  = React.useState(false);
  const [updating,  setUpdating]  = React.useState({});
  const [updAll,    setUpdAll]    = React.useState(false);

  const load = async () => {
    const [r1,r2,r3] = await Promise.all([
      fetch('/network/dynamic-dns',             {credentials:'include'}).then(r=>r.json()).catch(()=>({})),
      fetch('/network/dynamic-dns/cron-status', {credentials:'include'}).then(r=>r.json()).catch(()=>({})),
      fetch('https://api4.ipify.org?format=json').then(r=>r.json()).catch(()=>({})),
    ]);
    setEntries((r1.entries || r1.services || []));
    setCron(r2);
    if (r3.ip) setPublicIP(r3.ip);
    setLoading(false);
  };
  React.useEffect(() => { load(); }, []);

  const forceUpdate = async (entry) => {
    setUpdating(u=>({...u,[entry.id]:true}));
    try {
      const r = await fetch(`/network/dynamic-dns/${entry.id}/update`,{method:'POST',credentials:'include'});
      const d = await r.json().catch(()=>({}));
      if (!r.ok || d.error) throw new Error(d.error || `HTTP ${r.status}`);
      setEntries(es=>es.map(e=>e.id===entry.id?{...e,...d,status:d.status,statusMsg:d.statusMsg||d.result,lastIp:d.ip,lastUpdate:d.lastUpdate}:e));
    } catch (e) {
      window.toast?.error(`Aktualizacja ${entry.hostname || entry.domain || entry.id} nie powiodła się: ${e.message}`);
    }
    setUpdating(u=>({...u,[entry.id]:false}));
  };

  const forceUpdateAll = async () => {
    setUpdAll(true);
    try {
      const r = await fetch('/network/dynamic-dns/update-all',{method:'POST',credentials:'include'});
      const d = await r.json().catch(()=>({}));
      if (!r.ok || d.error) throw new Error(d.error || `HTTP ${r.status}`);
      if (d.results) {
        setEntries(es=>es.map(e=>{
          const res=d.results.find(x=>x.id===e.id);
          return res?{...e,status:res.status,statusMsg:res.msg,lastIp:d.ip,lastUpdate:new Date().toISOString()}:e;
        }));
        if (d.ip) setPublicIP(d.ip);
      }
    } catch (e) {
      window.toast?.error('Aktualizacja wszystkich wpisów nie powiodła się: ' + e.message);
    }
    setUpdAll(false);
  };

  const toggleEntry = async (entry) => {
    const upd = {...entry, enabled: !entry.enabled};
    setEntries(es=>es.map(e=>e.id===entry.id?upd:e)); // optymistycznie
    try {
      const r = await fetch(`/network/dynamic-dns/${entry.id}`,{method:'PUT',credentials:'include',
        headers:{'Content-Type':'application/json'},body:JSON.stringify(upd)});
      if (!r.ok) { const d = await r.json().catch(()=>({})); throw new Error(d.error || `HTTP ${r.status}`); }
    } catch (e) {
      setEntries(es=>es.map(x=>x.id===entry.id?entry:x)); // przywróć poprzedni stan
      window.toast?.error('Nie udało się zmienić stanu wpisu: '+e.message);
    }
  };

  const deleteEntry = async (id) => {
    if (!await confirmFn('Usunąć wpis?', 'Tej operacji nie można cofnąć.', true)) return;
    try {
      const r = await fetch(`/network/dynamic-dns/${id}`,{method:'DELETE',credentials:'include'});
      if (!r.ok) { const d = await r.json().catch(()=>({})); throw new Error(d.error || `HTTP ${r.status}`); }
      setEntries(es=>es.filter(e=>e.id!==id));
    } catch (e) {
      window.toast?.error('Błąd usuwania wpisu: '+e.message);
    }
  };

  const provColor = id => DDNS_PROVIDERS.find(p=>p.id===id)?.color||'var(--fg-dim)';
  const provLabel = id => DDNS_PROVIDERS.find(p=>p.id===id)?.label||id;
  const fmtDate   = iso => { try { return new Date(iso).toLocaleString('pl',{dateStyle:'short',timeStyle:'short'}); } catch { return iso||'—'; } };

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}
      {(showAdd||editEntry) && <AddDDNSDialog editEntry={editEntry}
        onClose={()=>{setShowAdd(false);setEditEntry(null);}}
        onAdd={d=>{if(editEntry)setEntries(es=>es.map(e=>e.id===d.id?d:e));else setEntries(es=>[...es,d]);}}/>}
      {showCron && <CronDialog current={cron} onClose={()=>setShowCron(false)} onInstalled={d=>setCron(d)}/>}

      {/* KPIs */}
      <div className="grid grid-4">
        <div className="kpi">
          <div className="kpi-label">PUBLICZNY IP</div>
          <div className="kpi-value mono" style={{fontSize:16}}>{publicIP||'…'}</div>
          <div className="kpi-foot">aktualny adres WAN</div>
        </div>
        <div className="kpi">
          <div className="kpi-label">WPISY</div>
          <div className="kpi-value">{entries.length}</div>
          <div className="kpi-foot">{entries.filter(e=>e.enabled).length} aktywnych</div>
        </div>
        <div className="kpi">
          <div className="kpi-label">STATUS</div>
          <div className="kpi-value" style={{fontSize:16,color:entries.some(e=>e.status==='error'&&e.enabled)?'var(--err)':'var(--ok)'}}>
            {entries.some(e=>e.status==='error'&&e.enabled)?'BŁĄD':'OK'}
          </div>
          <div className="kpi-foot">{entries.filter(e=>e.status==='error').length} błędów</div>
        </div>
        <div className="kpi" style={{cursor:'pointer'}} onClick={()=>setShowCron(true)}>
          <div className="kpi-label">HARMONOGRAM</div>
          <div className="kpi-value" style={{fontSize:14,color:cron?.installed?'var(--ok)':'var(--fg-dim)'}}>
            {cron?.installed?`co ${cron.interval} min`:'wyłączony'}
          </div>
          <div className="kpi-foot">kliknij aby konfigurować</div>
        </div>
      </div>
      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">Wpisy Dynamic DNS</div>
            <div className="card-sub">Automatyczna aktualizacja rekordów DNS przy zmianie IP</div>
          </div>
          <div className="card-actions">
            <button className="btn sm" onClick={()=>setShowCron(true)}>
              <Icon name="time" size={11}/> Harmonogram{cron?.installed&&<span className="badge ok" style={{marginLeft:4}}>ON</span>}
            </button>
            <button className="btn sm" onClick={forceUpdateAll} disabled={updAll||!entries.length}>
              {updAll?<><span className="dot pulse" style={{marginRight:6}}/>Aktualizuję…</>:<><Icon name="refresh" size={11}/> Aktualizuj wszystkie</>}
            </button>
            <button className="btn sm primary" onClick={()=>setShowAdd(true)}>
              <Icon name="plus" size={11}/> Dodaj wpis
            </button>
          </div>
        </div>

        {loading?(
          <div style={{padding:32,textAlign:'center',color:'var(--fg-dim)'}}><span className="dot pulse" style={{display:'inline-block',marginRight:8}}/>Ładowanie…</div>
        ):entries.length===0?(
          <div style={{padding:40,textAlign:'center',color:'var(--fg-dim)'}}>
            <Icon name="globe" size={32} style={{color:'var(--line-strong)',display:'block',margin:'0 auto 12px'}}/>
            <div style={{fontSize:'var(--fs-sm)',marginBottom:6}}>Brak wpisów Dynamic DNS</div>
            <div style={{fontSize:'var(--fs-xs)',marginBottom:16}}>Dodaj wpis aby automatycznie aktualizować DNS przy zmianie IP</div>
            <button className="btn sm primary" onClick={()=>setShowAdd(true)}><Icon name="plus" size={11}/> Dodaj pierwszy wpis</button>
          </div>
        ):(
          <div className="col" style={{gap:8,padding:'0 0 8px'}}>
            {entries.map(e=>{
              const color = provColor(e.provider);
              const isErr = e.status==='error';
              const busy  = updating[e.id];
              return (
                <div key={e.id} style={{margin:'0 16px',borderRadius:9,overflow:'hidden',
                  border:'1px solid '+(isErr?'oklch(0.65 0.2 25 / 0.35)':'var(--line-strong)'),
                  background:isErr?'oklch(0.65 0.2 25 / 0.04)':'var(--bg-2)'}}>
                  <div style={{display:'flex',alignItems:'center',gap:12,padding:'12px 14px'}}>
                    <div style={{width:42,height:42,borderRadius:10,background:color+'22',display:'flex',alignItems:'center',justifyContent:'center',flexShrink:0}}>
                      <Icon name="globe" size={20} style={{color}}/>
                    </div>
                    <div style={{flex:1,minWidth:0}}>
                      <div style={{display:'flex',alignItems:'center',gap:8,marginBottom:3,flexWrap:'wrap'}}>
                        <span style={{fontWeight:600,fontFamily:'var(--font-mono)',fontSize:'var(--fs-sm)'}}>{e.hostname}</span>
                        <span style={{fontSize:10,color,background:color+'18',padding:'1px 7px',borderRadius:4,fontWeight:500}}>{provLabel(e.provider)}</span>
                        <span className={"badge "+(e.status==='active'?'ok':isErr?'err':'')}>{e.status==='active'?'OK':isErr?'BŁĄD':'pending'}</span>
                      </div>
                      <div style={{display:'flex',gap:14,fontSize:'var(--fs-xs)',color:'var(--fg-dim)',flexWrap:'wrap'}}>
                        {e.lastIp    && <span>IP: <span className="mono" style={{color:'var(--fg)'}}>{e.lastIp}</span></span>}
                        {e.lastUpdate && <span>Aktualizacja: {fmtDate(e.lastUpdate)}</span>}
                        {e.statusMsg  && <span style={{color:isErr?'var(--err)':'var(--fg-dim)',maxWidth:280,overflow:'hidden',textOverflow:'ellipsis',whiteSpace:'nowrap'}}>{e.statusMsg}</span>}
                      </div>
                    </div>
                    <div style={{display:'flex',alignItems:'center',gap:8,flexShrink:0}}>
                      <div className={"toggle "+(e.enabled?'on':'')} onClick={()=>toggleEntry(e)}/>
                      {busy
                        ?<span className="badge warn"><span className="dot pulse"/>Aktualizuję…</span>
                        :<button className="btn sm" onClick={()=>forceUpdate(e)} disabled={!e.enabled}><Icon name="refresh" size={11}/> Aktualizuj</button>}
                      <button className="icon-btn" onClick={()=>setEditEntry(e)} title="Edytuj"><Icon name="edit" size={13}/></button>
                      <button className="icon-btn" onClick={()=>deleteEntry(e.id)} title="Usuń"><Icon name="trash" size={13}/></button>
                    </div>
                  </div>
                  {isErr&&e.statusMsg&&(
                    <div style={{padding:'6px 14px 10px',borderTop:'1px solid oklch(0.65 0.2 25 / 0.15)'}}>
                      <div style={{fontSize:'var(--fs-xs)',color:'var(--err)',fontFamily:'var(--font-mono)'}}>⚠ {e.statusMsg}</div>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
};

const Network = () => {
  const [netTab, setNetTab] = React.useState('interfaces');
  const [editIface, setEditIface] = React.useState(null);
  const NETWORK = useStore('NETWORK');
  const N = NETWORK || {hostname:'—',domain:'—',gateway:'—',dns:[],interfaces:[]};

  const NET_TABS = [
    {id:'interfaces', label:'Interfejsy'},
    {id:'wireguard',  label:'WireGuard VPN'},
    {id:'dhcp',       label:'DHCP'},
    {id:'dns',        label:'DNS'},
    {id:'firewall',   label:'Firewall'},
    {id:'proxy',      label:'Reverse Proxy'},
    {id:'ddns',       label:'Dynamic DNS'},
  ];

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      <div className="segmented" style={{flexWrap:'wrap'}}>
        {NET_TABS.map(t=><button key={t.id} className={netTab===t.id?'active':''} onClick={()=>setNetTab(t.id)}>{t.label}</button>)}
      </div>
      {netTab==='interfaces' && <window.NetworkWorkspace onAdvanced={setEditIface}/>}

      {netTab==='wireguard' && <NetworkWireGuard/>}
      {netTab==='dhcp'      && <NetworkDhcp/>}
      {netTab==='dns'       && <NetworkDns N={N}/>}

      {/* ── Firewall ── */}
      {netTab==='firewall' && <NetworkFirewall/>}

      {/* ── Reverse Proxy ── */}
      {netTab==='ddns'  && <DynamicDNS/>}
      {netTab==='proxy'   && <NetworkProxy/>}
      {editIface && <EditIfaceModal iface={editIface} onClose={()=>setEditIface(null)}/>}
    </div>
  );
};

// ── Edit Interface Modal ────────────────────────────────────────────────────
const EditIfaceModal = ({ iface, onClose }) => {
  const N = useStore('NETWORK') || {};
  const [ip,      setIp]      = React.useState((iface.addresses||[]).find(a=>a.includes('.')) || (iface.ip === '—' ? '' : iface.ip));
  const [mode,    setMode]    = React.useState(ip ? 'static' : 'dhcp');
  const [gw,      setGw]      = React.useState(N.gateway || '');
  const [dns,     setDns]     = React.useState((N.dns || []).join(', '));
  const [vlan,    setVlan]    = React.useState(iface.vlan === '—' ? '' : iface.vlan);
  const [mtu,     setMtu]     = React.useState(String(iface.mtu||1500));
  const [enabled, setEnabled] = React.useState(iface.admin_up ?? iface.state === 'up');
	const [error,setError]=React.useState('');
  const [saving,  setSaving]  = React.useState(false);
  
  const [result,setResult]=React.useState(''),[elapsed,setElapsed]=React.useState(0);
  React.useEffect(()=>{if(!saving)return;const start=Date.now();setElapsed(0);const id=setInterval(()=>setElapsed(Math.floor((Date.now()-start)/1000)),1000);return()=>clearInterval(id)},[saving]);
  const inpCss = {width:'100%',background:'var(--bg-1)',border:'1px solid var(--line)',color:'var(--fg)',padding:'7px 10px',borderRadius:5,fontSize:'var(--fs-sm)',fontFamily:'var(--font-mono)',outline:'none'};
  
  const save = async () => {
    if(saving)return;
    setSaving(true);setError('');setResult('');
    try {
      const d=await window.networkRequest(`/network/interfaces/details/${encodeURIComponent(iface.name)}`,{
        action:enabled?'configure':'down',mode,
        IP:ip.split('/')[0],Prefix:ip.split('/')[1]||'24',Gateway:gw,DNS:dns,VLAN:vlan,MTU:+mtu,
      });
      setResult((d.message||'Polecenie wykonane.')+' Stan interfejsu: '+({up:'włączony',down:'wyłączony','no-carrier':'włączony, brak połączenia fizycznego'}[d.state]||d.state||'nieznany'));
    }catch(e){setError(e.message)}finally{setSaving(false)}
  };

  return (
    <Modal title={`Edytuj interfejs · ${iface.name}`} sub={`${iface.speed || '—'} · MAC ${iface.mac}`} onClose={onClose} width={620}
      footer={<>
        <button className="btn sm ghost" onClick={onClose}>{result?'Zamknij':'Anuluj'}</button>
        <button className="btn sm primary" onClick={save} disabled={saving}>
          {saving ? `Zapisywanie… ${elapsed} s` : 'Zapisz i zastosuj'}
        </button>
      </>}
    >
      {saving&&<p role="status">Stosowanie konfiguracji… {elapsed} s. Zmiana adresu lub wyłączenie karty może przerwać dostęp do panelu.</p>}
      {result&&<p role="status" style={{color:'var(--ok)'}}>{result}</p>}
      <p className="dim">Zaawansowane ustawienia stosowane są od razu, bez automatycznego cofania. Zmianę IPv4, MTU lub stanu karty z potwierdzeniem wykonasz w szczegółach interfejsu.</p>
      <div style={{display:'grid',gridTemplateColumns:'1fr 1fr',gap:14,marginBottom:14}}>
        <div style={{padding:'10px 14px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:6,display:'flex',justifyContent:'space-between',alignItems:'center',gridColumn:'1/-1'}}>
          <div>
            <div style={{fontWeight:500}}>Interfejs aktywny</div>
            <div className="dim" style={{fontSize:11}}>ip link set {iface.name} {enabled?'up':'down'}</div>
          </div>
          <div className={"toggle "+(enabled?'on':'')} onClick={()=>setEnabled(v=>!v)}/>
        </div>
      </div>

      <div style={{marginBottom:14}}>
        <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4,textTransform:'uppercase',letterSpacing:'.06em',fontWeight:500}}>Tryb adresowania</div>
        <div style={{display:'flex',gap:8}}>
          {['dhcp','static'].map(m=>(
            <div key={m} onClick={()=>setMode(m)} style={{flex:1,padding:'8px 14px',border:'1px solid '+(mode===m?'var(--accent)':'var(--line)'),background:mode===m?'color-mix(in oklch,var(--accent) 10%,transparent)':'var(--bg-1)',borderRadius:5,cursor:'pointer',textAlign:'center',fontFamily:'var(--font-mono)',fontSize:'var(--fs-sm)',fontWeight:mode===m?600:400}}>
              {m === 'dhcp' ? 'DHCP (automatyczny)' : 'Statyczny IP'}
            </div>
          ))}
        </div>
      </div>
		{error&&<div style={{padding:'9px 11px',color:'var(--err)',border:'1px solid color-mix(in oklch,var(--err) 35%,var(--line))',borderRadius:5,marginBottom:12}}>{error}</div>}

      {mode === 'static' && (
        <div style={{display:'grid',gridTemplateColumns:'1fr 1fr',gap:12,marginBottom:14}}>
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Adres IP / maska</div>
            <input style={inpCss} value={ip} onChange={e=>setIp(e.target.value)} placeholder="192.168.1.10/24"/>
          </div>
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Brama domyślna</div>
            <input style={inpCss} value={gw} onChange={e=>setGw(e.target.value)} placeholder="192.168.1.1"/>
          </div>
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>DNS (oddziel przecinkiem)</div>
            <input style={inpCss} value={dns} onChange={e=>setDns(e.target.value)} placeholder="1.1.1.1, 9.9.9.9"/>
          </div>
          <div>
            <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>MTU</div>
            <input style={inpCss} value={mtu} onChange={e=>setMtu(e.target.value)} placeholder="1500"/>
          </div>
        </div>
      )}

      <div style={{display:'grid',gridTemplateColumns:'1fr 1fr',gap:12,marginBottom:14}}>
        <div>
          <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>VLAN ID (puste = brak)</div>
          <input style={inpCss} value={vlan} onChange={e=>setVlan(e.target.value)} placeholder="100"/>
        </div>
      </div>

      <div style={{marginBottom:14}}>
        <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4,textTransform:'uppercase',letterSpacing:'.06em',fontWeight:500}}>Polecenia (podgląd)</div>
        <pre className="mono" style={{margin:0,padding:'10px 12px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:5,fontSize:11,color:'var(--fg-muted)',lineHeight:1.7}}>
{mode==='dhcp'
  ? `dhclient ${iface.name}`
  : `ip addr flush dev ${iface.name}\nip addr add ${ip||'<ip/mask>'} dev ${iface.name}\nip route add default via ${gw||'<gw>'}`}
{vlan ? `\nip link add link ${iface.name} name ${iface.name}.${vlan} type vlan id ${vlan}` : ''}
        </pre>
      </div>
    </Modal>
  );
};

// ─── Shared InstallBanner component ────────────────────────────────────────────
// Domyślna instalacja: POST installEndpoint, sukces tylko gdy HTTP 2xx i odpowiedź nie zawiera ok:false.
const postInstall = async (endpoint, body) => {
  const r = await fetch(endpoint, {method:'POST', credentials:'include',
    headers:{'Content-Type':'application/json'}, body: JSON.stringify(body||{})});
  const t = await r.text().catch(()=> '');
  let d = null; try { d = JSON.parse(t); } catch {}
  if (!r.ok || d?.ok === false) throw new Error(d?.error || d?.message || t.trim().slice(0,300) || `HTTP ${r.status}`);
  return d;
};
// Instalacja pakietów przez /api/packages/install (strumień tekstu z [OK]/[ERROR] na końcu).
const aptInstallPackages = async (packages) => {
  for (const name of packages) {
    const r = await fetch('/api/packages/install', {method:'POST', credentials:'include',
      headers:{'Content-Type':'application/json'}, body: JSON.stringify({name})});
    const t = await r.text().catch(()=> '');
    if (!r.ok || !t.includes('[OK]')) {
      let d = null; try { d = JSON.parse(t); } catch {}
      throw new Error(`${name}: ` + (d?.error || t.trim().split('\n').slice(-3).join(' ') || `HTTP ${r.status}`));
    }
  }
};

const InstallBanner = ({ name, icon='download', desc, packages=[], installEndpoint, installFn, onInstalled, docsUrl, docsLabel }) => {
  const [installing, setInstalling] = React.useState(false);
  const [log, setLog] = React.useState([]);
  const [err, setErr] = React.useState('');

  const doInstall = async () => {
    setInstalling(true); setErr('');
    setLog([`apt install ${packages.join(' ')}…`]);
    try {
      if (installFn) await installFn();
      else await postInstall(installEndpoint, {packages});
      setLog(l=>[...l, '✓ Instalacja zakończona pomyślnie']);
      setTimeout(()=>onInstalled&&onInstalled(), 800);
    } catch(e) {
      const msg = 'Błąd instalacji: ' + e.message;
      setErr(msg);
      setLog(l=>[...l, '✗ '+msg]);
    } finally { setInstalling(false); }
  };

  return (
    <div className="card" style={{padding:40,textAlign:'center'}}>
      <Icon name={icon} size={48} style={{opacity:.2,display:'block',margin:'0 auto 20px'}}/>
      <div style={{fontWeight:700,fontSize:'var(--fs-lg)',marginBottom:10}}>{name} nie jest zainstalowany</div>
      <div style={{color:'var(--fg-muted)',fontSize:'var(--fs-sm)',maxWidth:560,margin:'0 auto 24px',lineHeight:1.7}}>{desc}</div>
      <div style={{display:'flex',gap:10,flexWrap:'wrap',justifyContent:'center',marginBottom:20}}>
        {packages.map(p=>(<span key={p} className="chip mono" style={{fontSize:13,padding:'4px 12px'}}>{p}</span>))}
      </div>
      {log.length > 0 && (
        <div style={{background:'var(--bg)',borderRadius:7,padding:'10px 14px',fontFamily:'var(--font-mono)',
          fontSize:'var(--fs-xs)',lineHeight:1.7,maxHeight:120,overflowY:'auto',
          border:'1px solid var(--line)',textAlign:'left',maxWidth:480,margin:'0 auto 16px'}}>
          {log.map((l,i)=><div key={i} style={{color:l.startsWith('✓')?'var(--ok)':l.startsWith('✗')?'var(--err)':'var(--fg-muted)'}}>{l}</div>)}
        </div>
      )}
      {err && <div style={{color:'var(--err)',fontSize:'var(--fs-sm)',marginBottom:12}}>{err}</div>}
      <div className="row gap-sm" style={{justifyContent:'center'}}>
        <button className="btn primary" onClick={doInstall} disabled={installing} style={{padding:'9px 24px',fontSize:'var(--fs-base)'}}>
          <Icon name="download" size={14}/>
          {installing ? 'Instalowanie…' : `Zainstaluj ${name}`}
        </button>
        {docsUrl && (
          <a href={docsUrl} target="_blank" rel="noopener noreferrer" className="btn" style={{padding:'9px 16px'}}>
            Dokumentacja ↗
          </a>
        )}
      </div>
      <div style={{marginTop:12,fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>
        Wymaga uprawnień root · instalacja przez apt
      </div>
    </div>
  );
};


const FirewallInstallCheck = () => {
  const [installed, setInstalled] = React.useState(true); // assume installed; check async
  React.useEffect(()=>{
    fetch('/api/network', {credentials:'include'})
      .then(r=>r.ok?r.json():null)
      .then(d=>{ if(d?.ufw_installed===false) setInstalled(false); })
      .catch(()=>{});
  },[]);
  if (installed) return null;
  return <InstallBanner name="UFW Firewall" icon="shield"
    desc="UFW (Uncomplicated Firewall) to prosty interfejs do zarządzania regułami iptables. Pozwala łatwo kontrolować połączenia przychodzące i wychodzące."
    packages={['ufw']}
    installFn={()=>postInstall('/api/security/install', {id:'ufw'})}
    onInstalled={()=>setInstalled(true)}
    docsUrl="https://help.ubuntu.com/community/UFW"
    docsLabel="Ubuntu UFW"/>;
};

const ReverseProxyInstallCheck = () => {
  const [installed, setInstalled] = React.useState(true);
  React.useEffect(()=>{
    fetch('/api/network', {credentials:'include'})
      .then(r=>r.ok?r.json():null)
      .then(d=>{ if(d?.nginx_installed===false) setInstalled(false); })
      .catch(()=>{});
  },[]);
  if (installed) return null;
  return <InstallBanner name="Nginx Reverse Proxy" icon="globe"
    desc="Nginx jako reverse proxy pozwala przekierowywać żądania HTTP/HTTPS do lokalnych usług. Obsługuje SSL/TLS, load balancing i cache."
    packages={['nginx', 'certbot', 'python3-certbot-nginx']}
    installFn={()=>aptInstallPackages(['nginx', 'certbot', 'python3-certbot-nginx'])}
    onInstalled={()=>setInstalled(true)}
    docsUrl="https://nginx.org/en/docs/"
    docsLabel="nginx.org"/>;
};


// ── WireGuard ─────────────────────────────────────────────────────────────────
// Podgląd stanu z /api/vpn/wireguard. Pełne zarządzanie peerami (klucze, QR,
// konfiguracje klientów) jest w ekranie VPN — tutaj nie dublujemy tej logiki.
const wgBytes = n => {
  if (!n) return '0 B';
  const u = ['B','KiB','MiB','GiB','TiB']; let i = 0; let v = n;
  while (v >= 1024 && i < u.length-1) { v /= 1024; i++; }
  return `${v.toFixed(i ? 1 : 0)} ${u[i]}`;
};
const NetworkWireGuard = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [installed, setInstalled] = React.useState(null); // null = sprawdzanie
  const [data, setData] = React.useState(null);
  const [autostart, setAutostart] = React.useState(null);
  const [error, setError] = React.useState('');
  const [busy, setBusy] = React.useState('');

  const load = React.useCallback(async () => {
    try {
      const ov = await fetch('/api/vpn/overview', {credentials:'include'}).then(r => r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`)));
      const isInst = !!ov?.wireguard?.installed;
      setInstalled(isInst);
      if (!isInst) return;
      const r = await fetch('/api/vpn/wireguard', {credentials:'include'});
      const d = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(d.error || `HTTP ${r.status}`);
      setData(d);
      const name = d.interface?.name || 'wg0';
      const a = await fetch(`/api/vpn/wireguard/${encodeURIComponent(name)}/autostart`, {credentials:'include'}).then(r => r.ok ? r.json() : null).catch(() => null);
      setAutostart(a ? !!a.enabled : null);
      setError('');
    } catch (e) {
      setError(e.message);
    }
  }, []);

  React.useEffect(() => {
    load();
    const t = setInterval(() => { if (!document.hidden) load(); }, 10000);
    return () => clearInterval(t);
  }, [load]);

  const wgi = data?.interface || {};
  const iface = wgi.name || 'wg0';
  const peers = Array.isArray(data?.peers) ? data.peers : [];
  const up = wgi.state === 'up';
  const noConfig = data && !wgi.pubkey && !wgi.listen_port;

  const act = async (action) => {
    if (action === 'down' && !await confirmFn(`Zatrzymać ${iface}?`, 'Wszyscy połączeni klienci VPN stracą połączenie.', true)) return;
    setBusy(action);
    try {
      const r = await fetch(`/api/vpn/wireguard/${encodeURIComponent(iface)}/${action}`, {method:'POST', credentials:'include'});
      const d = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(d.error || `HTTP ${r.status}`);
      window.toast?.success({up:`${iface} uruchomiony`, down:`${iface} zatrzymany`, restart:`${iface} zrestartowany`, enable:'Autostart włączony', disable:'Autostart wyłączony'}[action]);
    } catch (e) {
      window.toast?.error(`${iface}: ${e.message}`);
    } finally {
      setBusy('');
      load();
    }
  };

  const openVpn = () => { location.hash = 'vpn'; };

  if (installed === false) return (
    <InstallBanner
      name="WireGuard VPN" icon="shield"
      desc="WireGuard to nowoczesny, wydajny tunel VPN. Po instalacji możesz zarządzać peerami i połączeniami."
      packages={['wireguard', 'wireguard-tools']}
      installEndpoint="/api/vpn/install-wireguard"
      onInstalled={()=>{ setInstalled(null); load(); }}
      docsUrl="https://www.wireguard.com/install/"
      docsLabel="wireguard.com"
    />
  );

  if (installed === null || (!data && !error)) return (
    <div className="card" style={{padding:32,textAlign:'center',color:'var(--fg-dim)'}}>
      {error ? `Nie udało się odczytać stanu WireGuard: ${error}` : 'Odczytywanie stanu WireGuard…'}
    </div>
  );

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}
      {error && <div className="card" style={{padding:'10px 16px',color:'var(--err)'}}>Nie udało się odświeżyć stanu: {error}</div>}
      {noConfig ? (
        <div className="card" style={{padding:24}}>
          <div className="card-title" style={{marginBottom:6}}>Brak skonfigurowanego interfejsu</div>
          <div className="dim" style={{marginBottom:12}}>WireGuard jest zainstalowany, ale nie ma jeszcze pliku /etc/wireguard/{iface}.conf. Utwórz serwer w ekranie VPN.</div>
          <button className="btn primary" onClick={openVpn}><Icon name="shield" size={13}/> Otwórz VPN</button>
        </div>
      ) : <>
      <div className="grid grid-4">
        <div className="kpi">
          <div className="kpi-label">STATUS</div>
          <div className="kpi-value" style={{fontSize:20,color:up?'var(--ok)':'var(--fg-dim)'}}>{up?'ONLINE':'ZATRZYMANY'}</div>
          <div className="kpi-foot"><span>{iface}{wgi.listen_port ? ` · port ${wgi.listen_port}/UDP` : ''}{up && wgi.uptime ? ` · ${wgi.uptime}` : ''}</span></div>
        </div>
        <div className="kpi"><div className="kpi-label">PEERY</div><div className="kpi-value">{peers.length}</div><div className="kpi-foot"><span>{peers.filter(p=>p.state==='online').length} online</span></div></div>
        <div className="kpi"><div className="kpi-label">ODEBRANO</div><div className="kpi-value" style={{fontSize:18,color:'var(--accent)'}}>{(wgi.total_rx||0).toFixed(2)} GiB</div><div className="kpi-foot"><span>łącznie</span></div></div>
        <div className="kpi"><div className="kpi-label">WYSŁANO</div><div className="kpi-value" style={{fontSize:18}}>{(wgi.total_tx||0).toFixed(2)} GiB</div><div className="kpi-foot"><span>łącznie</span></div></div>
      </div>
      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">Interfejs {iface}</div>
            <div className="card-sub">{wgi.subnet || '—'}{wgi.endpoint ? ` · endpoint ${wgi.endpoint}` : ''}</div>
          </div>
          <div className="card-actions">
            {up
              ? <><button className="btn sm" disabled={!!busy} onClick={()=>act('restart')}><Icon name="refresh" size={12}/> {busy==='restart'?'Restart…':'Restart'}</button>
                  <button className="btn sm danger" disabled={!!busy} onClick={()=>act('down')}>{busy==='down'?'Zatrzymywanie…':'Zatrzymaj'}</button></>
              : <button className="btn sm primary" disabled={!!busy} onClick={()=>act('up')}>{busy==='up'?'Uruchamianie…':'Uruchom'}</button>}
            {autostart !== null && (
              <label className="row gap-sm" style={{fontSize:'var(--fs-sm)',alignItems:'center',cursor:'pointer'}} title="Uruchamiaj przy starcie systemu (wg-quick@)">
                <div className={'toggle '+(autostart?'on':'')} onClick={()=>!busy&&act(autostart?'disable':'enable')}/> Autostart
              </label>
            )}
            <button className="btn sm primary" onClick={openVpn}><Icon name="shield" size={12}/> Zarządzaj peerami</button>
          </div>
        </div>
        {peers.length === 0
          ? <div style={{padding:24,textAlign:'center',color:'var(--fg-dim)'}}>Brak peerów. Dodaj je w ekranie VPN.</div>
          : <table className="table">
              <thead><tr><th>Nazwa</th><th>Klucz publiczny</th><th>Adres IP</th><th>Endpoint</th><th>Ostatni handshake</th><th>↓ / ↑</th><th>Stan</th></tr></thead>
              <tbody>
                {peers.map(p=>(
                  <tr key={p.public_key || p.id}>
                    <td style={{fontWeight:500}}>{p.name || '—'}</td>
                    <td className="mono dim" style={{fontSize:'var(--fs-xs)'}} title={p.public_key}>{(p.public_key||'').slice(0,16)}…</td>
                    <td className="mono">{p.ip || p.allowed_ips || '—'}</td>
                    <td className="mono dim">{p.endpoint || '—'}</td>
                    <td className="mono dim">{p.last_handshake || '—'}</td>
                    <td className="mono">{wgBytes(p.rx_bytes)} / {wgBytes(p.tx_bytes)}</td>
                    <td>{p.state==='online'?<span className="badge ok">online</span>:p.state==='idle'?<span className="badge warn">bezczynny</span>:<span className="badge dim">offline</span>}</td>
                  </tr>
                ))}
              </tbody>
            </table>}
      </div>
      </>}
    </div>
  );
};

// ── DHCP ──────────────────────────────────────────────────────────────────────
// Jedna konfiguracja, dwa możliwe serwery: dnsmasq albo ISC Kea (zapis po stronie API).

const DHCP_BACKENDS = {
  dnsmasq: { label: 'dnsmasq', pkg: 'dnsmasq', desc: 'Lekki serwer DHCP + DNS. Dobry wybór dla domowej sieci.' },
  kea:     { label: 'Kea (ISC)', pkg: 'kea-dhcp4-server', desc: 'Nowoczesny serwer DHCP od ISC, następca isc-dhcp-server. Tylko DHCP.' },
};

const dhcpFetch = async (url, opts = {}) => {
  const r = await fetch(url, { credentials: 'include', headers: { 'Content-Type': 'application/json' }, ...opts });
  const t = await r.text();
  let d = {}; try { d = t ? JSON.parse(t) : {}; } catch { d = { error: t }; }
  if (!r.ok) throw new Error(d.error || ('HTTP ' + r.status));
  return d;
};

const fmtLeaseExpiry = s => {
  if (!s) return 'bez końca';
  const diff = s * 1000 - Date.now();
  if (diff <= 0) return 'wygasła';
  const h = Math.floor(diff / 3600000), m = Math.floor(diff % 3600000 / 60000);
  return h >= 24 ? `za ${Math.floor(h / 24)} d ${h % 24} h` : h ? `za ${h} h ${m} min` : `za ${m} min`;
};

const NetworkDhcp = () => {
  const Modal = window.Modal;
  const [data, setData] = React.useState(null);
  const [cfg, setCfg] = React.useState(null);
  const [leases, setLeases] = React.useState([]);
  const [err, setErr] = React.useState('');
  const [loadErr, setLoadErr] = React.useState('');
  const [saving, setSaving] = React.useState(false);
  const [installing, setInstalling] = React.useState('');
  const [resForm, setResForm] = React.useState(null);
  const [dirty, setDirty] = React.useState(false);
  const inpSt = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5,
    padding: '6px 10px', color: 'var(--fg)', fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-sm)', outline: 'none', width: '100%' };
  const label = t => <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--fg-dim)', marginBottom: 4 }}>{t}</div>;

  const loadConfig = async () => {
    try {
      const d = await dhcpFetch('/api/network/dhcp/config');
      setData(d); setCfg({ ...d.config, dnsText: (d.config.dns || []).join(', ') }); setDirty(false); setLoadErr('');
    } catch (e) { setLoadErr(e.message); }
  };
  const loadLeases = async () => {
    try { const d = await dhcpFetch('/api/network/dhcp/leases'); setLeases(d.leases || []); } catch {}
  };
  React.useEffect(() => { loadConfig(); loadLeases(); const id = setInterval(loadLeases, 15000); return () => clearInterval(id); }, []);

  const upd = patch => { setCfg(c => ({ ...c, ...patch })); setDirty(true); };

  const save = async (override) => {
    const c = { ...cfg, ...(override || {}) };
    setSaving(true); setErr('');
    try {
      const body = { enabled: c.enabled, backend: c.backend, range_start: c.range_start, range_end: c.range_end,
        lease_hours: Number(c.lease_hours), gateway: c.gateway,
        dns: (c.dnsText || '').split(/[\s,]+/).filter(Boolean), reservations: c.reservations || [] };
      await dhcpFetch('/api/network/dhcp/config', { method: 'POST', body: JSON.stringify(body) });
      window.toast?.success(c.enabled ? `DHCP działa (${DHCP_BACKENDS[c.backend].label})` : 'DHCP wyłączony');
      await loadConfig(); loadLeases();
      return true;
    } catch (e) { setErr(e.message); return false; }
    finally { setSaving(false); }
  };

  const install = async backend => {
    setInstalling(backend); setErr('');
    try {
      await dhcpFetch('/api/network/dhcp/install', { method: 'POST', body: JSON.stringify({ backend }) });
      window.toast?.success(DHCP_BACKENDS[backend].label + ' zainstalowany');
      await loadConfig();
      setCfg(c => c && ({ ...c, backend })); setDirty(true);
    } catch (e) { setErr(e.message); }
    finally { setInstalling(''); }
  };

  if (loadErr && !data) return <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>Nie udało się wczytać DHCP: {loadErr} <button className="btn sm" onClick={loadConfig}>Spróbuj ponownie</button></div></div>;
  if (!data || !cfg) return <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;

  const be = data.backends || {};
  const anyInstalled = be.dnsmasq?.installed || be.kea?.installed;
  const nets = data.interfaces || [];
  const ifaceUsed = (() => {
    const toN = ip => { const p = (ip || '').split('.').map(Number); return p.length === 4 && p.every(x => x >= 0 && x <= 255) ? ((p[0] << 24) >>> 0) + (p[1] << 16) + (p[2] << 8) + p[3] : null; };
    const s = toN(cfg.range_start);
    if (s == null) return null;
    return nets.find(n => { const [ip, bits] = n.cidr.split('/'); const mask = bits == 0 ? 0 : (~0 << (32 - bits)) >>> 0; return ((toN(ip) & mask) >>> 0) === ((s & mask) >>> 0); });
  })();
  const total = (() => { const a = cfg.range_start.split('.').map(Number), b = cfg.range_end.split('.').map(Number); if (a.length !== 4 || b.length !== 4) return 0; const n = x => ((x[0] << 24) >>> 0) + (x[1] << 16) + (x[2] << 8) + x[3]; return Math.max(0, n(b) - n(a) + 1); })();
  const pct = total ? Math.min(100, Math.round(leases.filter(l => !l.static).length / total * 100)) : 0;
  const curRunning = be[cfg.backend]?.running && data.config.enabled && data.config.backend === cfg.backend;

  if (!anyInstalled) return (
    <div className="card">
      <div className="card-head"><div><div className="card-title">Serwer DHCP</div><div className="card-sub">Wybierz, który serwer zainstalować — naraz działa jeden</div></div></div>
      <div className="card-body grid grid-2" style={{ gap: 12 }}>
        {Object.entries(DHCP_BACKENDS).map(([id, b]) => (
          <div key={id} style={{ border: '1px solid var(--line)', borderRadius: 8, padding: 14 }}>
            <div style={{ fontWeight: 600, marginBottom: 4 }}>{b.label}</div>
            <div className="dim" style={{ fontSize: 'var(--fs-sm)', marginBottom: 10 }}>{b.desc}</div>
            <div className="mono dim" style={{ fontSize: 'var(--fs-xs)', marginBottom: 10 }}>apt install {b.pkg}</div>
            <button className="btn primary sm" disabled={!!installing} onClick={() => install(id)}>{installing === id ? 'Instalowanie…' : 'Zainstaluj'}</button>
          </div>
        ))}
        {err && <div role="alert" style={{ color: 'var(--err)', gridColumn: '1/-1' }}>{err}</div>}
      </div>
    </div>
  );

  const saveRes = async () => {
    const list = [...(cfg.reservations || [])];
    if (resForm.index >= 0) list[resForm.index] = { mac: resForm.mac, ip: resForm.ip, hostname: resForm.hostname };
    else list.push({ mac: resForm.mac, ip: resForm.ip, hostname: resForm.hostname });
    if (!cfg.enabled) { upd({ reservations: list }); setResForm(null); return; }
    if (await save({ reservations: list })) setResForm(null);
  };
  const delRes = async i => {
    const list = (cfg.reservations || []).filter((_, j) => j !== i);
    if (!cfg.enabled) { upd({ reservations: list }); return; }
    await save({ reservations: list });
  };

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      <div className="grid grid-2">
        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Konfiguracja serwera DHCP</div><div className="card-sub">{DHCP_BACKENDS[cfg.backend].label}{ifaceUsed ? ` · ${ifaceUsed.name} (${ifaceUsed.cidr})` : ''}</div></div>
            <span className={'badge ' + (curRunning ? 'ok' : '')}>{curRunning ? 'DZIAŁA' : 'WYŁĄCZONY'}</span>
          </div>
          <div className="card-body col" style={{ gap: 12 }}>
            <div>
              {label('Serwer')}
              <div className="segmented" role="radiogroup" aria-label="Serwer DHCP">
                {Object.entries(DHCP_BACKENDS).map(([id, b]) => (
                  <button key={id} type="button" role="radio" aria-checked={cfg.backend === id} className={cfg.backend === id ? 'active' : ''} onClick={() => upd({ backend: id })}>
                    {b.label}{!be[id]?.installed && ' · brak'}
                  </button>
                ))}
              </div>
              <div className="dim" style={{ fontSize: 'var(--fs-xs)', marginTop: 6 }}>{DHCP_BACKENDS[cfg.backend].desc}</div>
              {!be[cfg.backend]?.installed && (
                <div className="row" style={{ gap: 8, marginTop: 8 }}>
                  <span style={{ fontSize: 'var(--fs-sm)', color: 'var(--warn)' }}>{DHCP_BACKENDS[cfg.backend].label} nie jest zainstalowany.</span>
                  <button className="btn sm" disabled={!!installing} onClick={() => install(cfg.backend)}>{installing ? 'Instalowanie…' : 'Zainstaluj'}</button>
                </div>
              )}
            </div>
            <label className="row" style={{ gap: 8, cursor: 'pointer' }}>
              <input type="checkbox" checked={!!cfg.enabled} onChange={e => upd({ enabled: e.target.checked })} />
              Rozdawaj adresy w sieci (serwer DHCP włączony)
            </label>
            {cfg.enabled && <div style={{ fontSize: 'var(--fs-xs)', color: 'var(--warn)' }}>W sieci może działać tylko jeden serwer DHCP — wyłącz DHCP w routerze, zanim zapiszesz.</div>}
            <div className="grid" style={{ gridTemplateColumns: '1fr 1fr', gap: 10 }}>
              <div>{label('Zakres od')}<input style={inpSt} value={cfg.range_start} onChange={e => upd({ range_start: e.target.value })} placeholder="192.168.1.100" /></div>
              <div>{label('Zakres do')}<input style={inpSt} value={cfg.range_end} onChange={e => upd({ range_end: e.target.value })} placeholder="192.168.1.200" /></div>
              <div>{label('Brama (router)')}<input style={inpSt} value={cfg.gateway} onChange={e => upd({ gateway: e.target.value })} placeholder="192.168.1.1" /></div>
              <div>{label('Czas dzierżawy (godziny)')}<input style={inpSt} type="number" min="1" value={cfg.lease_hours} onChange={e => upd({ lease_hours: e.target.value })} /></div>
            </div>
            <div>{label('Serwery DNS dla klientów (po przecinku)')}<input style={inpSt} value={cfg.dnsText} onChange={e => upd({ dnsText: e.target.value })} placeholder="192.168.1.1, 1.1.1.1" /></div>
            {err && <div role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{err}</div>}
            <div className="row" style={{ gap: 8 }}>
              <button className="btn primary" onClick={() => save()} disabled={saving || !dirty || (cfg.enabled && !be[cfg.backend]?.installed)}>
                {saving ? 'Zapisywanie…' : <><Icon name="upload" size={11} /> Zapisz i zastosuj</>}
              </button>
              {dirty && <button className="btn" disabled={saving} onClick={() => { loadConfig(); setErr(''); }}>Odrzuć zmiany</button>}
            </div>
          </div>
        </div>
        <div className="card">
          <div className="card-head"><div className="card-title">Stan</div></div>
          <div className="card-body col" style={{ gap: 10 }}>
            <div>
              <div className="row" style={{ justifyContent: 'space-between', marginBottom: 4, fontSize: 'var(--fs-xs)' }}>
                <span className="dim">Pula adresów</span><span className="mono">{leases.filter(l => !l.static).length} / {total}</span>
              </div>
              <div className="bar"><i style={{ width: pct + '%' }} /></div>
            </div>
            <KV k="Aktywne dzierżawy" v={<span className="mono">{leases.length}</span>} />
            <KV k="Rezerwacje statyczne" v={<span className="mono">{(cfg.reservations || []).length}</span>} />
            {Object.entries(DHCP_BACKENDS).map(([id, b]) => (
              <KV key={id} k={b.label} v={<span className={'badge ' + (be[id]?.running ? 'ok' : '')}>{!be[id]?.installed ? 'nie zainstalowany' : be[id]?.running ? 'działa' : 'zatrzymany'}</span>} />
            ))}
            <hr className="div" />
            {label('Sieci serwera')}
            {nets.length ? nets.map(n => <div key={n.name + n.cidr} className="mono" style={{ fontSize: 'var(--fs-xs)' }}>{n.name} · {n.cidr}</div>) : <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>brak adresów IPv4</div>}
          </div>
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Rezerwacje statyczne</div><div className="card-sub">Urządzenie o danym MAC zawsze dostaje ten sam adres</div></div>
          <div className="card-actions"><button className="btn sm primary" onClick={() => setResForm({ index: -1, mac: '', ip: '', hostname: '' })}><Icon name="plus" size={12} /> Dodaj rezerwację</button></div>
        </div>
        {(cfg.reservations || []).length === 0
          ? <div className="card-body dim" style={{ fontSize: 'var(--fs-sm)' }}>Brak rezerwacji. Możesz też kliknąć „Zarezerwuj” przy dzierżawie poniżej.</div>
          : <table className="table">
              <thead><tr><th>MAC</th><th>Adres IP</th><th>Nazwa</th><th></th></tr></thead>
              <tbody>{cfg.reservations.map((r, i) => (
                <tr key={r.mac + i}>
                  <td className="mono dim">{r.mac}</td><td className="mono" style={{ fontWeight: 500 }}>{r.ip}</td><td className="mono">{r.hostname || '—'}</td>
                  <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                    <button className="icon-btn" aria-label={'Edytuj rezerwację ' + r.mac} onClick={() => setResForm({ index: i, ...r })}><Icon name="edit" size={13} /></button>
                    <button className="icon-btn" aria-label={'Usuń rezerwację ' + r.mac} disabled={saving} onClick={() => delRes(i)}><Icon name="trash" size={13} /></button>
                  </td>
                </tr>))}
              </tbody>
            </table>}
      </div>

      <div className="card">
        <div className="card-head"><div><div className="card-title">Dzierżawy DHCP</div><div className="card-sub">{leases.length} aktywnych · odświeżane co 15 s</div></div></div>
        {leases.length === 0
          ? <div style={{ padding: 32, textAlign: 'center', color: 'var(--fg-dim)' }}>{curRunning ? 'Brak dzierżaw — żadne urządzenie nie pobrało jeszcze adresu.' : 'Serwer DHCP nie działa.'}</div>
          : <table className="table">
              <thead><tr><th>Adres IP</th><th>MAC</th><th>Nazwa</th><th>Wygasa</th><th>Typ</th><th></th></tr></thead>
              <tbody>{leases.map(l => (
                <tr key={l.ip}>
                  <td className="mono" style={{ fontWeight: 500 }}>{l.ip}</td>
                  <td className="mono dim" style={{ fontSize: 'var(--fs-xs)' }}>{l.mac}</td>
                  <td className="mono">{l.hostname || '—'}</td>
                  <td className="mono dim">{fmtLeaseExpiry(l.expires)}</td>
                  <td>{l.static ? <span className="badge accent">statyczny</span> : <span className="badge">dynamiczny</span>}</td>
                  <td style={{ textAlign: 'right' }}>{!l.static && <button className="btn sm" onClick={() => setResForm({ index: -1, mac: l.mac, ip: l.ip, hostname: (l.hostname || '').replace(/[^A-Za-z0-9-]/g, '') })}>Zarezerwuj</button>}</td>
                </tr>))}
              </tbody>
            </table>}
      </div>

      {resForm && Modal && (
        <Modal title={resForm.index >= 0 ? 'Edytuj rezerwację' : 'Nowa rezerwacja'} onClose={() => !saving && setResForm(null)} width={460}
          footer={<><button className="btn" disabled={saving} onClick={() => setResForm(null)}>Anuluj</button>
            <button className="btn primary" disabled={saving || !resForm.mac || !resForm.ip} onClick={saveRes}>{saving ? 'Zapisywanie…' : (cfg.enabled ? 'Zapisz i zastosuj' : 'Dodaj')}</button></>}>
          <div className="col" style={{ gap: 12 }}>
            <div>{label('Adres MAC')}<input style={inpSt} value={resForm.mac} onChange={e => setResForm({ ...resForm, mac: e.target.value })} placeholder="aa:bb:cc:dd:ee:ff" /></div>
            <div>{label('Adres IP')}<input style={inpSt} value={resForm.ip} onChange={e => setResForm({ ...resForm, ip: e.target.value })} placeholder="192.168.1.50" /></div>
            <div>{label('Nazwa (opcjonalnie)')}<input style={inpSt} value={resForm.hostname} onChange={e => setResForm({ ...resForm, hostname: e.target.value })} placeholder="drukarka" /></div>
            {err && <div role="alert" style={{ color: 'var(--err)', fontSize: 'var(--fs-sm)' }}>{err}</div>}
          </div>
        </Modal>
      )}
    </div>
  );
};

// ── DNS ───────────────────────────────────────────────────────────────────────
const NetworkDns = ({ N }) => {
  const [upstream, setUpstream] = React.useState((N?.dns||[]).length ? N.dns : ['1.1.1.1','9.9.9.9']);
  const [hosts,    setHosts]    = React.useState([]);
  const [newIp,    setNewIp]    = React.useState('');
  const [newName,  setNewName]  = React.useState('');
  const [cache,    setCache]    = React.useState(true);
  const [dnssec,   setDnssec]   = React.useState(false);
  const [saving,   setSaving]   = React.useState(false);
  const [savingHost, setSavingHost] = React.useState(false);
  const inpSt = {background:'var(--bg-2)',border:'1px solid var(--line-strong)',borderRadius:5,
    padding:'5px 10px',color:'var(--fg)',fontFamily:'var(--font-mono)',fontSize:'var(--fs-sm)',outline:'none',width:'100%'};

  const load = async () => {
    try {
      const r = await fetch('/api/network/dns/status', {credentials:'include'});
      if (!r.ok) return;
      const d = await r.json();
      if (d.upstream?.length) setUpstream(d.upstream);
      if (d.hosts?.length)    setHosts(d.hosts);
    } catch {}
  };

  React.useEffect(() => {
    load();
    if (N?.dns && N.dns.length) setUpstream(N.dns);
  }, [N]);

  const saveUpstream = async () => {
    setSaving(true);
    try {
      await fetch('/api/network/dns/upstream', {
        method:'POST', credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify({servers: upstream.filter(u=>u.trim())}),
      });
    } finally { setSaving(false); }
  };

  const addHost = async () => {
    if (!newIp || !newName) return;
    setSavingHost(true);
    try {
      await fetch('/api/network/dns/hosts', {
        method:'POST', credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify({ip: newIp, name: newName}),
      });
      setHosts(h=>[...h, {ip:newIp, name:newName}]);
      setNewIp(''); setNewName('');
    } finally { setSavingHost(false); }
  };

  const removeHost = async (name) => {
    await fetch('/api/network/dns/hosts', {
      method:'DELETE', credentials:'include',
      headers:{'Content-Type':'application/json'},
      body: JSON.stringify({name}),
    });
    setHosts(h=>h.filter(x=>x.name!==name));
  };

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      <div className="grid grid-2">
        <div className="card">
          <div className="card-head"><div className="card-title">Konfiguracja DNS</div><div className="card-sub">dnsmasq / systemd-resolved</div></div>
          <div className="card-body col" style={{gap:12}}>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div><div style={{fontWeight:500}}>Cache DNS</div><div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>Buforowanie odpowiedzi lokalnie</div></div>
              <div className={'toggle '+(cache?'on':'')} onClick={()=>setCache(v=>!v)}/>
            </div>
            <div className="row" style={{justifyContent:'space-between'}}>
              <div><div style={{fontWeight:500}}>DNSSEC</div><div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>Walidacja podpisów DNS</div></div>
              <div className={'toggle '+(dnssec?'on':'')} onClick={()=>setDnssec(v=>!v)}/>
            </div>
            <hr className="div"/>
            <div style={{fontWeight:500,fontSize:'var(--fs-sm)',marginBottom:2}}>Serwery upstream</div>
            {upstream.map((u,i)=>(
              <div key={i} className="row gap-sm">
                <input style={inpSt} value={u} onChange={e=>setUpstream(us=>us.map((x,j)=>j===i?e.target.value:x))}/>
                <button className="icon-btn" onClick={()=>setUpstream(us=>us.filter((_,j)=>j!==i))}><Icon name="trash" size={13}/></button>
              </div>
            ))}
            <button className="btn sm" onClick={()=>setUpstream(us=>[...us,''])}><Icon name="plus" size={11}/> Dodaj serwer</button>
            <button className="btn sm primary" onClick={saveUpstream} disabled={saving} style={{marginTop:4}}>
              {saving ? 'Zapisywanie…' : <><Icon name="upload" size={11}/> Zastosuj serwery DNS</>}
            </button>
          </div>
        </div>
        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Lokalne wpisy DNS</div><div className="card-sub">/etc/hosts</div></div>
            <div className="card-actions">
              <input style={{...inpSt,width:110}} placeholder="192.168.1.x" value={newIp} onChange={e=>setNewIp(e.target.value)}/>
              <input style={{...inpSt,width:140}} placeholder="host.lan"    value={newName} onChange={e=>setNewName(e.target.value)}/>
              <button className="btn sm primary" onClick={addHost} disabled={savingHost}>
                <Icon name="plus" size={11}/> {savingHost?'…':'Dodaj'}
              </button>
            </div>
          </div>
          {hosts.length === 0
            ? <div style={{padding:24,textAlign:'center',color:'var(--fg-dim)',fontSize:'var(--fs-sm)'}}>Brak lokalnych wpisów DNS</div>
            : <table className="table">
                <thead><tr><th>Adres IP</th><th>Nazwa hosta</th><th></th></tr></thead>
                <tbody>
                  {hosts.map((h,i)=>(
                    <tr key={i}>
                      <td className="mono">{h.ip}</td>
                      <td className="mono">{h.name}</td>
                      <td><button className="icon-btn" onClick={()=>removeHost(h.name)}><Icon name="trash" size={13}/></button></td>
                    </tr>
                  ))}
                </tbody>
              </table>
          }
        </div>
      </div>
    </div>
  );
};

// ═══════════════════════════════════════════════════════════════════════════
// FILE SERVICES (SMB / NFS / FTP / SSH)
// ═══════════════════════════════════════════════════════════════════════════

const FileServices = () => {
  const SERVICES = useStore('SERVICES');
  const SHARES   = useStore('SHARES');
  const [services, setServices] = React.useState(SERVICES || []);
  const [shares,   setShares]   = React.useState(SHARES   || []);
  const [loadingId, setLoadingId] = React.useState(null);
  const [errorId, setErrorId] = React.useState(null);
  const [errorMsg, setErrorMsg] = React.useState('');

  // Synchronizuj ze store gdy dane z API przyjdą
  React.useEffect(() => { if (SERVICES?.length) setServices(SERVICES); }, [SERVICES]);

  // Własny polling statusu usług co 8s — nie czeka na globalny sync
  React.useEffect(() => {
    let cancelled = false;
    const SVC_ENDPOINTS = {
      smb:   '/services/samba/status',
      ssh:   '/services/ssh/status',
      nfs:   '/api/nfs-server/status',
      ftp:   '/api/services/ftp-sftp/status',
      tm:    '/services/timemachine/status',
      rsync: '/services/rsync/status',
      webdav:'/services/webdav/status',
      iscsi: '/api/iscsi/status',
    };
    const fetchStatuses = async () => {
      const results = await Promise.all(
        Object.entries(SVC_ENDPOINTS).map(async ([id, url]) => {
          try {
            const r = await fetch(url, {credentials:'include'});
            if (!r.ok) return null;
            const d = await r.json();
            return {id, active: d.active || false, port: id === 'webdav' && d.port ? String(d.port) : null};
          } catch { return null; }
        })
      );
      if (cancelled) return;
      setServices(prev => {
        const updated = prev.map(s => {
          const result = results.find(r => r?.id === s.id);
          if (!result) return s;
          return {...s, status: result.active ? 'running' : 'stopped', ...(result.port ? {port: result.port} : {})};
        });
        storeSet('SERVICES', updated);
        return updated;
      });
    };
    fetchStatuses();
    const id = setInterval(fetchStatuses, 8000);
    return () => { cancelled = true; clearInterval(id); };
  }, []);

  const toggleSvc = async (id) => {
    const svc    = services.find(s=>s.id===id);
    const enable = svc?.status !== 'running';
    
    // Ustaw loading dla tego serwisu
    setLoadingId(id);
    setErrorId(null);
    setErrorMsg('');
    
    const ep = {
      smb:   '/services/samba/toggle',
      nfs:   '/api/nfs-server/toggle',
      ftp:   '/api/services/ftp-sftp/toggle',
      ssh:   '/services/ssh/toggle',
      rsync: '/services/rsync/toggle',
      webdav:'/services/webdav/toggle',
      iscsi: '/api/iscsi/toggle',
      tm:    null,
    };
    
    let timeoutId = null;
    
    try {
      if (!ep[id]) throw new Error('Przełączanie tej usługi nie jest obsługiwane');
      {
        // Ustaw timeout 15 sekund
        const timeoutPromise = new Promise((_, reject) => {
          timeoutId = setTimeout(() => reject(new Error('Timeout: usługa nie odpowiada')), 15000);
        });
        
        const fetchPromise = fetch(ep[id], {
          method:'POST', credentials:'include',
          headers:{'Content-Type':'application/json'},
          body:JSON.stringify({enable})
        });
        
        const response = await Promise.race([fetchPromise, timeoutPromise]);
        clearTimeout(timeoutId);
        
        const respData = await response.json().catch(() => ({}));
        if (!response.ok || respData.error) {
          throw new Error(respData.error || `HTTP ${response.status}`);
        }
      }
      
      // Optymistyczna aktualizacja stanu
      const updated = services.map(s=>s.id===id ? {...s, status: enable ? 'running' : 'stopped'} : s);
      setServices(updated);
      storeSet('SERVICES', updated);
      
    } catch (err) {
      clearTimeout(timeoutId);
      setErrorId(id);
      setErrorMsg(err.message);
      // Po błędzie przywróć poprzedni stan za chwilę
      setTimeout(async () => {
        try {
          const statusEp = ep[id]?.replace('/toggle', '/status') || `/services/${id}/status`;
          const r = await fetch(statusEp, {credentials:'include'});
          if (r.ok) {
            const d = await r.json();
            const realStatus = d.active ? 'running' : 'stopped';
            const restored = services.map(s => s.id === id ? {...s, status: realStatus} : s);
            setServices(restored);
            storeSet('SERVICES', restored);
          }
        } catch(e) {}
        setLoadingId(null);
      }, 1000);
      return;
    }
    
    // Po 3 sekundach wyczyść loading
    setTimeout(() => {
      setLoadingId(null);
    }, 3000);
  };

  // Mapowanie serwisów do stron konfiguracji
  const configUrls = {
    smb:   'samba',
    nfs:   'nfs',
    ftp:   'ftp_svc',
    ssh:   'ssh_svc',
    tm:    'timemachine',
    rsync: 'rsync_svc',
    webdav:'webdav',
    iscsi: 'iscsi',
  };

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {/* Protokoły */}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Protokoły plików</div><div className="card-sub">Włącz lub wyłącz usługi udostępniania</div></div>
        </div>
        <div className="card-body grid" style={{gridTemplateColumns:'repeat(3,1fr)',gap:12}}>
          {services.map(s => {
            const isLoading = loadingId === s.id;
            const hasError = errorId === s.id;
            const isRunning = s.status === 'running';
            
            return (
              <div key={s.id} style={{
                padding:14,
                background: hasError ? 'color-mix(in oklch, var(--err) 8%, var(--bg-2))' : 'var(--bg-2)',
                border: `1px solid ${hasError ? 'var(--err)' : 'var(--line)'}`,
                borderRadius:8,
                position: 'relative',
                overflow: 'hidden',
              }}>
                {/* Pasek postępu podczas ładowania */}
                {isLoading && (
                  <div style={{
                    position: 'absolute',
                    bottom: 0,
                    left: 0,
                    right: 0,
                    height: 3,
                    background: 'var(--accent)',
                    animation: 'loadingProgress 2s ease-in-out infinite',
                  }}>
                    <div style={{
                      position: 'absolute',
                      left: '-50%',
                      width: '50%',
                      height: '100%',
                      background: 'var(--accent)',
                      opacity: 0.5,
                      animation: 'loadingShimmer 1.2s linear infinite',
                    }}/>
                  </div>
                )}
                
                <div className="row" style={{justifyContent:'space-between'}}>
                  <div className="row gap-sm">
                    <div className="cont-icon" style={{width:32,height:32,fontSize:11}}>{s.id === 'webdav' ? 'DAV' : s.id.toUpperCase().slice(0,3)}</div>
                    <div>
                      <div style={{fontWeight:600}}>{s.name}</div>
                      <div className="mono dim" style={{fontSize:'var(--fs-xs)'}}>port {s.port}</div>
                    </div>
                  </div>
                  <div style={{position:'relative'}}>
                    {isLoading ? (
                      <div style={{
                        width: 48,
                        height: 24,
                        borderRadius: 24,
                        background: 'var(--bg-3)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'center',
                      }}>
                        <div className="spinner" style={{
                          width: 14,
                          height: 14,
                          border: '2px solid var(--fg-dim)',
                          borderTopColor: 'var(--accent)',
                          borderRadius: '50%',
                          animation: 'spin 0.8s linear infinite',
                        }}/>
                      </div>
                    ) : s.toggle === false ? null : (
                      <div className={'toggle' + (isRunning ? ' on' : '')} role="switch" tabIndex={0}
                        aria-checked={isRunning} aria-label={(isRunning ? 'Wyłącz ' : 'Włącz ') + s.name}
                        onClick={() => toggleSvc(s.id)}
                        onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); toggleSvc(s.id); } }}/>
                    )}
                  </div>
                </div>
                
                <div className="dim" style={{fontSize:'var(--fs-xs)',marginTop:8}}>{s.desc}</div>
                
                {hasError && (
                  <div style={{
                    marginTop: 8,
                    fontSize: 10,
                    color: 'var(--err)',
                    background: 'color-mix(in oklch, var(--err) 10%, transparent)',
                    padding: '4px 8px',
                    borderRadius: 4,
                  }}>
                    ⚠️ Błąd: {errorMsg}
                  </div>
                )}
                
                <div className="row" style={{marginTop:10,justifyContent:'space-between',alignItems:'center'}}>
                  <div style={{display:'flex',alignItems:'center',gap:6}}>
                    <span className={`badge ${isRunning ? 'ok' : hasError ? 'err' : ''}`}>
                      <span className={`dot${isRunning ? ' pulse' : ''}`}/>
                      {isLoading ? 'ZMIANA…' : (isRunning ? (s.id === 'tm' ? 'AKTYWNY' : 'RUNNING') : (hasError ? 'BŁĄD' : (s.id === 'tm' ? 'NIESKONFIG.' : 'STOPPED')))}
                    </span>
                    {isLoading && (
                      <span className="dim" style={{fontSize:10}}>proszę czekać…</span>
                    )}
                  </div>
                  <button 
                    className="btn ghost sm" 
                    onClick={() => {
                      const url = configUrls[s.id];
                      if (url && window.navigateTo) {
                        window.navigateTo(url);
                      } else if (url) {
                        window.location.hash = url;
                      } else {
                        window.toast?.info(`Strona konfiguracji dla ${s.name} będzie dostępna wkrótce`);
                      }
                    }}
                    disabled={isLoading}
                  >
                    Konfiguruj →
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
};

// ── SSH keys helper ──────────────────────────────────────────────────────────
const SshKeyList = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [keys, setKeys] = React.useState([]);
  
  React.useEffect(() => {
    fetch('/services/ssh/keys', {credentials:'include'})
      .then(r => r.ok ? r.json() : null)
      .then(data => {
        if (data?.keys && Array.isArray(data.keys)) {
          setKeys(data.keys);
        }
      }).catch(() => {});
  }, []);
  
  if (keys.length === 0) return (
    <div className="dim" style={{fontSize:'var(--fs-sm)'}}>
      Zarządzaj kluczami przez: <span className="chip">~/.ssh/authorized_keys</span>
      <br/><span style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',display:'block',marginTop:4}}>lub użyj terminala → <code>ssh-keygen -t ed25519</code></span>
    </div>
  );
  
  const deleteKey = async (k) => {
    if (!await confirmFn('Usunąć klucz SSH?', `${k.user || ''} ${k.type || ''} ${k.fingerprint || ''}`.trim(), true)) return;
    try {
      const r = await fetch('/services/ssh/keys/delete', {
        method: 'DELETE',
        credentials: 'include',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({user: k.user, key: k.raw}), // pełna linia authorized_keys
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(d.error || `HTTP ${r.status}`);
      setKeys(prev => prev.filter(x => x.raw !== k.raw));
      window.toast?.success('Klucz usunięty');
    } catch (e) {
      window.toast?.error('Błąd usuwania klucza: ' + e.message);
    }
  };

  return (
    <div>
      {confirmEl}
      {keys.map((k, i) => (
        <div key={k.raw || i} className="row" style={{padding:'10px 12px',background:'var(--bg-2)',border:'1px solid var(--line)',borderRadius:6,gap:12,marginBottom:6}}>
          <Icon name="key" size={16}/>
          <div style={{flex:1}}>
            <div style={{fontWeight:500}}>{k.user || '—'} <span className="chip">{k.type || 'ssh'}</span></div>
            <div className="mono dim" style={{fontSize:'var(--fs-xs)'}}>{k.fingerprint || '—'}</div>
          </div>
          <button className="icon-btn" title="Usuń klucz" disabled={!k.raw} onClick={() => deleteKey(k)}><Icon name="trash"/></button>
        </div>
      ))}
    </div>
  );
};

// ── SSH sessions helper ──────────────────────────────────────────────────────
const SshSessions = () => {
  const [conns, setConns] = React.useState([]);
  
  React.useEffect(() => {
    fetch('/services/ssh/connections', {credentials:'include'})
      .then(r => r.ok ? r.json() : null)
      .then(data => {
        if (data?.connections && Array.isArray(data.connections)) {
          setConns(data.connections);
        }
      }).catch(() => {});
  }, []);
  
  if (conns.length === 0) return (
    <div className="card-body dim" style={{fontSize:'var(--fs-sm)'}}>
      Brak aktywnych sesji SSH
    </div>
  );
  
  return (
    <table className="table">
      <thead>
        <tr>
          <th>Użytkownik</th>
          <th>Adres</th>
          <th>Czas</th>
          <th></th>
        </tr>
      </thead>
      <tbody>
        {conns.map((c, i) => (
          <tr key={i}>
            <td style={{fontWeight:500}}>{c.user || '—'}</td>
            <td className="mono">{c.ip || '—'}</td>
            <td className="mono dim">{c.since || '—'}</td>
            <td>
              <button className="btn sm danger" onClick={() => {
                if (c.pid) {
                  fetch('/api/storage/exec-command', {
                    method: 'POST',
                    credentials: 'include',
                    headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify({command: `kill ${c.pid}`}),
                  });
                }
              }}>Kill</button>
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
};

// ── NFS exports helper ───────────────────────────────────────────────────────
const NfsExports = () => {
  const [exports, setExports] = React.useState([]);
  React.useEffect(() => {
    fetch('/api/nfs-server/exports', {credentials:'include'})
      .then(r=>r.ok?r.json():null)
      .then(data=>{
        if (!data) return;
        const list = data.exports||data||[];
        setExports(Array.isArray(list)?list:[]);
      }).catch(()=>{});
  }, []);
  if (exports.length === 0) return (
    <div className="card-body dim" style={{fontSize:'var(--fs-sm)'}}>
      Brak eksportów NFS · dodaj przez przycisk wyżej lub edytuj <span className="chip">/etc/exports</span>
    </div>
  );
  return (
    <table className="table">
      <thead><tr><th>Ścieżka</th><th>Klienci</th><th>Opcje</th><th></th></tr></thead>
      <tbody>
        {exports.map((e,i)=>(
          <tr key={i}>
            <td className="mono">{e.path||e.Path||'—'}</td>
            <td className="mono dim">{e.clients||e.Clients||'*'}</td>
            <td className="mono dim" style={{fontSize:'var(--fs-xs)'}}>{e.options||e.Options||'rw'}</td>
            <td><button className="icon-btn"><Icon name="trash" size={13}/></button></td>
          </tr>
        ))}
      </tbody>
    </table>
  );
};

// ═══════════════════════════════════════════════════════════════════════════
// MEDIA
// ═══════════════════════════════════════════════════════════════════════════


const DEFAULT_MEDIA_SERVERS = [];

const MediaEditModal=({server,onClose,onSave,onLibraries})=>{
 const [form,setForm]=React.useState({...server}),[saving,setSaving]=React.useState(false);
 return <Modal title={'Konfiguracja · '+server.name} onClose={()=>!saving&&onClose()} footer={<><button className="btn" disabled={saving} onClick={onClose}>Anuluj</button><button className="btn primary" disabled={saving} onClick={async()=>{setSaving(true);await onSave(form);setSaving(false);}}>{saving?'Zapisywanie…':'Zapisz'}</button></>}><div className="mw-form">{[['name','Nazwa','text'],['url','Adres serwera','url'],['port','Port','number'],['api_key','Klucz API','password']].map(([key,label,type])=><label key={key}>{label}<input type={type} value={form[key]??''} onChange={e=>setForm({...form,[key]:key==='port'?Number(e.target.value):e.target.value})}/></label>)}<p>Adres localhost oznacza usługę na serwerze Nimbus. Foldery i uprawnienia biblioteki ustawisz w panelu aplikacji.</p></div></Modal>;
};
const Media = () => {
  const [confirmEl,confirmFn]=useConfirm();
  const [configLoaded,setConfigLoaded]=React.useState(false);
  const [selected,setSelected]=React.useState(null),[catalog,setCatalog]=React.useState(false),[statuses,setStatuses]=React.useState({}),[pageError,setPageError]=React.useState(''),[busy,setBusy]=React.useState(''),[result,setResult]=React.useState(null);
  const currentServers=React.useRef([]),refreshLock=React.useRef(false);
  const request=async(url,options={})=>{const controller=new AbortController(),timer=setTimeout(()=>controller.abort(),35000);try{const r=await fetch(url,{credentials:'include',...options,signal:controller.signal});const d=await r.json().catch(()=>({}));if(!r.ok||d.error)throw Error(d.error||'HTTP '+r.status);return d;}catch(e){if(e.name==='AbortError')throw Error('Brak odpowiedzi serwera. Wynik operacji nieznany — odśwież status.');throw e;}finally{clearTimeout(timer);}};
  const [servers, setServers] = React.useState([]);
  currentServers.current=servers;
  const [loading, setLoading] = React.useState(true);
  const [editingServer, setEditingServer] = React.useState(null);
  const [showAddDialog, setShowAddDialog] = React.useState(false);
  const [newServer, setNewServer] = React.useState({ id: '', name: '', port: '', api_key: '', url: '' });
  const [refreshing, setRefreshing] = React.useState(false);
  const [sessionError,setSessionError]=React.useState('');
  const [allStreams, setAllStreams] = React.useState([]);
  const [totalBandwidth, setTotalBandwidth] = React.useState(0);
  // Załaduj konfigurację z API
  const loadMediaConfig = async () => {
    try { const data=await request('/api/media/config');setServers(data.servers||[]);setConfigLoaded(true);setPageError(''); }
    catch(e){setPageError('Nie udało się pobrać konfiguracji: '+e.message);}
    finally{setLoading(false);}
  };
  const saveMediaConfig=async(list)=>{await request('/api/media/config',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({servers:list})});};
  React.useEffect(() => {
    loadMediaConfig();
  }, []);

  // Pobierz wszystkie strumienie z wszystkich serwerów

// Wykryj typ serwera mediów na podstawie id lub name
const detectMediaType = (server) => {
  const s = ((server.type||'')+' '+server.id + ' ' + server.name).toLowerCase();
  if (s.includes('jellyfin')) return 'jellyfin';
  if (s.includes('plex'))     return 'plex';
  if (s.includes('emby'))     return 'emby';
  if (s.includes('navidrome') || s.includes('navi')) return 'navidrome';
  return server.id?.toLowerCase() || '';
};

const fetchAllStreams = async (source=currentServers.current) => {
  if(!Array.isArray(source))source=currentServers.current;
  const streamErrors=[];
  const allStreamsData = [];
  let totalBitrate = 0;
  
  for (const server of source) {
    if (!server.api_key || !server.enabled) continue;
    
    try {
      let url = '';
      if (detectMediaType(server) === 'jellyfin') {
        url = `${server.url}/Sessions?api_key=${server.api_key}`;
      } else if (detectMediaType(server) === 'plex') {
        url = `${server.url}/status/sessions?X-Plex-Token=${server.api_key}`;
      } else if (detectMediaType(server) === 'emby') {
        url = `${server.url}/emby/Sessions?api_key=${server.api_key}`;
      } else {
        continue;
      }
      
      // Użyj oryginalnego fetch (przed interceptorem) dla zewnętrznych URL
      const fetchFn = window._origFetch || window.fetch;
      const ctrl=new AbortController(),timer=setTimeout(()=>ctrl.abort(),8000);let res;try{res=await fetchFn('/api/media/proxy/'+encodeURIComponent(server.id)+'?action=sessions',{credentials:'include',signal:ctrl.signal,headers:{Accept:'application/json'}});}finally{clearTimeout(timer);}
      if (!res.ok) {
        streamErrors.push(server.name+': HTTP '+res.status);
        continue;
      }
      
      const data = await res.json();
      

if (['jellyfin','emby'].includes(detectMediaType(server)) && Array.isArray(data)) {
  for (const s of data) {
    if (s.NowPlayingItem) {
      const item = s.NowPlayingItem;
      
      // MediaStreams jest BEZPOŚREDNIO w NowPlayingItem, nie w MediaSources!
      const mediaStreams = item.MediaStreams;
      
      let bitrate = 0;
      let quality = '—';
      let displayTitle = '—';
      
      if (mediaStreams && Array.isArray(mediaStreams)) {
        const videoStream = mediaStreams.find(m => m.Type === 'Video');
        if (videoStream) {
          // Bitrate ze strumienia wideo
          bitrate = videoStream.BitRate || 0;
          
          // DisplayTitle np. "404p MPEG4 SDR"
          if (videoStream.DisplayTitle) {
            displayTitle = videoStream.DisplayTitle;
            quality = displayTitle;
          }
          // Jeśli nie ma DisplayTitle, zbuduj z Height i Codec
          else if (videoStream.Height) {
            const height = videoStream.Height;
            const codec = videoStream.Codec ? videoStream.Codec.toUpperCase() : '';
            
            if (height >= 2160) quality = '4K';
            else if (height >= 1440) quality = '1440p';
            else if (height >= 1080) quality = '1080p';
            else if (height >= 720) quality = '720p';
            else quality = `${height}p`;
            
            if (codec) quality = `${quality} ${codec}`;
          }
        }
      }
      
      // Jeśli nadal brak bitrate, spróbuj z TranscodingInfo
      if (bitrate === 0 && s.TranscodingInfo) {
        bitrate = s.TranscodingInfo.Bitrate || 0;
      }
      
      totalBitrate += bitrate;
      
      allStreamsData.push({
        server: server.name,
        serverId: server.id,
        sessionId: s.Id,
        user: s.UserName || '—',
        userInitial: (s.UserName || '?').charAt(0).toUpperCase(),
        title: item.Name || '—',
        year: item.ProductionYear || '',
        device: s.DeviceName || '—',
        quality: quality,
        bitrate: bitrate,
        bitrateText: bitrate > 0 ? `${(bitrate / 1000).toFixed(1)} Mb/s` : '—',
        transcode: s.TranscodingInfo?.IsTranscoding || false,
        progress: s.PlayState?.PositionTicks ? (s.PlayState.PositionTicks / item.RunTimeTicks * 100) : 0,
        progressCurrent: s.PlayState?.PositionTicks || 0,
        progressTotal: item?.RunTimeTicks || 0,
        progressText: formatProgress(s.PlayState?.PositionTicks, item?.RunTimeTicks)
      });
    }
  }
} else if (detectMediaType(server) === 'plex' && data.MediaContainer?.Metadata) {
        for (const s of data.MediaContainer.Metadata) {
          const media = s.Media?.[0];
          let bitrate = media?.bitrate ? media.bitrate * 1000 : 0;
          totalBitrate += bitrate;
          
          let quality = media?.videoResolution || 'SD';
          if (media?.width && media?.height) {
            if (media.width >= 3840) quality = '4K';
            else if (media.width >= 2560) quality = '1440p';
            else if (media.width >= 1920) quality = '1080p';
            else if (media.width >= 1280) quality = '720p';
            else quality = `${media.height}p`;
          }
          
          allStreamsData.push({
            server: server.name,
            serverId: server.id,
            sessionId: s.sessionKey,
            user: s.User?.title || '—',
            userInitial: (s.User?.title || '?').charAt(0).toUpperCase(),
            title: s.title || '—',
            year: s.year || '',
            device: s.Player?.title || '—',
            quality: quality,
            bitrate: bitrate,
            bitrateText: bitrate > 0 ? `${Math.round(bitrate / 1000000)} Mb/s` : '—',
            transcode: s.TranscodeSession !== undefined,
            progress: (s.viewOffset || 0) / (s.duration || 1) * 100,
            progressCurrent: s.viewOffset || 0,
            progressTotal: s.duration || 0,
            progressText: formatProgress(s.viewOffset, s.duration)
          });
        }
      }
    } catch (e) {
      streamErrors.push(server.name+': nie udało się odczytać sesji (połączenie lub CORS).');
    }
  }
  
  setSessionError(streamErrors.join(' · '));
  setAllStreams(allStreamsData);
  setTotalBandwidth(totalBitrate);
  
  // Aktualizuj licznik strumieni w serwerach
  const streamsByServer = {};
  for (const s of allStreamsData) {
    streamsByServer[s.serverId] = (streamsByServer[s.serverId] || 0) + 1;
  }
  
  setServers(prev=>prev.map(s=>({...s,active_streams:streamsByServer[s.id]||0})));
  return allStreamsData;
};
  
    const fetchSessionDetails = async (server, sessionId) => {
	  if (!server.api_key) return null;
	  
	  try {
		const url = `${server.url}/Sessions/${sessionId}?api_key=${server.api_key}`;
		const res = await fetch(url);
		if (!res.ok) return null;
		return await res.json();
	  } catch (e) {
		return null;
	  }
	};
  
  // Formatuj postęp (HH:MM:SS / HH:MM:SS)
  const formatProgress = (position, duration) => {
    if (!position || !duration) return '—';
    const posSec = Math.floor(position / 10000000);
    const durSec = Math.floor(duration / 10000000);
    return `${formatTime(posSec)} / ${formatTime(durSec)}`;
  };
  
  const formatTime = (seconds) => {
    const h = Math.floor(seconds / 3600);
    const m = Math.floor((seconds % 3600) / 60);
    const s = seconds % 60;
    if (h > 0) return `${h}:${m.toString().padStart(2, '0')}:${s.toString().padStart(2, '0')}`;
    return `${m}:${s.toString().padStart(2, '0')}`;
  };

  // Odśwież status wszystkich serwerów
  const refreshAllStatus = async () => {
    if(refreshLock.current)return;refreshLock.current=true;setRefreshing(true);
    try {const state=await request('/api/media/status/all');setStatuses(state);setPageError('');const updated=currentServers.current.map(s=>({...s,enabled:state[s.id]?.active===true,version:state[s.id]?.version||s.version}));setServers(updated);await fetchAllStreams(updated);}
    catch(e){setStatuses({});setPageError('Nie udało się odświeżyć stanu: '+e.message);}
    finally{refreshLock.current=false;setRefreshing(false);}
  };
  // Odświeżaj status co 15 sekund
  React.useEffect(() => {
    if (servers.length > 0) {
      refreshAllStatus();
      const interval = setInterval(refreshAllStatus, 15000);
      return () => clearInterval(interval);
    }
  }, [servers.length]);

  // Akcja start/stop/restart
  const doAction=async(id,action)=>{
   if(busy)return;setBusy(id+':'+action);setResult({text:'Wykonywanie operacji…'});
   try{await request('/api/media/'+encodeURIComponent(id)+'/'+action,{method:'POST'});setResult({text:'Operacja zakończona. Odświeżanie stanu…'});await refreshAllStatus();}
   catch(e){setResult({error:true,text:e.message});}finally{setBusy('');}
  };
  // Zapisz edycję serwera
  const saveServerConfig=async(server)=>{
   const updated=currentServers.current.map(s=>s.id===server.id?server:s);
   try{await saveMediaConfig(updated);setServers(updated);setEditingServer(null);setResult({text:'Konfiguracja zapisana.'});return true;}
   catch(e){setResult({error:true,text:'Nie zapisano konfiguracji: '+e.message});window.toast?.error(e.message);return false;}
  };
  // Dodaj nowy serwer
  const addNewServer = async () => {
    if (!newServer.id || !newServer.name || servers.some(s=>s.id===newServer.id)) {
      window.toast?.error('Podaj nazwę i unikalny identyfikator serwera');
      return;
    }
    const server = {
      ...newServer,
      enabled: false,
      version: '—',
      libraries: [],
      active_streams: 0,
      transcode: false
    };
    const updated = [...servers, server];
    try{await saveMediaConfig(updated);}catch(e){window.toast?.error(e.message);setResult({error:true,text:e.message});return;}
    setServers(updated);
    setShowAddDialog(false);
    setNewServer({ id: '', name: '', port: '', api_key: '', url: '' });
  };

  // Usuń serwer
  const removeServer = async (id) => {
    if(busy)return;
    if(!await confirmFn(`Usunąć połączenie ${id} z Nimbusa?`, 'Aplikacja i jej biblioteki pozostaną na serwerze.',true))return;
    setBusy(id+':remove');setResult(null);
    try{await request('/api/media/'+encodeURIComponent(id)+'/config',{method:'DELETE'});setServers(prev=>prev.filter(s=>s.id!==id));setSelected(prev=>prev===id?null:prev);setResult({text:'Połączenie zostało usunięte z Nimbusa.'});}
    catch(e){setResult({error:true,text:'Nie usunięto połączenia: '+e.message});}
    finally{setBusy('');}
  };

  // Zatrzymaj strumień (tylko Jellyfin/Emby)
  const stopStream = async (serverId, sessionId) => {
    const server = servers.find(s => s.id === serverId);
    if (!server || !server.api_key) return;
    
    try {
      if (!['jellyfin','emby'].includes(detectMediaType(server))) return;
      await request('/api/media/proxy/'+encodeURIComponent(serverId)+'?action=stop&id='+encodeURIComponent(sessionId),{method:'POST'});
      setTimeout(refreshAllStatus, 1000);
    } catch (e) {
      window.toast?.error(e.message);setResult({error:true,text:e.message});
    }
  };
  
  const fetchLibraries = async (server) => {
  if (!server.api_key) {
    window.toast?.error('Brak klucza API - najpierw skonfiguruj klucz API w edycji');
    return;
  }
  
  try {
    let url = '';
    if (detectMediaType(server) === 'jellyfin') {
      url = `${server.url}/Library/VirtualFolders?api_key=${server.api_key}`;
    } else if (detectMediaType(server) === 'plex') {
      url = `${server.url}/library/sections?X-Plex-Token=${server.api_key}`;
    } else if (detectMediaType(server) === 'emby') {
      url = `${server.url}/emby/Library/VirtualFolders?api_key=${server.api_key}`;
    } else {
      window.toast?.error(`Nieznany typ serwera: ${server.id} — ustaw id na: jellyfin, plex, emby lub navidrome`); return;
      return;
    }
    
    const res = await fetch('/api/media/proxy/'+encodeURIComponent(server.id)+'?action=libraries',{credentials:'include'});
    if (!res.ok) {
      window.toast?.error(`Błąd pobierania bibliotek: ${res.status}`); return;
      return;
    }
    
    const data = await res.json();
    let libraries = [];
    
    if (detectMediaType(server) === 'plex' && data.MediaContainer?.Directory) {
      libraries = data.MediaContainer.Directory.map(d => ({ 
        id: d.key, 
        name: d.title, 
        type: d.type 
      }));
    } else if (Array.isArray(data)) {
      libraries = data.map(d => ({ 
        id: d.Id || d.id, 
        name: d.Name || d.name,
        type: d.Type || d.type
      }));
    }
    
    // Zapisz biblioteki w serwerze
    const updatedServers = currentServers.current.map(s =>
      s.id === server.id ? { ...s, libraries } : s
    );
    await saveMediaConfig(updatedServers);
    setServers(updatedServers);
    window.toast?.success(`Pobrano ${libraries.length} bibliotek · ${server.name}`);
    
  } catch (e) {
    window.toast?.error('Błąd: ' + e.message);
  }
};

// Odśwież bibliotekę
const refreshLibrary = async (server, libraryId) => {
  if (!server.api_key) {
    window.toast?.error('Brak klucza API');
    return;
  }
  
  try {
    let url = '';
    if (detectMediaType(server) === 'jellyfin') {
      url = `${server.url}/Library/Refresh?api_key=${server.api_key}`;
    } else if (detectMediaType(server) === 'plex') {
      url = `${server.url}/library/sections/${libraryId}/refresh?X-Plex-Token=${server.api_key}`;
    } else if (detectMediaType(server) === 'emby') {
      url = `${server.url}/emby/Library/Refresh?api_key=${server.api_key}`;
    } else {
      return;
    }
    
    const res = await fetch('/api/media/proxy/'+encodeURIComponent(server.id)+'?action=refresh&id='+encodeURIComponent(libraryId), { method: 'POST',credentials:'include' });
    if (res.ok) {
      window.toast?.success('Odświeżanie biblioteki rozpoczęte');
    } else {
      window.toast?.error('Błąd HTTP: ' + res.status);
    }
  } catch (e) {
    window.toast?.error('Błąd: ' + e.message);
  }
};

  // Dialog dodawania nowego serwera
  const renderAddServerModal = () => {
    const inputStyle = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5,
      padding: '6px 10px', color: 'var(--fg)', fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-sm)', outline: 'none', width: '100%' };
    
    return (
      <Modal title="Dodaj serwer multimediów" sub="Jellyfin, Plex, Emby, Navidrome..." onClose={() => setShowAddDialog(false)} width={520}
        footer={<><button className="btn sm ghost" onClick={() => setShowAddDialog(false)}>Anuluj</button><button className="btn sm primary" onClick={addNewServer}>Dodaj</button></>}>
        <Field label="ID (unikalny identyfikator)">
          <input style={inputStyle} value={newServer.id} onChange={e => setNewServer({ ...newServer, id: e.target.value.toLowerCase().replace(/[^a-z0-9_-]/g, '') })} placeholder="jellyfin" />
        </Field>
        <Field label="Nazwa wyświetlana">
          <input style={inputStyle} value={newServer.name} onChange={e => setNewServer({ ...newServer, name: e.target.value })} placeholder="Jellyfin" />
        </Field>
        <Field label="Port">
          <input style={inputStyle} type="number" value={newServer.port} onChange={e => setNewServer({ ...newServer, port: parseInt(e.target.value) || 0 })} placeholder="8096" />
        </Field>
        <Field label="URL">
          <input style={inputStyle} value={newServer.url} onChange={e => setNewServer({ ...newServer, url: e.target.value })} placeholder="http://localhost:8096" />
        </Field>
        <Field label="Klucz API (opcjonalnie)">
          <input style={inputStyle} value={newServer.api_key} onChange={e => setNewServer({ ...newServer, api_key: e.target.value })} type="password" />
        </Field>
      </Modal>
    );
  };

  if (loading) {
    return (
      <div className="card" style={{ padding: 40, textAlign: 'center', color: 'var(--fg-dim)' }}>
        <span className="dot pulse" style={{ display: 'inline-block', marginRight: 8 }} />
        Ładowanie konfiguracji serwerów multimediów…
      </div>
    );
  }

  if(!configLoaded)return <div className="mw-error" role="alert"><p>{pageError||'Konfiguracja niedostępna.'}</p><button className="btn" onClick={loadMediaConfig}>Spróbuj ponownie</button></div>;
  const enabledCount = servers.filter(s => s.enabled).length;
  const totalStreams = allStreams.length;
  const bandwidthText = totalBandwidth > 0 ? `${Math.round(totalBandwidth / 1000000)} Mb/s` : '0 Mb/s';

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {confirmEl}
      <window.MediaWorkspace servers={servers} statuses={statuses} selected={selected} onSelect={setSelected} catalog={catalog} onCatalog={setCatalog} onEdit={setEditingServer} onAdd={()=>setShowAddDialog(true)} onRemove={removeServer} onAction={doAction} busy={busy} result={result} error={pageError} onRefresh={refreshAllStatus} refreshing={refreshing} onLibraries={fetchLibraries} onLibraryRefresh={refreshLibrary} onConnect={async c=>{const list=currentServers.current;if(list.some(s=>s.container_id===c.container_id))return;const item={id:c.id,name:c.name,type:c.type,container_id:c.container_id,url:c.url,port:Number(new URL(c.url).port),api_key:'',libraries:[]};const next=[...list,item];await saveMediaConfig(next);setServers(next);setSelected(item.id);setCatalog(false);setResult({text:'Kontener połączony. Dodaj klucz API w konfiguracji.'});}} onInstalled={async app=>{let list=currentServers.current;if(!list.some(s=>s.id===app.id))list=[...list,{id:app.id,name:app.name,port:app.port,url:'http://localhost:'+app.port,api_key:'',libraries:[]}];await saveMediaConfig(list);setServers(list);setSelected(app.id);await refreshAllStatus();}}/>
      {sessionError&&<div className="mw-error" role="status">{sessionError}</div>}
      <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">Aktywne strumienie</div>
            <div className="card-sub">{totalStreams} · {totalBandwidth > 0 ? `${Math.round(totalBandwidth / 1000000)} Mb/s` : '0 Mb/s'}</div>
          </div>
          <div className="card-actions">
            <button className="btn sm" onClick={fetchAllStreams}>
              <Icon name="refresh" size={12} /> Odśwież
            </button>
          </div>
        </div>
        
        {totalStreams === 0 ? (
          <div style={{ padding: 40, textAlign: 'center', color: 'var(--fg-dim)' }}>
            {refreshing ? (
              <><span className="dot pulse" style={{ display: 'inline-block', marginRight: 8 }} />Sprawdzanie aktywnych strumieni...</>
            ) : (
              sessionError?'Nie udało się potwierdzić wszystkich sesji.':!servers.some(s=>s.enabled&&s.api_key&&['jellyfin','plex','emby'].includes(detectMediaType(s)))?'Połącz API aktywnego serwera, aby odczytać sesje.':'Brak aktywnych strumieni'
            )}
          </div>
        ) : (
          <table className="table">
            <thead>
              <tr>
                <th>Użytkownik</th>
                <th>Tytuł</th>
                <th>Urządzenie</th>
                <th>Jakość</th>
                <th>Tryb</th>
                <th>Postęp</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {allStreams.map((stream, idx) => (
                <tr key={idx}>
                  <td>
                    <span className="row gap-sm">
                      <div className="avatar" style={{ width: 24, height: 24, fontSize: 10 }}>{stream.userInitial}</div>
                      {stream.user}
                    </span>
                  </td>
                  <td style={{ fontWeight: 500 }}>
                    {stream.title}
                    {stream.year && <span className="dim" style={{ marginLeft: 6 }}>({stream.year})</span>}
                  </td>
                  <td className="dim">{stream.device}</td>
                  <td className="mono">{stream.quality !== '—' ? stream.quality : '?p'} · {stream.bitrateText !== '—' ? stream.bitrateText : '—'}</td>
                  <td>
                    {stream.transcode 
                      ? <span className="badge warn">Transkodowanie</span>
                      : <span className="badge ok">Direct Play</span>}
                  </td>
                  <td style={{ width: 200 }}>
                    <div className="bar"><i style={{ width: Math.min(100, stream.progress) + '%' }} /></div>
                    <div className="mono dim" style={{ fontSize: 10, marginTop: 2 }}>{stream.progressText}</div>
                  </td>
                  <td>
                    {(['jellyfin','emby'].includes(detectMediaType(servers.find(s=>s.id===stream.serverId)||{}))) && (
                      <button className="btn sm ghost" onClick={() => stopStream(stream.serverId, stream.sessionId)} title="Zatrzymaj strumień">
                        <Icon name="stop" size={12} />
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      {editingServer && <MediaEditModal key={editingServer.id} server={editingServer} onClose={() => setEditingServer(null)} onSave={saveServerConfig} onLibraries={fetchLibraries}/>}
      {showAddDialog && renderAddServerModal()}
    </div>
  );
};

// ── Export ────────────────────────────────────────────────────────────────────
window.useConfirm = useConfirm;
window.DockerLegacyTabs = { images: DockerImages, networks: DockerNetworks, volumes: DockerVolumes, templates: DockerTemplates };
window.DockerNewContainer = NewContainerDialog;
window.Network      = Network;
window.FileServices = FileServices;
window.Media        = Media;

// ── NetworkFirewall — prawdziwe API UFW ───────────────────────────────────────
const NetworkFirewall = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [rules,     setRules]     = React.useState([]);
  const [f2bJails,  setF2bJails]  = React.useState([]);
  const [ufwActive, setUfwActive] = React.useState(null);
  const [loading,   setLoading]   = React.useState(true);
  const [showAdd,   setShowAdd]   = React.useState(false);
  const [newRule,   setNewRule]   = React.useState({action:'allow', port:'', proto:'tcp', from:'any', comment:''});
  const [saving,    setSaving]    = React.useState(false);

  const load = async () => {
    setLoading(true);
    try {
      const [statusR, rulesR, f2bR] = await Promise.all([
        fetch('/network/firewall/status',   {credentials:'include'}),
        fetch('/network/firewall/rules',    {credentials:'include'}),
        fetch('/api/system/fail2ban-status',{credentials:'include'}).catch(()=>null),
      ]);
      if (statusR.ok) { const d = await statusR.json(); setUfwActive(d.active); }
      if (rulesR.ok) {
        const d = await rulesR.json();
        // Parse raw UFW numbered output: [ 1] 22/tcp ALLOW IN Anywhere
        const raw = (d.rules || []);
        const parsed = raw.map(line => {
          const m = line.match(/\[\s*(\d+)\]\s+(\S+)\s+(ALLOW|DENY|REJECT|LIMIT)\s+(IN|OUT|FWD)?\s*(.*)/i);
          if (!m) return null;
          return { num: m[1], port: m[2], action: m[3].toLowerCase(), dir: m[4]||'IN', from: m[5]||'any' };
        }).filter(Boolean);
        setRules(parsed.length ? parsed : raw.map((r,i)=>({num:i+1, port:'—', action:'allow', dir:'IN', from:r})));
      }
      if (f2bR?.ok) { const d = await f2bR.json(); setF2bJails(d.jails||[]); }
    } finally { setLoading(false); }
  };

  React.useEffect(() => { load(); }, []);

  const checkResp = async (r) => {
    if (r.ok) return;
    const t = await r.text().catch(()=> '');
    let d = null; try { d = JSON.parse(t); } catch {}
    throw new Error(d?.error || t.trim().slice(0,300) || `HTTP ${r.status}`);
  };

  const toggleUfw = async () => {
    const action = ufwActive ? 'disable' : 'enable';
    if (action === 'enable') {
      if (!await confirmFn('Włączyć UFW?',
        'Upewnij się, że istnieje reguła zezwalająca na SSH (np. 22/tcp ALLOW) oraz na port panelu Nimbus. W przeciwnym razie możesz utracić zdalny dostęp do serwera.', false)) return;
    } else {
      if (!await confirmFn('Wyłączyć UFW?', 'Serwer przestanie filtrować ruch przychodzący.', true)) return;
    }
    try {
      await checkResp(await fetch('/network/firewall/status/'+action, {method:'POST',credentials:'include'}));
      window.toast?.success(action === 'enable' ? 'UFW włączony' : 'UFW wyłączony');
    } catch (e) {
      window.toast?.error('Nie udało się zmienić stanu UFW: '+e.message);
    }
    load();
  };

  const deleteRule = async (rule) => {
    if (!await confirmFn(`Usunąć regułę #${rule.num}?`, `${rule.action.toUpperCase()} ${rule.port} ${rule.dir} ${rule.from}`, true)) return;
    try {
      await checkResp(await fetch('/network/firewall/rules/'+rule.num, {method:'DELETE',credentials:'include'}));
      window.toast?.success('Reguła usunięta');
    } catch (e) {
      window.toast?.error('Błąd usuwania reguły: '+e.message);
    }
    load(); // numery reguł UFW przesuwają się po każdym usunięciu
  };

  const addRule = async () => {
    setSaving(true);
    try {
      await checkResp(await fetch('/network/firewall/rules', {
        method:'POST', credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify(newRule),
      }));
      setShowAdd(false);
      setNewRule({action:'allow',port:'',proto:'tcp',from:'any',comment:''});
      load();
    } catch (e) {
      window.toast?.error('Błąd dodawania reguły: '+e.message);
    } finally { setSaving(false); }
  };

  const inpSt = {background:'var(--bg-2)',border:'1px solid var(--line-strong)',borderRadius:5,
    padding:'5px 10px',color:'var(--fg)',fontFamily:'var(--font-mono)',fontSize:'var(--fs-sm)',outline:'none'};

  if (loading) return (
    <div style={{padding:60,textAlign:'center',color:'var(--fg-dim)'}}>
      <div style={{width:18,height:18,border:'2px solid var(--line-strong)',borderTopColor:'var(--accent)',
        borderRadius:'50%',animation:'_spin .6s linear infinite',margin:'0 auto 12px'}}/>
      <div style={{fontFamily:'var(--font-mono)',fontSize:'var(--fs-sm)'}}>Sprawdzanie UFW…</div>
    </div>
  );

  if (ufwActive === false && rules.length === 0) return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}
      <div className="card" style={{padding:40,textAlign:'center'}}>
        <Icon name="shield" size={48} style={{opacity:.2,display:'block',margin:'0 auto 20px'}}/>
        <div style={{fontWeight:700,fontSize:'var(--fs-lg)',marginBottom:10}}>UFW Firewall jest wyłączony</div>
        <div style={{color:'var(--fg-muted)',fontSize:'var(--fs-sm)',marginBottom:24}}>
          Zapora sieciowa nie jest aktywna. Włącz ją aby chronić serwer.
        </div>
        <button className="btn primary" onClick={toggleUfw} style={{padding:'9px 24px'}}>
          <Icon name="shield" size={14}/> Włącz UFW
        </button>
      </div>
    </div>
  );

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}
      <div className="grid grid-4">
        <div className="kpi">
          <div className="kpi-label">STATUS UFW</div>
          <div className="kpi-value" style={{fontSize:18,color:ufwActive?'var(--ok)':'var(--err)'}}>
            {ufwActive?'AKTYWNY':'NIEAKTYWNY'}
          </div>
          <div className="kpi-foot">
            <button className="btn sm" onClick={toggleUfw}>{ufwActive?'Wyłącz':'Włącz'}</button>
          </div>
        </div>
        <div className="kpi">
          <div className="kpi-label">REGUŁY</div>
          <div className="kpi-value">{rules.length}</div>
          <div className="kpi-foot"><span>skonfigurowanych</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">ALLOW</div>
          <div className="kpi-value" style={{color:'var(--ok)'}}>{rules.filter(r=>r.action==='allow').length}</div>
          <div className="kpi-foot"><span>przepuszczane</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">DENY/REJECT</div>
          <div className="kpi-value" style={{color:'var(--err)'}}>{rules.filter(r=>r.action!=='allow').length}</div>
          <div className="kpi-foot"><span>blokowane</span></div>
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Reguły UFW</div><div className="card-sub">ufw status numbered</div></div>
          <div className="card-actions">
            <button className="btn sm" onClick={load}><Icon name="refresh" size={11}/> Odśwież</button>
            <button className="btn sm primary" onClick={()=>setShowAdd(s=>!s)}><Icon name="plus" size={12}/> Reguła</button>
          </div>
        </div>
        {showAdd && (
          <div style={{padding:'12px 16px',borderBottom:'1px solid var(--line)',background:'var(--bg-2)',
            display:'grid',gridTemplateColumns:'1fr 1fr 1fr 1fr 1fr auto',gap:10,alignItems:'end'}}>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Akcja</div>
              <select style={inpSt} value={newRule.action} onChange={e=>setNewRule(r=>({...r,action:e.target.value}))}>
                <option value="allow">ALLOW</option>
                <option value="deny">DENY</option>
                <option value="reject">REJECT</option>
                <option value="limit">LIMIT</option>
              </select>
            </div>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Port</div>
              <input style={inpSt} value={newRule.port} onChange={e=>setNewRule(r=>({...r,port:e.target.value}))} placeholder="22"/>
            </div>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Protokół</div>
              <select style={inpSt} value={newRule.proto} onChange={e=>setNewRule(r=>({...r,proto:e.target.value}))}>
                <option>tcp</option><option>udp</option><option>any</option>
              </select>
            </div>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Źródło</div>
              <input style={inpSt} value={newRule.from} onChange={e=>setNewRule(r=>({...r,from:e.target.value}))} placeholder="any"/>
            </div>
            <div>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:4}}>Komentarz</div>
              <input style={inpSt} value={newRule.comment} onChange={e=>setNewRule(r=>({...r,comment:e.target.value}))} placeholder="opcjonalny"/>
            </div>
            <div className="row gap-sm" style={{paddingBottom:1}}>
              <button className="btn sm primary" onClick={addRule} disabled={saving||!newRule.port}>
                {saving?'…':'Dodaj'}
              </button>
              <button className="btn sm" onClick={()=>setShowAdd(false)}>✕</button>
            </div>
          </div>
        )}
        {rules.length === 0
          ? <div style={{padding:32,textAlign:'center',color:'var(--fg-dim)',fontSize:'var(--fs-sm)'}}>
              Brak reguł UFW lub UFW nie jest zainstalowany
            </div>
          : <table className="table">
              <thead><tr><th>#</th><th>Akcja</th><th>Port/Usługa</th><th>Kierunek</th><th>Źródło</th><th></th></tr></thead>
              <tbody>
                {rules.map(r=>(
                  <tr key={r.num}>
                    <td className="mono dim">{r.num}</td>
                    <td><span className={'badge '+(r.action==='allow'?'ok':'err')}>{r.action.toUpperCase()}</span></td>
                    <td className="mono">{r.port}</td>
                    <td className="mono dim">{r.dir}</td>
                    <td className="mono dim">{r.from}</td>
                    <td><button className="icon-btn" title="Usuń regułę" onClick={()=>deleteRule(r)}><Icon name="trash" size={13}/></button></td>
                  </tr>
                ))}
              </tbody>
            </table>
        }
      </div>

      {f2bJails.length > 0 && (
        <div className="card">
          <div className="card-head"><div className="card-title">Fail2Ban · aktywne banki</div></div>
          <table className="table">
            <thead><tr><th>Jail</th><th>Status</th><th>Zbanowanych</th><th>Prób</th></tr></thead>
            <tbody>
              {f2bJails.map((j,i)=>(
                <tr key={i}>
                  <td className="mono">{j.name||j}</td>
                  <td><span className={'badge '+(j.active?'ok':'')}>{j.active?'aktywny':'nieaktywny'}</span></td>
                  <td className="mono" style={{color:j.banned>0?'var(--err)':'var(--fg)'}}>{j.banned||0}</td>
                  <td className="mono dim">{j.failed||0}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
};

// ── ProxyRouteForm — zewnętrzny komponent (unikamy utraty focusu) ─────────────
const ProxyRouteForm = ({ form, setF, editItem, applying, onCancel, onSave }) => {
  const [certOptions, setCertOptions] = React.useState([]);
  const [certLoading, setCertLoading] = React.useState(false);
  React.useEffect(() => { if (!form.ssl || form.tls_mode !== 'custom') return; setCertLoading(true); fetch('/api/proxy/certificates',{credentials:'include'}).then(r=>r.ok?r.json():Promise.reject(new Error('Nie można pobrać certyfikatów'))).then(d=>setCertOptions(d.certificates||[])).catch(()=>setCertOptions([])).finally(()=>setCertLoading(false)); }, [form.ssl, form.tls_mode]);
  const mono = {fontFamily:'var(--font-mono)', fontSize:'var(--fs-xs)'};
  const inpSt = {background:'var(--bg-2)', border:'1px solid var(--line-strong)',
    borderRadius:6, padding:'6px 10px', color:'var(--fg)', ...mono, outline:'none', width:'100%'};

  const Toggle2 = ({label, k}) => (
    <div style={{display:'flex',alignItems:'center',gap:8,cursor:'pointer'}} onClick={()=>setF(k,!form[k])}>
      <div className={'toggle'+(form[k]?' on':'')} style={{transform:'scale(0.8)',flexShrink:0}}/>
      <span style={{fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>{label}</span>
    </div>
  );

  return (
    <div style={{background:'var(--bg-2)',border:'1px solid var(--line-strong)',
      borderRadius:10,padding:20,marginBottom:16}}>
      <div style={{fontWeight:600,fontSize:'var(--fs-base)',marginBottom:14}}>
        {editItem ? 'Edytuj trasę' : 'Nowa trasa reverse proxy'}
      </div>
      <div style={{display:'grid',gridTemplateColumns:'1fr 1fr',gap:12,marginBottom:12}}>
        <div>
          <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:5,textTransform:'uppercase',letterSpacing:'.04em'}}>Domena</div>
          <input style={inpSt} value={form.domain} onChange={e=>setF('domain',e.target.value)}
            placeholder="app.nasserver.pl" autoFocus/>
        </div>
        <div>
          <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:5,textTransform:'uppercase',letterSpacing:'.04em'}}>Cel (IP:port)</div>
          <input style={inpSt} value={form.target} onChange={e=>setF('target',e.target.value)}
            placeholder="192.168.1.23:7878"/>
        </div>
        <div style={{gridColumn:'1 / -1',padding:12,background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:8}}>
          <div style={{fontSize:'var(--fs-xs)',fontWeight:600,marginBottom:8}}>TLS połączenia z backendem (iLO / iDRAC / inne HTTPS)</div>
          <div style={{display:'flex',gap:16,flexWrap:'wrap',marginBottom:8}}>
            <div style={{display:'flex',alignItems:'center',gap:8,cursor:'pointer'}} onClick={()=>setF('upstream_tls_insecure',!form.upstream_tls_insecure)}>
              <div className={'toggle'+(form.upstream_tls_insecure?' on':'')} style={{transform:'scale(0.8)',flexShrink:0}}/>
              <span style={{fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>Akceptuj certyfikat self-signed (bez weryfikacji)</span>
            </div>
          </div>
          <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:5}}>Ścieżka do własnego CA (PEM) – opcjonalnie</div>
          <input style={inpSt} value={form.upstream_ca_file||''} onChange={e=>setF('upstream_ca_file',e.target.value)}
            placeholder="/etc/nimbus/proxy-ca/idrac-ca.pem"/>
          <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginTop:6,lineHeight:1.5}}>
            Domyślnie certyfikat backendu jest weryfikowany. Wybierz jedną metodę: zaufany CA systemowy/własny albo wyjątek dla certyfikatu self-signed.
          </div>
        </div>
      </div>
      <div>
        <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginBottom:5,textTransform:'uppercase',letterSpacing:'.04em'}}>Opis (opcjonalny)</div>
        <input style={inpSt} value={form.comment} onChange={e=>setF('comment',e.target.value)}
          placeholder="np. Radarr — biblioteka filmów"/>
      </div>
      <div style={{display:'flex',gap:20,marginTop:14,flexWrap:'wrap'}}>
        <Toggle2 label="SSL / HTTPS" k="ssl"/>
        <Toggle2 label="Wymuszaj HTTPS (redirect 80→443)"  k="https"/>
        <Toggle2 label="WebSocket proxy"                    k="ws_proxy"/>
      </div>
      {form.ssl && (
        <div style={{marginTop:14,padding:14,background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:8}}>
          <div style={{fontSize:'var(--fs-xs)',fontWeight:600,marginBottom:8}}>Metoda certyfikatu TLS</div>
          <div style={{display:'flex',gap:8,marginBottom:12}}>
            <button type="button" className={'btn sm '+((form.tls_mode||'acme')==='acme'?'primary':'')} onClick={()=>setF('tls_mode','acme')}>Let's Encrypt (ACME)</button>
            <button type="button" className={'btn sm '+(form.tls_mode==='custom'?'primary':'')} onClick={()=>setF('tls_mode','custom')}>Własny certyfikat</button>
          </div>
          {(form.tls_mode||'acme')==='acme' ? <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>Automatyczne wystawianie i odnawianie. HTTP-01 wymaga publicznego DNS oraz portu TCP 80.</div> :
            <div style={{display:'grid',gap:8}}>
              <select style={inpSt} value={form.cert_file||''} onChange={e=>{const c=certOptions.find(x=>x.cert_file===e.target.value);setF('cert_file',c?.cert_file||'');setF('key_file',c?.key_file||'');}}>
                <option value="">{certLoading?'Skanowanie certyfikatów…':'Wybierz certyfikat z serwera…'}</option>
                {certOptions.map(c=><option key={c.cert_file} value={c.cert_file}>{c.name} · ważny do {new Date(c.expires_at).toLocaleDateString('pl-PL')}</option>)}
              </select>
              {!certLoading && certOptions.length===0 && <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>Nie znaleziono gotowych par certyfikat + klucz w obsługiwanych katalogach systemowych.</div>}
            </div>}
        </div>
      )}
      <div style={{display:'flex',gap:8,marginTop:16,justifyContent:'flex-end'}}>
        <button className="btn" onClick={onCancel}>Anuluj</button>
        <button className="btn primary" onClick={onSave} disabled={applying}>
          {applying ? 'Zapisywanie…' : editItem ? 'Zapisz zmiany' : 'Dodaj trasę'}
        </button>
      </div>
    </div>
  );
};


// ── NetworkProxy — zarządzanie trasami reverse proxy (nas-web) ───────────────
const NetworkProxy = () => {
  const [confirmEl, confirmFn] = useConfirm();
  const [routes,   setRoutes]   = React.useState([]);
  const [nasWeb,   setNasWeb]   = React.useState(null); // null=checking
  const [loading,  setLoading]  = React.useState(true);
  const [applying, setApplying] = React.useState(false);
  const [showAdd,  setShowAdd]  = React.useState(false);
  const [showPrev, setShowPrev] = React.useState(false);
  const [preview,  setPreview]  = React.useState('');
  const [editItem, setEditItem] = React.useState(null);
  const [err,      setErr]      = React.useState('');
  const [ok,       setOk]       = React.useState('');

  const emptyRoute = { domain:'', target:'', ssl:false, https:false, ws_proxy:false, active:true, comment:'', tls_mode:'acme', cert_file:'', key_file:'', upstream_tls_insecure:false, upstream_ca_file:'' };
  const [form, setForm] = React.useState(emptyRoute);
  const setF = (k, v) => setForm(f => ({...f, [k]: v}));

  const load = async () => {
    setLoading(true);
    try {
      const [routesR, statusR] = await Promise.all([
        fetch('/api/proxy/routes', {credentials:'include'}),
        fetch('/api/proxy/status', {credentials:'include'}),
      ]);
      if (routesR.ok) { const d = await routesR.json(); setRoutes(d.routes || []); }
      if (statusR.ok) { const d = await statusR.json(); setNasWeb(d); }
      else setNasWeb({running: false});
    } catch(e) {
      setNasWeb({running: false, error: e.message});
    } finally { setLoading(false); }
  };

  React.useEffect(() => { load(); }, []);

  const flash = (msg, isErr=false) => {
    if (isErr) { setErr(msg); setTimeout(()=>setErr(''), 4000); }
    else       { setOk(msg);  setTimeout(()=>setOk(''),  3000); }
  };

  // Uwaga: trasy są stosowane przez backend od razu przy zapisie (brak osobnego „apply”).
  const respError = async (r) => {
    const t = await r.text().catch(()=> '');
    let d = null; try { d = JSON.parse(t); } catch {}
    return new Error(d?.error || t.trim().slice(0,300) || `HTTP ${r.status}`);
  };

  const saveRoute = async () => {
    if (!form.domain || !form.target) { flash('Domena i cel są wymagane', true); return; }
    if (form.ssl && form.tls_mode === 'custom' && (!form.cert_file || !form.key_file)) { flash('Wybierz certyfikat i klucz prywatny z serwera', true); return; }
    setApplying(true);
    try {
      const isEdit = !!editItem;
      const url    = isEdit ? `/api/proxy/routes/${editItem.id}` : '/api/proxy/routes';
      const method = isEdit ? 'PUT' : 'POST';
      const r = await fetch(url, {
        method, credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify(form),
      });
      if (!r.ok) throw new Error(await r.text());
      flash(isEdit ? '✓ Trasa zaktualizowana i zastosowana' : '✓ Trasa dodana i zastosowana');
      setShowAdd(false); setEditItem(null); setForm(emptyRoute);
      load();
    } catch(e) { flash(e.message, true); }
    finally { setApplying(false); }
  };

  const deleteRoute = async (id) => {
    if (!await confirmFn('Usunąć trasę?', 'Tej operacji nie można cofnąć.', true)) return;
    try {
      const r = await fetch(`/api/proxy/routes/${id}`, {method:'DELETE', credentials:'include'});
      if (!r.ok) throw await respError(r);
      flash('Trasa usunięta');
    } catch (e) { flash('Błąd usuwania trasy: ' + e.message, true); }
    load();
  };

  const toggleActive = async (route) => {
    try {
      const r = await fetch(`/api/proxy/routes/${route.id}`, {
        method:'PUT', credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify({...route, active: !route.active}),
      });
      if (!r.ok) throw await respError(r);
    } catch (e) { flash('Błąd zmiany stanu trasy: ' + e.message, true); }
    load();
  };

  const loadPreview = async () => {
    try {
      const r = await fetch('/api/proxy/preview', {credentials:'include'});
      if (!r.ok) throw await respError(r);
      const d = await r.json();
      setPreview(d.config || '');
      setShowPrev(true);
    } catch (e) { flash('Błąd podglądu: ' + e.message, true); }
  };

  const mono = {fontFamily:'var(--font-mono)', fontSize:'var(--fs-xs)'};
  const inpSt = {background:'var(--bg-2)', border:'1px solid var(--line-strong)',
    borderRadius:6, padding:'6px 10px', color:'var(--fg)', ...mono, outline:'none', width:'100%'};

  if (loading) return (
    <div style={{padding:60,textAlign:'center',color:'var(--fg-dim)'}}>
      <div style={{width:18,height:18,border:'2px solid var(--line-strong)',borderTopColor:'var(--accent)',
        borderRadius:'50%',animation:'_spin .6s linear infinite',margin:'0 auto 12px'}}/>
      <div style={mono}>Ładowanie tras proxy…</div>
    </div>
  );

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>
      {confirmEl}

      {/* ── Status nas-web ── */}
      <div className="card">
        <div style={{padding:'12px 16px',display:'flex',alignItems:'center',gap:12}}>
          <div style={{width:36,height:36,borderRadius:8,flexShrink:0,display:'grid',placeItems:'center',
            background: nasWeb?.running
              ? 'color-mix(in oklch,var(--ok) 15%,transparent)'
              : 'color-mix(in oklch,var(--err) 15%,transparent)'}}>
            <Icon name="globe" size={18} style={{color: nasWeb?.running ? 'var(--ok)' : 'var(--err)'}}/>
          </div>
          <div style={{flex:1}}>
            <div style={{fontWeight:600,fontSize:'var(--fs-sm)'}}>Reverse proxy (nimbus built-in)</div>
            <div style={{...mono,color:'var(--fg-dim)',marginTop:2}}>
              {nasWeb?.running
                ? `RUNNING · ${nasWeb?.engine || 'nimbus built-in'} · ${nasWeb?.active_routes||0} aktywnych tras`
                : 'Ładowanie…'}
            </div>
          </div>
          <div style={{display:'flex',gap:8}}>
            <span className={'badge '+(nasWeb?.running ? 'ok' : 'err')}>
              <span className={'dot'+(nasWeb?.running?' pulse':'')}/>
              {nasWeb?.running ? 'ONLINE' : 'OFFLINE'}
            </span>
            <button className="btn sm" onClick={load}><Icon name="refresh" size={11}/></button>
          </div>
        </div>
      </div>

      <style>{'@keyframes _proxyProgress{0%{transform:translateX(-120%)}100%{transform:translateX(300%)}}'}</style>
      {nasWeb?.acme && (
        <div className="card" style={{padding:'12px 16px'}}>
          <div style={{display:'flex',alignItems:'center',gap:10,marginBottom:8}}>
            <Icon name="shield-check" size={17} style={{color:'var(--ok)'}}/>
            <div style={{fontWeight:600,fontSize:'var(--fs-sm)'}}>Let's Encrypt / ACME</div>
            <span className="badge ok" style={{marginLeft:'auto'}}>AUTOMATYCZNIE</span>
          </div>
          <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>
            Walidacja {nasWeb.acme.challenge} · HTTP :{nasWeb.acme.http_port} · HTTPS :{nasWeb.acme.https_port}
            · certyfikaty odnawiane automatycznie
          </div>
          {(nasWeb.certificates||[]).length > 0 && (
            <div style={{display:'grid',gap:6,marginTop:10}}>
              {(nasWeb.certificates||[]).map(cert=>(
                <div key={cert.domain} style={{display:'flex',alignItems:'center',gap:8,fontSize:'var(--fs-xs)'}}>
                  <span className={'dot'+(cert.status==='issued'?' pulse':'')} style={{background:cert.status==='issued'?'var(--ok)':cert.status==='error'?'var(--err)':'var(--warn)'}}/>
                  <span style={{...mono,flex:1}}>{cert.domain}</span>
                  <span style={{color:cert.status==='issued'?'var(--ok)':cert.status==='error'?'var(--err)':'var(--fg-muted)'}}>
                    {cert.status==='issued'?'Certyfikat aktywny':cert.status==='pending'?'Weryfikacja ACME…':cert.status==='error'?'Błąd ACME':'Oczekuje'}
                  </span>
                  {cert.expires_at && <span style={{color:'var(--fg-dim)'}}>ważny do {new Date(cert.expires_at).toLocaleDateString('pl-PL')}</span>}
                  {cert.status==='pending' && <span style={{color:'var(--fg-dim)',maxWidth:420}}>{cert.message || 'Oczekiwanie na walidację domeny przez Let\'s Encrypt'}{cert.started_at ? ' · rozpoczęto '+new Date(cert.started_at).toLocaleTimeString('pl-PL') : ''}</span>}
                  {cert.status==='error' && <span style={{color:'var(--err)',maxWidth:300,overflow:'hidden',textOverflow:'ellipsis'}}>{cert.message||'Nie udało się wystawić certyfikatu'}</span>}
                </div>
              ))}
            </div>
          )}
          {(nasWeb.certificates||[]).some(cert=>cert.status==='error') && (
            <div style={{marginTop:8,color:'var(--err)',fontSize:'var(--fs-xs)'}}>
              {(nasWeb.certificates||[]).filter(cert=>cert.status==='error').map(cert=>cert.domain+': '+cert.message).join(' · ')}
            </div>
          )}
        </div>
      )}

      {/* ── Komunikaty ── */}
      {ok  && <div style={{padding:'10px 14px',background:'color-mix(in oklch,var(--ok) 10%,transparent)',border:'1px solid color-mix(in oklch,var(--ok) 25%,transparent)',borderRadius:7,color:'var(--ok)',fontSize:'var(--fs-sm)'}}>{ok}</div>}
      {err && <div style={{padding:'10px 14px',background:'color-mix(in oklch,var(--err) 10%,transparent)',border:'1px solid color-mix(in oklch,var(--err) 25%,transparent)',borderRadius:7,color:'var(--err)',fontSize:'var(--fs-sm)'}}>{err}</div>}

      {/* ── Toolbar ── */}
      <div style={{display:'flex',gap:8,alignItems:'center'}}>
        <button className="btn primary" onClick={()=>{setShowAdd(true);setEditItem(null);setForm(emptyRoute);}}>
          <Icon name="plus" size={12}/> Dodaj trasę
        </button>
        <button className="btn" onClick={load}><Icon name="refresh" size={12}/> Odśwież</button>
        <button className="btn" onClick={loadPreview}>
          <Icon name="log" size={12}/> Podgląd konfiguracji
        </button>
        <div style={{flex:1}}/>
        <div style={{...mono,color:'var(--fg-dim)',fontSize:'var(--fs-xs)'}}>
          {routes.filter(r=>r.active).length} aktywnych · {routes.length} łącznie
        </div>
      </div>

      {/* ── Formularz ── */}
      {(showAdd || editItem) && <ProxyRouteForm form={form} setF={setF} editItem={editItem} applying={applying} onCancel={()=>{setShowAdd(false);setEditItem(null);setForm(emptyRoute);}} onSave={saveRoute}/>}

      {/* ── Lista tras ── */}
      {routes.length === 0 ? (
        <div className="card" style={{padding:48,textAlign:'center'}}>
          <Icon name="globe" size={48} style={{opacity:.15,display:'block',margin:'0 auto 16px'}}/>
          <div style={{fontWeight:600,fontSize:'var(--fs-lg)',marginBottom:8}}>Brak tras proxy</div>
          <div style={{color:'var(--fg-muted)',fontSize:'var(--fs-sm)',marginBottom:20}}>
            Dodaj pierwszą trasę — wpisz domenę i adres IP:port docelowej usługi
          </div>
          <button className="btn primary" onClick={()=>{setShowAdd(true);setForm(emptyRoute);}}>
            <Icon name="plus" size={12}/> Dodaj trasę
          </button>
        </div>
      ) : (
        <div className="card">
          <table style={{width:'100%',borderCollapse:'collapse'}}>
            <thead>
              <tr style={{borderBottom:'1px solid var(--line)'}}>
                {['Domena','Cel (IP:port)','Opcje','Status',''].map(h=>(
                  <th key={h} style={{padding:'10px 16px',textAlign:'left',fontSize:'var(--fs-xs)',
                    color:'var(--fg-dim)',fontWeight:500,textTransform:'uppercase',letterSpacing:'.04em'}}>{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {routes.map(route => (
                <tr key={route.id} style={{borderBottom:'1px solid var(--line)',
                  opacity: route.active ? 1 : 0.45,
                  transition:'opacity .2s'}}>
                  <td style={{padding:'12px 16px'}}>
                    <div style={{fontWeight:600,...mono}}>{route.domain}</div>
                    {route.comment && <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',marginTop:2}}>{route.comment}</div>}
                  </td>
                  <td style={{padding:'12px 16px'}}>
                    <span style={{...mono,color:'var(--accent)'}}>→ {route.target}</span>
                  </td>
                  <td style={{padding:'12px 16px'}}>
                    <div style={{display:'flex',gap:6,flexWrap:'wrap'}}>
                      {route.ssl      && <span className="badge ok"  style={{fontSize:10}}>SSL</span>}
                      {route.https    && <span className="badge ok"  style={{fontSize:10}}>HTTPS</span>}
                      {route.ws_proxy && <span className="chip"      style={{fontSize:10}}>WS</span>}
                      {route.target?.toLowerCase().startsWith('https://') && <span className="badge" style={{fontSize:10}}>{route.upstream_tls_insecure?'TLS · SELF-SIGNED':route.upstream_ca_file?'TLS · CUSTOM CA':'TLS · VERIFY'}</span>}
                    </div>
                  </td>
                  <td style={{padding:'12px 16px'}}>
                    <div className={'toggle'+(route.active?' on':'')}
                      style={{cursor:'pointer'}}
                      onClick={()=>toggleActive(route)}
                      title={route.active?'Kliknij aby wyłączyć':'Kliknij aby włączyć'}/>
                  </td>
                  <td style={{padding:'12px 16px'}}>
                    <div style={{display:'flex',gap:4}}>
                      <button className="btn sm" onClick={()=>{
                        setEditItem(route);
                        setForm({...route});
                        setShowAdd(false);
                        window.scrollTo({top:0,behavior:'smooth'});
                      }}>
                        <Icon name="edit" size={11}/>
                      </button>
                      <button className="btn sm danger" onClick={()=>deleteRoute(route.id)}>
                        <Icon name="trash" size={11}/>
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {/* ── Podgląd konfiguracji nas-web ── */}
      {showPrev && (
        <div style={{position:'fixed',inset:0,zIndex:900,display:'flex',alignItems:'center',justifyContent:'center',
          background:'rgba(0,0,0,.6)',backdropFilter:'blur(3px)'}}
          onClick={e=>{if(e.target===e.currentTarget)setShowPrev(false);}}>
          <div style={{width:760,maxWidth:'95vw',maxHeight:'85vh',display:'flex',flexDirection:'column',
            background:'var(--bg-1)',border:'1px solid var(--line-strong)',borderRadius:12,overflow:'hidden',
            boxShadow:'0 32px 80px rgba(0,0,0,.6)'}}>
            <div style={{padding:'14px 20px',borderBottom:'1px solid var(--line)',display:'flex',alignItems:'center',gap:10}}>
              <div style={{fontWeight:600,flex:1}}>Podgląd /etc/nas-web/nas-web.conf</div>
              <button className="btn sm" onClick={()=>setShowPrev(false)}>Zamknij</button>
            </div>
            <div style={{flex:1,overflowY:'auto',padding:16}}>
              <pre style={{...mono,lineHeight:1.7,color:'var(--fg-muted)',margin:0,whiteSpace:'pre-wrap',wordBreak:'break-all'}}>
                {preview}
              </pre>
            </div>
          </div>
        </div>
      )}

    </div>
  );
};
