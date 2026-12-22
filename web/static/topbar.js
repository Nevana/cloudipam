// Draws the alerts count and the avatar from the last visit while the page is still parsing, so
// they do not blink when app.js (a deferred module) takes over. app.js repaints the same markup (paintAlerts).
(function () {
  // Zen only changes the Explorer and the dashboard; elsewhere the switch stays hidden (app.js: setView).
  document.getElementById('view-switch').hidden = /^\/(activity|admin|api)(\/|$)/.test(location.pathname);
  try {
    var a = (localStorage.getItem('ipam.alerts') || '').split(',').map(Number), bell = document.getElementById('alerts-pill');
    if (a.length === 2 && a.every(isFinite)) {
      var n = bell.querySelector('.bell-n');
      bell.className = 'bell' + (a[0] ? ' crit' : a[1] ? ' warn' : '');
      n.textContent = String(a[1]);
      n.hidden = !a[1];
      bell.setAttribute('aria-label', a[1] ? a[1] + ' alert' + (a[1] > 1 ? 's' : '') : 'No alerts');
    }
    document.getElementById('view-switch').setAttribute('aria-checked', String(document.documentElement.getAttribute('data-view') === 'zen'));
    document.getElementById('user-btn').textContent = localStorage.getItem('ipam.me') || '';
  } catch (e) { /* storage unavailable: app.js paints it */ }
})();
