// ===== Temperatura systemu — lm-sensors + i8k (API-driven) =====

const tempColor = (t, warn, crit) => {
  if (t >= crit)       return 'var(--err)';
  if (t >= warn)       return 'var(--warn)';
  if (t >= warn - 10)  return 'oklch(0.78 0.15 75)';
  return 'var(--ok)';
};

const TempBar = ({ temp, warn, crit, max }) => {
  const pct     = Math.min(100, (temp / max) * 100);
  const color   = tempColor(temp, warn, crit);
  const warnPct = (warn / max) * 100;
  const critPct = (crit / max) * 100;
  return (
    <div style={{ position:'relative', height:6, background:'var(--bg-3)', borderRadius:4, overflow:'hidden', flex:1 }}>
      <div style={{ position:'absolute', left:0, top:0, height:'100%', width:pct+'%',
        background:color, borderRadius:4, transition:'width .4s' }}/>
      <div style={{ position:'absolute', left:warnPct+'%', top:0, width:1, height:'100%', background:'oklch(0.78 0.15 75 / 0.5)' }}/>
      <div style={{ position:'absolute', left:critPct+'%', top:0, width:1, height:'100%', background:'var(--err)', opacity:0.5 }}/>
    </div>
  );
};

const MiniSparkTemp = ({ data, color }) => {
  if (!data || data.length < 2) return null;
  const w=120, h=30;
  const mn = Math.min(...data)-2, mx = Math.max(...data)+2;
  const range = mx - mn || 1;
  const pts = data.map((v,i) => {
    const x = (i/(data.length-1))*w;
    const y = h-((v-mn)/range)*(h-4)-2;
    if (!isFinite(x) || !isFinite(y)) return null;
    return `${x},${y}`;
  }).filter(Boolean);
  if (pts.length < 2) return null;
  return (
    <svg viewBox={`0 0 ${w} ${h}`} style={{ width:120, height:30 }} preserveAspectRatio="none">
      <path d={`M 0,${h} L ${pts.join(' L ')} L ${w},${h} Z`} fill={color} opacity=".15"/>
      <path d={`M ${pts.join(' L ')}`} fill="none" stroke={color} strokeWidth="1.5"/>
    </svg>
  );
};

const SensorGroup = ({ title, sensors, icon }) => {
  if (!sensors || !sensors.length) return null;
  const hottest = sensors.reduce((a,b) => a.temp > b.temp ? a : b, sensors[0]);
  const anyWarn = sensors.some(s => s.temp >= s.warn);
  const anyCrit = sensors.some(s => s.temp >= s.crit);
  return (
    <div className="card">
      <div className="card-head">
        <div style={{ display:'flex', alignItems:'center', gap:10 }}>
          <div style={{ width:32, height:32, borderRadius:8, background:'var(--bg-3)',
            display:'flex', alignItems:'center', justifyContent:'center', flexShrink:0 }}>
            <Icon name={icon} size={15} style={{ color: anyCrit?'var(--err)':anyWarn?'var(--warn)':'var(--accent)' }}/>
          </div>
          <div>
            <div className="card-title">{title}</div>
            <div className="card-sub">Najcieplej: <span style={{ fontFamily:'var(--font-mono)', color:tempColor(hottest.temp,hottest.warn,hottest.crit) }}>{hottest.temp.toFixed(1)}°C</span> · {hottest.label}</div>
          </div>
        </div>
        {anyCrit && <span className="badge err">KRYTYCZNY</span>}
        {!anyCrit && anyWarn && <span className="badge warn">OSTRZEŻENIE</span>}
      </div>
      <div style={{ padding:'0 0 4px' }}>
        {sensors.map(s => (
          <div key={s.label} style={{
            display:'grid', gridTemplateColumns:'110px 1fr 58px',
            alignItems:'center', gap:10,
            padding:'6px var(--pad-card)',
            borderTop:'1px solid var(--line)',
            background: s.temp >= s.crit ? 'oklch(0.66 0.2 25 / 0.05)' : s.temp >= s.warn ? 'oklch(0.78 0.15 75 / 0.04)' : '',
          }}>
            <div style={{ fontSize:'var(--fs-xs)', fontFamily:'var(--font-mono)', color:'var(--fg-muted)' }}>{s.label}</div>
            <TempBar temp={s.temp} warn={s.warn} crit={s.crit} max={s.crit+5}/>
            <div style={{ fontFamily:'var(--font-mono)', fontSize:'var(--fs-sm)', fontWeight:600,
              color:tempColor(s.temp,s.warn,s.crit), textAlign:'right' }}>
              {s.temp.toFixed(1)}°C
            </div>
          </div>
        ))}
      </div>
    </div>
  );
};

// ===== Fan control (pełny UI z szablonu, podpięty pod API) =====

const FAN_STYLE = `
@keyframes fan-spin { from { transform:rotate(0deg); } to { transform:rotate(360deg); } }
.fan-svg { animation: fan-spin linear infinite; transform-origin:50% 50%; }
.fan-stop { animation: none !important; }
@keyframes auto-shimmer { 0%,100% { opacity:0.4; } 50% { opacity:1; } }
.auto-glow { animation: auto-shimmer 2.6s ease-in-out infinite; }
@keyframes auto-sweep {
  0%   { background-position: -200% 0; }
  100% { background-position: 200% 0; }
}
.auto-banner-sweep {
  background: linear-gradient(90deg, transparent 0%,
    color-mix(in oklch, var(--accent) 30%, transparent) 50%, transparent 100%);
  background-size: 200% 100%;
  animation: auto-sweep 3.5s linear infinite;
}
.fan-dashboard { gap:16px !important; }
.fan-status-card { position:relative; overflow:hidden; border-radius:14px; }
.fan-status-grid { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:12px; padding:0 var(--pad-card) var(--pad-card); }
.fan-status-metric { min-width:0; padding:13px 14px; border:1px solid var(--line); border-radius:10px; background:var(--bg-2); }
.fan-status-value { font:600 20px/1.25 var(--font-mono); color:var(--fg); overflow-wrap:anywhere; margin-top:5px; }
.fan-section-title { font-size:var(--fs-base); font-weight:700; letter-spacing:-.02em; }
.fan-card-grid { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:12px; padding:var(--pad-card); }
.fan-kpi-grid .kpi { min-width:0; border-radius:12px; }
.fan-kpi-grid .kpi-value { font-variant-numeric:tabular-nums; }
@media (max-width:760px) {
  .fan-status-grid { grid-template-columns:repeat(2,minmax(0,1fr)); }
  .fan-card-grid { grid-template-columns:1fr; }
}
@media (max-width:480px) {
  .fan-status-grid { grid-template-columns:1fr 1fr; padding-left:12px; padding-right:12px; }
  .fan-status-value { font-size:17px; }
}
.fan-health-top { display:grid; grid-template-columns:minmax(0,1fr); gap:14px; }
.fan-tech-grid { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:14px; align-items:stretch; }
.fan-chart-grid > .card { min-width:0; }
.fan-tech-grid > .card { min-width:0; overflow:hidden; border:1px solid var(--line); border-radius:12px; }
.fan-chart-current { display:flex; flex-direction:column; align-items:flex-end; gap:3px; }
.fan-chart-current span { color:var(--fg-dim); font-size:9px; font-weight:800; letter-spacing:.12em; }
.fan-chart-current strong { font:700 23px/1.2 var(--font-mono); color:var(--accent); }
.fan-chart-wrap { padding:8px 14px 0; min-height:165px; }
.fan-pwm-chart .fan-chart-wrap { min-height:165px; }
.fan-pwm-chart .fan-temp-chart { height:170px; }
.fan-temp-chart { display:block; width:100%; height:170px; overflow:visible; }
.fan-chart-empty { display:grid; place-items:center; min-height:150px; color:var(--fg-muted); text-align:center; font-size:var(--fs-sm); padding:20px; }
.fan-pwm-history { margin:0; padding:0; border:0; }
.fan-pwm-history-head { display:flex; align-items:center; justify-content:space-between; margin-bottom:8px; font-size:var(--fs-xs); color:var(--fg-muted); }
.fan-pwm-history-head strong { color:var(--fg); font-weight:600; }
.fan-legend-pwm { display:inline-block; width:14px; height:3px; border-radius:3px; background:var(--ok); margin-right:6px; vertical-align:middle; }
.fan-chart-legend { display:flex; align-items:center; justify-content:space-between; gap:12px; flex-wrap:wrap; padding:10px 16px 14px; color:var(--fg-muted); font-size:var(--fs-xs); border-top:1px solid var(--line); }
.fan-chart-legend > span:first-child { display:flex; align-items:center; gap:7px; }
.fan-legend-temp { display:inline-block; width:16px; height:3px; border-radius:3px; background:var(--accent); }
.fan-health-list { padding:4px 16px 12px; }
.fan-health-list > div { display:flex; align-items:flex-start; justify-content:space-between; gap:14px; padding:11px 0; border-bottom:1px solid var(--line); }
.fan-health-list > div:last-child { border-bottom:0; }
.fan-health-list span { color:var(--fg-muted); font-size:var(--fs-xs); }
.fan-health-list strong { text-align:right; font-size:var(--fs-xs); font-weight:650; overflow-wrap:anywhere; max-width:60%; }
.fan-diagnostic-error { display:flex; gap:8px; align-items:flex-start; margin:0 16px 14px; padding:10px 12px; border-radius:8px; background:color-mix(in oklch,var(--err) 9%,var(--bg-1)); color:var(--err); font-size:var(--fs-xs); }
.fan-health-message { padding:0 16px 14px; color:var(--fg-muted); font-size:var(--fs-xs); line-height:1.5; }
.fan-dashboard-head { padding:8px 2px 0; display:flex; flex-direction:column; gap:14px; }
.fan-dashboard-title { display:flex; align-items:center; justify-content:space-between; gap:18px; flex-wrap:wrap; }
.fan-eyebrow { color:var(--accent); font-size:10px; font-weight:800; letter-spacing:.16em; text-transform:uppercase; margin-bottom:5px; }
.fan-main-title { font-size:clamp(25px,3vw,34px); font-weight:750; letter-spacing:-.045em; line-height:1.1; color:var(--fg); }
.fan-main-sub { font-size:var(--fs-sm); color:var(--fg-muted); margin-top:6px; }
.fan-live-status { display:flex; align-items:center; gap:10px; padding:10px 14px; border:1px solid var(--line); border-radius:10px; background:var(--bg-2); min-width:220px; }
.fan-live-status.is-active { border-color:color-mix(in oklch,var(--ok) 45%,var(--line)); }
.fan-live-status.is-error { border-color:color-mix(in oklch,var(--err) 50%,var(--line)); }
.fan-live-dot { width:9px; height:9px; border-radius:50%; background:var(--fg-dim); flex-shrink:0; }
.fan-live-status.is-active .fan-live-dot { background:var(--ok); box-shadow:0 0 0 4px color-mix(in oklch,var(--ok) 14%,transparent); }
.fan-live-status.is-error .fan-live-dot { background:var(--err); }
.fan-live-label { font-weight:700; font-size:var(--fs-sm); }
.fan-live-caption { color:var(--fg-muted); font-size:var(--fs-xs); margin-top:2px; }
.fan-runtime-strip { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:0; border-top:1px solid var(--line); border-bottom:1px solid var(--line); background:var(--bg-1); }
.fan-runtime-item { padding:13px 16px; display:flex; flex-direction:column; gap:7px; min-width:0; border-right:1px solid var(--line); }
.fan-runtime-item:nth-child(3) { border-right:0; }
.fan-runtime-label { color:var(--fg-muted); font-size:10px; font-weight:700; letter-spacing:.07em; }
.fan-runtime-item strong { font:600 17px/1.25 var(--font-mono); overflow-wrap:anywhere; }
.fan-runtime-note { grid-column:1/-1; padding:9px 16px; color:var(--fg-muted); background:var(--bg-2); font-size:var(--fs-xs); }
.fan-error-inline { display:flex; align-items:center; gap:8px; color:var(--err); font-size:var(--fs-sm); padding:10px 12px; border-radius:8px; background:color-mix(in oklch,var(--err) 7%,var(--bg-1)); }
.fan-kpi-grid { gap:12px; }
.fan-kpi-grid .kpi { padding:16px; border:1px solid var(--line); background:var(--bg-1); }
.fan-kpi-grid .kpi-label { letter-spacing:.08em; }
.fan-kpi-grid .kpi-value { font-size:clamp(23px,2.5vw,30px); margin:8px 0; }
.fan-card-grid { grid-template-columns:repeat(3,minmax(0,1fr)); }
.fan-card-grid > .card { border-radius:12px; }
@media (max-width:1000px) { .fan-tech-grid { grid-template-columns:1fr; } .fan-card-grid { grid-template-columns:repeat(2,minmax(0,1fr)); } }
@media (max-width:760px) {
 .fan-tech-grid { grid-template-columns:1fr; }
 .fan-runtime-strip { grid-template-columns:repeat(2,minmax(0,1fr)); }
 .fan-runtime-item:nth-child(2) { border-right:0; }
 .fan-runtime-item:nth-child(3) { border-top:1px solid var(--line); }
 .fan-card-grid { grid-template-columns:1fr; }
}
@media (max-width:480px) {
 .fan-dashboard-title { align-items:stretch; flex-direction:column; }
 .fan-live-status { min-width:0; }
 .fan-runtime-item { padding:11px; }
 .fan-runtime-item strong { font-size:14px; }
}
`;

