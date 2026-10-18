// ===== Katalog opcjonalnych komponentów systemowych =====
const OptionalApps = () => {
  const [apps, setApps] = React.useState([]);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState('');
  const [query, setQuery] = React.useState('');
  const [activeInstall, setActiveInstall] = React.useState(null);
  const [refreshKey, setRefreshKey] = React.useState(0);

  const refresh = React.useCallback(async () => {
    setLoading(true); setError('');
    try {
      const r = await fetch('/api/optional-apps', {credentials:'include'});
      const d = await r.json();
      if (!r.ok) throw new Error(d.error || 'Nie udało się sprawdzić komponentów');
      setApps(d.apps || []);
    } catch (e) { setError(e.message || String(e)); }
    finally { setLoading(false); }
  }, []);
  React.useEffect(() => { refresh(); }, [refresh, refreshKey]);

  const filtered = apps.filter(a => (a.name+' '+a.description+' '+a.category+' '+a.package).toLocaleLowerCase('pl').includes(query.toLocaleLowerCase('pl')));
  const installed = apps.filter(a => a.installed).length;
  const categories = [...new Set(filtered.map(a=>a.category))];

  return <div className="col" style={{gap:18}}>
    <div className="row" style={{gap:14,alignItems:'stretch',flexWrap:'wrap'}}>
      <div className="card" style={{flex:'1 1 180px',padding:16}}>
        <div style={{fontSize:12,color:'var(--fg-dim)',textTransform:'uppercase',letterSpacing:'.06em'}}>Komponenty wykryte</div>
        <div style={{fontSize:28,fontWeight:700,marginTop:6}}>{loading?'—':installed}<span style={{fontSize:14,color:'var(--fg-dim)',fontWeight:500}}> / {apps.length}</span></div>
      </div>
      <div className="card" style={{flex:'1 1 180px',padding:16}}>
        <div style={{fontSize:12,color:'var(--fg-dim)',textTransform:'uppercase',letterSpacing:'.06em'}}>Do zainstalowania</div>
        <div style={{fontSize:28,fontWeight:700,marginTop:6}}>{loading?'—':apps.length-installed}</div>
      </div>
      <div className="card" style={{flex:'2 1 260px',padding:16,display:'flex',alignItems:'center',gap:12}}>
        <Icon name="package" size={28}/>
        <div><div style={{fontWeight:650}}>Katalog komponentów</div><div style={{fontSize:13,color:'var(--fg-dim)',marginTop:3}}>Instalacja przez APT lub pip · log na żywo</div></div>
        <button className="btn sm" style={{marginLeft:'auto'}} onClick={()=>setRefreshKey(v=>v+1)} disabled={loading}><Icon name="refresh-cw" size={13}/> Odśwież</button>
      </div>
    </div>

    <div className="row" style={{gap:10,alignItems:'center',flexWrap:'wrap'}}>
      <div style={{position:'relative',flex:'1 1 260px'}}>
        <Icon name="search" size={15}/>
        <input value={query} onChange={e=>setQuery(e.target.value)} placeholder="Szukaj komponentu…" aria-label="Szukaj komponentu" style={{width:'100%',height:38,padding:'0 12px 0 34px',background:'var(--bg-1)',border:'1px solid var(--line)',borderRadius:8,color:'var(--fg)'}}/>
      </div>
      <span style={{fontSize:13,color:'var(--fg-dim)'}}>{filtered.length} pozycji</span>
    </div>

    {error && <div className="card" role="alert" style={{padding:14,borderColor:'var(--err)',color:'var(--err)'}}>{error}<button className="btn sm" style={{marginLeft:12}} onClick={()=>setRefreshKey(v=>v+1)}>Spróbuj ponownie</button></div>}
    {loading && <div className="card" style={{padding:24,textAlign:'center',color:'var(--fg-dim)'}}>Sprawdzanie dostępności komponentów…</div>}
    {!loading && categories.map(category=><section key={category} className="col" style={{gap:10}}>
      <div className="row" style={{alignItems:'center',justifyContent:'space-between'}}>
        <h3 style={{fontSize:14,fontWeight:650,margin:0}}>{category}</h3>
        <span style={{fontSize:12,color:'var(--fg-dim)'}}>{filtered.filter(a=>a.category===category).filter(a=>a.installed).length} dostępnych</span>
      </div>
      <div style={{display:'grid',gridTemplateColumns:'repeat(auto-fill,minmax(min(100%,290px),1fr))',gap:12}}>
        {filtered.filter(a=>a.category===category).map(app=><article key={app.id} className="card" style={{padding:16,display:'flex',flexDirection:'column',gap:12,minWidth:0}}>
          <div className="row" style={{alignItems:'flex-start',gap:10}}>
            <div style={{width:38,height:38,flexShrink:0,borderRadius:10,display:'grid',placeItems:'center',background:app.installed?'color-mix(in srgb,var(--ok) 13%,transparent)':'var(--bg-2)',color:app.installed?'var(--ok)':'var(--fg-muted)'}}><Icon name={app.id==='docker'?'box':app.id==='kvm'?'monitor':app.id==='wireguard'?'shield':app.id==='zfs'?'database':app.id==='ffmpeg'?'film':app.id==='postfix'||app.id==='dovecot'?'mail':app.id==='wget'||app.id==='aria2'||app.id==='yt-dlp'?'download':'package'} size={19}/></div>
            <div style={{flex:1,minWidth:0}}><div style={{fontWeight:650}}>{app.name}</div><div style={{fontSize:12,color:'var(--fg-dim)',marginTop:4,lineHeight:1.45}}>{app.description}</div></div>
            <span className={'badge '+(app.installed?'ok':'')} style={{flexShrink:0}}>{app.installed?'DOSTĘPNY':'BRAK'}</span>
          </div>
          <div style={{fontSize:12,color:'var(--fg-dim)',display:'flex',gap:6,alignItems:'center',flexWrap:'wrap'}}><Icon name="terminal" size={12}/><code style={{fontSize:11,overflowWrap:'anywhere'}}>{app.install_hint}</code></div>
          <div className="row" style={{justifyContent:'flex-end',marginTop:'auto'}}>
            {app.installed
              ? <button className="btn sm" disabled><Icon name="check" size={13}/> Zainstalowano</button>
              : <button className="btn sm primary" onClick={()=>setActiveInstall(app)} disabled={!!activeInstall}><Icon name="download" size={13}/> Instaluj</button>}
          </div>
        </article>)}
      </div>
    </section>)}
    {!loading && !filtered.length && <div className="card" style={{padding:24,textAlign:'center',color:'var(--fg-dim)'}}>Nie znaleziono komponentów dla „{query}”.</div>}
    {activeInstall && <OptionalAppInstallModal app={activeInstall} onClose={()=>setActiveInstall(null)} onFinished={()=>setRefreshKey(v=>v+1)}/>}
  </div>;
};

