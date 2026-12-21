// ===== Ruch sieciowy z historią =====
// Sumy pobranych i wysłanych danych (fizyczne karty sieciowe), wykres słupkowy w zakresach
// 24 h / 7 dni / 30 dni / 12 miesięcy, rozkład według godzin doby, alarmy i limit miesięczny.
// Kolory: sloty 1 i 2 palety wykresów historii (.hz-root) — pobrane / wysłane.

const TR_RANGES = [['24h', '24 godziny'], ['7d', '7 dni'], ['30d', '30 dni'], ['12m', '12 miesięcy']];
const trBytes = n => {
  if (n == null || !isFinite(n)) return '—';
  const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0, v = n;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return v.toLocaleString('pl-PL', { maximumFractionDigits: v >= 100 || i === 0 ? 0 : 1 }) + ' ' + u[i];
};
const trRate = bps => { const mbit = bps * 8 / 1e6; return mbit >= 1 ? mbit.toLocaleString('pl-PL', { maximumFractionDigits: mbit >= 100 ? 0 : 1 }) + ' Mb/s' : Math.round(bps * 8 / 1e3) + ' kb/s'; };
const trLabel = (t, rng) => {
  const d = new Date(t * 1000);
  if (rng === '24h') return d.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' });
  if (rng === '12m') return d.toLocaleDateString('pl-PL', { month: 'short' });
  return d.toLocaleDateString('pl-PL', { day: 'numeric', month: rng === '7d' ? 'short' : 'numeric' });
};
const trFull = (t, rng) => {
  const d = new Date(t * 1000);
  if (rng === '24h') { const e = new Date(d.getTime() + 3600e3); return d.toLocaleString('pl-PL', { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) + '–' + e.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' }); }
  if (rng === '12m') return d.toLocaleDateString('pl-PL', { month: 'long', year: 'numeric' });
  return d.toLocaleDateString('pl-PL', { weekday: 'long', day: 'numeric', month: 'long' });
};
function trTicks(max) {
  if (max <= 0) return [0, 1];
  const u = 1024 ** Math.max(0, Math.floor(Math.log(max) / Math.log(1024)));
  const raw = max / u / 4, mag = 10 ** Math.floor(Math.log10(raw));
  const step = ([1, 2, 2.5, 5, 10].map(m => m * mag).find(s => s >= raw) || raw) * u;
  const out = []; for (let v = 0; v <= max + step * 0.999; v += step) out.push(v);
  return out;
}
function useTrWidth() {
  const ref = React.useRef(null), [w, setW] = React.useState(0);
  React.useEffect(() => {
    if (!ref.current) return;
    const ro = new ResizeObserver(e => setW(Math.round(e[0].contentRect.width)));
    ro.observe(ref.current); return () => ro.disconnect();
  }, []);
  return [ref, w];
}

// Słupki zgrupowane: pobrane (slot 1) i wysłane (slot 2) obok siebie, jedna oś.
function TrBars({ title, sub, rows, labelOf, fullOf, peak, height = 220, everyLabel = 1 }) {
  const [box, width] = useTrWidth();
  const [hover, setHover] = React.useState(null);
  const [table, setTable] = React.useState(false);
  React.useEffect(() => setHover(null), [rows]);
  const M = { l: 58, r: 8, t: 10, b: 24 };
  const W = Math.max(width, 280), H = height, iw = W - M.l - M.r, ih = H - M.t - M.b;
  const max = Math.max(0, ...rows.flatMap(r => [r.rx, r.tx]));
  const ticks = trTicks(max), top = ticks[ticks.length - 1] || 1;
  const n = rows.length || 1, slot = iw / n;
  const bw = Math.max(2, Math.min(18, (slot - 4) / 2 - 1));
  const y = v => M.t + ih - v / top * ih;
  const has = max > 0;
  const step = Math.max(everyLabel, Math.ceil(n / Math.max(1, Math.floor(iw / 52))));
  // słupek z zaokrąglonym górnym końcem (4px), zakotwiczony przy osi
  const bar = (x, v) => {
    const h = Math.max(v > 0 ? 1.5 : 0, ih - (y(v) - M.t)), r = Math.min(4, bw / 2, h);
    const yb = M.t + ih, yt = yb - h;
    return `M${x},${yb}V${yt + r}Q${x},${yt} ${x + r},${yt}H${x + bw - r}Q${x + bw},${yt} ${x + bw},${yt + r}V${yb}Z`;
  };
  const onKey = e => {
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') { e.preventDefault(); setHover(h => Math.max(0, Math.min(n - 1, (h ?? n - 1) + (e.key === 'ArrowLeft' ? -1 : 1)))); }
    else if (e.key === 'Escape') setHover(null);
  };
  const pick = cx => { const r = box.current?.getBoundingClientRect(); if (!r) return; const i = Math.floor((cx - r.left - M.l) / slot); setHover(i >= 0 && i < n ? i : null); };
  const tipLeft = hover == null ? 0 : (M.l + slot * (hover + 0.5) + 14 + 250 > W ? M.l + slot * (hover + 0.5) - 14 - 250 : M.l + slot * (hover + 0.5) + 14);
  return (
    <div className="card hz-card">
      <div className="card-head">
        <div><div className="card-title">{title}</div>{sub && <div className="card-sub">{sub}</div>}</div>
        <div className="card-actions"><button className="btn sm" aria-pressed={table} onClick={() => setTable(v => !v)}>{table ? 'Wykres' : 'Tabela'}</button></div>
      </div>
      <div className="card-body">
        <div className="hz-legend"><span><i className="hz-swatch" style={{ background: 'var(--hz-1)' }} />Pobrane</span><span><i className="hz-swatch" style={{ background: 'var(--hz-2)' }} />Wysłane</span></div>
        {!table && (
          <div ref={box} className="hz-plot" tabIndex={has ? 0 : -1} onKeyDown={onKey} onPointerMove={e => pick(e.clientX)} onPointerLeave={() => setHover(null)} onBlur={() => setHover(null)}
            role="img" aria-label={title + ': wykres słupkowy; strzałkami w lewo i w prawo przeglądasz wartości, przycisk „Tabela” pokazuje dane jako tabelę'}>
            {width > 0 && (
              <svg width={W} height={H} style={{ display: 'block' }}>
                {ticks.map(v => <g key={v}><line x1={M.l} x2={M.l + iw} y1={y(v)} y2={y(v)} className="hz-grid" /><text x={M.l - 8} y={y(v)} className="hz-axis" textAnchor="end" dominantBaseline="middle">{v === 0 ? '0' : trBytes(v)}</text></g>)}
                {hover != null && <rect x={M.l + slot * hover} y={M.t} width={slot} height={ih} className="tr-hover" />}
                {rows.map((r, i) => {
                  const x0 = M.l + slot * i + (slot - (bw * 2 + 2)) / 2;
                  return <g key={i}>
                    {r.rx > 0 && <path d={bar(x0, r.rx)} fill="var(--hz-1)" />}
                    {r.tx > 0 && <path d={bar(x0 + bw + 2, r.tx)} fill="var(--hz-2)" />}
                    {i % step === 0 && <text x={M.l + slot * (i + 0.5)} y={H - 7} className="hz-axis" textAnchor="middle">{labelOf(r)}</text>}
                  </g>;
                })}
              </svg>
            )}
            {hover != null && rows[hover] && (
              <div className="hz-tip" style={{ left: tipLeft, top: M.t }}>
                <div className="hz-tip-time">{fullOf(rows[hover])}</div>
                <div className="hz-tip-row"><i className="hz-swatch" style={{ background: 'var(--hz-1)' }} /><b>{trBytes(rows[hover].rx)}</b><span>pobrane</span></div>
                <div className="hz-tip-row"><i className="hz-swatch" style={{ background: 'var(--hz-2)' }} /><b>{trBytes(rows[hover].tx)}</b><span>wysłane</span></div>
                {peak && (rows[hover].peak_rx > 0 || rows[hover].peak_tx > 0) && <div className="tr-tip-peak">Najwyższa prędkość: ↓ {trRate(rows[hover].peak_rx)} · ↑ {trRate(rows[hover].peak_tx)}</div>}
              </div>
            )}
            {!has && <div className="hz-empty">Brak danych w tym zakresie.</div>}
          </div>
        )}
        {table && (
          <div className="hz-table-wrap">
            <table className="table" style={{ fontSize: 'var(--fs-sm)' }}>
              <thead><tr><th>Okres</th><th style={{ textAlign: 'right' }}>Pobrane</th><th style={{ textAlign: 'right' }}>Wysłane</th></tr></thead>
              <tbody>{[...rows].reverse().map((r, i) => <tr key={i}><td>{fullOf(r)}</td><td style={{ textAlign: 'right', fontVariantNumeric: 'tabular-nums' }}>{trBytes(r.rx)}</td><td style={{ textAlign: 'right', fontVariantNumeric: 'tabular-nums' }}>{trBytes(r.tx)}</td></tr>)}</tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}

const TrSettings = ({ s, onSave }) => {
  const [limit, setLimit] = React.useState(s.month_limit_gb ? String(s.month_limit_gb) : '');
  const [start, setStart] = React.useState(s.month_start || 1);
  const dirty = (Number(limit) || 0) !== (s.month_limit_gb || 0) || Number(start) !== s.month_start;
  return (
    <div className="card">
      <div className="card-head"><div><div className="card-title">Alarmy</div><div className="card-sub">Powiadomienia idą na kanały z Powiadomień i na telefon</div></div></div>
      <div className="card-body tr-settings">
        <label className="tr-check"><input type="checkbox" checked={s.spike_alerts} onChange={e => onSave({ ...s, spike_alerts: e.target.checked })} />
          <span><b>Nietypowo dużo wysłanych danych</b><small>Gdy w ciągu godziny serwer wyśle ponad 2 GB i czterokrotnie więcej niż zwykle (porównanie z ostatnimi 14 dniami). Może oznaczać wyciek danych albo niezaplanowane wysyłanie.</small></span></label>
        <form className="tr-limit" onSubmit={e => { e.preventDefault(); onSave({ ...s, month_limit_gb: Number(limit) || 0, month_start: Number(start) }); }}>
          <label><span>Miesięczny limit danych (GB)</span><input className="input" inputMode="decimal" placeholder="bez limitu" value={limit} onChange={e => setLimit(e.target.value.replace(',', '.').replace(/[^0-9.]/g, ''))} /></label>
          <label><span>Okres od dnia</span><select className="input" value={start} onChange={e => setStart(e.target.value)}>{Array.from({ length: 28 }, (_, i) => <option key={i + 1} value={i + 1}>{i + 1}.</option>)}</select></label>
          <button className="btn primary" disabled={!dirty}>Zapisz</button>
          <small>Przydatne przy internecie z limitem (LTE/5G). Ostrzeżenie przy 80% i po przekroczeniu — pobrane i wysłane razem.</small>
        </form>
      </div>
    </div>
  );
};

const NetTraffic = () => {
  const [rng, setRng] = React.useState('24h');
  const [iface, setIface] = React.useState('');
  const [d, setD] = React.useState(null);
  const [err, setErr] = React.useState('');
  const load = React.useCallback(async () => {
    try {
      const r = await fetch(`/api/traffic?range=${rng}&iface=${encodeURIComponent(iface)}`, { credentials: 'include' });
      const j = await r.json(); if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
      setD(j); setErr('');
    } catch (e) { setErr(e.message); }
  }, [rng, iface]);
  React.useEffect(() => { load(); const t = setInterval(load, 60000); return () => clearInterval(t); }, [load]);
  const save = async s => {
    try {
      const r = await fetch('/api/traffic/settings', { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(s) });
      const j = await r.json(); if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
      window.toast?.success('Zapisano'); load();
    } catch (e) { window.toast?.error(e.message); }
  };

  if (!d) return <div className="hz-root tr-root">{err ? <div className="card"><div className="card-body" style={{ color: 'var(--err)' }}>{err}</div></div> : <div className="mon-empty">Wczytywanie…</div>}</div>;

  const T = d.totals, s = d.settings;
  const lim = s.month_limit_gb > 0 ? s.month_limit_gb * 1024 ** 3 : 0;
  const periodUsed = T.period.rx + T.period.tx;
  const periodLabel = s.month_start === 1 ? 'Ten miesiąc' : 'Ten okres (od ' + new Date(d.period_start).toLocaleDateString('pl-PL', { day: 'numeric', month: 'short' }) + ')';
  const tiles = [['Dziś', T.today], ['Wczoraj', T.yesterday], [periodLabel, T.period], [s.month_start === 1 ? 'Poprzedni miesiąc' : 'Poprzedni okres', T.prev]];
  const live = d.ifaces.reduce((a, x) => [a[0] + x.rx_rate, a[1] + x.tx_rate], [0, 0]);
  const peakHour = d.hours.reduce((b, h) => h.rx + h.tx > b.rx + b.tx ? h : b, d.hours[0]);
  const young = Date.now() / 1000 - d.since < 86400;

  return (
    <div className="hz-root tr-root">
      <div className="tr-bar">
        <div className="segmented" role="group" aria-label="Zakres">
          {TR_RANGES.map(([k, l]) => <button key={k} className={rng === k ? 'active' : ''} aria-pressed={rng === k} onClick={() => setRng(k)}>{l}</button>)}
        </div>
        {d.ifaces.length > 1 && (
          <select className="input tr-iface" aria-label="Karta sieciowa" value={iface} onChange={e => setIface(e.target.value)}>
            <option value="">Wszystkie karty</option>
            {d.ifaces.map(x => <option key={x.name} value={x.name}>{x.name}</option>)}
          </select>
        )}
        <span className="tr-live" title="Średnio w ostatniej minucie">Teraz: <b>↓ {trRate(live[0])}</b> · <b>↑ {trRate(live[1])}</b></span>
      </div>

      <div className="tr-tiles">
        {tiles.map(([label, v]) => (
          <div key={label} className="card tr-tile">
            <span className="tr-tile-label">{label}</span>
            <b>{trBytes(v.rx + v.tx)}</b>
            <small><i className="hz-swatch" style={{ background: 'var(--hz-1)' }} />↓ {trBytes(v.rx)} <i className="hz-swatch" style={{ background: 'var(--hz-2)' }} />↑ {trBytes(v.tx)}</small>
            {label === periodLabel && lim > 0 && (
              <div className="tr-limit-bar" role="meter" aria-label="Wykorzystanie limitu" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(periodUsed / lim * 100)}>
                <i style={{ width: Math.min(100, periodUsed / lim * 100) + '%' }} className={periodUsed >= lim ? 'err' : periodUsed >= lim * 0.8 ? 'warn' : ''} />
                <span>{Math.round(periodUsed / lim * 100)}% z {s.month_limit_gb} GB</span>
              </div>
            )}
          </div>
        ))}
      </div>

      {young && <div className="hz-muted">Panel liczy ruch od {new Date(d.since * 1000).toLocaleString('pl-PL', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })} — historia będzie się wypełniać z czasem.</div>}

      <TrBars title={{ '24h': 'Ostatnie 24 godziny', '7d': 'Ostatnie 7 dni', '30d': 'Ostatnie 30 dni', '12m': 'Ostatnie 12 miesięcy' }[rng]}
        sub={rng === '24h' ? 'Na godzinę · w podpowiedzi także najwyższa prędkość' : rng === '12m' ? 'Na miesiąc' : 'Na dobę'}
        rows={d.buckets} peak={rng === '24h'} labelOf={r => trLabel(r.t, rng)} fullOf={r => trFull(r.t, rng)}
        everyLabel={rng === '24h' ? 3 : rng === '30d' ? 5 : 1} />

      <TrBars title="Kiedy jest największy ruch" sub={'Średnio na godzinę doby, z ostatnich 30 dni' + (peakHour && peakHour.rx + peakHour.tx > 0 ? ` · najwięcej ok. ${peakHour.h}:00` : '')}
        rows={d.hours} labelOf={r => r.h + ':00'} fullOf={r => `${r.h}:00–${r.h + 1}:00`} everyLabel={3} height={180} />

      <TrSettings key={JSON.stringify(s)} s={s} onSave={save} />
      <p className="hz-muted tr-foot">Liczone są fizyczne karty sieciowe serwera — cały ruch do i z serwera, także kontenerów i maszyn wirtualnych. Ruch między innymi urządzeniami w sieci domowej nie przechodzi przez serwer i nie jest tu widoczny.</p>
    </div>
  );
};

window.NetTraffic = NetTraffic;
