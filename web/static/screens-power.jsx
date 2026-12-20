// ===== Oszczędzanie energii: usypianie dysków, tryb procesora, harmonogram wyłączania =====

const PIcon = window.Icon;
const P_SPIN = [[0, 'nigdy'], [10, '10 min'], [20, '20 min'], [30, '30 min'], [60, '1 godz.'], [120, '2 godz.'], [240, '4 godz.']];
const P_DAYS = ['Pn', 'Wt', 'Śr', 'Cz', 'Pt', 'So', 'Nd'];
const P_GOV = {
  powersave: ['Oszczędny', 'najniższe zużycie prądu; na nowszych procesorach Intel/AMD i tak przyspiesza pod obciążeniem'],
  schedutil: ['Zrównoważony', 'taktowanie dopasowane do obciążenia — dobry wybór dla NAS'],
  ondemand: ['Na żądanie', 'przyspiesza, gdy jest praca'],
  conservative: ['Ostrożny', 'przyspiesza stopniowo'],
  performance: ['Wydajny', 'zawsze najwyższe taktowanie — najwięcej prądu'],
  userspace: ['Ręczny', 'taktowanie ustawiane przez inny program'],
};
const P_EPP = {
  power: 'Maksymalna oszczędność', balance_power: 'Oszczędność', balance_performance: 'Równowaga',
  performance: 'Wydajność', default: 'Domyślne',
};
const pBytes = b => { const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; while (b >= 1000 && i < 4) { b /= 1000; i++; } return (i ? b.toFixed(b >= 10 ? 0 : 1) : b) + ' ' + u[i]; };
const pSel = { background: 'var(--bg-2)', border: '1px solid var(--line-strong)', borderRadius: 5, padding: '5px 8px', color: 'var(--fg)', fontSize: 'var(--fs-sm)' };

