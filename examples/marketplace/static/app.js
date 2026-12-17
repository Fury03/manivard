// Small enhancements. Every page works without this file: it only copies text, swaps the
// gallery photo, folds the filters on a phone and keeps the payment status current.
(() => {
  const $$ = (s, r = document) => [...r.querySelectorAll(s)];

  // Colour theme: system (the default, stored as nothing), light or dark.
  const KEY = 'kk.theme';
  const bar = { light: '#f7f3ec', dark: '#171512' };
  const current = () => { try { const t = localStorage.getItem(KEY); return t === 'light' || t === 'dark' ? t : 'system'; } catch { return 'system'; } };
  const apply = (t) => {
    try { if (t === 'system') localStorage.removeItem(KEY); else localStorage.setItem(KEY, t); } catch { /* not saved */ }
    if (t === 'system') delete document.documentElement.dataset.theme; else document.documentElement.dataset.theme = t;
    $$('meta[name="theme-color"]').forEach((m) => { const sch = /dark/.test(m.media) ? 'dark' : 'light'; m.content = t === 'system' ? bar[sch] : bar[t]; });
    $$('[data-theme-choice]').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.themeChoice === t)));
  };
  apply(current());
  $$('[data-theme-choice]').forEach((b) => b.addEventListener('click', () => apply(b.dataset.themeChoice)));

  $$('[data-copy]').forEach((b) => b.addEventListener('click', async () => {
    const label = b.textContent;
    try {
      await navigator.clipboard.writeText(b.dataset.copy);
      b.textContent = 'Copied';
    } catch {
      b.textContent = 'Select and copy it by hand';
    }
    setTimeout(() => { b.textContent = label; }, 1800);
  }));

  $$('.gallery .thumbs button').forEach((b) => b.addEventListener('click', () => {
    const main = document.getElementById('main-img');
    if (main) main.src = b.dataset.img;
    $$('.gallery .thumbs button').forEach((x) => x.removeAttribute('aria-current'));
    b.setAttribute('aria-current', 'true');
  }));

  $$('[data-toggle]').forEach((b) => b.addEventListener('click', () => {
    const t = document.querySelector(b.dataset.toggle);
    if (!t) return;
    const open = t.classList.toggle('open');
    b.setAttribute('aria-expanded', String(open));
  }));

  // Payment and order pages follow the order until it is paid.
  const box = document.getElementById('pay-status');
  if (box && box.dataset.statusUrl) {
    let known = box.dataset.status;
    let events = null;
    const tick = async () => {
      try {
        const r = await fetch(box.dataset.statusUrl, { headers: { Accept: 'application/json' }, cache: 'no-store' });
        if (r.ok) {
          const s = await r.json();
          if (events === null) events = s.events;
          if (s.status !== known || s.events !== events) { location.reload(); return; }
        }
      } catch { /* try again on the next tick */ }
      setTimeout(tick, 4000);
    };
    setTimeout(tick, 4000);
  }
})();
