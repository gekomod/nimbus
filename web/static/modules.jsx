// modules.jsx — system włączania/wyłączania modułów
// Lista modułów powstaje z nawigacji (window.NAV z data.jsx), więc każdy ekran
// z menu automatycznie dostaje przełącznik. MODULE_META dodaje tylko opis,
// ikonę i domyślny stan. Wyłączony moduł znika z menu i nie pobiera danych.

// Ekrany, których nie da się wyłączyć (bez nich nie ma jak wrócić do ustawień).
const CORE_MODULES = new Set(['dashboard', 'settings']);

const MODULE_META = {
  // Magazyn
  disks:     { icon:'💾', desc:'ZFS pools, SMART, I/O stats' },
  encryption: { icon:'🔒', desc:'Foldery szyfrowane hasłem' },
  maintenance: { icon:'🩺', desc:'Testy SMART i scrub według harmonogramu' },
  panelusers: { icon:'👤', desc:'Dostęp do plików w panelu dla zwykłych użytkowników' },
  history: { icon:'📈', desc:'Wykresy z 30 dni i prognoza zapełnienia pul' },
  selfupdate: { icon:'🔄', desc:'Aktualizacja panelu z GitHuba z powrotem do poprzedniej wersji' },
  audit: { icon:'🧾', desc:'Kto, kiedy i co zmienił w panelu' },
  weeklyreport: { icon:'📊', desc:'Cotygodniowe podsumowanie stanu serwera' },
  configbackup: { icon:'📦', desc:'Eksport i import ustawień panelu i usług' },
  power:     { icon:'🔋', desc:'Usypianie dysków, tryb procesora, wyłączanie na noc' },
  wol:       { icon:'⚡', desc:'Wake-on-LAN: budzenie komputerów w sieci' },
  traffic:   { icon:'📶', desc:'Ruch sieciowy z historią, alarm i limit miesięczny' },
  netdevices: { icon:'📡', desc:'Urządzenia w sieci i powiadomienie o nowym' },
  monitor:   { icon:'📡', desc:'Monitor dostępności: strony, porty i ping z alarmem i historią' },
  dupes:     { icon:'🗂️', desc:'Duplikaty plików: identyczna zawartość w kilku miejscach' },
  space:     { icon:'📦', desc:'Co zajmuje miejsce: rozmiary folderów, największe pliki, co rośnie' },
  quotas:    { icon:'📏', desc:'Limity miejsca dla użytkowników i grup (ZFS)' },
  protect:   { icon:'🛟', desc:'Kopie zapasowe (restic) i automatyczne snapshoty ZFS' },
  files:     { icon:'📁', desc:'Przeglądarka, upload, uprawnienia' },
  shares:    { icon:'🔗', desc:'SMB · NFS · FTP · SSH · rsync' },
  downloads: { icon:'⬇', desc:'Pobieranie plików z internetu na NAS' },
  // Aplikacje
  docker:    { icon:'🐳', desc:'Kontenery, obrazy, Compose, sieci' },
  kvm:       { icon:'🖥', desc:'QEMU/KVM, noVNC, snapshoty', enabled:false },
  media:     { icon:'🎬', desc:'Plex · Jellyfin · Navidrome' },
  nfs:       { icon:'📡', desc:'Eksporty NFS, klienci, montowanie' },
  ssh_svc:   { icon:'🔑', desc:'OpenSSH, klucze, sesje, fail2ban' },
  samba:     { icon:'🪟', desc:'SMB3, udziały sieciowe, połączenia' },
  ftp_svc:   { icon:'📤', desc:'vsftpd, TLS, tryb pasywny', enabled:false },
  webdav:    { icon:'☁', desc:'Wbudowany serwer WebDAV, HTTPS, logowanie PAM', enabled:false },
  timemachine: { icon:'⏱', desc:'Kopie zapasowe Maców przez SMB', enabled:false },
  iscsi:     { icon:'💽', desc:'Dyski blokowe przez sieć (LIO / targetcli)', enabled:false },
  rsync_svc: { icon:'🔁', desc:'Serwer rsync, moduły, użytkownicy', enabled:false },
  mail:      { icon:'✉', desc:'Postfix + Dovecot, kolejka, konta', enabled:false },
  webmail:   { icon:'📬', desc:'Klient IMAP w przeglądarce', enabled:false },
  clamav:    { icon:'🛡', desc:'Skanowanie, kwarantanna, ochrona RT' },
  // Sieć
  network:   { icon:'🌐', desc:'Interfejsy, DHCP, DNS, UFW' },
  vpn:       { icon:'🔐', desc:'WireGuard: peery, statystyki, kody QR' },
  remote:    { icon:'🛰', desc:'Tailscale · Cloudflare Tunnel · reverse proxy' },
  netdetail: { icon:'📊', desc:'Bandwidth, per-kontener, firewall' },
  servers:   { icon:'🖧', desc:'SSH do zdalnych hostów, CPU/RAM/dyski na żywo' },
  routers:   { icon:'📶', desc:'Xiaomi BE6500 · Cudy LT400 · MikroTik · OpenWrt' },
  // Bezpieczeństwo
  security:  { icon:'🛡️', desc:'Fail2ban, iptables, nftables, UFW' },
  connections: { icon:'👥', desc:'Kto jest teraz połączony: panel, SMB, SSH, NFS' },
  ransomware: { icon:'🪤', desc:'Pliki-pułapki w udziałach: migawka i blokada SMB przy szyfrowaniu' },
  // System
  logs:      { icon:'📋', desc:'journald stream, filtrowanie, eksport' },
  processes: { icon:'⚙', desc:'Lista wg CPU, kill z potwierdzeniem' },
  smart:     { icon:'🔍', desc:'Pełny raport dysków, błędy, testy' },
  temps:     { icon:'🌡', desc:'CPU, płyta główna, wentylatory, dyski' },
  ipmi:      { icon:'🧭', desc:'BMC, zasilanie, SEL — ipmitool' },
  terminal:  { icon:'💻', desc:'Sesja powłoki bash w przeglądarce' },
  hardware:  { icon:'🔧', desc:'CPU, RAM, PCIe, USB, BIOS' },
  ups:       { icon:'🔋', desc:'NUT, historia napięcia, shutdown kaskadowy', enabled:false },
  // Administracja
  cron:      { icon:'🕐', desc:'Zadania cron, dodaj/edytuj/uruchom' },
  notif:     { icon:'🔔', desc:'Email, Telegram, Discord, Slack, reguły' },
  users:     { icon:'👥', desc:'Konta, grupy, uprawnienia, 2FA' },
  updates:   { icon:'🔄', desc:'apt, unattended-upgrades, historia' },
  packages:  { icon:'📦', desc:'dpkg, wyszukiwanie, instalacja, zależności', enabled:false },
  optional_apps: { icon:'🧩', desc:'Katalog komponentów, instalacja z logiem na żywo' },
};