const PowerSaving = () => {
  const [data, setData] = React.useState(null);
  const [cfg, setCfg] = React.useState(null);
  const [dirty, setDirty] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [error, setError] = React.useState('');
  const [warnings, setWarnings] = React.useState([]);

  const load = React.useCallback(async () => {
    try {
      const r = await fetch('/api/power-saving', { credentials: 'include' });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
      setData(d); setCfg(c => (dirtyRef.current && c) ? c : d.config); setError('');
    } catch (e) { setError(e.message); }
  }, []);
  const dirtyRef = React.useRef(false); dirtyRef.current = dirty;
  React.useEffect(() => { load(); const id = setInterval(load, 30000); return () => clearInterval(id); }, [load]);

  const up = p => { setCfg(c => ({ ...c, ...p })); setDirty(true); };
  const upSched = p => { setCfg(c => ({ ...c, schedule: { ...c.schedule, ...(typeof p === 'function' ? p(c.schedule) : p) } })); setDirty(true); };
  const save = async () => {
    setSaving(true); setError(''); setWarnings([]);
    try {
      const r = await fetch('/api/power-saving', { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(cfg) });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || d.error) throw new Error(d.error || 'HTTP ' + r.status);
      setDirty(false); setWarnings(d.warnings || []);
      window.toast?.success('Ustawienia oszczędzania energii zapisane');
      await load();
    } catch (e) { setError(e.message); }
    finally { setSaving(false); }
  };

  if (!data || !cfg) return error ? <div className="card"><div className="card-body" role="alert" style={{ color: 'var(--err)' }}>{error}</div></div> : <div className="dim" style={{ padding: 40, textAlign: 'center' }}>Wczytywanie…</div>;
  const cpu = data.cpu || {};
  const sc = cfg.schedule;
  const nextInfo = (() => {
    if (!sc.enabled) return null;
    const days = P_DAYS.filter((_, i) => sc.days[i]);
    const crosses = sc.on <= sc.off;
    return `Wyłączenie o ${sc.off} (${days.length === 7 ? 'codziennie' : days.join(', ')}), włączenie o ${sc.on}${crosses ? ' następnego dnia' : ''}.`;
  })();

  return (
    <div className="col" style={{ gap: 'var(--gutter)' }}>
      {/* Dyski */}
      <div className="card">
        <div className="card-head"><div>
          <div className="card-title">Usypianie dysków</div>
          <div className="card-sub">Dysk HDD zatrzymuje talerze po okresie bez odczytów i zapisów — zużywa wtedy ok. 1 W zamiast 5–8 W i jest cichszy. Pierwszy dostęp po uśpieniu trwa kilka sekund.</div>
        </div></div>
        {!data.hdparm ? <div className="card-body">Brak programu <span className="mono">hdparm</span>. Doinstaluj moduł „Narzędzia dysków”: <span className="mono">sudo bash install.sh --update --packages disktools</span></div>
          : !(data.disks || []).length ? <div className="card-body dim">Nie znaleziono dysków talerzowych (HDD). Dyski SSD i NVMe same oszczędzają energię.</div>
          : <table className="table">
              <thead><tr><th>Dysk</th><th>Model</th><th>Teraz</th><th>Uśpij po bezczynności</th></tr></thead>
              <tbody>{data.disks.map(d => (
                <tr key={d.serial}>
                  <td><span className="mono" style={{ fontWeight: 500 }}>/dev/{d.name}</span><div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>{pBytes(d.size)}{d.tran ? ' · ' + d.tran.toUpperCase() : ''}</div></td>
                  <td style={{ fontSize: 'var(--fs-sm)' }}>{d.model || '—'}<div className="mono dim" style={{ fontSize: 'var(--fs-xs)' }}>{d.serial}</div></td>
                  <td>{d.state === 'standby' ? <span className="badge">uśpiony</span> : d.state === 'active' ? <span className="badge ok">pracuje</span> : <span className="dim">—</span>}</td>
                  <td><select style={pSel} aria-label={'Uśpij ' + d.name + ' po'} value={cfg.disks[d.serial] || 0}
                    onChange={e => { const m = Number(e.target.value); setCfg(c => { const disks = { ...c.disks }; if (m) disks[d.serial] = m; else delete disks[d.serial]; return { ...c, disks }; }); setDirty(true); }}>
                    {P_SPIN.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
                  </select></td>
                </tr>))}
              </tbody>
            </table>}
        {data.hdparm && (data.disks || []).length > 0 && <div className="card-body dim" style={{ fontSize: 'var(--fs-xs)', paddingTop: 0 }}>
          Dysk nie zaśnie, jeśli coś stale go używa (np. baza danych, pobieranie, logi aplikacji na tym dysku). Nie ustawiaj zbyt krótkiego czasu dla często używanych dysków — częste rozkręcanie zużywa mechanikę. Niektóre dyski (np. część Seagate IronWolf) ignorują to ustawienie.
        </div>}
      </div>

      {/* Procesor */}
      <div className="card">
        <div className="card-head"><div>
          <div className="card-title">Procesor</div>
          <div className="card-sub">{cpu.supported ? `Sterownik ${cpu.driver || '—'} · ${cpu.count} rdzeni · teraz: ${P_GOV[cpu.governor]?.[0] || cpu.governor}${cpu.epp ? ' / ' + (P_EPP[cpu.epp] || cpu.epp) : ''}` : 'Ten system nie pozwala zmieniać taktowania procesora (brak cpufreq — np. maszyna wirtualna).'}</div>
        </div></div>
        {cpu.supported && <div className="card-body col" style={{ gap: 10 }}>
          <div role="radiogroup" aria-label="Tryb procesora" className="col" style={{ gap: 6 }}>
            <label className="row" style={{ gap: 8, cursor: 'pointer', alignItems: 'flex-start' }}><input type="radio" name="gov" checked={!cfg.governor} onChange={() => up({ governor: '', epp: '' })} />
              <span><b>Bez zmian</b> <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>— ustawienie systemu</span></span></label>
            {(cpu.governors || []).filter(g => g !== 'userspace').map(g => (
              <label key={g} className="row" style={{ gap: 8, cursor: 'pointer', alignItems: 'flex-start' }}><input type="radio" name="gov" checked={cfg.governor === g} onChange={() => up({ governor: g })} />
                <span><b>{P_GOV[g]?.[0] || g}</b> <span className="mono dim" style={{ fontSize: 'var(--fs-xs)' }}>{g}</span> <span className="dim" style={{ fontSize: 'var(--fs-xs)' }}>— {P_GOV[g]?.[1] || ''}</span></span></label>
            ))}
          </div>
          {(cpu.epps || []).length > 0 && cfg.governor && cfg.governor !== 'performance' && (
            <label className="row" style={{ gap: 8, alignItems: 'center', fontSize: 'var(--fs-sm)' }}>Preferencja procesora
              <select style={pSel} value={cfg.epp} onChange={e => up({ epp: e.target.value })}>
                <option value="">bez zmian</option>
                {cpu.epps.map(e => <option key={e} value={e}>{P_EPP[e] || e}</option>)}
              </select></label>
          )}
        </div>}
      </div>

      {/* Harmonogram */}
      <div className="card">
        <div className="card-head">
          <div><div className="card-title">Wyłączanie na noc</div>
            <div className="card-sub">Serwer wyłącza się o wybranej porze i sam włącza rano — budzikiem w zegarze płyty głównej. Gdy trwa kopia zapasowa lub aktualizacja kontenerów, wyłączenie czeka na jej koniec (do 2 godzin).</div></div>
          <div className="card-actions"><div className={'toggle' + (sc.enabled ? ' on' : '')} role="switch" aria-checked={sc.enabled} aria-label="Wyłączanie na noc"
            aria-disabled={!data.schedule_supported && !sc.enabled} tabIndex={0}
            style={{ cursor: data.schedule_supported || sc.enabled ? 'pointer' : 'not-allowed', opacity: data.schedule_supported || sc.enabled ? 1 : .45 }}
            onClick={() => (data.schedule_supported || sc.enabled) && upSched(s => ({ enabled: !s.enabled }))}
            onKeyDown={e => { if ((e.key === ' ' || e.key === 'Enter') && (data.schedule_supported || sc.enabled)) { e.preventDefault(); upSched(s => ({ enabled: !s.enabled })); } }} /></div>
        </div>
        <div className="card-body col" style={{ gap: 10 }}>
          {!data.schedule_supported && <div style={{ fontSize: 'var(--fs-sm)', color: 'var(--warn)' }}>Ten serwer nie ma budzika w zegarze płyty głównej dostępnego dla systemu (brak rtcwake lub /sys/class/rtc/rtc0/wakealarm) — automatyczne włączanie nie zadziała.</div>}
          <div className="row" style={{ gap: 14, flexWrap: 'wrap', alignItems: 'center', opacity: sc.enabled ? 1 : .55 }}>
            <label className="row" style={{ gap: 6, alignItems: 'center', fontSize: 'var(--fs-sm)' }}>Wyłącz o <input type="time" style={pSel} value={sc.off} disabled={!sc.enabled} onChange={e => upSched({ off: e.target.value })} /></label>
            <label className="row" style={{ gap: 6, alignItems: 'center', fontSize: 'var(--fs-sm)' }}>Włącz o <input type="time" style={pSel} value={sc.on} disabled={!sc.enabled} onChange={e => upSched({ on: e.target.value })} /></label>
            <div className="row" role="group" aria-label="Dni wyłączania" style={{ gap: 4 }}>
              {P_DAYS.map((d, i) => (
                <button key={d} type="button" className={'btn sm' + (sc.days[i] ? ' primary' : '')} aria-pressed={sc.days[i]} disabled={!sc.enabled}
                  onClick={() => upSched(s => { const days = [...s.days]; days[i] = !days[i]; return { days }; })}>{d}</button>
              ))}
            </div>
          </div>
          {nextInfo && <div className="dim" style={{ fontSize: 'var(--fs-sm)' }}>{nextInfo}</div>}
          <div className="dim" style={{ fontSize: 'var(--fs-xs)' }}>
            Przed pierwszą nocą sprawdź w BIOS/UEFI, że budzenie z zegara (RTC Alarm / Resume by RTC) nie jest wyłączone, i ustaw kopie zapasowe poza godzinami wyłączenia. Serwer włączony ręcznie w nocy nie wyłączy się ponownie tej samej nocy.
          </div>
        </div>
      </div>

      {(error || warnings.length > 0) && <div className="card"><div className="card-body" role="alert" style={{ fontSize: 'var(--fs-sm)' }}>
        {error && <div style={{ color: 'var(--err)' }}>{error}</div>}
        {warnings.length > 0 && <><div style={{ color: 'var(--warn)' }}>Zapisano, ale części ustawień nie udało się zastosować od razu:</div><ul style={{ margin: '4px 0 0 18px' }}>{warnings.map((w, i) => <li key={i} className="mono" style={{ fontSize: 'var(--fs-xs)' }}>{w}</li>)}</ul></>}
      </div></div>}

      <div className="row" style={{ gap: 8, justifyContent: 'flex-end' }}>
        {dirty && <button className="btn" disabled={saving} onClick={() => { setCfg(data.config); setDirty(false); }}>Odrzuć</button>}
        <button className="btn primary" disabled={!dirty || saving} onClick={save}>{saving ? 'Zapisywanie…' : 'Zapisz'}</button>
      </div>
    </div>
  );
};

window.PowerSaving = PowerSaving;
