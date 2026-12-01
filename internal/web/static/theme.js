// Applies the saved theme before first paint and wires the toggle button.
(function () {
  var root = document.documentElement;
  try {
    var saved = localStorage.getItem('lh-theme');
    if (saved) root.dataset.theme = saved;
  } catch (e) {}
  document.addEventListener('click', function (e) {
    if (!e.target.closest('[data-theme-toggle]')) return;
    var dark = root.dataset.theme ? root.dataset.theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches;
    root.dataset.theme = dark ? 'light' : 'dark';
    try {
      localStorage.setItem('lh-theme', root.dataset.theme);
    } catch (e2) {}
  });
})();
