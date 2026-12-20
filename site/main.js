// Motyw jasny/ciemny i kopiowanie komend. Bez zależności.
(function () {
  var root = document.documentElement;
  var btn = document.querySelector('.theme-btn');
  function apply(t) {
    root.dataset.theme = t;
    if (btn) {
      btn.setAttribute('aria-pressed', t === 'dark' ? 'true' : 'false');
    }
  }
  apply(root.dataset.theme || 'light');
  if (btn) btn.addEventListener('click', function () {
    var t = root.dataset.theme === 'dark' ? 'light' : 'dark';
    apply(t);
    try { localStorage.setItem('nimbus-site-theme', t); } catch (e) {}
  });

  document.querySelectorAll('.copy').forEach(function (b) {
    b.addEventListener('click', function () {
      var text = b.getAttribute('data-copy');
      var done = b.getAttribute('data-done') || 'OK';
      var label = b.textContent;
      var ok = function () { b.textContent = done; setTimeout(function () { b.textContent = label; }, 1800); };
      if (navigator.clipboard) navigator.clipboard.writeText(text).then(ok, function () {});
    });
  });
})();