const FAN_PRESETS = {
  silent:   { label:'Cichy',        icon:'🔇', desc:'Minimalne obroty · maks. komfort akustyczny', color:'oklch(0.7 0.15 230)' },
  balanced: { label:'Zbalansowany', icon:'⚖️', desc:'Wyważony hałas i chłodzenie · zalecane',     color:'oklch(0.7 0.15 160)' },
  turbo:    { label:'Turbo',        icon:'🚀', desc:'Maks. chłodzenie · wyższy hałas',             color:'oklch(0.75 0.18 50)' },
};

// Progi krzywej dla widgetu (spójne z backendem)
const PRESET_CURVE = {
  silent:   [[25,5],[40,10],[50,20],[65,50],[75,80],[85,100]],
  balanced: [[25,5],[40,15],[50,35],[60,55],[70,80],[85,100]],
  turbo:    [[25,15],[35,25],[45,50],[55,70],[65,90],[75,100]],
};

const FanGraphic = ({ rpm, size=80, color='var(--accent)', stopped=false, max=2200 }) => {
  const safeRpm = Math.max(1, rpm);
  const dur = stopped ? 0 : Math.max(0.22, 60 / Math.min(safeRpm, max));
  const blades = 7;
  const uid = `fan${size}${(color||'').replace(/\W/g,'')}`;
  return (
    <div style={{ position:'relative', width:size, height:size, display:'inline-block' }}>
      <svg width={size} height={size} viewBox="0 0 100 100" style={{ position:'absolute', inset:0 }}>
        <defs>
          <radialGradient id={`fan-bg-${uid}`} cx="50%" cy="50%" r="50%">
            <stop offset="0%"   stopColor="var(--bg)"/>
            <stop offset="80%"  stopColor="var(--bg-2)"/>
            <stop offset="100%" stopColor="var(--bg-3)"/>
          </radialGradient>
        </defs>
        <rect x="2" y="2" width="96" height="96" rx="8" fill="var(--bg-2)" stroke="var(--line-strong)" strokeWidth="1"/>
        <circle cx="50" cy="50" r="47" fill={`url(#fan-bg-${uid})`} stroke="var(--line-strong)" strokeWidth="0.8"/>
        {[[10,10],[90,10],[10,90],[90,90]].map(([x,y],i)=>(
          <g key={i}>
            <circle cx={x} cy={y} r="3" fill="var(--bg-3)" stroke="var(--line-strong)" strokeWidth="0.5"/>
            <circle cx={x} cy={y} r="1.2" fill="var(--bg)"/>
          </g>
        ))}
      </svg>
      <svg width={size} height={size} viewBox="0 0 100 100"
        className={"fan-svg" + (stopped ? " fan-stop" : "")}
        style={{ position:'absolute', inset:0, animationDuration: dur+'s' }}>
        <defs>
          <linearGradient id={`fan-blade-${uid}`} x1="50%" y1="50%" x2="100%" y2="0%">
            <stop offset="0%"   stopColor={color} stopOpacity="0.35"/>
            <stop offset="60%"  stopColor={color} stopOpacity="0.85"/>
            <stop offset="100%" stopColor={color} stopOpacity="0.55"/>
          </linearGradient>
        </defs>
        {Array.from({length:blades}).map((_,i) => (
          <g key={i} transform={`rotate(${(i/blades)*360} 50 50)`}>
            <path d="M 50 50 C 58 44 70 36 84 42 C 80 50 70 56 60 58 C 54 56 51 53 50 50 Z"
              fill={`url(#fan-blade-${uid})`} stroke={color} strokeWidth="0.5" strokeOpacity="0.7"/>
            <path d="M 53 49 C 62 43 72 38 82 43" fill="none" stroke={color} strokeOpacity="0.55" strokeWidth="0.6" strokeLinecap="round"/>
          </g>
        ))}
        <circle cx="50" cy="50" r="14" fill="var(--bg-1)" stroke={color} strokeWidth="0.8"/>
        <circle cx="50" cy="50" r="12" fill="var(--bg-2)" stroke="var(--line)" strokeWidth="0.5"/>
        <circle cx="50" cy="50" r="9"  fill={color} opacity="0.18"/>
        <circle cx="50" cy="50" r="2.5" fill={color}/>
        <circle cx="50" cy="50" r="0.9" fill="var(--bg)"/>
      </svg>
      {!stopped && rpm > 1200 && (
        <div style={{ position:'absolute', inset:6, borderRadius:'50%',
          background:`radial-gradient(circle, transparent 50%, color-mix(in oklch, ${color} 8%, transparent) 70%, transparent 80%)`,
          pointerEvents:'none' }}/>
      )}
    </div>
  );
};

