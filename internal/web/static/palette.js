// Before the first paint, so the page never flashes in another palette.
try {
  const saved = localStorage.getItem("palette");
  if (/^[a-z-]+$/.test(saved)) document.documentElement.dataset.palette = saved;
} catch (e) { /* no storage: the default */ }
