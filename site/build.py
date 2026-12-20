#!/usr/bin/env python3
"""Generuje site/index.html (PL) i site/en/index.html (EN) z jednego szablonu.
Uruchom: python site/build.py"""
from pathlib import Path

ROOT = Path(__file__).resolve().parent
REPO = "https://github.com/gekomod/nimbus"
INSTALL = "git clone https://github.com/gekomod/nimbus && cd nimbus\nsudo bash install.sh"

ICONS = {
    "disk": '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5"/><path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/></svg>',
    "share": '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 7h13l-3-3M21 17H8l3 3"/></svg>',
    "box": '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 8l-9-5-9 5 9 5 9-5z"/><path d="M3 8v8l9 5 9-5V8"/><path d="M12 13v8"/></svg>',
    "net": '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 010 18M12 3a14 14 0 000 18"/></svg>',
    "shield": '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3l8 3v6c0 4.5-3.4 8.3-8 9-4.6-.7-8-4.5-8-9V6l8-3z"/><path d="M9 12l2 2 4-4"/></svg>',
    "pulse": '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 12h4l3-8 4 16 3-8h4"/></svg>',
}
GITHUB_ICON = '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M12 .5a11.5 11.5 0 00-3.6 22.4c.6.1.8-.3.8-.6v-2.2c-3.2.7-3.9-1.4-3.9-1.4-.5-1.3-1.3-1.7-1.3-1.7-1-.7.1-.7.1-.7 1.2.1 1.8 1.2 1.8 1.2 1 1.8 2.8 1.3 3.5 1 .1-.8.4-1.3.7-1.6-2.6-.3-5.3-1.3-5.3-5.7 0-1.3.5-2.3 1.2-3.1-.1-.3-.5-1.5.1-3.1 0 0 1-.3 3.2 1.2a11 11 0 015.8 0c2.2-1.5 3.2-1.2 3.2-1.2.6 1.6.2 2.8.1 3.1.8.8 1.2 1.8 1.2 3.1 0 4.4-2.7 5.4-5.3 5.7.4.4.8 1.1.8 2.2v3.3c0 .3.2.7.8.6A11.5 11.5 0 0012 .5z"/></svg>'
LOGO = '<svg viewBox="0 0 64 64" aria-hidden="true"><defs><linearGradient id="ng" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#6366f1"/><stop offset="1" stop-color="#4f46e5"/></linearGradient></defs><rect width="64" height="64" rx="16" fill="url(#ng)"/><path d="M19 45V19h5l15 18V19h6v26h-5L25 27v18z" fill="#fff"/></svg>'
RACKLINE_LOGO = '<svg class="rl-logo" viewBox="0 0 64 64" aria-hidden="true"><defs><linearGradient id="rg" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#6366f1"/><stop offset="1" stop-color="#4f46e5"/></linearGradient></defs><rect width="64" height="64" rx="16" fill="url(#rg)"/><rect x="22" y="22" width="20" height="20" rx="5" fill="none" stroke="#fff" stroke-width="4"/></svg>'
RACKLINE = "https://rackline.pl/"
MOON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12.8A9 9 0 1111.2 3a7 7 0 009.8 9.8z"/></svg>'

