export function replaceState(url) {
  const target = url instanceof URL ? url.href : String(url);
  window.history.replaceState({}, '', target);
}