const FanCard = ({ fan, index, autoMode, hwmonFans, onFansUpdate }) => {
  const [localPWM, setLocalPWM] = React.useState(fan.pwm >= 0 ? fan.pwm : 128);
  const [changing,  setChanging]  = React.useState(false);
  const [controlError, setControlError] = React.useState('');

  React.useEffect(() => {
    if (fan.pwm >= 0) setLocalPWM(fan.pwm);
  }, [fan.pwm]);

  const pwmMax  = fan.pwm_max || 255;
  const pwmPct  = Math.round((localPWM / pwmMax) * 100);
  const rpm     = fan.rpm || 0;
  const rpmKnown = fan.rpm_available !== false;
  const mode    = fan.mode; // 1=manual,2=auto
  const canControl = !!fan.controllable || !!fan.pwm_file || Number(fan.i8k_idx) >= 0;
  const isILO = fan.control_method === 'ilo4-ssh';

  const pctColor = pwmPct > 80 ? 'var(--err)' : pwmPct > 50 ? 'var(--warn)' : pwmPct > 20 ? 'var(--ok)' : 'var(--fg-dim)';

  const applyPWM = async (val) => {
    if (autoMode) return;
    setChanging(true);
    try {
      // Używamy pwm_file (ścieżka /sys/.../pwmN) — stabilna identyfikacja
      // niezależna od kolejności wykrywania hwmon
      // IPMI pokazuje wentylatory jako 1–6, ale komendy iLO4 są indeksowane 0–5.
      const iloIndex = Math.max(0, Number(fan.index || (index + 1)) - 1);
      const body = isILO
        ? { pwm_file: 'ilo4:' + iloIndex, fan: iloIndex, pwm: val }
        : fan.pwm_file
          ? { pwm_file: fan.pwm_file, pwm: val }
          : { fan: fan.index, pwm: val };
      const r = await fetch('/api/fans/control', {
        method:'POST', credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify(body),
      });
      const d = await r.json();
      if (!r.ok) throw new Error(d.error || d.message || 'Sterowanie wentylatorem zostało odrzucone');
      setControlError('');
      if (d.fans) onFansUpdate && onFansUpdate(d.fans);
    } catch (e) {
      setControlError(e?.message || 'Nie udało się sterować wentylatorem');
    } finally { setTimeout(() => setChanging(false), 400); }
  };

  const setPresetPWM = (val) => {
    setLocalPWM(val);
    applyPWM(val);
  };

  return (
    <div className="card" style={{ padding:'14px 16px' }}>
      <div style={{ display:'flex', alignItems:'center', gap:14, marginBottom:12 }}>
        <FanGraphic rpm={rpm} size={58} color={pctColor} stopped={rpmKnown && rpm === 0} max={fan.rpm_max || 4500}/>
        <div style={{ flex:1, minWidth:0 }}>
          <div style={{ fontWeight:600, fontSize:'var(--fs-sm)', marginBottom:2 }}>{fan.label}</div>
          <div style={{ fontSize:'var(--fs-xs)', color:'var(--fg-dim)' }}>{fan.loc}</div>
          <div style={{ fontSize:'var(--fs-xs)', color:'var(--fg-dim)', fontFamily:'var(--font-mono)', marginTop:2 }}>
            {isILO ? 'iLO 4 · SSH' : (fan.hwmon_path?.replace('/sys/class/hwmon/','') || fan.control_method || '')} {fan.pwm_file?.split('/').pop() || ''}
          </div>
        </div>
        <div style={{ textAlign:'right' }}>
          <div style={{ fontFamily:'var(--font-mono)', fontSize:20, fontWeight:700, color:pctColor, lineHeight:1 }}>
            {rpmKnown ? (rpm > 0 ? rpm.toLocaleString('pl') : '0') : (fan.pwm_pct != null && fan.pwm >= 0 ? String(Number(fan.pwm_pct))+'%' : '—')}
          </div>
          <div style={{ fontSize:9, color:'var(--fg-dim)', letterSpacing:'.08em', marginTop:2 }}>{rpmKnown ? 'RPM' : (fan.pwm_pct != null && fan.pwm >= 0 ? 'PRĘDKOŚĆ BMC' : 'BRAK DANYCH')}</div>
        </div>
      </div>

      {controlError && <div role="alert" style={{ marginBottom:10, padding:'8px 10px', borderRadius:6, color:'var(--err)', background:'color-mix(in oklch, var(--err) 8%, transparent)', fontSize:'var(--fs-xs)' }}>{controlError}</div>}
      {/* Suwak PWM */}
      {canControl ? <div style={{ marginBottom:10 }}>
        <div style={{ display:'flex', justifyContent:'space-between', alignItems:'center', marginBottom:6 }}>
          <span style={{ fontSize:'var(--fs-xs)', color:'var(--fg-dim)' }}>{isILO ? 'Ustawiana prędkość' : 'PWM'}</span>
          <span style={{ fontFamily:'var(--font-mono)', fontSize:'var(--fs-sm)', fontWeight:600, color:pctColor }}>
            {localPWM} / {pwmMax} <span style={{ color:'var(--fg-dim)', fontWeight:400 }}>({pwmPct}%)</span>
          </span>
        </div>
        <input type="range" min={isILO ? 51 : (fan.pwm_min || 0)} max={pwmMax} value={localPWM}
          disabled={autoMode || changing}
          onChange={e => setLocalPWM(parseInt(e.target.value))}
          onMouseUp={e => applyPWM(parseInt(e.target.value))}
          onTouchEnd={e => applyPWM(parseInt(e.target.value))}
          style={{ width:'100%', accentColor:pctColor, cursor: autoMode ? 'not-allowed' : 'pointer' }}/>
        <div style={{ display:'flex', justifyContent:'space-between', fontSize:9,
          color:'var(--fg-dim)', fontFamily:'var(--font-mono)', marginTop:2 }}>
          <span>{fan.pwm_min || 0}</span>
          <span style={{ color:'var(--fg-dim)' }}>
            {mode === 2 ? '⚙ BIOS auto' : mode === 1 ? '✎ manual' : ''}
          </span>
          <span>{pwmMax}</span>
        </div>
      </div> : (
        <div style={{ marginBottom:10, fontSize:'var(--fs-xs)', color:'var(--fg-dim)' }}>
          Odczyt tylko do podglądu. Aby sterować iLO 4, skonfiguruj klucz SSH i odblokowane polecenia wentylatorów.
        </div>
      )}

      {/* Szybkie presety PWM */}
      {canControl && <div style={{ display:'flex', gap:5 }}>
        {[
          ...(!isILO ? [{ label:'Stop', val:0, color:'var(--fg-dim)' }] : []),
          { label:'25%',   val:64,  color:'var(--ok)' },
          { label:'50%',   val:128, color:'var(--ok)' },
          { label:'75%',   val:192, color:'var(--warn)' },
          { label:'Max',   val:255, color:'var(--err)' },
        ].map(p => (
          <button key={p.val}
            disabled={autoMode || changing}
            onClick={() => setPresetPWM(p.val)}
            style={{
              flex:1, padding:'5px 2px', borderRadius:5, border:'1px solid',
              fontSize:10, fontFamily:'var(--font-mono)', cursor: autoMode ? 'not-allowed' : 'pointer',
              borderColor: localPWM === p.val ? p.color : 'var(--line-strong)',
              background: localPWM === p.val ? `color-mix(in oklch, ${p.color} 15%, var(--bg-2))` : 'var(--bg-2)',
              color: localPWM === p.val ? p.color : 'var(--fg-dim)',
              opacity: autoMode ? 0.5 : 1,
              transition:'all .15s',
            }}>{p.label}</button>
        ))}
      </div>}
      {autoMode && canControl && (
        <div style={{ marginTop:6, fontSize:'var(--fs-xs)', color:'var(--accent)', textAlign:'center' }}>
          ⚙ Tryb automatyczny — wyłącz aby sterować ręcznie
        </div>
      )}
    </div>
  );
};
// Krzywa PWM dla presetu
const FanCurve = ({ preset, color='var(--accent)' }) => {
  const pts = PRESET_CURVE[preset] || PRESET_CURVE.balanced;
  const w=300, h=120, pl=28, pr=12, pt=10, pb=22;
  const x = t => pl + ((t-20)/(95-20))*(w-pl-pr);
  const y = p => h-pb - (p/100)*(h-pt-pb);
  const path = "M " + pts.map(([t,p]) => `${x(t)},${y(p)}`).join(" L ");
  const area = `${path} L ${x(pts[pts.length-1][0])},${h-pb} L ${x(pts[0][0])},${h-pb} Z`;
  return (
    <svg viewBox={`0 0 ${w} ${h}`} style={{ width:'100%', height:120 }}>
      {[0,25,50,75,100].map(p=>(
        <line key={p} x1={pl} x2={w-pr} y1={y(p)} y2={y(p)} stroke="var(--line)" strokeDasharray="2 4"/>
      ))}
      {pts.map(([t])=>(
        <text key={t} x={x(t)} y={h-6} fontSize="9" fill="var(--fg-dim)" textAnchor="middle" fontFamily="var(--font-mono)">{t}°</text>
      ))}
      {[0,50,100].map(p=>(
        <text key={p} x={pl-4} y={y(p)+3} fontSize="9" fill="var(--fg-dim)" textAnchor="end" fontFamily="var(--font-mono)">{p}%</text>
      ))}
      <path d={area} fill={color} opacity="0.15"/>
      <path d={path} fill="none" stroke={color} strokeWidth="2"/>
      {pts.map(([t,p],i)=>(
        <circle key={i} cx={x(t)} cy={y(p)} r="3" fill={color}/>
      ))}
    </svg>
  );
};