// Definicje modułów zbudowane z menu: { id: {label, group, icon, desc, enabled} }
function buildModuleDefs(nav) {
  const defs = {};
  (nav || []).forEach(g => (g.items || []).forEach(it => {
    if (CORE_MODULES.has(it.id) || defs[it.id]) return;
    const meta = MODULE_META[it.id] || {};
    defs[it.id] = {
      label: it.label, group: g.group,
      icon: meta.icon || '🧩', desc: meta.desc || '',
      enabled: meta.enabled !== undefined ? meta.enabled : true,
    };
  }));
  return defs;
}

const MODULES_API = '/api/modules';

function mergeWithDefaults(saved) {
  const merged = buildModuleDefs(window.NAV);
  Object.keys(merged).forEach(id => {
    if (saved && typeof saved[id] === 'boolean') merged[id].enabled = saved[id];
  });
  return merged;
}

async function fetchModules() {
  try {
    const r = await fetch(MODULES_API, { credentials: 'include' });
    if (!r.ok) return;
    const d = await r.json();
    _modules = mergeWithDefaults(d.modules || {});
    notifyModules();
  } catch {}
}

async function saveModules(mods) {
  const toSave = {};
  Object.entries(mods).forEach(([id, m]) => { toSave[id] = m.enabled; });
  const r = await fetch(MODULES_API, {
    method: 'POST', credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(toSave),
  });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.error) throw new Error(d.error || `HTTP ${r.status}`);
}