T = {
    "pl": {
        "html_lang": "pl", "path": "", "assets": "assets/", "other": "en/", "other_label": "EN", "other_name": "English",
        "title": "Nimbus — panel do zarządzania domowym serwerem NAS",
        "desc": "Nimbus to otwarty panel w przeglądarce do zarządzania domowym serwerem NAS na Debianie i Ubuntu: dyski ZFS, Docker, maszyny wirtualne, udziały SMB/NFS, Time Machine, rsync, WebDAV, reverse proxy z Let's Encrypt.",
        "skip": "Przejdź do treści", "theme": "Przełącz ciemny motyw",
        "nav": [("#funkcje", "Funkcje"), ("#instalacja", "Instalacja")],
        "eyebrow": ("MIT", "Panel Nimbus · domowy NAS na Debianie i Ubuntu"),
        "note": "Bezpłatny i otwarty · Ubuntu 22.04+ / Debian 12+",
        "promo": ("Od twórcy Nimbusa:", "Rackline", "— serwery, switche i routery klientów w jednym oknie", "Sprawdź"),
        "rl_kicker": "Od twórcy Nimbusa",
        "rl_h": "Rackline — sieć wszystkich klientów w jednym oknie",
        "rl_p": "Aplikacja na Windows dla firm MSP i administratorów: monitoring, konsola SSH, topologia sieci i automatyczne kopie konfiguracji serwerów, switchy i routerów wielu producentów.",
        "rl_meta": "Windows 10 / 11 · bezpłatnie do 50 urządzeń · własny serwer albo chmura",
        "rl_btn": "Poznaj Rackline",
        "h1": "Zarządzaj domowym serwerem NAS z&nbsp;jednego panelu",
        "lead": "Dyski ZFS, kontenery Docker, maszyny wirtualne, udziały sieciowe i kopie zapasowe Twojego domowego serwera — wszystko z przeglądarki. Nimbus instaluje się na zwykłym Debianie lub Ubuntu.",
        "cta1": "Zainstaluj", "cta2": "Kod na GitHubie",
        "hero_alt": "Pulpit panelu Nimbus: model serwera z zatokami dysków, stan zasilania i UPS",
        "hero_cap": "Pulpit Nimbusa · dane przykładowe",
        "f_h": "Wszystko, czego potrzebuje domowy serwer",
        "f_lead": "Moduły włączasz według potrzeb — instalator pyta, które pakiety doinstalować, a w panelu ukryjesz to, czego nie używasz.",
        "features": [
            ("disk", "Magazyn", "Pule ZFS z migawkami, RAID mdadm, LVM, punkty montowania i S.M.A.R.T. dla każdego dysku."),
            ("share", "Usługi plików", "Samba (SMB), NFS, FTP/FTPS, SFTP, Time Machine dla Maców, serwer rsync i wbudowany WebDAV."),
            ("box", "Aplikacje", "Kontenery i projekty Docker Compose, maszyny wirtualne KVM z konsolą noVNC, serwery mediów Jellyfin, Plex, Emby i Navidrome."),
            ("net", "Sieć", "Reverse proxy z certyfikatami Let's Encrypt, domena panelu z SSL, WireGuard, firewall UFW, dnsmasq, Tailscale i Cloudflare Tunnel."),
            ("shield", "Bezpieczeństwo", "Logowanie kontem systemowym (PAM) z 2FA, blokada zgadywania haseł, fail2ban i antywirus ClamAV."),
            ("pulse", "Monitoring", "UPS przez NUT, temperatury i IPMI, logi, procesy, terminal w przeglądarce i powiadomienia: e-mail, Telegram, Discord, Slack."),
        ],
        "s_h": "Zobacz, jak wygląda w praktyce",
        "shots": [
            ("panel-docker.webp", 1366, 545, "Ekran Kontenery Docker w panelu Nimbus: lista aplikacji z ich stanem, portami i przyciskami Restart oraz Stop",
             "Docker bez wiersza poleceń",
             ["Kontenery i projekty Compose w jednym widoku", "Obrazy z pobieraniem jednym kliknięciem", "Sieci, wolumeny, szablony i topologia"]),
            ("panel-uslugi-plikow.webp", 1366, 583, "Ekran Usługi plików w panelu Nimbus: kafelki SMB, NFS, FTP, SSH, Time Machine, rsync i WebDAV z przełącznikami",
             "Udostępnianie plików na każde urządzenie",
             ["Windows i macOS przez SMB, Linux przez NFS", "Kopie Time Machine z limitem na użytkownika", "WebDAV i rsync z kontami NAS"]),
        ],
        "shots_cap": "Dane przykładowe",
        "i_h": "Instalacja jedną komendą",
        "i_lead": "Instalator sam doinstaluje Go i brakujące pakiety, zbuduje panel i uruchomi go jako usługę systemd.",
        "copy": "Kopiuj", "copied": "Skopiowano",
        "steps": [
            ("Sklonuj repozytorium i uruchom instalator", "Jako root lub przez sudo."),
            ("Wybierz magazyn i usługi", "ZFS, bcache, RAID, LVM, Docker, KVM, Samba, NFS i inne — tylko to, czego potrzebujesz."),
            ("Zaloguj się w przeglądarce", "Kontem systemowym z grupy sudo lub nimbus. Aktualizacja: <code>sudo bash install.sh --update</code>."),
        ],
        "req": "Wymagania: Linux — Ubuntu 22.04+ lub Debian 12+, procesor x86_64 lub arm64.",
        "h_h": "Jak to działa",
        "points": [
            ("Jeden program", "Backend w Go i interfejs w przeglądarce. Żadnej osobnej dystrybucji — Nimbus działa na Twoim systemie."),
            ("Twoje konta", "Logujesz się kontem Linuksa. Te same konta mają dostęp do udziałów SMB, WebDAV i Time Machine."),
            ("Zwykłe narzędzia", "Panel steruje standardowymi usługami: ZFS, Samba, Docker, libvirt. Możesz zawsze wrócić do terminala."),
            ("Otwarty kod", "Licencja MIT. Kod, zgłoszenia i zmiany są publiczne na GitHubie."),
        ],
        "foot_license": "Licencja MIT",
        "foot_note": "Nimbus to niezależny projekt open source.",
    },
    "en": {
        "html_lang": "en", "path": "en/", "assets": "../assets/", "other": "../", "other_label": "PL", "other_name": "Polski",
        "title": "Nimbus — a panel for managing your home NAS server",
        "desc": "Nimbus is an open-source web panel for managing a home NAS server on Debian and Ubuntu: ZFS storage, Docker, virtual machines, SMB/NFS shares, Time Machine, rsync, WebDAV and a reverse proxy with Let's Encrypt.",
        "skip": "Skip to content", "theme": "Toggle dark theme",
        "nav": [("#features", "Features"), ("#install", "Install")],
        "eyebrow": ("MIT", "Nimbus panel · home NAS on Debian and Ubuntu"),
        "note": "Free and open source · Ubuntu 22.04+ / Debian 12+",
        "promo": ("From the maker of Nimbus:", "Rackline", "— your clients' servers, switches and routers in one window", "Take a look"),
        "rl_kicker": "From the maker of Nimbus",
        "rl_h": "Rackline — every client's network in one window",
        "rl_p": "A Windows app for MSPs and administrators: monitoring, an SSH console, network topology and automatic configuration backups for servers, switches and routers from many vendors.",
        "rl_meta": "Windows 10 / 11 · free for up to 50 devices · self-hosted or cloud",
        "rl_btn": "Discover Rackline",
        "h1": "Manage your home NAS server from&nbsp;one&nbsp;panel",
        "lead": "ZFS storage, Docker containers, virtual machines, network shares and backups of your home server — all from your browser. Nimbus installs on plain Debian or Ubuntu.",
        "cta1": "Install", "cta2": "Code on GitHub",
        "hero_alt": "Nimbus dashboard: server model with drive bays, power supply and UPS status",
        "hero_cap": "Nimbus dashboard · sample data (interface in Polish)",
        "f_h": "Everything a home server needs",
        "f_lead": "Turn modules on as you need them — the installer asks which packages to add, and the panel hides what you don't use.",
        "features": [
            ("disk", "Storage", "ZFS pools with snapshots, mdadm RAID, LVM, mount points and S.M.A.R.T. for every drive."),
            ("share", "File services", "Samba (SMB), NFS, FTP/FTPS, SFTP, Time Machine for Macs, an rsync server and built-in WebDAV."),
            ("box", "Apps", "Docker containers and Compose projects, KVM virtual machines with a noVNC console, Jellyfin, Plex, Emby and Navidrome."),
            ("net", "Network", "Reverse proxy with Let's Encrypt certificates, panel domain with SSL, WireGuard, UFW firewall, dnsmasq, Tailscale and Cloudflare Tunnel."),
            ("shield", "Security", "Sign in with your system account (PAM) plus 2FA, brute-force lockout, fail2ban and ClamAV antivirus."),
            ("pulse", "Monitoring", "UPS via NUT, temperatures and IPMI, logs, processes, a browser terminal and alerts by e-mail, Telegram, Discord and Slack."),
        ],
        "s_h": "See it in practice",
        "shots": [
            ("panel-docker.webp", 1366, 545, "Nimbus Docker containers screen: a list of apps with their state, ports and Restart and Stop buttons",
             "Docker without the command line",
             ["Containers and Compose projects in one view", "Pull images with a single click", "Networks, volumes, templates and topology"]),
            ("panel-uslugi-plikow.webp", 1366, 583, "Nimbus file services screen: tiles for SMB, NFS, FTP, SSH, Time Machine, rsync and WebDAV with on/off switches",
             "File sharing for every device",
             ["Windows and macOS over SMB, Linux over NFS", "Time Machine backups with a per-user quota", "WebDAV and rsync with your NAS accounts"]),
        ],
        "shots_cap": "Sample data · interface in Polish",
        "i_h": "Install with one command",
        "i_lead": "The installer adds Go and any missing packages, builds the panel and runs it as a systemd service.",
        "copy": "Copy", "copied": "Copied",
        "steps": [
            ("Clone the repository and run the installer", "As root or with sudo."),
            ("Pick storage and services", "ZFS, bcache, RAID, LVM, Docker, KVM, Samba, NFS and more — only what you need."),
            ("Sign in from your browser", "With a system account in the sudo or nimbus group. Update with <code>sudo bash install.sh --update</code>."),
        ],
        "req": "Requirements: Linux — Ubuntu 22.04+ or Debian 12+, x86_64 or arm64 CPU.",
        "h_h": "How it works",
        "points": [
            ("One program", "A Go backend and a browser UI. No separate distribution — Nimbus runs on your existing system."),
            ("Your accounts", "Sign in with your Linux account. The same accounts reach SMB, WebDAV and Time Machine shares."),
            ("Standard tools", "The panel drives standard services: ZFS, Samba, Docker, libvirt. The terminal is always there."),
            ("Open source", "MIT license. Code, issues and changes are public on GitHub."),
        ],
        "foot_license": "MIT License",
        "foot_note": "Nimbus is an independent open-source project.",
    },
}

