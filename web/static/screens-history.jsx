// ===== Historia z 30 dni: zajętość, temperatury, CPU/RAM, obciążenie =====
// Wykresy liniowe w SVG: jedna oś Y na wykres, kolory serii w stałej kolejności (--hz-1…8),
// linia pomocnicza z dymkiem pod kursorem (i klawiaturą), legenda + podpisy na końcu linii,
// widok tabeli (średnia i maksimum z każdej doby).

const HZ_MAX_SERIES = 8;
const HZ_RANGES = [[1, '24 godziny'], [7, '7 dni'], [30, '30 dni']];
const hzNum = (v, d = 1) => v == null || !isFinite(v) ? '—' : Number(v).toLocaleString('pl-PL', { minimumFractionDigits: d, maximumFractionDigits: d });
const hzBytes = n => {
  if (n == null || !isFinite(n)) return '—';
  const u = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']; let i = 0, v = Math.abs(n);
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return (n < 0 ? '−' : '') + hzNum(v, v >= 100 || i === 0 ? 0 : 1) + ' ' + u[i];
};
const hzTime = (ms, days) => {
  const d = new Date(ms);
  if (days <= 1) return d.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' });
  return d.toLocaleDateString('pl-PL', { day: 'numeric', month: 'short' });
};
const hzFull = ms => new Date(ms).toLocaleString('pl-PL', { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const hzDay = ms => new Date(ms).toLocaleDateString('pl-PL', { weekday: 'short', day: 'numeric', month: 'short' });

function hzNiceTicks(min, max, count = 4) {
  if (min === max) { min -= 1; max += 1; }
  const raw = (max - min) / count, mag = Math.pow(10, Math.floor(Math.log10(raw)));
  const step = [1, 2, 2.5, 5, 10].map(m => m * mag).find(s => s >= raw) || raw;
  const lo = Math.floor(min / step) * step, hi = Math.ceil(max / step) * step, ticks = [];
  for (let v = lo; v <= hi + step / 2; v += step) ticks.push(Math.round(v * 1000) / 1000);
  return ticks;
}

function useHzWidth() {
  const ref = React.useRef(null), [w, setW] = React.useState(0);
  React.useEffect(() => {
    if (!ref.current) return;
    const ro = new ResizeObserver(e => setW(Math.round(e[0].contentRect.width)));
    ro.observe(ref.current);
    return () => ro.disconnect();
  }, []);
  return [ref, w];
}

// series: [{key, label, slot (1–8), values: [...] (null = brak danych)}]
function HzChart({ title, sub, unit, digits = 1, series, times, step, days, yMin, yMax, note, height = 210 }) {
  const [boxRef, width] = useHzWidth();
  const [hover, setHover] = React.useState(null);
  const [table, setTable] = React.useState(false);
  React.useEffect(() => setHover(null), [times]); // nowy zakres = nowe indeksy
  const direct = series.length >= 2 && series.length <= 4;
  const endW = direct ? Math.min(160, 16 + Math.max(...series.map(s => s.label.length)) * 6.4) : 14; // miejsce na podpisy końców linii
  const M = { l: 46, r: endW, t: 12, b: 26 };
  const W = Math.max(width, 280), H = height, iw = W - M.l - M.r, ih = H - M.t - M.b;
  const all = series.flatMap(s => s.values.filter(v => v != null));
  const has = all.length > 0 && times.length > 1;
  const ticks = has ? hzNiceTicks(yMin ?? Math.min(...all), yMax ?? Math.max(...all)) : [0, 1];
  const y0 = yMin ?? ticks[0], y1 = yMax ?? ticks[ticks.length - 1];
  const t0 = times[0] || 0, t1 = times[times.length - 1] || 1;
  const x = t => M.l + (t1 === t0 ? 0 : (t - t0) / (t1 - t0) * iw);
  const y = v => M.t + ih - (v - y0) / (y1 - y0 || 1) * ih;
  const gap = step * 1000 * 1.5;

  const path = vals => {
    let d = '', pen = false;
    vals.forEach((v, i) => {
      if (v == null || (i > 0 && times[i] - times[i - 1] > gap)) pen = false;
      if (v == null) return;
      d += (pen ? 'L' : 'M') + x(times[i]).toFixed(1) + ' ' + y(v).toFixed(1);
      pen = true;
    });
    return d;
  };
  // pojedyncze punkty między przerwami — rysuj kropką, żeby nie zniknęły
  const lone = vals => vals.map((v, i) => {
    if (v == null) return null;
    const prev = i > 0 && vals[i - 1] != null && times[i] - times[i - 1] <= gap;
    const next = i < vals.length - 1 && vals[i + 1] != null && times[i + 1] - times[i] <= gap;
    return prev || next ? null : i;
  }).filter(i => i != null);

  // podpisy na końcu linii, rozsunięte, żeby się nie nakładały
  const ends = direct ? series.map(s => {
    let i = s.values.length - 1; while (i >= 0 && s.values[i] == null) i--;
    return i < 0 ? null : { s, v: s.values[i], y: y(s.values[i]) };
  }).filter(Boolean).sort((a, b) => a.y - b.y) : [];
  for (let i = 1; i < ends.length; i++) if (ends[i].y - ends[i - 1].y < 13) ends[i].y = ends[i - 1].y + 13;

  const xTicks = (() => {
    if (!has) return [];
    const res = [], span = t1 - t0;
    const every = days <= 1 ? 3 * 3600e3 : days <= 7 ? 86400e3 : 5 * 86400e3;
    const start = new Date(t0); start.setMinutes(0, 0, 0);
    if (days > 1) start.setHours(0);
    for (let t = start.getTime(); t <= t1; t += every) if (t >= t0) res.push(t);
    return span > 0 ? res : [];
  })();

  const pick = clientX => {
    const r = boxRef.current?.getBoundingClientRect(); if (!r || !has) return;
    const px = clientX - r.left, t = t0 + (px - M.l) / iw * (t1 - t0);
    let best = 0;
    for (let i = 1; i < times.length; i++) if (Math.abs(times[i] - t) < Math.abs(times[best] - t)) best = i;
    setHover(best);
  };
  const onKey = e => {
    if (!has) return;
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      setHover(h => Math.max(0, Math.min(times.length - 1, (h ?? times.length - 1) + (e.key === 'ArrowLeft' ? -1 : 1))));
    } else if (e.key === 'Escape') setHover(null);
  };

  const tip = hover != null && has ? (() => {
    const hx = x(times[hover]);
    const left = hx + 14 + 210 > W ? hx - 14 - 210 : hx + 14;
    return { hx, left };
  })() : null;

  const dayRows = React.useMemo(() => {
    if (!table) return [];
    const by = new Map();
    times.forEach((t, i) => {
      const k = new Date(t).toDateString();
      if (!by.has(k)) by.set(k, { t, cols: series.map(() => []) });
      series.forEach((s, j) => { if (s.values[i] != null) by.get(k).cols[j].push(s.values[i]); });
    });
    return [...by.values()].reverse();
  }, [table, times, series]);

  return (
    <div className="card hz-card">
      <div className="card-head">
        <div><div className="card-title">{title}</div>{sub && <div className="card-sub">{sub}</div>}</div>
        <div className="card-actions"><button className="btn sm" aria-pressed={table} onClick={() => setTable(v => !v)}>{table ? 'Wykres' : 'Tabela'}</button></div>
      </div>
      <div className="card-body">
        {series.length >= 2 && (
          <div className="hz-legend" aria-hidden={table}>
            {series.map(s => <span key={s.key}><i className="hz-swatch" style={{ background: `var(--hz-${s.slot})` }} />{s.label}</span>)}
          </div>
        )}
        {!table && (
          <div ref={boxRef} className="hz-plot" tabIndex={has ? 0 : -1} onKeyDown={onKey}
            onPointerMove={e => pick(e.clientX)} onPointerLeave={() => setHover(null)} onBlur={() => setHover(null)}
            role="img" aria-label={`${title}: wykres; strzałkami w lewo i w prawo przeglądasz wartości, przycisk „Tabela” pokazuje dane jako tabelę`}>
            {width > 0 && (
              <svg width={W} height={H} style={{ display: 'block' }}>
                {ticks.map(v => (
                  <g key={v}>
                    <line x1={M.l} x2={M.l + iw} y1={y(v)} y2={y(v)} className="hz-grid" />
                    <text x={M.l - 8} y={y(v)} className="hz-axis" textAnchor="end" dominantBaseline="middle">{hzNum(v, v % 1 ? 1 : 0)}{unit === '%' ? '%' : ''}</text>
                  </g>
                ))}
                {xTicks.map(t => <text key={t} x={x(t)} y={H - 8} className="hz-axis" textAnchor="middle">{hzTime(t, days)}</text>)}
                {series.map(s => (
                  <g key={s.key}>
                    <path d={path(s.values)} fill="none" stroke={`var(--hz-${s.slot})`} strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" />
                    {lone(s.values).map(i => <circle key={i} cx={x(times[i])} cy={y(s.values[i])} r="2.5" fill={`var(--hz-${s.slot})`} />)}
                  </g>
                ))}
                {ends.map(e => (
                  <text key={e.s.key} x={M.l + iw + 8} y={e.y} className="hz-end" dominantBaseline="middle">{e.s.label}</text>
                ))}
                {tip && (
                  <g>
                    <line x1={tip.hx} x2={tip.hx} y1={M.t} y2={M.t + ih} className="hz-cross" />
                    {series.map(s => s.values[hover] != null && (
                      <circle key={s.key} cx={tip.hx} cy={y(s.values[hover])} r="4" fill={`var(--hz-${s.slot})`} className="hz-dot" />
                    ))}
                  </g>
                )}
              </svg>
            )}
            {tip && (
              <div className="hz-tip" style={{ left: tip.left, top: M.t }}>
                <div className="hz-tip-time">{hzFull(times[hover])}</div>
                {series.map(s => (
                  <div key={s.key} className="hz-tip-row">
                    <i className="hz-swatch" style={{ background: `var(--hz-${s.slot})` }} />
                    <b>{s.values[hover] == null ? '—' : hzNum(s.values[hover], digits) + (unit ? ' ' + unit : '')}</b>
                    <span>{s.label}{s.values[hover] == null && s.why?.(hover) ? ' · ' + s.why(hover) : ''}</span>
                  </div>
                ))}
              </div>
            )}
            {!has && <div className="hz-empty">Brak danych w tym zakresie.</div>}
          </div>
        )}
        {table && (
          <div className="hz-table-wrap">
            <table className="table" style={{ fontSize: 'var(--fs-sm)' }}>
              <thead><tr><th>Doba</th>{series.map(s => <th key={s.key} style={{ textAlign: 'right' }}>{s.label} <span className="hz-th-sub">śr. / maks.</span></th>)}</tr></thead>
              <tbody>{dayRows.map(r => (
                <tr key={r.t}><td>{hzDay(r.t)}</td>{r.cols.map((c, j) => (
                  <td key={j} style={{ textAlign: 'right', fontVariantNumeric: 'tabular-nums' }}>
                    {c.length ? `${hzNum(c.reduce((a, b) => a + b, 0) / c.length, digits)} / ${hzNum(Math.max(...c), digits)}` : '—'}{c.length && unit ? ' ' + unit : ''}
                  </td>))}</tr>
              ))}</tbody>
            </table>
          </div>
        )}
        {note && <div className="hz-note">{note}</div>}
      </div>
    </div>
  );
}

function HzForecast({ f }) {
  const pct = f.size ? f.used / f.size * 100 : 0;
  const soon = f.days_left != null && !f.uncertain && f.days_left < 60;
  let line;
  if (f.uncertain) line = 'Za mało danych na prognozę — potrzeba co najmniej 3 dni.';
  else if (f.days_left != null) line = `Przybywa ${hzBytes(f.per_day)} na dobę — przy tym tempie zapełni się za ${hzLeft(f.days_left)}`.replace(/\.?$/, '.');
  else if (f.per_day < -f.size * 0.0001) line = `Ubywa ${hzBytes(-f.per_day)} na dobę.`;
  else line = 'Zajętość stoi w miejscu.';
  return (
    <div className={'hz-fc' + (soon ? ' soon' : '')}>
      <div className="hz-fc-name">{f.name}{soon && <span className="badge err" style={{ marginLeft: 8 }}>⚠ Kończy się miejsce</span>}</div>
      <div className="hz-fc-pct">{hzNum(pct, 0)}%</div>
      <div className="hz-fc-sub">{hzBytes(f.used)} z {hzBytes(f.size)}</div>
      <div className="hz-bar"><i style={{ width: Math.min(100, pct) + '%' }} /></div>
      <div className="hz-fc-line">{line}</div>
    </div>
  );
}
const hzLeft = d => d > 3650 ? 'ponad 10 lat' : d >= 730 ? `ok. ${Math.round(d / 365)} lat` : d >= 365 ? 'ok. rok' : d >= 60 ? `ok. ${Math.round(d / 30.4)} mies.` : d >= 2 ? `ok. ${Math.round(d)} dni` : 'mniej niż 2 dni';

const HistoryCharts = () => {
  const [days, setDays] = React.useState(7);
  const [d, setD] = React.useState(null);
  const [error, setError] = React.useState('');
  const [picked, setPicked] = React.useState(null); // numer seryjny → slot koloru (stały)

  React.useEffect(() => {
    let alive = true;
    const load = async () => {
      try {
        const r = await fetch('/api/history?days=' + days, { credentials: 'include' });
        const j = await r.json();
        if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
        if (alive) { setD(j); setError(''); }
      } catch (e) { if (alive) setError(e.message); }
    };
    load();
    const t = setInterval(load, 5 * 60e3);
    return () => { alive = false; clearInterval(t); };
  }, [days]);

  const pts = d?.points || [];
  const times = React.useMemo(() => pts.map(p => p.t * 1000), [d]);
  const diskKeys = React.useMemo(() => {
    const seen = new Set(); pts.forEach(p => { Object.keys(p.temps || {}).forEach(k => seen.add(k)); (p.asleep || []).forEach(k => seen.add(k)); });
    const name = k => d?.disks?.[k]?.name || k;
    return [...seen].sort((a, b) => name(a).localeCompare(name(b), 'pl', { numeric: true }));
  }, [d]);
  // kolor należy do dysku, nie do pozycji: przy wyborze dostaje pierwszy wolny slot i go zachowuje
  React.useEffect(() => {
    if (!diskKeys.length) return;
    setPicked(p => {
      if (p && Object.keys(p).some(k => diskKeys.includes(k))) return p;
      const init = {}; diskKeys.slice(0, HZ_MAX_SERIES).forEach((k, i) => init[k] = i + 1); return init;
    });
  }, [diskKeys]);
  const toggleDisk = k => setPicked(p => {
    const n = { ...p };
    if (n[k]) { delete n[k]; return n; }
    const used = new Set(Object.values(n));
    const free = [1, 2, 3, 4, 5, 6, 7, 8].find(s => !used.has(s));
    if (!free) { window.toast?.info('Naraz najwyżej 8 dysków — odznacz któryś'); return p; }
    n[k] = free; return n;
  });

  if (error) return <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>Nie udało się wczytać historii: {error}</div></div>;
  if (!d) return <div className="card"><div className="card-body" style={{ color: 'var(--fg-dim)' }}>Wczytywanie…</div></div>;

  const step = d.step || 900;
  const volKeys = (d.forecast || []).map(f => f.key).filter(k => pts.some(p => p.vols?.[k]));
  const volSeries = volKeys.slice(0, HZ_MAX_SERIES).map((k, i) => ({ key: k, label: d.vols?.[k] || k, slot: i + 1, values: pts.map(p => p.vols?.[k]?.s ? p.vols[k].u / p.vols[k].s * 100 : null) }));
  const diskLabel = k => d.disks?.[k]?.name || k;
  const diskSeries = diskKeys.filter(k => picked?.[k]).map(k => ({
    key: k, label: diskLabel(k), slot: picked[k],
    values: pts.map(p => p.temps?.[k] ?? null),
    why: i => (pts[i]?.asleep || []).includes(k) ? 'uśpiony' : '',
  }));
  const hasCpuTemp = pts.some(p => p.cpu_temp > 0);
  const sinceDays = d.since ? (Date.now() / 1000 - d.since) / 86400 : 0;

  return (
    <div className="hz-root" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div className="hz-filters">
        <div className="segmented" role="group" aria-label="Zakres czasu">
          {HZ_RANGES.map(([v, l]) => <button key={v} className={days === v ? 'active' : ''} aria-pressed={days === v} onClick={() => setDays(v)}>{l}</button>)}
        </div>
        <span className="hz-muted">
          {pts.length ? `Punkt co ${step >= 3600 ? step / 3600 + ' godz.' : step / 60 + ' min'}` : ''}
          {d.since && sinceDays < days ? ` · dane zbierane od ${hzFull(d.since * 1000)}` : ''}
        </span>
      </div>

      {pts.length < 2 ? (
        <div className="card"><div className="card-body">
          <b>Historia dopiero się zbiera.</b>
          <div className="hz-muted" style={{ marginTop: 6 }}>Panel zapisuje punkt co 15 minut i przechowuje 30 dni. Pierwsze wykresy pojawią się po około pół godzinie, prognoza zapełnienia — po 3 dniach.</div>
        </div></div>
      ) : (<>
        {(d.forecast || []).length > 0 && (
          <div className="card">
            <div className="card-head"><div><div className="card-title">Miejsce na dane</div><div className="card-sub">Prognoza z ostatnich {Math.max(1, Math.round(Math.min(30, sinceDays)))} dni (trend liniowy)</div></div></div>
            <div className="card-body hz-fc-grid">{d.forecast.map(f => <HzForecast key={f.key} f={f} />)}</div>
          </div>
        )}
        {volSeries.length > 0 && <HzChart title="Zajętość" sub="Procent zajętego miejsca" unit="%" series={volSeries} times={times} step={step} days={days} yMin={0} yMax={100} />}
        {diskKeys.length > 0 && (<>
          {diskKeys.length > HZ_MAX_SERIES && (
            <div className="hz-chips" role="group" aria-label="Dyski na wykresie temperatur">
              {diskKeys.map(k => <button key={k} className={'hz-chip' + (picked?.[k] ? ' on' : '')} aria-pressed={!!picked?.[k]} onClick={() => toggleDisk(k)}>
                {picked?.[k] && <i className="hz-swatch" style={{ background: `var(--hz-${picked[k]})` }} />}{diskLabel(k)}</button>)}
            </div>
          )}
          <HzChart title="Temperatury dysków" sub={days <= 1 ? 'Odczyt co 15 minut' : 'Najwyższa temperatura w przedziale'} unit="°C" digits={0}
            series={diskSeries} times={times} step={step} days={days}
            note="Przerwa w linii: dysk był uśpiony (panel nie budzi go do odczytu temperatury) albo serwer był wyłączony." />
        </>)}
        <HzChart title="Procesor i pamięć" sub="Średnie wykorzystanie w przedziale" unit="%" series={[
          { key: 'cpu', label: 'Procesor', slot: 1, values: pts.map(p => p.cpu) },
          { key: 'mem', label: 'Pamięć RAM', slot: 2, values: pts.map(p => p.mem) },
        ]} times={times} step={step} days={days} yMin={0} yMax={100} />
        {hasCpuTemp && <HzChart title="Temperatura procesora" sub="Najwyższa w przedziale" unit="°C" digits={0}
          series={[{ key: 'ct', label: 'Procesor', slot: 1, values: pts.map(p => p.cpu_temp > 0 ? p.cpu_temp : null) }]} times={times} step={step} days={days} />}
        <HzChart title="Obciążenie systemu" sub="Średnie obciążenie (load average, 1 min)" digits={2}
          series={[{ key: 'load', label: 'Obciążenie', slot: 1, values: pts.map(p => p.load) }]} times={times} step={step} days={days} yMin={0} />
      </>)}
    </div>
  );
};

window.HistoryCharts = HistoryCharts;