// Global state
let _modules = mergeWithDefaults({});
const _modListeners = new Set();

function notifyModules() {
  _modListeners.forEach(fn => fn({ ..._modules }));
  window.dispatchEvent(new Event('nimbus_modules_changed'));
}

// Wczytaj z serwera przy starcie
if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', fetchModules);
} else {
  fetchModules();
}

window.moduleEnabled = (id) => _modules[id]?.enabled !== false;

// Zmienia kilka modułów naraz jednym zapisem; przy błędzie przywraca poprzedni stan.
window.setModulesEnabled = async (ids, enabled) => {
  const previous = _modules;
  const next = { ..._modules };
  ids.forEach(id => { if (next[id]) next[id] = { ...next[id], enabled }; });
  _modules = next;
  notifyModules();
  try {
    await saveModules(next);
  } catch (e) {
    _modules = previous;
    notifyModules();
    window.toast?.error('Nie zapisano ustawień modułów: ' + e.message);
  }
};
window._origSetModuleEnabled = (id, enabled) => window.setModulesEnabled([id], enabled);
window.setModuleEnabled = window._origSetModuleEnabled;

window.useModules = function() {
  const [mods, setMods] = React.useState({ ..._modules });
  React.useEffect(() => {
    _modListeners.add(setMods);
    return () => _modListeners.delete(setMods);
  }, []);
  return mods;
};

