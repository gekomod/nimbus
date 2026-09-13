// Desktop chrome uses the existing screen registry and APIs.
const DesktopIcon=({id,icon,small=false})=>{
 const shapes={files:<><path d="M5 12h13l4 5h21v24H5z" fill="#0878ed"/><path d="M5 20h38v21H5z" fill="#38b5ff"/></>,disks:<><ellipse cx="24" cy="13" rx="14" ry="6" fill="white"/><path d="M10 14v9c0 8 28 8 28 0v-9c-5 8-23 8-28 0m0 12v9c0 8 28 8 28 0v-9c-5 8-23 8-28 0" fill="white"/></>,kvm:<><path d="m24 7 17 9-17 10L7 16z" fill="white"/><path d="m7 19 15 9v16L7 35zm19 9 15-9v16l-15 9" fill="#e5dcff"/></>,downloads:<path d="M19 7h10v21h10L24 43 9 28h10z" fill="white"/>,dashboard:<><path d="M5 24 24 7l19 17h-6v18H11V24" fill="white"/><path d="M21 30h7v12h-7z" fill="#258bff"/></>,network:<g stroke="white" strokeWidth="3" fill="white"><path d="M24 18v9M10 33v-6h28v6" fill="none"/><rect x="18" y="6" width="12" height="12" rx="3"/><rect x="4" y="33" width="12" height="11" rx="3"/><rect x="32" y="33" width="12" height="11" rx="3"/></g>};
 return <span aria-hidden="true" className={'desktop-icon icon-'+id+(small?' small':'')}>{shapes[id]?<svg viewBox="0 0 48 48">{shapes[id]}</svg>:<window.Icon name={icon||'settings'} size={small?25:31}/>}</span>;
};
class DesktopScreenBoundary extends React.Component{
 constructor(p){super(p);this.state={error:null};}static getDerivedStateFromError(error){return{error};}
 render(){return this.state.error?<div role="alert" className="desktop-screen-error"><h2>Nie udało się wyświetlić aplikacji</h2><p>{this.state.error.message}</p><button className="btn" onClick={()=>this.setState({error:null})}>Spróbuj ponownie</button></div>:this.props.children;}
}
const DesktopClock=()=>{
 const [now,setNow]=React.useState(()=>new Date());
 React.useEffect(()=>{const timer=setInterval(()=>setNow(new Date()),1000);return()=>clearInterval(timer);},[]);
 return <time className="desktop-clock" dateTime={now.toISOString()}><span>{now.toLocaleTimeString('pl-PL',{hour:'2-digit',minute:'2-digit'})}</span><span>{now.toLocaleDateString('pl-PL')}</span></time>;
};
const NimbusDesktop=({screens,user,onLogout})=>{
 const initial=Object.prototype.hasOwnProperty.call(screens,location.hash.slice(1))?location.hash.slice(1):'dashboard';
 const [active,setActive]=React.useState(initial),[opened,setOpened]=React.useState([initial]);
 const [minimized,setMinimized]=React.useState(false),[maximized,setMaximized]=React.useState(false),[launcher,setLauncher]=React.useState(false),[query,setQuery]=React.useState('');
 const [theme,setTheme]=React.useState(()=>{try{return localStorage.getItem('nimbus_desktop_theme')==='dark'?'dark':'light';}catch{return'light';}});
 const [moduleVersion,setModuleVersion]=React.useState(0),[offset,setOffset]=React.useState({x:0,y:0});
 const [windowBox,setWindowBox]=React.useState(null);
 const resizeRef=React.useRef(null);
 const pinKey='nimbus_desktop_shortcuts:'+user;
 const [pinned,setPinned]=React.useState(()=>{
  try{const saved=JSON.parse(localStorage.getItem(pinKey));if(Array.isArray(saved))return [...new Set(saved.filter(id=>typeof id==='string'&&Object.prototype.hasOwnProperty.call(screens,id)))];}catch{}
  return ['files','disks','kvm','downloads'];
 });
 const togglePin=id=>{
  const next=pinned.includes(id)?pinned.filter(p=>p!==id):[...pinned,id];
  setPinned(next);
  try{localStorage.setItem(pinKey,JSON.stringify(next));}catch{window.toast?.warn('Skróty zmieniono, ale przeglądarka nie pozwala zapamiętać wyboru.');}
 };
 const searchRef=React.useRef(null),menuRef=React.useRef(null),menuButtonRef=React.useRef(null),dragRef=React.useRef(null);
 const valid=id=>Object.prototype.hasOwnProperty.call(screens,id);
 const groups=React.useMemo(()=>(window.NAV||[]).map(g=>({...g,items:g.items.filter(i=>valid(i.id)&&(!window.moduleEnabled||window.moduleEnabled(i.id)!==false))})).filter(g=>g.items.length),[moduleVersion,screens]);
 const items=groups.flatMap(g=>g.items),find=id=>items.find(i=>i.id===id)||{id,label:screens[id]?.title||id,icon:'settings'};
 const open=React.useCallback(id=>{if(!Object.prototype.hasOwnProperty.call(screens,id))return;setOpened(p=>p.includes(id)?p:[...p,id]);setActive(id);setMinimized(false);setLauncher(false);setQuery('');if(location.hash!=='#'+id)location.hash=id;window.__onScreenChange?.(id);},[screens]);
 React.useEffect(()=>{const f=()=>setModuleVersion(v=>v+1);window.addEventListener('nimbus_modules_changed',f);return()=>window.removeEventListener('nimbus_modules_changed',f);},[]);
 React.useEffect(()=>{const h=()=>open(location.hash.slice(1));window.addEventListener('hashchange',h);return()=>window.removeEventListener('hashchange',h);},[open]);
 React.useEffect(()=>{document.documentElement.dataset.theme=theme;document.documentElement.dataset.font='system';document.documentElement.dataset.density='normal';try{localStorage.setItem('nimbus_desktop_theme',theme);}catch{}},[theme]);
 React.useEffect(()=>{if(launcher)searchRef.current?.focus();},[launcher]);
 React.useEffect(()=>{const key=e=>{if((e.ctrlKey||e.metaKey)&&e.key==='k'){e.preventDefault();setLauncher(v=>!v);}if(e.key==='Escape'){setLauncher(false);setQuery('');menuButtonRef.current?.focus();}};window.addEventListener('keydown',key);return()=>window.removeEventListener('keydown',key);},[]);
 const shortcuts=pinned.filter(id=>items.some(i=>i.id===id));
 const dock=[...new Set(['dashboard','files','disks','network','kvm','downloads',...opened])].filter(id=>items.some(i=>i.id===id)||opened.includes(id));
 const shortName=id=>({dashboard:'Pulpit',files:'Pliki',disks:'Magazyn',kvm:'Maszyny',downloads:'Pobieranie'})[id]||find(id).label;
 const title=active==='dashboard'?'Przegląd serwera':screens[active]?.title;
 const close=()=>{const next=opened.filter(id=>id!==active);setOpened(next);if(next.length)open(next[next.length-1]);else{setMinimized(true);history.replaceState(null,'',location.pathname+location.search);}};
 const beginResize=(e,edge)=>{
  if(e.button!==0)return;e.preventDefault();e.stopPropagation();
  const r=e.currentTarget.closest('.desktop-window').getBoundingClientRect();
  const box={left:r.left,top:r.top,width:r.width,height:r.height};
  resizeRef.current={edge,x:e.clientX,y:e.clientY,...box};
  setWindowBox(box);setOffset({x:0,y:0});e.currentTarget.setPointerCapture(e.pointerId);
 };
 const moveResize=e=>{
  const r=resizeRef.current;if(!r)return;
  const dx=e.clientX-r.x,dy=e.clientY-r.y;
  const minW=Math.min(400,innerWidth),minH=Math.min(240,innerHeight-52);
  let left=r.left,width=r.width,height=r.height;
  if(r.edge.includes('w')){left=Math.max(0,Math.min(r.left+dx,r.left+r.width-minW));width=r.left+r.width-left;}
  if(r.edge.includes('e'))width=Math.max(minW,Math.min(innerWidth-r.left,r.width+dx));
  if(r.edge.includes('s'))height=Math.max(minH,Math.min(innerHeight-52-r.top,r.height+dy));
  setWindowBox({left,top:r.top,width,height});
 };
 const matched=groups.map(g=>({...g,items:g.items.filter(i=>(i.label+' '+i.id).toLocaleLowerCase('pl').includes(query.toLocaleLowerCase('pl')))})).filter(g=>g.items.length);
 return <div className="nimbus-desktop"><window.ToastContainer/>

 <nav className="desktop-shortcuts" aria-label="Skróty na pulpicie">{shortcuts.map(id=><div className="desktop-shortcut" key={id}><button onClick={()=>open(id)}><DesktopIcon id={id} icon={find(id).icon}/><span>{shortName(id)}</span></button><button className="desktop-unpin" onClick={()=>togglePin(id)} aria-label={'Usuń skrót: '+find(id).label} title="Usuń skrót z pulpitu">×</button></div>)}<button className="desktop-add-shortcut" onClick={()=>setLauncher(true)} aria-label="Dodaj skrót na pulpit"><span aria-hidden="true">＋</span><span>Dodaj skrót</span></button></nav>
 {(!opened.length||minimized)&&<div className="desktop-welcome"><span>NIMBUS NAS</span><h1>Twoje miejsce.<br/>Twoje możliwości.</h1><p>Otwórz aplikację z pulpitu lub dolnego paska.</p>{opened.length>0&&<button className="btn" onClick={()=>open(active)}>Przywróć: {title}</button>}</div>}
 {!!opened.length&&<section className={'desktop-window'+(maximized?' maximized':'')} hidden={minimized} aria-label={title} style={maximized?undefined:{...(windowBox?{...windowBox,right:'auto',bottom:'auto',maxWidth:'none',margin:0}:{}),transform:`translate(${offset.x}px,${offset.y}px)`}}>
 <div className="desktop-window-bar" onDoubleClick={e=>{if(!e.target.closest('button')){setMaximized(v=>!v);setOffset({x:0,y:0});}}} onPointerDown={e=>{if(maximized||e.target.closest('button')||e.button!==0)return;const r=e.currentTarget.closest('.desktop-window').getBoundingClientRect();dragRef.current={x:e.clientX-offset.x,y:e.clientY-offset.y,left:r.left-offset.x,top:r.top-offset.y,width:r.width,height:r.height};e.currentTarget.setPointerCapture(e.pointerId);}} onPointerMove={e=>{if(dragRef.current)setOffset({x:Math.max(-dragRef.current.left,Math.min(innerWidth-dragRef.current.left-dragRef.current.width,e.clientX-dragRef.current.x)),y:Math.max(-dragRef.current.top,Math.min(innerHeight-100-dragRef.current.top,e.clientY-dragRef.current.y))});}} onPointerUp={()=>{dragRef.current=null;}} onPointerCancel={()=>{dragRef.current=null;}}>
 <div className="desktop-window-controls"><button className="close" aria-label="Zamknij aplikację" onClick={close}>×</button><button className="minimize" aria-label="Minimalizuj okno" onClick={()=>setMinimized(true)}>−</button><button className="maximize" aria-label={maximized?'Przywróć rozmiar okna':'Maksymalizuj okno'} onClick={()=>{setMaximized(v=>!v);setOffset({x:0,y:0});}}>+</button></div><h1><window.Icon name={find(active).icon} size={17}/>{title}</h1><button className="desktop-top-button" aria-label="Wybierz aplikację" onClick={()=>setLauncher(true)}>•••</button></div>
 {opened.map(id=><div key={id} className="desktop-window-content" hidden={id!==active} data-screen={id}><DesktopScreenBoundary><div className="desktop-page-heading"><div><span>{screens[id].crumbs.slice(1,-1).join(' / ')||'Nimbus NAS'}</span><h2>{id==='dashboard'?'Twój serwer. Wszystko pod kontrolą.':screens[id].title}</h2></div><div className="page-actions">{['servers','routers'].includes(id)&&<><button className="btn" onClick={()=>document.dispatchEvent(new CustomEvent('nimbus:refresh-'+id))}>Odśwież statusy</button><button className="btn primary" onClick={()=>document.dispatchEvent(new CustomEvent('nimbus:add-'+(id==='servers'?'server':'router')))}>Dodaj {id==='servers'?'serwer':'router'}</button></>}</div></div>{screens[id].comp()}</DesktopScreenBoundary></div>)}
 {!maximized&&['w','e','se','sw'].map(edge=><div key={edge} className={'desktop-resize desktop-resize-'+edge} aria-hidden="true" onPointerDown={e=>beginResize(e,edge)} onPointerMove={moveResize} onPointerUp={()=>{resizeRef.current=null;}} onPointerCancel={()=>{resizeRef.current=null;}}/>)}
 </section>}
 <footer className="desktop-taskbar"><button className="desktop-taskbar-brand" onClick={()=>open('dashboard')} aria-label="Nimbus — pulpit" title="Nimbus"><svg aria-hidden="true" viewBox="0 0 32 32"><path d="M5 25V8a3 3 0 0 1 5-2l12 14V7" fill="none" stroke="currentColor" strokeWidth="6" strokeLinecap="round" strokeLinejoin="round"/><path d="M27 7v18" fill="none" stroke="#73dfff" strokeWidth="5" strokeLinecap="round"/></svg><strong>Nimbus</strong></button><nav className="desktop-dock" aria-label="Pasek aplikacji"><button ref={menuButtonRef} className="desktop-start" aria-label="Start — wszystkie aplikacje" aria-expanded={launcher} onClick={()=>setLauncher(v=>!v)} title="Start"><span aria-hidden="true" className="desktop-start-mark"><i/><i/><i/><i/></span></button><button aria-label="Szukaj aplikacji" title="Szukaj aplikacji" onClick={()=>setLauncher(true)}><window.Icon name="search" size={21}/></button>{dock.map(id=><button key={id} onClick={()=>active===id&&!minimized?setMinimized(true):open(id)} title={find(id).label} aria-label={find(id).label} aria-current={!minimized&&active===id?'page':undefined} className={(opened.includes(id)?'running ':'')+(!minimized&&active===id?'active':'')}><DesktopIcon id={id} icon={find(id).icon} small/><span>{shortName(id)}</span></button>)}</nav><div className="desktop-taskbar-tray"><button className="desktop-top-button" onClick={()=>setTheme(v=>v==='light'?'dark':'light')} aria-label={theme==='dark'?'Włącz jasny motyw':'Włącz ciemny motyw'} title="Zmień motyw">{theme==='dark'?'☀':'☾'}</button><button className="desktop-top-button" aria-label="Powiadomienia" title="Powiadomienia" onClick={()=>open('notif')}><window.Icon name="bell" size={17}/></button><button className="desktop-top-button desktop-account" onClick={onLogout} aria-label="Wyloguj" title={user+' — wyloguj'}><window.Icon name="users" size={17}/></button><button className="desktop-top-button" aria-label="Ustawienia sieci" onClick={()=>open('network')} title="Sieć"><window.Icon name="network" size={17}/></button><DesktopClock/><button className="desktop-show-desktop" aria-label={minimized?'Przywróć okno':'Pokaż pulpit'} title={minimized?'Przywróć okno':'Pokaż pulpit'} onClick={()=>setMinimized(v=>!v)}/></div></footer>
 {launcher&&<div className="desktop-launcher-backdrop" onClick={()=>{setLauncher(false);menuButtonRef.current?.focus();}}><section id="desktop-launcher" className="desktop-launcher" ref={menuRef} role="dialog" aria-modal="true" aria-label="Wszystkie aplikacje" onClick={e=>e.stopPropagation()} onKeyDown={e=>{if(e.key==='Tab'){const nodes=menuRef.current.querySelectorAll('input,button'),first=nodes[0],last=nodes[nodes.length-1];if(e.shiftKey&&document.activeElement===first){e.preventDefault();last.focus();}else if(!e.shiftKey&&document.activeElement===last){e.preventDefault();first.focus();}}}}><div className="desktop-launcher-search"><window.Icon name="search" size={20}/><input ref={searchRef} value={query} onChange={e=>setQuery(e.target.value)} placeholder="Szukaj aplikacji…" aria-label="Szukaj aplikacji"/><button className="desktop-top-button" aria-label="Zamknij menu aplikacji" onClick={()=>{setLauncher(false);menuButtonRef.current?.focus();}}>×</button></div><div className="desktop-launcher-groups">{matched.map(g=><section key={g.group}><h2>{g.group}</h2><div>{g.items.map(it=><div className="desktop-launcher-app" key={it.id}><button className="desktop-launcher-open" onClick={()=>open(it.id)}><DesktopIcon id={it.id} icon={it.icon}/><span>{it.label}</span></button><button className="desktop-pin" aria-pressed={pinned.includes(it.id)} aria-label={(pinned.includes(it.id)?'Usuń z pulpitu: ':'Dodaj na pulpit: ')+it.label} onClick={()=>togglePin(it.id)}>{pinned.includes(it.id)?'✓ Na pulpicie':'+ Na pulpit'}</button></div>)}</div></section>)}{!matched.length&&<p>Brak aplikacji pasujących do „{query}”.</p>}</div></section></div>}
 </div>;
};
window.NimbusDesktop=NimbusDesktop;