const OptionalAppInstallModal = ({app,onClose,onFinished}) => {
  const [log,setLog] = React.useState([]);
  const [done,setDone] = React.useState(false);
  const [ok,setOk] = React.useState(false);
  const logRef = React.useRef(null);
  React.useEffect(()=>{
    let cancelled=false;
    const allLines=[];
    (async()=>{
      try {
        const r=await fetch('/api/optional-apps/install',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:app.id})});
        if(!r.ok){const t=await r.text();throw new Error(t||('HTTP '+r.status));}
        const reader=r.body.getReader(),dec=new TextDecoder();
        let buf='';
        while(true){
          const {done:ended,value}=await reader.read();
          if(ended)break;
          buf+=dec.decode(value,{stream:true});
          const lines=buf.split('\n');buf=lines.pop();
          allLines.push(...lines);
          if(!cancelled&&lines.length)setLog(prev=>[...prev,...lines]);
          requestAnimationFrame(()=>{if(logRef.current)logRef.current.scrollTop=logRef.current.scrollHeight;});
        }
        if(buf){allLines.push(buf);if(!cancelled)setLog(prev=>[...prev,buf]);}
        if(!cancelled){setDone(true);setOk(!allLines.some(x=>x.includes('[ERROR]')));onFinished();}
      } catch(e) {if(!cancelled){setLog(prev=>[...prev,'[ERROR] '+e.message]);setDone(true);setOk(false);}}
    })();
    return()=>{cancelled=true;};
  },[]);
  const hasError=log.some(line=>line.includes('[ERROR]'));
  const succeeded=done&&ok&&!hasError;
  return <div role="dialog" aria-modal="true" aria-label={'Instalacja '+app.name} style={{position:'fixed',inset:0,zIndex:10000,background:'rgba(0,0,0,.62)',display:'grid',placeItems:'center',padding:18}}>
    <div className="card" style={{width:'min(720px,100%)',maxHeight:'min(82vh,760px)',display:'flex',flexDirection:'column',padding:0,overflow:'hidden',boxShadow:'0 24px 80px rgba(0,0,0,.35)'}}>
      <div style={{padding:'17px 20px',borderBottom:'1px solid var(--line)',display:'flex',alignItems:'center',gap:12}}>
        <div style={{width:38,height:38,borderRadius:10,display:'grid',placeItems:'center',background:'var(--bg-2)'}}><Icon name="terminal" size={19}/></div>
        <div style={{flex:1}}><div style={{fontWeight:700}}>Instalacja: {app.name}</div><div style={{fontSize:12,color:'var(--fg-dim)',marginTop:3}}>{app.install_hint}</div></div>
        <span className={'badge '+(done?(succeeded?'ok':'err'):'warn')}>{done?(succeeded?'ZAKOŃCZONO':'BŁĄD'):'INSTALOWANIE'}</span>
      </div>
      <div style={{padding:'10px 20px',background:'var(--bg-2)',borderBottom:'1px solid var(--line)',fontSize:12,color:'var(--fg-dim)'}}>{done?(succeeded?'Instalacja zakończona. Sprawdź status komponentu po zamknięciu.':'Instalacja nie zakończyła się poprawnie — sprawdź log poniżej.'):'Trwa instalacja. Nie zamykaj okna, jeśli chcesz obserwować cały przebieg.'}</div>
      <div ref={logRef} aria-live="polite" style={{margin:14,padding:14,background:'var(--bg)',borderRadius:8,overflow:'auto',flex:1,minHeight:180,maxHeight:460,fontFamily:'var(--font-mono)',fontSize:12,lineHeight:1.7,whiteSpace:'pre-wrap',overflowWrap:'anywhere'}}>
        {log.map((line,i)=><div key={i} style={{color:line.includes('[ERROR]')?'var(--err)':line.includes('[OK]')?'var(--ok)':line.includes('[WARN]')?'var(--warn)':'var(--fg-muted)'}}>{line||' '}</div>)}
        {!done&&<div style={{color:'var(--accent)'}}>▍ Oczekiwanie na dane instalatora…</div>}
      </div>
      <div style={{padding:'12px 20px',borderTop:'1px solid var(--line)',display:'flex',justifyContent:'flex-end',gap:8}}>
        {done&&<button className="btn sm primary" onClick={onClose}>{succeeded?'Gotowe':'Zamknij'}</button>}
        {!done&&<button className="btn sm" onClick={onClose}>Ukryj okno</button>}
      </div>
    </div>
  </div>;
};
window.OptionalApps = OptionalApps;