// ── Komponent ustawień modułów ────────────────────────────────────────────────
const ModuleSettings = () => {
  const mods = window.useModules();
  const [search, setSearch] = React.useState('');

  const byGroup = {};
  Object.entries(mods).forEach(([id, m]) => {
    if (search && !m.label.toLowerCase().includes(search.toLowerCase()) && !id.includes(search.toLowerCase())) return;
    if (!byGroup[m.group]) byGroup[m.group] = [];
    byGroup[m.group].push({ id, ...m });
  });

  const groupColors = {
    'Magazyn':       'oklch(0.65 0.18 245)',
    'Aplikacje':     'oklch(0.72 0.14 150)',
    'Sieć':          'oklch(0.65 0.18 200)',
    'System':        'oklch(0.68 0.12 290)',
    'Bezpieczeństwo':'oklch(0.66 0.19 25)',
    'Administracja': 'oklch(0.78 0.15 75)',
  };

  const totalEnabled  = Object.values(mods).filter(m => m.enabled).length;
  const totalModules  = Object.values(mods).length;

  return (
    <div className="col" style={{gap:'var(--gutter)'}}>

      {/* Nagłówek z infobarem i wyszukiwarką */}
      <div style={{display:'flex', gap:12, flexWrap:'wrap', alignItems:'center'}}>
        <div style={{
          flex:1, padding:'10px 16px',
          background:'color-mix(in oklch,var(--accent) 8%,transparent)',
          border:'1px solid color-mix(in oklch,var(--accent) 20%,transparent)',
          borderRadius:8, fontSize:'var(--fs-sm)', color:'var(--fg-muted)', lineHeight:1.7,
        }}>
          💡 Wyłączone moduły znikają z menu i <strong>nie pobierają danych</strong> — zmniejsza obciążenie.
          Aktywnych: <strong>{totalEnabled}/{totalModules}</strong>
        </div>
        <input
          className="inp"
          placeholder="🔍 Szukaj modułu…"
          value={search}
          onChange={e => setSearch(e.target.value)}
          style={{width:200}}
        />
      </div>

      {Object.entries(byGroup).map(([group, items]) => (
        <div key={group} className="card">
          <div className="card-head">
            <div style={{display:'flex',alignItems:'center',gap:10}}>
              <div style={{width:8,height:8,borderRadius:'50%',background:groupColors[group]||'var(--accent)',flexShrink:0}}/>
              <div className="card-title">{group}</div>
            </div>
            <div style={{display:'flex',alignItems:'center',gap:10}}>
              <div style={{fontSize:'var(--fs-xs)',color:'var(--fg-dim)'}}>
                {items.filter(m=>m.enabled).length}/{items.length} aktywnych
              </div>
              {/* Szybkie akcje: włącz/wyłącz grupę */}
              <button className="btn sm"
                onClick={() => window.setModulesEnabled(items.map(m => m.id), true)}
                style={{fontSize:10, padding:'2px 8px'}}>
                Wszystkie ✓
              </button>
              <button className="btn sm"
                onClick={() => window.setModulesEnabled(items.map(m => m.id), false)}
                style={{fontSize:10, padding:'2px 8px', color:'var(--fg-dim)'}}>
                Brak ✗
              </button>
            </div>
          </div>
          <div style={{
            display:'grid',
            gridTemplateColumns:'repeat(auto-fill,minmax(240px,1fr))',
            gap:8, padding:'8px var(--pad-card) var(--pad-card)',
          }}>
            {items.map(m => (
              <div key={m.id}
                role="switch" aria-checked={m.enabled} tabIndex={0} aria-label={m.label}
                onClick={() => window.setModuleEnabled(m.id, !m.enabled)}
                onKeyDown={e => { if (e.key === ' ' || e.key === 'Enter') { e.preventDefault(); window.setModuleEnabled(m.id, !m.enabled); } }}
                style={{
                  display:'flex', alignItems:'center', gap:12, padding:'10px 14px',
                  borderRadius:8, cursor:'pointer',
                  border:`1px solid ${m.enabled
                    ? 'color-mix(in oklch,var(--accent) 25%,var(--line-strong))'
                    : 'var(--line)'}`,
                  background: m.enabled
                    ? 'color-mix(in oklch,var(--accent) 5%,var(--bg-2))'
                    : 'var(--bg-2)',
                  transition:'all .15s',
                  userSelect:'none',
                }}>
                {/* Emoji ikona */}
                <div style={{
                  width:34, height:34, borderRadius:8, flexShrink:0,
                  background: m.enabled ? 'color-mix(in oklch,var(--accent) 12%,var(--bg-3))' : 'var(--bg-3)',
                  display:'flex', alignItems:'center', justifyContent:'center',
                  fontSize:16, transition:'background .2s',
                }}>
                  {m.icon || '🔧'}
                </div>

                {/* Treść */}
                <div style={{flex:1, minWidth:0}}>
                  <div style={{
                    fontSize:'var(--fs-sm)', fontWeight:500,
                    color: m.enabled ? 'var(--fg)' : 'var(--fg-dim)',
                    marginBottom: m.desc ? 2 : 0,
                  }}>{m.label}</div>
                  {m.desc && (
                    <div style={{
                      fontSize:9, color:'var(--fg-dim)',
                      overflow:'hidden', textOverflow:'ellipsis', whiteSpace:'nowrap',
                    }}>{m.desc}</div>
                  )}
                </div>

                {/* Toggle switch */}
                <div style={{
                  width:34, height:18, borderRadius:9, flexShrink:0,
                  background: m.enabled ? 'var(--accent)' : 'var(--bg-3)',
                  transition:'background .2s', position:'relative',
                  border:`1px solid ${m.enabled ? 'var(--accent)' : 'var(--line)'}`,
                }}>
                  <div style={{
                    position:'absolute', top:2,
                    left: m.enabled ? 17 : 2,
                    width:12, height:12, borderRadius:'50%',
                    background: m.enabled ? 'white' : 'var(--fg-dim)',
                    transition:'left .2s',
                    boxShadow:'0 1px 3px rgba(0,0,0,.3)',
                  }}/>
                </div>
              </div>
            ))}
          </div>
        </div>
      ))}

      {Object.keys(byGroup).length === 0 && search && (
        <div style={{
          textAlign:'center', padding:'32px 20px',
          color:'var(--fg-dim)', fontSize:'var(--fs-sm)',
        }}>
          Brak modułów pasujących do: <strong>{search}</strong>
        </div>
      )}
    </div>
  );
};

window.ModuleSettings = ModuleSettings;
