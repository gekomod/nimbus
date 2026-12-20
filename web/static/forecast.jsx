// ===== Prognoza zapełnienia — wspólne dla pulpitu i ekranu „Dyski i pule” =====
// Dane z /api/history/forecast (regresja z 30 dni, liczona na serwerze). Jedno zapytanie
// na 10 minut dla całej strony, niezależnie od liczby miejsc, które je pokazują.

let fcCache = null, fcAt = 0, fcPending = null;
const fcSubs = new Set();
async function fcFetch(force) {
  if (!force && fcCache && Date.now() - fcAt < 600000) return fcCache;
  if (fcPending) return fcPending;
  fcPending = fetch('/api/history/forecast', { credentials: 'include' })
    .then(r => r.ok ? r.json() : null).catch(() => null)
    .then(j => { fcPending = null; fcAt = Date.now(); fcCache = j?.forecast || []; fcSubs.forEach(f => f(fcCache)); return fcCache; });
  return fcPending;
}

function useForecast() {
  const [list, setList] = React.useState(fcCache || []);
  React.useEffect(() => {
    fcSubs.add(setList); fcFetch();
    const t = setInterval(() => fcFetch(), 600000);
    return () => { fcSubs.delete(setList); clearInterval(t); };
  }, []);
  return list;
}

// „ok. 3 tyg.”, „ok. 4 mies.” — jak plTimeLeft na serwerze, z tygodniami dla czytelności.
function fcLeft(d) {
  if (d < 2) return 'mniej niż 2 dni';
  if (d < 21) return 'ok. ' + Math.round(d) + ' dni';
  if (d < 60) return 'ok. ' + Math.round(d / 7) + ' tyg.';
  if (d < 365) return 'ok. ' + Math.round(d / 30.4) + ' mies.';
  if (d < 730) return 'ok. rok';
  return 'ponad 2 lata';
}
const fcPerDay = b => { const g = b / 2 ** 30; return g >= 1 ? g.toLocaleString('pl-PL', { maximumFractionDigits: g >= 100 ? 0 : 1 }) + ' GB' : Math.round(b / 2 ** 20) + ' MB'; };

// forecastFor(list, 'zfs', 'tank') | forecastFor(list, 'mnt', '/srv')
const forecastFor = (list, kind, name) => list.find(f => f.key === kind + ':' + name);
// tylko pewne prognozy (≥3 dni danych) zapełnienia w ciągu roku
const forecastShown = f => f && !f.uncertain && f.days_left != null && f.days_left < 365;
const forecastTone = f => f.days_left <= 7 ? 'err' : f.days_left <= 30 ? 'warn' : '';

// Jedna linijka pod paskiem zajętości.
const ForecastNote = ({ f, className }) => {
  if (!forecastShown(f)) return null;
  return (
    <span className={'fc-note ' + forecastTone(f) + ' ' + (className || '')} title={'Przybywa ok. ' + fcPerDay(f.per_day) + ' na dobę (trend z ' + Math.round(f.span_days) + ' dni)'}>
      Zapełni się za {fcLeft(f.days_left)}
    </span>
  );
};

Object.assign(window, { useForecast, forecastFor, forecastShown, forecastTone, ForecastNote, fcLeft, fcPerDay });