THEME_INIT = """<script>(function(){var t;try{t=localStorage.getItem('nimbus-site-theme')}catch(e){}if(!t)t=matchMedia('(prefers-color-scheme: dark)').matches?'dark':'light';document.documentElement.dataset.theme=t})();</script>"""


def esc(s):
    return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace('"', "&quot;")


def page(t):
    a = t["assets"]
    nav = "".join(f'<a class="hide-sm" href="{h}">{l}</a>' for h, l in t["nav"])
    feats = "".join(
        f'<div class="card"><div class="ico">{ICONS[i]}</div><h3>{h}</h3><p>{p}</p></div>' for i, h, p in t["features"])
    shots = ""
    for n, (img, w, h, alt, head, items) in enumerate(t["shots"]):
        lis = "".join(f"<li>{x}</li>" for x in items)
        shots += (f'<div class="feature{" rev" if n % 2 else ""}"><div class="feature-text"><h3>{head}</h3><ul>{lis}</ul></div>'
                  f'<figure><a href="{a}{img}"><img class="shot" src="{a}{img}" width="{w}" height="{h}" alt="{esc(alt)}" loading="lazy" decoding="async"></a>'
                  f'<figcaption>{t["shots_cap"]}</figcaption></figure></div>')
    steps = "".join(f"<li><strong>{h}</strong><span>{p}</span></li>" for h, p in t["steps"])
    points = "".join(f'<div class="point"><h3>{h}</h3><p>{p}</p></div>' for h, p in t["points"])
    fid, iid = t["nav"][0][0][1:], t["nav"][1][0][1:]
    install_html = esc(INSTALL).replace("\n", '\n<span class="prompt">$ </span>')
    return f"""<!DOCTYPE html>
<html lang="{t['html_lang']}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{esc(t['title'])}</title>
<meta name="description" content="{esc(t['desc'])}">
<link rel="alternate" hreflang="pl" href="{'../' if t['path'] else './'}">
<link rel="alternate" hreflang="en" href="{'./' if t['path'] else 'en/'}">
<meta property="og:title" content="{esc(t['title'])}">
<meta property="og:description" content="{esc(t['desc'])}">
<meta property="og:type" content="website">
<meta property="og:image" content="{a}panel-pulpit.webp">
<meta name="color-scheme" content="light dark">
<link rel="icon" href="{a}favicon.svg" type="image/svg+xml">
<link rel="stylesheet" href="{a}../styles.css">
{THEME_INIT}
</head>
<body>
<a class="skip" href="#main">{t['skip']}</a>
<a class="promo" href="{RACKLINE}">{t['promo'][0]} <b>{t['promo'][1]}</b> {t['promo'][2]} · <span>{t['promo'][3]} →</span></a>
<header class="top"><div class="wrap">
  <a class="brand" href="./">{LOGO}<span>Nimbus</span></a>
  <nav class="nav" aria-label="{'Główna' if t['html_lang']=='pl' else 'Main'}">
    {nav}
    <a href="{REPO}">GitHub</a>
    <a class="lang" href="{t['other']}" hreflang="{'en' if t['html_lang']=='pl' else 'pl'}" lang="{'en' if t['html_lang']=='pl' else 'pl'}" aria-label="{t['other_name']}">{t['other_label']}</a>
    <button class="theme-btn" type="button" aria-label="{t['theme']}" aria-pressed="false">{MOON}</button>
  </nav>
</div></header>

<main id="main">
<div class="wrap hero">
  <p class="eyebrow"><b>{t['eyebrow'][0]}</b>{t['eyebrow'][1]}</p>
  <h1>{t['h1']}</h1>
  <p class="lead">{t['lead']}</p>
  <div class="cta">
    <a class="btn primary" href="#{iid}">{t['cta1']}</a>
    <a class="btn" href="{REPO}">{GITHUB_ICON}{t['cta2']}</a>
  </div>
  <p class="note">{t['note']}</p>
  <figure class="hero-shot">
    <img class="shot" src="{a}panel-pulpit.webp" width="1366" height="430" alt="{esc(t['hero_alt'])}" fetchpriority="high">
    <figcaption>{t['hero_cap']}</figcaption>
  </figure>
</div>

<section id="{fid}" aria-labelledby="{fid}-h"><div class="wrap">
  <h2 id="{fid}-h">{t['f_h']}</h2>
  <p class="section-lead">{t['f_lead']}</p>
  <div class="grid">{feats}</div>
</div></section>

<section aria-labelledby="shots-h"><div class="wrap">
  <h2 id="shots-h">{t['s_h']}</h2>
  <div style="margin-top:36px">{shots}</div>
</div></section>

<section id="{iid}" aria-labelledby="{iid}-h"><div class="wrap">
  <h2 id="{iid}-h">{t['i_h']}</h2>
  <p class="section-lead">{t['i_lead']}</p>
  <div class="install">
    <div>
      <div class="code"><button class="copy" type="button" data-copy="{esc(INSTALL)}" data-done="{t['copied']}">{t['copy']}</button><pre><span class="prompt">$ </span>{install_html}</pre></div>
      <p class="req">{t['req']}</p>
    </div>
    <ol class="steps">{steps}</ol>
  </div>
</div></section>

<section aria-labelledby="how-h"><div class="wrap">
  <h2 id="how-h">{t['h_h']}</h2>
  <div class="points" style="margin-top:28px">{points}</div>
</div></section>

<section aria-labelledby="rl-h"><div class="wrap">
  <div class="rackline">
    {RACKLINE_LOGO}
    <div>
      <p class="kicker">{t['rl_kicker']}</p>
      <h2 id="rl-h">{t['rl_h']}</h2>
      <p>{t['rl_p']}</p>
      <p class="meta">{t['rl_meta']}</p>
    </div>
    <a class="btn primary" href="{RACKLINE}">{t['rl_btn']} →</a>
  </div>
</div></section>
</main>

<footer><div class="wrap">
  <span class="grow">{t['foot_note']}</span>
  <a href="{REPO}/blob/master/LICENSE">{t['foot_license']}</a>
  <a href="{REPO}">GitHub</a>
  <a href="{RACKLINE}">Rackline</a>
  <a href="{t['other']}" hreflang="{'en' if t['html_lang']=='pl' else 'pl'}">{t['other_name']}</a>
</div></footer>
<script src="{a}../main.js" defer></script>
</body>
</html>
"""


for lang, t in T.items():
    out = ROOT / t["path"] / "index.html"
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(page(t), encoding="utf-8")
    print("zapisano", out.relative_to(ROOT))
