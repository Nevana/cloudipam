// Applies saved UI preferences before first paint (loaded synchronously in
// <head>), so there is no flash of the wrong theme. app.js owns the same keys.
(function () {
  var themes = { dusk: 1, forest: 1, ink: 1 };
  var p = { theme: 'forest', mode: 'dark', density: 'comfortable', hints: true, colorblind: false, contrast: false, view: 'detailed' };
  try {
    var saved = JSON.parse(localStorage.getItem('ipam.prefs') || 'null');
    if (saved && typeof saved === 'object') {
      for (var k in p) if (k in saved) p[k] = saved[k];
    }
  } catch (e) { /* storage unavailable: defaults */ }
  if (!themes[p.theme]) p.theme = 'forest';
  var dark = p.mode === 'dark' ||
    (p.mode === 'system' && window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches);
  var r = document.documentElement;
  r.setAttribute('data-theme', p.theme);
  r.setAttribute('data-mode', dark ? 'dark' : 'light');
  r.setAttribute('data-density', p.density === 'compact' ? 'compact' : 'comfortable');
  r.setAttribute('data-hints', p.hints === false ? 'off' : 'on');
  r.setAttribute('data-cvd', p.colorblind === true ? 'on' : 'off');
  r.setAttribute('data-contrast', p.contrast === true ? 'high' : 'normal');
  r.setAttribute('data-view', p.view === 'zen' ? 'zen' : 'detailed');
  // Nobody was signed in last time: do not draw the app chrome before the login page.
  try { if (!localStorage.getItem('ipam.me')) r.classList.add('signed-out'); } catch (e) { r.classList.add('signed-out'); }
  r.classList.add('booting'); // the page body stays hidden until app.js has drawn the first view
})();
