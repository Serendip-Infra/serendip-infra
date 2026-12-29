// Before the first paint, so a chosen theme never flashes the other. A file of its own: the CSP allows no inline script.
// The key and the values are src/lib/theme.ts's.
try {
  var chosen = localStorage.getItem("serendip-theme");
  if (chosen === "light" || chosen === "dark") document.documentElement.dataset.theme = chosen;
} catch (e) {
  // No storage: the computer's setting.
}
