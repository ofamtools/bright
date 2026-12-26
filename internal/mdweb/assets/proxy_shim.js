// Injected by mdweb's /proxy into every proxied HTML page. The page runs in a
// sandbox with an opaque origin, so the side-by-side lightbox cannot reach its
// document: this script reports the page's scroll metrics to the lightbox and
// scrolls when asked, over postMessage. It also keeps links working under the
// injected <base>: "#section" links scroll in place and links to other pages
// load through the proxy again.
(() => {
  if (window.__mdSbsShim) return;
  window.__mdSbsShim = true;

  // In an opaque null-origin sandbox, accessing document.cookie, localStorage,
  // or sessionStorage throws SecurityError and aborts scripts like anti-flicker
  // snippets or SPA hydration. Provide harmless in-memory fallbacks when blocked.
  try { void document.cookie; } catch (_) {
    let memCookie = '';
    try {
      Object.defineProperty(document, 'cookie', {
        configurable: true,
        get: () => memCookie,
        set: (v) => { memCookie = String(v); },
      });
    } catch (_) {}
  }
  for (const name of ['localStorage', 'sessionStorage']) {
    try { void window[name]; } catch (_) {
      const m = new Map();
      const fake = {
        get length() { return m.size; },
        clear: () => m.clear(),
        getItem: (k) => (m.has(String(k)) ? m.get(String(k)) : null),
        key: (i) => Array.from(m.keys())[i] ?? null,
        removeItem: (k) => m.delete(String(k)),
        setItem: (k, v) => m.set(String(k), String(v)),
      };
      try { Object.defineProperty(window, name, { configurable: true, get: () => fake }); } catch (_) {}
    }
  }

  const framed = window.parent !== window;
  const ECHO_WINDOW_MS = 120;
  let quietUntil = 0; // scroll events before this are echoes of a scrollTo
  const scroller = () => document.scrollingElement || document.documentElement;

  function report(scrolled) {
    if (!framed) return;
    const se = scroller();
    if (!se) return;
    window.parent.postMessage({
      sbs: 'metrics', top: se.scrollTop, height: se.scrollHeight,
      maxY: Math.max(0, se.scrollHeight - window.innerHeight), scrolled, href: location.href,
    }, '*');
  }

  window.addEventListener('scroll', () => report(performance.now() >= quietUntil), { passive: true });
  // Real input makes this page the scroll source at once.
  for (const type of ['wheel', 'touchstart', 'pointerdown', 'mousedown', 'keydown']) {
    window.addEventListener(type, () => (quietUntil = 0), { passive: true, capture: true });
  }
  window.addEventListener('resize', () => report(false));
  window.addEventListener('load', () => {
    report(false);
    if (window.ResizeObserver) {
      const ro = new ResizeObserver(() => report(false));
      ro.observe(document.documentElement);
      if (document.body) ro.observe(document.body);
    }
  });

  window.addEventListener('message', (e) => {
    if (!framed || e.source !== window.parent) return;
    const d = e.data;
    if (!d || typeof d !== 'object') return;
    if (d.sbs === 'hello') report(false);
    if (d.sbs === 'scrollTo' && Number.isFinite(d.ratio)) {
      const se = scroller();
      if (!se) return;
      quietUntil = performance.now() + ECHO_WINDOW_MS;
      const max = Math.max(0, se.scrollHeight - window.innerHeight);
      // 'instant' beats the page's own html { scroll-behavior: smooth }.
      window.scrollTo({ top: Math.min(1, Math.max(0, d.ratio)) * max, left: se.scrollLeft, behavior: 'instant' });
    }
  });

  // Esc, S, [ and ] reach the lightbox wherever the focus is.
  window.addEventListener('keydown', (e) => {
    if (!framed || e.defaultPrevented) return;
    if (e.key === 'Escape') return window.parent.postMessage({ sbs: 'key', key: 'Escape' }, '*');
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const t = e.target;
    const typing = t && t.nodeType === 1 && (/^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || t.isContentEditable);
    if (!typing && (e.key === 's' || e.key === 'S')) window.parent.postMessage({ sbs: 'key', key: 's' }, '*');
    if (!typing && (e.key === '[' || e.key === ']')) window.parent.postMessage({ sbs: 'key', key: e.key }, '*');
  });

  // Bubble phase on window: a page's own router gets the click first.
  window.addEventListener('click', (e) => {
    const a = e.target && e.target.closest ? e.target.closest('a[href]') : null;
    if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    if (a.target && a.target !== '_self') return;
    let to, here;
    try {
      to = new URL(a.href);
      here = new URL(document.baseURI);
    } catch (_) {
      return;
    }
    if (!/^https?:$/.test(to.protocol)) return;
    e.preventDefault();
    const hash = to.hash;
    to.hash = '';
    here.hash = '';
    if (hash && to.href === here.href) {
      const id = decodeURIComponent(hash.slice(1));
      const el = document.getElementById(id) || document.getElementsByName(id)[0];
      if (el) el.scrollIntoView();
      return;
    }
    // Absolute: a relative URL would resolve against the injected <base>.
    location.assign(location.protocol + '//' + location.host + location.pathname + '?url=' + encodeURIComponent(to.href) + hash);
  });
})();