// ── FanControl — główny komponent zakładki Wentylatory ──────────────────────
const FanControl = ({ data, fans, setFans, autoMode, setAutoMode, i8kInstalled, iloRefreshing }) => {
  const [preset, setPreset] = React.useState('balanced');
  const [fanCfg, setFanCfg] = React.useState({
    zero_rpm: true, hyst: 5, night_mode: false, night_from: 22, night_to: 6, alert_tach: true, log_pwm: false,
  });
  const [saving, setSaving] = React.useState(false);
  const [profileMessage, setProfileMessage] = React.useState('');
  const [iloCfg, setIloCfg] = React.useState({enabled:false,host:'',user:'root',password:'',password_set:false});
  const [iloBusy, setIloBusy] = React.useState(false);
  const [iloMessage, setIloMessage] = React.useState('');
  React.useEffect(() => {
    fetch('/api/fans/ilo4/config', {credentials:'include'})
      .then(r => r.ok ? r.json() : null)
      .then(d => { if (d) setIloCfg(v => ({...v,...d,password:''})); })
      .catch(() => {});
  }, []);
  const saveIloCfg = async (testOnly=false) => {
    setIloBusy(true); setIloMessage('');
    try {
      const r = await fetch('/api/fans/ilo4/config', {
        method:'POST', credentials:'include', headers:{'Content-Type':'application/json'},
        body:JSON.stringify({...iloCfg, enabled:testOnly ? true : !!iloCfg.enabled}),
      });
      const d = await r.json();
      if (!r.ok) throw new Error(d.error || 'Nie udało się zapisać konfiguracji');
      setIloCfg(v => ({...v,enabled:testOnly ? true : !!v.enabled,password:'',password_set:d.password_set || v.password_set}));
      if (testOnly) {
        const tr = await fetch('/api/fans/ilo4/test',{method:'POST',credentials:'include'});
        const td = await tr.json();
        if (!tr.ok) throw new Error(td.error || 'Test połączenia nieudany');
        setIloMessage(td.message || 'Połączenie działa.');
      } else setIloMessage('Konfiguracja iLO zapisana.');
    } catch(e) { setIloMessage(e.message || 'Błąd konfiguracji iLO'); }
    finally { setIloBusy(false); }
  };

  // Wczytaj konfigurację z /api/fans/config przy montowaniu
  React.useEffect(() => {
    fetch('/api/fans/config', { credentials:'include' })
      .then(r => r.ok ? r.json() : null)
      .then(d => {
        if (!d) return;
        setPreset(d.preset || 'balanced');
        setFanCfg({
          zero_rpm:   d.zero_rpm   ?? true,
          hyst:       d.hyst       > 0 ? d.hyst : 5,
          night_mode: d.night_mode ?? false,
          night_from: d.night_from ?? 22,
          night_to:   d.night_to   ?? 6,
          alert_tach: d.alert_tach ?? true,
          log_pwm:    d.log_pwm    ?? false,
        });
      })
      .catch(() => {});
  }, []);

  // saveCfgDirect — przyjmuje gotowy obiekt (omija problem zamrożonego closure)
  const saveCfgDirect = async (cfg) => {
    setSaving(true);
    const payload = {
      preset:     cfg.preset     || preset,
      zero_rpm:   cfg.zero_rpm   ?? true,
      hyst:       cfg.hyst > 0 ? cfg.hyst : 5,
      night_mode: cfg.night_mode ?? false,
      night_from: cfg.night_from ?? 22,
      night_to:   cfg.night_to   ?? 6,
      alert_tach: cfg.alert_tach ?? true,
      log_pwm:    cfg.log_pwm    ?? false,
    };
    try {
      setProfileMessage('');
      const r = await fetch('/api/fans/config', {
        method:'POST', credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify(payload),
      });
      const d = await r.json();
      if (!r.ok) throw new Error(d.error || 'Nie udało się zastosować profilu wentylatorów');
      if (autoMode) {
        const ar = await fetch('/api/fans/auto', {
          method:'POST', credentials:'include',
          headers:{'Content-Type':'application/json'},
          body: JSON.stringify({ enable: true, preset: payload.preset }),
        });
        const ad = await ar.json();
        if (!ar.ok) throw new Error(ad.error || 'Nie udało się uruchomić trybu Auto');
      }
      setProfileMessage(data?.is_hp_server
        ? 'Profil zastosowany do wentylatorów iLO 4 (kanały 0–5).'
        : 'Profil zapisany.');
    } catch(e) {
      setProfileMessage(e?.message || 'Nie udało się zastosować profilu');
      throw e;
    } finally { setSaving(false); }
  };

  // saveCfg — wersja dla presetu (przekazuje override presetu)
  const saveCfg = async (overridePreset) => {
    saveCfgDirect({ ...fanCfg, preset: overridePreset || preset });
  };

  const toggleAuto = async () => {
    const next = !autoMode;
    setAutoMode(next);
    try {
      const r = await fetch('/api/fans/auto', {
        method:'POST', credentials:'include',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify({ enable: next, preset }),
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(d.error || 'Nie udało się zmienić trybu');
      if (d.auto !== undefined) setAutoMode(d.auto);
      if (d.preset) setPreset(d.preset);
    } catch (e) {
      setAutoMode(!next);
      window.toast?.error('Nie udało się zmienić trybu Auto: ' + (e?.message || 'błąd'));
    }
  };

  // Zmiana presetu — zapisuje od razu do backendu
  const switchPreset = async (key) => {
    setPreset(key);
    try { await saveCfg(key); } catch(e) { /* komunikat jest pokazany w panelu */ }
  };

  const rpmKnownFans = fans.filter(f => f.rpm_available !== false && Number(f.rpm) > 0);
  const stoppedRpm = fans.filter(f => f.rpm_available !== false && Number(f.rpm) === 0);
  const unknownRpm = fans.filter(f => f.rpm_available === false || f.rpm == null).length;
  const percentFans = fans.filter(f => f.control_method === 'ipmi-readonly' && Number(f.pwm) >= 0 && Number(f.pwm_pct) >= 0);
  const percentValues = percentFans.map(f => Number(f.pwm_pct)).filter(Number.isFinite);
  const avgRpm = rpmKnownFans.length ? Math.round(rpmKnownFans.reduce((s,f) => s + Number(f.rpm || 0), 0) / rpmKnownFans.length) : 0;
  const maxRpmVal = rpmKnownFans.reduce((m,f) => Math.max(m, Number(f.rpm || 0)), 0);
  const avgPct = percentValues.length ? Math.round(percentValues.reduce((a,b) => a+b, 0) / percentValues.length) : 0;
  const maxPct = percentValues.length ? Math.max(...percentValues) : 0;

  const cpuHistory = Array.isArray(data?.history?.cpu) ? data.history.cpu.map(Number).filter(Number.isFinite) : [];
  const cpuHistoryView = cpuHistory.slice(-60);
  const cpuHistoryMin = cpuHistoryView.length ? Math.floor(Math.min(...cpuHistoryView, 35) - 2) : 0;
  const cpuHistoryMax = cpuHistoryView.length ? Math.ceil(Math.max(...cpuHistoryView, 70) + 2) : 100;
  const cpuHistoryRange = Math.max(1, cpuHistoryMax - cpuHistoryMin);
  const pwmHistory = Array.isArray(data?.history?.pwm) ? data.history.pwm.map(Number).filter(Number.isFinite) : [];
  const pwmHistoryView = pwmHistory.slice(-60);
  const currentPWM = Number(data?.auto_last_percent);
  const currentPWMValid = Number.isFinite(currentPWM) && currentPWM >= 0;

  // Hottest sensor do banera
  const allSensors = (data?.groups || []).flatMap(g => g.sensors || []).filter(s => s.temp > 0);
  const hottest = allSensors.length ? allSensors.reduce((a,b) => a.temp > b.temp ? a : b) : null;

  return (
    <div className="col fan-dashboard" style={{ gap:'var(--gutter)' }}>
      <style>{FAN_STYLE}</style>
      {profileMessage && <div role="status" style={{padding:'10px 14px',borderRadius:8,border:'1px solid var(--line)',background:'var(--bg-2)',fontSize:'var(--fs-sm)',color:profileMessage.includes('Nie udało') || profileMessage.includes('odrzuci') || profileMessage.includes('błąd') ? 'var(--err)' : 'var(--fg-muted)'}}>{profileMessage}</div>}

      {/* Główny status — kompaktowy nagłówek pulpitu, bez osobnej dominującej ramki */}
      <div className="fan-dashboard-head">
        <div className="fan-dashboard-title">
          <div>
            <div className="fan-eyebrow">NIMBUS / CHŁODZENIE</div>
            <div className="fan-main-title">Wentylatory</div>
            <div className="fan-main-sub">{data?.is_hp_server ? 'HPE ProLiant · zarządzanie przez iLO 4' : 'Monitorowanie i sterowanie chłodzeniem systemu'}</div>
          </div>
          <div className={"fan-live-status "+(data?.auto_last_error ? 'is-error' : autoMode ? 'is-active' : 'is-idle')}>
            <span className="fan-live-dot"/>
            <div>
              <div className="fan-live-label">{data?.auto_last_error ? 'Błąd sterowania' : autoMode ? 'Automatyka włączona' : 'Automatyka wyłączona'}</div>
              <div className="fan-live-caption">{data?.auto_last_error ? 'Sprawdź ostatnią komendę' : autoMode ? 'Regulator działa w usłudze' : 'Chłodzeniem zarządza iLO / tryb ręczny'}</div>
            </div>
          </div>
        </div>
        {data?.is_hp_server && <div className="fan-runtime-strip">
          <div className="fan-runtime-item"><span className="fan-runtime-label">CPU REGULATORA</span><strong>{Number(data?.auto_last_temp)>0 ? Number(data.auto_last_temp).toFixed(1)+'°C' : '—'}</strong></div>
          <div className="fan-runtime-item"><span className="fan-runtime-label">OSTATNIE ZADANE PWM</span><strong>{data?.auto_last_percent !== undefined && data?.auto_last_percent !== null ? data.auto_last_percent+'%' : '—'}</strong></div>
          <div className="fan-runtime-item"><span className="fan-runtime-label">OSTATNIA UDANA REGULACJA</span><strong>{data?.auto_last_update ? new Date(data.auto_last_update).toLocaleTimeString('pl-PL') : 'Brak potwierdzenia'}</strong></div>
          <div className="fan-runtime-note">{autoMode && !data?.auto_last_error ? 'Praca w tle aktywna · panel WWW może być zamknięty' : data?.auto_last_error ? data.auto_last_error : 'Wybierz tryb automatyczny, aby Nimbus regulował PWM według temperatury.'}</div>
        </div>}
        {data?.auto_last_error && <div className="fan-error-inline" role="alert"><Icon name="alert-triangle" size={14}/>{data.auto_last_error}</div>}
      </div>

      {/* Diagnostyka kontrolera — pełna szerokość nad wykresami */}
      <div className="fan-health-top">
        <section className="card fan-tech-health">
          <div className="card-head"><div><div className="card-title">Diagnostyka kontrolera</div><div className="card-sub">Stan odczytu i regulatora</div></div><span className={"badge "+(data?.ilo_data_status === 'connected' || data?.ilo_data_status === 'connected_percent' ? 'ok' : data?.ilo_data_status === 'connected_no_rpm' || data?.ilo_data_status === 'connected_no_fans' ? 'warn' : 'err')}>{data?.ilo_data_status === 'connected' ? 'ONLINE' : data?.ilo_data_status === 'connected_percent' ? 'ONLINE · %' : data?.ilo_data_status === 'connected_no_rpm' ? 'BRAK RPM' : data?.ilo_data_status === 'connected_no_fans' ? 'BRAK WENT.' : data?.ilo_data_status === 'unavailable' ? 'NIEDOSTĘPNE' : data?.ilo_data_status === 'checking' ? 'SPRAWDZANIE' : data?.ilo_data_status === 'error' ? 'BŁĄD' : 'STATUS —'}</span></div>
          <div className="fan-health-list">
            <div><span>Kontroler</span><strong>{data?.is_hp_server ? 'HPE iLO 4 / BMC' : 'Lokalne czujniki'}</strong></div>
            <div><span>Źródło telemetrii</span><strong>{data?.ilo_data_method || 'lm-sensors'}</strong></div>
            <div><span>Ostatnia próba odczytu</span><strong>{data?.ilo_data_checked_at ? new Date(data.ilo_data_checked_at).toLocaleTimeString('pl-PL') : '—'}</strong></div>
            <div><span>Zadane PWM regulatora</span><strong>{currentPWMValid ? currentPWM+'%' : 'Brak potwierdzonej wartości'}</strong></div>
          </div>
          {(data?.auto_last_error || data?.ilo_data_status === 'error' || data?.ilo_data_status === 'unavailable') && <div className="fan-diagnostic-error"><Icon name="alert-triangle" size={14}/><span>{data?.auto_last_error || data?.ilo_data_message || 'Nie udało się odczytać telemetrii.'}</span></div>}
          {!data?.auto_last_error && data?.ilo_data_message && <div className="fan-health-message">{data.ilo_data_message}</div>}
        </section>
      </div>
      {/* Wykresy temperatury i PWM obok siebie */}
      <div className="fan-tech-grid fan-chart-grid">
        <section className="card fan-tech-chart">
          <div className="card-head">
            <div><div className="card-title">Trend temperatury CPU</div><div className="card-sub">Ostatnie {cpuHistoryView.length} próbek · historia Nimbus</div></div>
            <div className="fan-chart-current"><span>TERAZ</span><strong>{Number(data?.auto_last_temp) > 0 ? Number(data.auto_last_temp).toFixed(1)+'°C' : '—'}</strong></div>
          </div>
          <div className="fan-chart-wrap">
            {cpuHistoryView.length > 1 ? <svg viewBox="0 0 640 190" role="img" aria-label="Historia temperatury CPU" className="fan-temp-chart" preserveAspectRatio="none">
              {[0,25,50,75,100].map(p => { const y=170-p*1.45; const v=cpuHistoryMin+(p/100)*cpuHistoryRange; return <g key={p}><line x1="38" x2="628" y1={y} y2={y} stroke="var(--line)" strokeDasharray="3 5"/><text x="30" y={y+3} textAnchor="end" fontSize="10" fill="var(--fg-dim)">{Math.round(v)}°</text></g>; })}
              <path d={'M '+cpuHistoryView.map((v,i)=>{const x=38+(i/(cpuHistoryView.length-1))*590;const y=170-((v-cpuHistoryMin)/cpuHistoryRange)*145;return x+','+y;}).join(' L ')} fill="none" stroke="var(--accent)" strokeWidth="2.5" vectorEffect="non-scaling-stroke"/>
            </svg> : <div className="fan-chart-empty">Historia temperatury pojawi się po zebraniu co najmniej dwóch próbek.</div>}
          </div>
          <div className="fan-chart-legend"><span><i className="fan-legend-temp"/>Temperatura CPU</span><span>Zakres historii: {cpuHistoryView.length ? cpuHistoryMin+'–'+cpuHistoryMax+'°C' : 'brak próbek'}</span></div>
        </section>
        <section className="card fan-tech-chart fan-pwm-chart">
          <div className="card-head"><div><div className="card-title">Historia zadanego PWM</div><div className="card-sub">Ostatnie próbki regulatora · interwał 10 s</div></div><div className="fan-chart-current"><span>OSTATNIO</span><strong>{pwmHistoryView.length ? pwmHistoryView[pwmHistoryView.length-1]+'%' : '—'}</strong></div></div>
          <div className="fan-chart-wrap">
            <div className="fan-pwm-history">
            <div className="fan-pwm-history-head"><strong>Historia zadanego PWM</strong><span>{pwmHistoryView.length ? pwmHistoryView[pwmHistoryView.length-1]+'%' : 'Brak próbek'}</span></div>
            {pwmHistoryView.length > 1 ? <svg viewBox="0 0 640 76" role="img" aria-label="Historia zadanego PWM podczas pracy automatycznej" className="fan-temp-chart" preserveAspectRatio="none">
              {[0,50,100].map(p => { const y=62-p*0.5; return <g key={p}><line x1="38" x2="628" y1={y} y2={y} stroke="var(--line)" strokeDasharray="3 5"/><text x="30" y={y+3} textAnchor="end" fontSize="10" fill="var(--fg-dim)">{p}%</text></g>; })}
              <path d={'M '+pwmHistoryView.map((v,i)=>{const x=38+(i/(pwmHistoryView.length-1))*590;const y=62-(Math.max(0,Math.min(100,v))*.5);return x+','+y;}).join(' L ')} fill="none" stroke="var(--ok)" strokeWidth="2.5" vectorEffect="non-scaling-stroke"/>
            </svg> : <div className="fan-chart-empty">Historia PWM zacznie się zbierać po uruchomieniu automatycznej regulacji.</div>}
            <div className="fan-chart-legend"><span><i className="fan-legend-pwm"/>PWM zadane przez regulator</span><span>Ostatnie próbki · interwał 10 s</span></div>
            </div>
          </div>
        </section>
      

      </div>

      {/* KPI — tylko prawdziwe dane z API */}
      <div className="grid grid-3 fan-kpi-grid">
        <div className="kpi">
          <div className="kpi-label">WENTYLATORY</div>
          <div className="kpi-value">{fans.length}<span style={{color:'var(--fg-dim)',fontSize:14,fontWeight:400}}> wykrytych</span></div>
          <div className="kpi-foot"><span>{rpmKnownFans.length} z RPM · {percentValues.length} z danymi % · {unknownRpm} bez telemetrii</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">{rpmKnownFans.length ? 'ŚREDNIE RPM' : 'ŚREDNIA PRĘDKOŚĆ'}</div>
          <div className="kpi-value">{rpmKnownFans.length ? avgRpm.toLocaleString('pl') : (percentValues.length ? String(avgPct)+'%' : '—')}</div>
          <div className="kpi-foot"><span>{rpmKnownFans.length ? rpmKnownFans.length+' z odczytem RPM' : percentValues.length+' z odczytem procentowym z BMC'}</span></div>
        </div>
        <div className="kpi">
          <div className="kpi-label">{rpmKnownFans.length ? 'MAX RPM' : 'MAKS. PRĘDKOŚĆ'}</div>
          <div className="kpi-value" style={{color: maxRpmVal > 3500 ? 'var(--err)' : maxRpmVal > 2000 ? 'var(--warn)' : 'var(--fg)'}}>
            {rpmKnownFans.length ? (maxRpmVal > 0 ? maxRpmVal.toLocaleString('pl') : '—') : (percentValues.length ? String(maxPct)+'%' : '—')}
          </div>
          <div className="kpi-foot"><span>{rpmKnownFans.length ? rpmKnownFans.length+' z odczytem RPM' : (percentValues.length ? percentValues.length+' z odczytem procentowym' : unknownRpm+' bez telemetrii')}</span></div>
        </div>
      </div>

      
      {/* Tryb pracy + presety + krzywa */}
      <div className="grid grid-2-1">
        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Tryb pracy</div><div className="card-sub">Sterowanie automatyczne lub ręczne</div></div>
            <div className="card-actions">
              <span style={{ fontSize:'var(--fs-xs)', color:'var(--fg-dim)' }}>{data?.is_hp_server ? 'iLO 4' : (autoMode?'AUTO':'RĘCZNY')}</span>
              {(!data?.is_hp_server || data?.ilo4_control_configured) && <div className={"toggle "+(autoMode?'on':'')} onClick={toggleAuto} title={autoMode?'Wyłącz Auto':'Włącz Auto'} />}
            </div>
          </div>
          <div className="card-body" style={{ display:'grid', gridTemplateColumns:'repeat(3,1fr)', gap:10 }}>
            {Object.entries(FAN_PRESETS).map(([key,p]) => {
              const active = preset === key;
              return (
                <div key={key} onClick={() => switchPreset(key)}
                  title={data?.is_hp_server ? 'Zapisz profil i podgląd krzywej; iLO 4 nadal wymaga ręcznego ustawienia wentylatorów' : 'Zmień profil chłodzenia'}
                  style={{ padding:'14px', borderRadius:9, cursor:'pointer',
                    background: active ? `color-mix(in oklch, ${p.color} 14%, var(--bg-2))` : 'var(--bg-2)',
                    border: '1px solid ' + (active ? p.color : 'var(--line)'),
                    position:'relative', transition:'all .2s' }}>
                  <div style={{ fontSize:22, marginBottom:6 }}>{p.icon}</div>
                  <div style={{ fontWeight:600, fontSize:'var(--fs-sm)', marginBottom:3, color:active?p.color:'var(--fg)' }}>{p.label}</div>
                  <div style={{ fontSize:10, color:'var(--fg-muted)', lineHeight:1.4 }}>{p.desc}</div>
                  {active && <div style={{ position:'absolute', top:8, right:8, width:8, height:8, borderRadius:'50%', background:p.color, boxShadow:`0 0 8px ${p.color}` }}/>}
                </div>
              );
            })}
          </div>
        </div>

        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Krzywa wentylatorów</div><div className="card-sub">PWM vs temperatura · profil {FAN_PRESETS[preset]?.label}</div></div>
          </div>
          <div style={{ padding:'10px var(--pad-card) 4px' }}>
            <FanCurve preset={preset} color={FAN_PRESETS[preset]?.color || 'var(--accent)'}/>
          </div>
        </div>
      </div>

      {data?.is_hp_server && <div className="card">
        <div className="card-head">
          <div>
            <div className="card-title">Stan pobierania danych z iLO / BMC</div>
            <div className="card-sub">Źródło telemetrii: {data?.ilo_data_method || 'ipmitool sensor list'} · odświeżanie co 5 s</div>
          </div>
          <span className={"badge " + (iloRefreshing ? "warn" : data?.ilo_data_status === 'connected' || data?.ilo_data_status === 'connected_percent' ? "ok" : data?.ilo_data_status === 'connected_no_rpm' || data?.ilo_data_status === 'connected_no_fans' ? "warn" : "err")}>
            {iloRefreshing ? 'POBIERANIE…' : ({
              connected:'POŁĄCZONO',
              connected_percent:'POŁĄCZONO · DANE %',
              connected_no_rpm:'BRAK RPM',
              connected_no_fans:'BRAK CZUJNIKÓW',
              error:'BŁĄD ODCZYTU',
              unavailable:'BRAK IPMITOOL',
              not_applicable:'NIE DOTYCZY',
              checking:'SPRAWDZANIE…'
            }[data?.ilo_data_status] || 'BRAK STATUSU')}
          </span>
        </div>
        <div className="card-body" style={{display:'grid',gridTemplateColumns:'minmax(0,1fr) auto',gap:12,alignItems:'center'}}>
          <div style={{fontSize:'var(--fs-sm)',color: data?.ilo_data_status === 'error' || data?.ilo_data_status === 'unavailable' ? 'var(--err)' : 'var(--fg-muted)',lineHeight:1.6}}>
            {iloRefreshing ? 'Trwa żądanie danych do backendu; czekam na odpowiedź z kontrolera.' : (data?.ilo_data_message || 'Oczekiwanie na pierwszy odczyt z iLO.')}
          </div>
          <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)',textAlign:'right'}}>
            <div>Ostatnia próba</div>
            <div style={{fontFamily:'var(--font-mono)',marginTop:3}}>{data?.ilo_data_checked_at ? new Date(data.ilo_data_checked_at).toLocaleTimeString('pl-PL') : 'jeszcze nie wykonano'}</div>
          </div>
        </div>
      </div>}

      {data?.is_hp_server && <div className="card">
        <div className="card-head">
          <div><div className="card-title">Połączenie HPE iLO 4</div><div className="card-sub">Konfiguracja SSH dla iLO 4 Unlocked</div></div>
          <span className={"badge "+(iloCfg.enabled ? "ok" : "warn")}>{iloCfg.enabled ? "WŁĄCZONE" : "WYŁĄCZONE"}</span>
        </div>
        <div className="card-body" style={{display:'grid',gridTemplateColumns:'repeat(2,minmax(0,1fr))',gap:12}}>
          <label style={{display:'flex',flexDirection:'column',gap:6,fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>
            Adres IP / host iLO
            <input className="input" value={iloCfg.host||''} placeholder="192.168.31.10" onChange={e=>setIloCfg(v=>({...v,host:e.target.value}))}/>
          </label>
          <label style={{display:'flex',flexDirection:'column',gap:6,fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>
            Użytkownik iLO
            <input className="input" value={iloCfg.user||''} placeholder="Administrator" onChange={e=>setIloCfg(v=>({...v,user:e.target.value}))}/>
          </label>
          <label style={{display:'flex',flexDirection:'column',gap:6,fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>
            Hasło SSH iLO
            <input className="input" type="password" autoComplete="new-password" value={iloCfg.password||''} placeholder={iloCfg.password_set ? 'Hasło zapisane — puste zachowuje obecne' : 'Hasło do konta iLO'} onChange={e=>setIloCfg(v=>({...v,password:e.target.value}))}/>
          </label>
          <label style={{display:'flex',alignItems:'center',gap:8,fontSize:'var(--fs-sm)'}}>
            <input type="checkbox" checked={!!iloCfg.enabled} onChange={e=>setIloCfg(v=>({...v,enabled:e.target.checked}))}/> Włącz ręczne sterowanie
          </label>
        </div>
        <div className="card-actions" style={{padding:'0 var(--pad-card) var(--pad-card)',display:'flex',gap:8,flexWrap:'wrap'}}>
          <button className="btn primary" disabled={iloBusy} onClick={()=>saveIloCfg(false)}>{iloBusy?'Zapisywanie…':'Zapisz konfigurację'}</button>
          <button className="btn" disabled={iloBusy} onClick={()=>saveIloCfg(true)}>Zapisz i testuj SSH</button>
          {iloMessage && <div style={{fontSize:'var(--fs-xs)',alignSelf:'center',color:iloMessage.includes('nie')||iloMessage.includes('Błąd')?'var(--err)':'var(--ok)'}}>{iloMessage}</div>}
        </div>
        <div style={{padding:'0 var(--pad-card) var(--pad-card)',fontSize:'var(--fs-xs)',color:'var(--fg-muted)'}}>
          Hasło jest przechowywane w pliku lokalnym z uprawnieniami 0600. Logowanie hasłem wymaga pakietu <code>sshpass</code>; bez niego użyj klucza SSH. Klucz hosta iLO musi być wcześniej zweryfikowany w <code>known_hosts</code>.
        </div>
      </div>}

      {/* Karty wentylatorów */}
      {fans.length === 0 ? (
        <div className="card" style={{ padding:40, textAlign:'center', color:'var(--fg-dim)' }}>
          <Icon name="refresh" size={40} style={{ opacity:.2, display:'block', margin:'0 auto 16px' }}/>
          <div>Brak wykrytych wentylatorów</div>
          <div style={{ fontSize:'var(--fs-xs)', marginTop:8 }}>
            Zainstaluj i8kutils lub sprawdź: <code>modprobe dell-smm-hwmon</code>
          </div>
        </div>
      ) : (
        <div className="card">
          <div className="card-head">
            <div><div className="fan-section-title">Wentylatory fizyczne</div><div className="card-sub">{fans.length} wykrytych kanałów · {rpmKnownFans.length} z pomiarem RPM · {percentValues.length} z odczytem procentowym</div></div>
            <div className="card-actions">
              {data?.hwmon_fans && <button className="btn sm" onClick={async () => {
                try {
                  const r = await fetch('/api/fans/control',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({fan:0,pwm:128})});
                  const d = await r.json().catch(() => ({}));
                  if (!r.ok || d.error) throw new Error(d.error || d.message || `HTTP ${r.status}`);
                  if (d.fans) setFans(d.fans);
                } catch (e) {
                  window.toast?.error('Sterowanie wentylatorem nie powiodło się: ' + e.message);
                }
              }}><Icon name="play" size={11}/> Uruchom (50%)</button>}
            </div>
          </div>
          <div className="fan-card-grid">
            {fans.map((fan,i) => (
              <FanCard key={i} fan={fan} index={i}
                autoMode={autoMode}
                hwmonFans={data?.hwmon_fans}
                onFansUpdate={newFans => setFans(newFans)}
              />
            ))}
          </div>
        </div>
      )}

      {/* Opcje dodatkowe */}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Opcje termostatu</div>
            <div className="card-sub">{saving ? 'Zapisywanie…' : 'Zmiany zapisują się automatycznie'}</div>
          </div>
        </div>
        <div style={{ padding:'4px 0' }}>
          {[
            { key:'zero_rpm',    icon:'check', label:'Zero-RPM przy niskiej temp.',
              desc:'Wentylatory zatrzymują się gdy CPU < 40°C' },
            { key:'alert_tach', icon:'bell',  label:'Alarm przy awarii (tach=0)',
              desc:'Powiadomienie gdy wentylator nie raportuje RPM' },
            { key:'log_pwm',    icon:'log',   label:'Loguj zmiany PWM do syslog',
              desc:'Każda zmiana prędkości trafia do /var/log/syslog' },
            { key:'night_mode', icon:'clock', label:'Tryb nocny (22:00 – 06:00)',
              desc:'Wymusza profil "Cichy" w nocy niezależnie od obciążenia' },
          ].map((opt, i) => (
            <div key={opt.key} style={{ display:'flex', alignItems:'center', gap:12,
              padding:'10px var(--pad-card)', borderTop: i>0 ? '1px solid var(--line)' : 'none' }}>
              <Icon name={opt.icon} size={14} style={{ color: fanCfg[opt.key]?'var(--accent)':'var(--fg-dim)' }}/>
              <div style={{ flex:1 }}>
                <div style={{ fontWeight:500, fontSize:'var(--fs-sm)' }}>{opt.label}</div>
                <div style={{ fontSize:'var(--fs-xs)', color:'var(--fg-dim)' }}>{opt.desc}</div>
              </div>
              <div className={"toggle "+(fanCfg[opt.key]?'on':'')}
                onClick={() => {
                  const updated = {...fanCfg, [opt.key]: !fanCfg[opt.key]};
                  setFanCfg(updated);
                  saveCfgDirect(updated);
                }}/>
            </div>
          ))}
          <div style={{ padding:'10px var(--pad-card)', borderTop:'1px solid var(--line)', display:'flex', alignItems:'center', gap:16 }}>
            <Icon name="settings" size={14} style={{ color:'var(--fg-dim)' }}/>
            <div style={{ flex:1 }}>
              <div style={{ fontWeight:500, fontSize:'var(--fs-sm)' }}>Hystereza temperatury</div>
              <div style={{ fontSize:'var(--fs-xs)', color:'var(--fg-dim)' }}>Minimalna zmiana temp. przed korektą prędkości</div>
            </div>
            <div style={{ display:'flex', alignItems:'center', gap:8 }}>
              <input type="range" min="1" max="15" value={fanCfg.hyst || 5}
                onChange={e => setFanCfg(c => ({...c, hyst: parseInt(e.target.value)}))}
                onMouseUp={e => saveCfgDirect({...fanCfg, hyst: parseInt(e.target.value)})}
                onTouchEnd={e => saveCfgDirect({...fanCfg, hyst: parseInt(e.target.value)})}
                style={{ width:80, accentColor:'var(--accent)' }}/>
              <span style={{ fontFamily:'var(--font-mono)', fontSize:'var(--fs-xs)', minWidth:30 }}>{fanCfg.hyst || 5}°C</span>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
};

// ── SystemTemps — główny komponent ────────────────────────────────────────────
const SystemTemps = () => {
  const [data,       setData]       = React.useState(null);
  const [loading,    setLoading]    = React.useState(true);
  const [tab,        setTab]        = React.useState('overview');
  const [cpuHist,    setCpuHist]    = React.useState([]);
  const [mbHist,     setMbHist]     = React.useState([]);
  const [fans,       setFans]       = React.useState([]);
  const [installing, setInstalling] = React.useState(false);
  const [autoMode,   setAutoMode]   = React.useState(false);
  const [disks,      setDisks]      = React.useState([]);

  const [iloRefreshing, setIloRefreshing] = React.useState(false);
  const load = async () => {
    setIloRefreshing(true);
    try {
      const r = await fetch('/api/temps', { credentials:'include' });
      if (!r.ok) return;
      const d = await r.json();
      setData(d);
      setFans(d.fans || []);
      if (d.history?.cpu?.length) setCpuHist(d.history.cpu);
      if (d.history?.mb?.length)  setMbHist(d.history.mb);
      if (d.auto_mode !== undefined) setAutoMode(d.auto_mode);
    } catch(e) {}
    finally { setLoading(false); setIloRefreshing(false); }
  };

  const loadDisks = async () => {
    try {
      const r = await fetch('/api/storage/devices', { credentials:'include' });
      if (!r.ok) return;
      const d = await r.json();
      if (!d || !d.devices) return;
      const mapped = d.devices
        .filter(dev => dev.type === 'disk' && dev.temp > 0)
        .map(dev => ({
          bay:   dev.bay,
          model: dev.model || '—',
          temp:  dev.temp  || 0,
          type:  dev.tran === 'nvme' ? 'NVMe' : dev.rota ? 'HDD' : 'SSD',
          warn:  dev.tran === 'nvme' ? 65 : 45,
          crit:  dev.tran === 'nvme' ? 80 : 60,
        }));
      setDisks(mapped);
      // Aktualizuj store żeby inne zakładki też miały świeże dane
      if (window.storeSet && d.devices) {
        const allDisks = d.devices.filter(dev => dev.type === 'disk');
        window.storeSet('DISKS', allDisks.map(dev => ({
          bay: dev.bay, model: dev.model||'—', serial: dev.serial||'—',
          size: dev.size||'—', pool: dev.pool||'—',
          type: dev.tran==='nvme'?'NVMe':dev.rota?'HDD':'SSD',
          temp: dev.temp||0, hours: dev.hours||0, smart: dev.smart||'ok',
          io: dev.io||0,
        })));
      }
    } catch(e) {}
  };

  React.useEffect(() => {
    load();
    loadDisks();
    const id = setInterval(load, 5000);
    const id2 = setInterval(loadDisks, 30000);
    return () => { clearInterval(id); clearInterval(id2); };
  }, []);

  const install = async () => {
    setInstalling(true);
    try {
      const r = await fetch('/api/temps/install', { method:'POST', credentials:'include' });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || d.error) window.toast?.error('Instalacja nie powiodła się: ' + (d.error || `HTTP ${r.status}`));
      else window.toast?.success('Zainstalowano narzędzia czujników');
      await load();
    } catch (e) {
      window.toast?.error('Błąd połączenia: ' + e.message);
    } finally { setInstalling(false); }
  };

  const groups = data?.groups || [];
  const cpuGroups   = groups.filter(g => /core|coretemp|k10temp|cpu/i.test(g.name));
  const mbGroups    = groups.filter(g => /acpi|dell_smm|nct|it8|w83/i.test(g.name) && !/core/i.test(g.name));

  const allSensors  = groups.flatMap(g => g.sensors || []);
  const bmcGroups = groups.filter(g => /ipmi|bmc|ilo/i.test(g.name));
  const cpuSensors  = [
    ...cpuGroups.flatMap(g => g.sensors || []),
    ...bmcGroups.flatMap(g => (g.sensors || []).filter(s => /cpu|processor|core/i.test(s.label))),
  ].filter(s => s.temp > 0);
  const mbSensors   = [
    ...mbGroups.flatMap(g => g.sensors || []),
    ...bmcGroups.flatMap(g => (g.sensors || []).filter(s => !/cpu|processor|core/i.test(s.label))),
  ].filter(s => s.temp > 0);

  const cpuMax  = cpuSensors.length ? Math.max(...cpuSensors.map(s => s.temp)) : 0;
  const mbMax   = mbSensors.length  ? Math.max(...mbSensors.map(s => s.temp))  : 0;
  const fanMax  = fans.length       ? Math.max(...fans.map(f => f.rpm))        : 0;
  const diskMax = disks.reduce((m,d) => Math.max(m, d.temp||0), 0);

  const anyAlert = allSensors.some(s => s.temp >= s.warn);
  const anyCrit  = allSensors.some(s => s.temp >= s.crit);

  if (loading) return (
    <div style={{ padding:60, textAlign:'center', color:'var(--fg-dim)' }}>
      <div style={{ width:18, height:18, border:'2px solid var(--line-strong)', borderTopColor:'var(--accent)',
        borderRadius:'50%', animation:'_spin .6s linear infinite', margin:'0 auto 12px' }}/>
      <div style={{ fontFamily:'var(--font-mono)', fontSize:'var(--fs-sm)' }}>Odczyt czujników…</div>
    </div>
  );

  if (!data?.installed && !data?.ipmi_available) return (
    <div className="card" style={{ padding:48, textAlign:'center' }}>
      <Icon name="thermometer" size={48} style={{ opacity:.2, display:'block', margin:'0 auto 20px' }}/>
      <div style={{ fontWeight:700, fontSize:'var(--fs-lg)', marginBottom:10 }}>lm-sensors nie jest zainstalowany</div>
      <div style={{ color:'var(--fg-muted)', fontSize:'var(--fs-sm)', maxWidth:520, margin:'0 auto 24px', lineHeight:1.7 }}>
        Aby odczytywać temperatury CPU, płyty głównej i sterować wentylatorami, zainstaluj:<br/>
        <code style={{ color:'var(--accent)' }}>lm-sensors</code> i <code style={{ color:'var(--accent)' }}>i8kutils</code>
      </div>
      <button className="btn primary" onClick={install} disabled={installing} style={{ padding:'9px 28px' }}>
        {installing ? 'Instalowanie…' : 'Zainstaluj lm-sensors + i8kutils'}
      </button>
    </div>
  );

  const TABS = [
    { id:'overview', label:'Mapa cieplna' },
    { id:'fans',     label:`Wentylatory (${fans.length})` },
    { id:'cpu',      label:'CPU' },
    { id:'mb',       label:'Płyta główna' },
    { id:'disks',    label:'Dyski' },
    { id:'history',  label:'Historia' },
  ];

  return (
    <div className="col" style={{ gap:'var(--gutter)' }}>
      {anyCrit && (
        <div style={{ padding:'10px 14px', background:'color-mix(in oklch,var(--err) 8%,transparent)',
          border:'1px solid color-mix(in oklch,var(--err) 25%,transparent)', borderRadius:8,
          display:'flex', alignItems:'center', gap:10, fontSize:'var(--fs-sm)' }}>
          <Icon name="thermometer" size={15} style={{ color:'var(--err)', flexShrink:0 }}/>
          <span>🔴 TEMPERATURA KRYTYCZNA! Sprawdź natychmiast wentylację i nakładkę termiczną.</span>
        </div>
      )}
      {!anyCrit && anyAlert && (
        <div style={{ padding:'10px 14px', background:'oklch(0.78 0.15 75 / 0.08)',
          border:'1px solid oklch(0.78 0.15 75 / 0.3)', borderRadius:8,
          display:'flex', alignItems:'center', gap:10, fontSize:'var(--fs-sm)' }}>
          <Icon name="thermometer" size={15} style={{ color:'var(--warn)', flexShrink:0 }}/>
          <span>Niektóre czujniki przekraczają próg ostrzeżenia. Sprawdź wentylację.</span>
        </div>
      )}

      <div className="grid grid-4">
        {[
          { label:'CPU',         val: cpuMax  ? cpuMax.toFixed(1)+'°C'  : '—', sub: cpuSensors.length+' czujników', color: cpuMax  ? tempColor(cpuMax, 75, 95)  : 'var(--fg-dim)', spark: cpuHist },
          { label:'PŁYTA GŁÓWNA',val: mbMax   ? mbMax.toFixed(1)+'°C'   : '—', sub: mbSensors.length+' czujników',  color: mbMax   ? tempColor(mbMax, 55, 85)   : 'var(--fg-dim)', spark: mbHist  },
          { label:'WENTYLATORY', val: fanMax  ? fanMax.toLocaleString('pl')+' RPM' : '—', sub: fans.length+' wentylatorów', color: fanMax > 3500 ? 'var(--err)' : 'var(--accent)', spark: null },
          { label:'DYSKI',       val: diskMax ? diskMax+'°C'            : '—', sub: 'SMART · HDD/SSD/NVMe',          color: diskMax ? tempColor(diskMax, 45, 60) : 'var(--fg-dim)', spark: null  },
        ].map(({ label, val, sub, color, spark }) => (
          <div key={label} className="kpi">
            <div className="kpi-label">{label}</div>
            <div className="kpi-value" style={{ color, fontSize:22 }}>{val}</div>
            <div className="kpi-foot">
              <span>{sub}</span>
              {spark && spark.length > 0 && <MiniSparkTemp data={spark} color={color}/>}
            </div>
          </div>
        ))}
      </div>

      <div style={{ display:'flex', justifyContent:'space-between', alignItems:'center', flexWrap:'wrap', gap:8 }}>
        <div className="segmented" style={{ flexWrap:'wrap' }}>
          {TABS.map(t => (
            <button key={t.id} className={tab===t.id?'active':''} onClick={()=>setTab(t.id)}>{t.label}</button>
          ))}
        </div>
        <div className="row gap-sm">
          <span className="badge dim" style={{ fontFamily:'var(--font-mono)', fontSize:'var(--fs-xs)' }}>
            <span className="dot pulse" style={{ background:'var(--ok)' }}/>
            lm-sensors · {data?.i8k_installed ? 'i8kutils ✓' : 'bez i8k'} · co 5s
          </span>
          <button className="btn sm" onClick={load}><Icon name="refresh" size={11}/></button>
        </div>
      </div>

      {tab === 'overview' && (
        <div className="card">
          <div className="card-head">
            <div><div className="card-title">Mapa cieplna systemu</div><div className="card-sub">Wszystkie czujniki · lm-sensors</div></div>
          </div>
          <div style={{ padding:'var(--pad-card)', display:'flex', flexWrap:'wrap', gap:8 }}>
            {allSensors.filter(s => s.temp > 0).map((s, i) => {
              const pct   = Math.min(1, (s.temp - 20) / ((s.crit||100) - 20));
              const color = tempColor(s.temp, s.warn||75, s.crit||100);
              return (
                <div key={i} style={{ padding:'8px 12px', borderRadius:8, minWidth:90,
                  background:`color-mix(in oklch, ${color} ${Math.round(pct*25+5)}%, var(--bg-2))`,
                  border:`1px solid color-mix(in oklch, ${color} 30%, var(--line-strong))` }}>
                  <div style={{ fontSize:10, color:'var(--fg-dim)', textTransform:'uppercase', letterSpacing:'.05em', marginBottom:3 }}>{s.unit||'°C'}</div>
                  <div style={{ fontSize:'var(--fs-xs)', fontFamily:'var(--font-mono)', color:'var(--fg-muted)', marginBottom:2 }}>{s.label}</div>
                  <div style={{ fontSize:18, fontWeight:700, fontFamily:'var(--font-mono)', color }}>{s.temp.toFixed(1)}°C</div>
                </div>
              );
            })}
            {allSensors.filter(s => s.temp > 0).length === 0 && (
              <div style={{ color:'var(--fg-dim)', padding:'20px 0' }}>Brak odczytów czujników</div>
            )}
          </div>
        </div>
      )}

      {tab === 'fans' && (
        <FanControl
          data={data} fans={fans} setFans={setFans}
          autoMode={autoMode} setAutoMode={setAutoMode}
          i8kInstalled={data?.i8k_installed} iloRefreshing={iloRefreshing}
        />
      )}

      {tab === 'cpu' && <SensorGroup title="Procesor" sensors={cpuSensors} icon="thermometer"/>}
      {tab === 'mb'  && (
        <div className="col" style={{ gap:'var(--gutter)' }}>
          <SensorGroup title="Płyta główna / Ambient" sensors={mbSensors} icon="settings"/>
          {mbSensors.length === 0 && (
            <div className="card" style={{ padding:32, textAlign:'center', color:'var(--fg-dim)', fontSize:'var(--fs-sm)' }}>
              Brak czujników płyty głównej (acpitz, dell_smm, nct*, w83*)
            </div>
          )}
        </div>
      )}

      {tab === 'disks' && (() => {
        const diskTemps = disks.filter(d => d.temp > 0).map(d => ({
          label: d.bay, model: d.model, temp: d.temp||0,
          warn: d.type==='NVMe' ? 65 : 45, crit: d.type==='NVMe' ? 80 : 60, type: d.type,
        }));
        return (
          <div className="card">
            <div className="card-head">
              <div><div className="card-title">Temperatura dysków</div><div className="card-sub">S.M.A.R.T. · {diskTemps.length} napędów</div></div>
            </div>
            {diskTemps.length === 0 ? (
              <div style={{ padding:32, textAlign:'center', color:'var(--fg-dim)', fontSize:'var(--fs-sm)' }}>
                Brak danych o temperaturze dysków
              </div>
            ) : (
              <table className="table">
                <thead><tr><th>Bay</th><th>Model</th><th>Typ</th><th style={{ width:220 }}>Temperatura</th><th>Warn</th><th>Crit</th><th>Status</th></tr></thead>
                <tbody>
                  {diskTemps.map(d => (
                    <tr key={d.label} style={{ background: d.temp>=d.crit?'oklch(0.66 0.2 25/0.05)':d.temp>=d.warn?'oklch(0.78 0.15 75/0.04)':'' }}>
                      <td className="mono" style={{ fontWeight:600 }}>{d.label}</td>
                      <td style={{ fontSize:'var(--fs-xs)', color:'var(--fg-muted)' }}>{d.model}</td>
                      <td><span className="chip">{d.type}</span></td>
                      <td>
                        <div style={{ display:'flex', alignItems:'center', gap:10 }}>
                          <TempBar temp={d.temp} warn={d.warn} crit={d.crit} max={d.crit+5}/>
                          <span className="mono" style={{ fontWeight:600, color:tempColor(d.temp,d.warn,d.crit), minWidth:46, textAlign:'right' }}>{d.temp}°C</span>
                        </div>
                      </td>
                      <td className="mono dim">{d.warn}°C</td>
                      <td className="mono dim">{d.crit}°C</td>
                      <td>{d.temp>=d.crit?<span className="badge err">KRYT.</span>:d.temp>=d.warn?<span className="badge warn">WARN</span>:<span className="badge ok">OK</span>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        );
      })()}

      {tab === 'history' && (() => {
        const series = [cpuHist, mbHist].filter(h => h.length > 0);
        const colors = ['var(--err)', 'var(--accent)'];
        const labels = ['CPU', 'Płyta główna'];
        if (!series.length) return (
          <div className="card" style={{ padding:40, textAlign:'center', color:'var(--fg-dim)' }}>
            Historia zbierana co 30s — wróć za chwilę
          </div>
        );
        const n = Math.max(...series.map(s => s.length));
        const all = series.flat();
        const mn = Math.floor(Math.min(...all) - 3);
        const mx = Math.ceil(Math.max(...all)  + 3);
        const range = mx - mn || 1;
        const W=800, H=220, pad=40;
        const x = (i, len) => pad + (i / (len-1)) * (W - pad*2);
        const y = v => H - pad - ((v-mn)/range) * (H-pad*2);
        const gridYs = [0.25,0.5,0.75,1].map(p => ({ v: Math.round(mn+p*range), y: H-pad-p*(H-pad*2) }));
        return (
          <div className="card">
            <div className="card-head">
              <div><div className="card-title">Historia temperatur</div><div className="card-sub">Próbkowanie co 30s · {n} próbek</div></div>
            </div>
            <div style={{ padding:'var(--pad-card)' }}>
              <svg viewBox={`0 0 ${W} ${H}`} style={{ width:'100%', height:220 }} preserveAspectRatio="none">
                {gridYs.map(g => (
                  <g key={g.v}>
                    <line x1={pad} x2={W-pad} y1={g.y} y2={g.y} stroke="var(--line)" strokeDasharray="3 5"/>
                    <text x={pad-4} y={g.y+4} fontSize="10" fill="var(--fg-dim)" textAnchor="end" fontFamily="var(--font-mono)">{g.v}°</text>
                  </g>
                ))}
                {series.map((s, si) => {
                  const path = 'M ' + s.map((v,i) => `${x(i,s.length)},${y(v)}`).join(' L ');
                  const area = `M ${x(0,s.length)},${H-pad} L ${s.map((v,i)=>`${x(i,s.length)},${y(v)}`).join(' L ')} L ${x(s.length-1,s.length)},${H-pad} Z`;
                  return (
                    <g key={si}>
                      <path d={area} fill={colors[si]} opacity=".08"/>
                      <path d={path} fill="none" stroke={colors[si]} strokeWidth="2"/>
                    </g>
                  );
                })}
              </svg>
              <div style={{ display:'flex', gap:20, marginTop:10, flexWrap:'wrap' }}>
                {series.map((s, i) => (
                  <div key={i} style={{ display:'flex', alignItems:'center', gap:6, fontSize:'var(--fs-xs)' }}>
                    <div style={{ width:24, height:3, borderRadius:2, background:colors[i] }}/>
                    <span style={{ color:'var(--fg-muted)' }}>{labels[i]}</span>
                    <span className="mono" style={{ color:colors[i] }}>{s[s.length-1]?.toFixed(1)}°C</span>
                  </div>
                ))}
              </div>
            </div>
          </div>
        );
      })()}
    </div>
  );
};

window.SystemTemps = SystemTemps;
