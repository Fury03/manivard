// Runs before first paint so a chosen theme never flashes the wrong one. The choice is
// "light", "dark" or nothing (follow the system, the default). js/theme.js is the switch.
try {
  var t = localStorage.getItem("manivard.theme");
  if (t === "light" || t === "dark") document.documentElement.dataset.theme = t;
} catch (e) { /* storage blocked: follow the system */ }
