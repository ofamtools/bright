// Side-by-side comparison: link checkboxes, table column selection, and a
// lightbox of identical-size iframes with proportional scroll sync.
// Opt out with settings.json "web.md.sideBySide": false. External links load
// through the same-origin proxy unless "web.md.sideBySideProxy" is false.
(() => {
  const state = window.__MD_LIVE__ || {};
  if (state.sideBySide === false) return;
  const docBody = document.getElementById('doc-body');
  const lightbox = document.getElementById('sbs-lightbox');
  if (!docBody || !lightbox) return;

  const $ = (id) => document.getElementById(id);
  const grid = $('sbs-grid');
  const titleEl = $('sbs-title');
  const countEl = $('sbs-count');
  const prevBtn = $('sbs-prev');
  const nextBtn = $('sbs-next');
  const syncBtn = $('sbs-sync');
  const progressEl = $('sbs-progress');

  const ECHO_WINDOW_MS = 120;

  // ---- Selection state (kept in memory only; the .md file is never touched)
  const colSel = new Map(); // table index -> Set of checked column indexes
  const linkSel = new Set(); // keys of individually checked links

  function isNavigable(a) {
    if (!(a instanceof HTMLAnchorElement) || a.classList.contains('anchor')) return false;
    const href = (a.getAttribute('href') || '').trim();
    return href !== '' && !href.startsWith('#') && !/^(mailto|javascript):/i.test(href);
  }
  const navLinks = (root) => Array.from(root.querySelectorAll('a[href]')).filter(isNavigable);
  const cellLink = (cell) => (cell ? navLinks(cell)[0] || null : null);
  const clip = (text, n) => (text.length > n ? text.slice(0, n - 1) + '…' : text);
  const selFor = (table) => {
    const key = table.dataset.sbsTable;
    if (!colSel.has(key)) colSel.set(key, new Set());
    return colSel.get(key);
  };
  const dataCells = (row) => Array.from(row.cells).filter((c) => !c.classList.contains('sbs-action-td') && !c.classList.contains('sbs-action-th'));

  function make(tag, cls, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    if (tag === 'button') el.type = 'button';
    return el;
  }

  // ---- Tables
  function enhanceTable(table, index) {
    const headRow = table.tHead && table.tHead.rows[0];
    const body = table.tBodies[0];
    if (!headRow || !body || table.dataset.sbsTable !== undefined) return;
    const linkCols = new Set();
    for (const row of body.rows) {
      Array.from(row.cells).forEach((cell, idx) => {
        if (cellLink(cell)) linkCols.add(idx);
      });
    }
    if (!linkCols.size) return;

    table.dataset.sbsTable = String(index);
    table._sbsLinkCols = Array.from(linkCols).sort((a, b) => a - b);
    table._sbsNames = Array.from(headRow.cells).map((th, idx) => th.textContent.trim() || 'Column ' + (idx + 1));
    const sel = selFor(table);
    for (const col of Array.from(sel)) if (!linkCols.has(col)) sel.delete(col);

    for (const col of table._sbsLinkCols) {
      const th = headRow.cells[col];
      if (!th) continue;
      const label = make('label', 'sbs-th-label');
      const check = make('input', 'sbs-col-check');
      check.type = 'checkbox';
      check.dataset.sbsCol = String(col);
      check.title = 'Select this column for Side-by-Side';
      check.checked = sel.has(col);
      label.append(check, ...Array.from(th.childNodes));
      th.append(label);
    }

    const actionTh = make('th', 'sbs-action-th', 'Compare');
    if (table._sbsLinkCols.length >= 2) {
      const all = make('button', 'mini-btn sbs-all-btn', 'All');
      all.title = 'Select all link columns, or none';
      actionTh.append(' ', all);
    }
    headRow.append(actionTh);

    for (const row of body.rows) {
      const hasLink = Array.from(row.cells).some((cell) => cellLink(cell));
      const td = make('td', 'sbs-action-td');
      if (hasLink) td.append(make('button', 'mini-btn sbs-row-btn', 'Side-by-Side'));
      row.append(td);
    }
    updateTable(table);
  }

  function frameFromCell(table, row, col) {
    const a = cellLink(row.cells[col]);
    return a ? { src: a.href, title: table._sbsNames[col] || a.textContent.trim() || a.href } : null;
  }

  function frameFromLink(a) {
    const cell = a.closest('td');
    const table = cell && cell.closest('table');
    const name = table && table._sbsNames ? table._sbsNames[cell.cellIndex] : '';
    return { src: a.href, title: name || a.textContent.trim() || a.href };
  }

  // The frames one row opens: the checked columns that hold a link here; with
  // no column checked, the row's individually checked links; failing that,
  // every link column of the row.
  function rowFrames(table, row) {
    const cols = Array.from(selFor(table)).sort((a, b) => a - b);
    if (cols.length) return cols.map((c) => frameFromCell(table, row, c)).filter(Boolean);
    const checked = Array.from(row.querySelectorAll('.sbs-link-check:checked'))
      .map((cb) => cb._sbsLink)
      .filter(Boolean)
      .map(frameFromLink);
    if (checked.length) return checked;
    return table._sbsLinkCols.map((c) => frameFromCell(table, row, c)).filter(Boolean);
  }

  function updateTable(table) {
    const sel = selFor(table);
    const headRow = table.tHead.rows[0];
    const rows = [headRow, ...table.tBodies[0].rows];
    for (const row of rows) {
      dataCells(row).forEach((cell, idx) => cell.classList.toggle('sbs-col-selected', sel.has(idx)));
    }
    headRow.querySelectorAll('.sbs-col-check').forEach((cb) => {
      cb.checked = sel.has(Number(cb.dataset.sbsCol));
    });
    const allBtn = headRow.querySelector('.sbs-all-btn');
    if (allBtn) allBtn.textContent = sel.size === table._sbsLinkCols.length ? 'None' : 'All';
    for (const row of table.tBodies[0].rows) {
      const btn = row.querySelector('.sbs-row-btn');
      if (!btn) continue;
      if (!sel.size) {
        btn.textContent = 'Side-by-Side';
        btn.disabled = false;
        btn.classList.remove('is-ready');
        continue;
      }
      const k = Array.from(sel).filter((c) => cellLink(row.cells[c])).length;
      btn.textContent = 'Side-by-Side (' + k + ')';
      btn.disabled = k === 0;
      btn.classList.toggle('is-ready', k > 0);
    }
  }

  function rowLabel(row) {
    const first = dataCells(row)[0];
    const text = first ? first.textContent.replace(/\s+/g, ' ').trim() : '';
    return text ? clip(text, 60) : 'Row ' + (row.sectionRowIndex + 1);
  }

  // ---- Individual links and the floating tray
  let tray = null;
  function ensureTray() {
    if (tray) return tray;
    tray = make('div', 'sbs-tray');
    tray.hidden = true;
    tray.setAttribute('role', 'region');
    tray.setAttribute('aria-label', 'Side-by-side link selection');
    const count = make('span', 'sbs-tray-count');
    const open = make('button', 'mini-btn sbs-tray-open is-ready');
    const clear = make('button', 'mini-btn sbs-tray-clear', 'Clear');
    open.addEventListener('click', () => {
      const frames = checkedLinkBoxes().map((cb) => frameFromLink(cb._sbsLink));
      if (frames.length) openLightbox(frames, { title: 'Side-by-Side' });
    });
    clear.addEventListener('click', () => {
      linkSel.clear();
      docBody.querySelectorAll('.sbs-link-check:checked').forEach((cb) => (cb.checked = false));
      updateTray();
      docBody.querySelectorAll('table[data-sbs-table]').forEach(updateTable);
    });
    tray.append(count, open, clear);
    document.body.append(tray);
    return tray;
  }

  const checkedLinkBoxes = () => Array.from(docBody.querySelectorAll('.sbs-link-check:checked')).filter((cb) => cb._sbsLink);

  function updateTray() {
    const n = checkedLinkBoxes().length;
    if (!n && !tray) return;
    const el = ensureTray();
    el.hidden = n === 0;
    el.querySelector('.sbs-tray-count').textContent = n + ' selected';
    el.querySelector('.sbs-tray-open').textContent = 'Side-by-Side (' + n + ')';
  }

  function enhanceLinks() {
    const seen = new Map();
    for (const a of navLinks(docBody)) {
      // A header link's column already has its column checkbox.
      // A path in a code block is text to copy, so no checkbox goes in there.
      if (a.closest('thead, pre')) continue;
      const href = a.getAttribute('href');
      const nth = seen.get(href) || 0;
      seen.set(href, nth + 1);
      const next = a.nextElementSibling;
      if (next && next.classList.contains('sbs-link-check')) continue;
      const check = make('input', 'sbs-link-check');
      check.type = 'checkbox';
      check.title = 'Select this link for Side-by-Side';
      check.setAttribute('aria-label', 'Select link for Side-by-Side: ' + (a.textContent.trim() || href));
      check.dataset.sbsKey = href + '|' + nth;
      check.checked = linkSel.has(check.dataset.sbsKey);
      check._sbsLink = a;
      a.after(check);
    }
  }

  function enhance() {
    Array.from(docBody.querySelectorAll('table')).forEach(enhanceTable);
    enhanceLinks();
    updateTray();
  }

  docBody.addEventListener('change', (e) => {
    const t = e.target;
    if (!(t instanceof HTMLInputElement)) return;
    if (t.classList.contains('sbs-col-check')) {
      const table = t.closest('table');
      const sel = selFor(table);
      const col = Number(t.dataset.sbsCol);
      if (t.checked) sel.add(col);
      else sel.delete(col);
      updateTable(table);
    } else if (t.classList.contains('sbs-link-check')) {
      if (t.checked) linkSel.add(t.dataset.sbsKey);
      else linkSel.delete(t.dataset.sbsKey);
      updateTray();
    }
  });

  docBody.addEventListener('click', (e) => {
    const t = e.target instanceof Element ? e.target.closest('.sbs-row-btn, .sbs-all-btn') : null;
    if (!t) return;
    const table = t.closest('table');
    if (t.classList.contains('sbs-all-btn')) {
      const sel = selFor(table);
      const all = sel.size === table._sbsLinkCols.length;
      sel.clear();
      if (!all) table._sbsLinkCols.forEach((c) => sel.add(c));
      updateTable(table);
      return;
    }
    openRow(table, t.closest('tr'));
  });

  docBody.addEventListener('md-live:rendered', enhance);

  // ---- Lightbox
  let panes = [];
  let syncOn = true;
  let currentRatio = 0; // last scroll progress, 0..1
  let lastSource = null; // the pane the user last scrolled
  let rowCtx = null; // { table, row } when opened from a table row

  function openRow(table, row) {
    const frames = rowFrames(table, row);
    if (!frames.length) return;
    openLightbox(frames, { title: rowLabel(row), table, row });
  }

  function navRows() {
    if (!rowCtx) return [];
    return Array.from(rowCtx.table.tBodies[0].rows).filter((r) => rowFrames(rowCtx.table, r).length > 0);
  }

  function stepRow(delta) {
    const rows = navRows();
    const next = rows[rows.indexOf(rowCtx.row) + delta];
    if (next && rows.includes(rowCtx.row)) openRow(rowCtx.table, next);
  }

  function openLightbox(frames, ctx) {
    clearPanes();
    rowCtx = ctx.table && ctx.row && ctx.table.isConnected ? { table: ctx.table, row: ctx.row } : null;
    titleEl.textContent = ctx.title || 'Side-by-Side';
    const rows = navRows();
    const at = rowCtx ? rows.indexOf(rowCtx.row) : -1;
    prevBtn.hidden = nextBtn.hidden = !rowCtx;
    prevBtn.disabled = at <= 0;
    nextBtn.disabled = at < 0 || at >= rows.length - 1;
    setProgress(0);
    lightbox.hidden = false;
    document.documentElement.classList.add('sbs-open');
    frames.forEach(addPane);
    layout();
    syncProxyControls();
    syncBtn.focus();
  }

  function closeLightbox() {
    if (lightbox.hidden) return;
    lightbox.hidden = true;
    document.documentElement.classList.remove('sbs-open');
    clearPanes();
    rowCtx = null;
    syncProxyControls();
  }

  function clearPanes() {
    panes.forEach(detach);
    panes = [];
    lastSource = null;
    grid.textContent = '';
  }

  // layout sets the column count and a whole-pixel column width: fr tracks
  // share out sub-pixel remainders unevenly, and every frame must be the same
  // size to the pixel.
  function layout() {
    const n = Math.max(1, panes.length);
    grid.style.setProperty('--sbs-cols', String(n));
    const cs = getComputedStyle(grid);
    const inner = grid.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight) - (parseFloat(cs.columnGap) || 0) * (n - 1);
    if (inner > 0) grid.style.setProperty('--sbs-col-w', Math.floor(inner / n) + 'px');
    else grid.style.removeProperty('--sbs-col-w');
    countEl.textContent = panes.length + (panes.length === 1 ? ' frame' : ' frames');
    refreshBadges();
  }

  // One selection drives both surfaces and all external frames.
  const PROXY_MODES = ['classic', 'static', 'origin', 'sub', 'site', 'shim', 'sw', 'render', 'shot'];
  const proxyPath = (state.basePath || '') + '/proxy';
  const proxyControlsEnabled = state.sideBySideProxy === true && state.sideBySideProxyBar !== false;
  const opaqueSandbox = 'allow-scripts allow-forms allow-popups';
  let savedMode;
  try { savedMode = localStorage.getItem('mdweb.proxyMode'); } catch (_) {}
  let proxyMode = [new URL(location.href).searchParams.get('proxyMode'), savedMode, state.sideBySideProxyMode, 'classic']
    .find((mode) => PROXY_MODES.includes(mode));

  function externalURL(href) {
    try {
      const u = new URL(href, location.href);
      return /^https?:$/.test(u.protocol) && u.origin !== location.origin ? u : null;
    } catch (_) { return null; }
  }

  const proxyRoute = (mode) => proxyPath + (mode === 'classic' ? '' : '/' + mode);
  function frameSrc(href, mode = proxyMode, resolve = false) {
    const u = externalURL(href);
    if (state.sideBySideProxy !== true || !u) return href;
    const hash = u.hash;
    u.hash = '';
    return proxyRoute(mode) + '?url=' + encodeURIComponent(u.href) + (resolve ? '&format=json' : hash);
  }

  function syncProxyControls() {
    document.querySelectorAll('[data-proxy-mode]').forEach((button) => {
      const active = button.dataset.proxyMode === proxyMode;
      button.classList.toggle('is-active', active);
      button.setAttribute('aria-checked', String(active));
      button.tabIndex = active ? 0 : -1;
    });
    for (const id of ['proxy-mode-select', 'sbs-proxy-select']) {
      if ($(id)) $(id).value = proxyMode;
    }
    if ($('proxy-route-hint')) $('proxy-route-hint').textContent = proxyRoute(proxyMode);
    const first = !lightbox.hidden && panes.find((pane) => externalURL(pane.href));
    const lab = proxyPath + '/lab' + (first ? '?url=' + encodeURIComponent(first.href) : '');
    for (const id of ['proxy-lab-link', 'sbs-proxy-lab']) {
      if ($(id)) $(id).href = lab;
    }
  }

  function setProxyMode(mode) {
    if (!proxyControlsEnabled || !PROXY_MODES.includes(mode) || proxyMode === mode) return;
    proxyMode = mode;
    try { localStorage.setItem('mdweb.proxyMode', mode); } catch (_) {}
    const url = new URL(location.href);
    url.searchParams.set('proxyMode', mode);
    history.replaceState(history.state, '', url.href);
    syncProxyControls();
    if (!lightbox.hidden) panes.filter((pane) => externalURL(pane.href)).forEach(loadPane);
  }

  function stepProxyMode(delta) {
    setProxyMode(PROXY_MODES[(PROXY_MODES.indexOf(proxyMode) + delta + PROXY_MODES.length) % PROXY_MODES.length]);
  }

  document.querySelectorAll('[data-proxy-mode]').forEach((button) => {
    button.addEventListener('click', () => setProxyMode(button.dataset.proxyMode));
    button.addEventListener('keydown', (e) => {
      const delta = { ArrowLeft: -1, ArrowUp: -1, ArrowRight: 1, ArrowDown: 1 }[e.key];
      if (!delta) return;
      e.preventDefault();
      stepProxyMode(delta);
      button.parentElement.querySelector('[aria-checked="true"]').focus();
    });
  });
  for (const id of ['proxy-mode-select', 'sbs-proxy-select']) {
    if ($(id)) $(id).addEventListener('change', (e) => setProxyMode(e.target.value));
  }
  for (const prefix of ['proxy', 'sbs-proxy']) {
    if ($(prefix + '-prev')) $(prefix + '-prev').addEventListener('click', () => stepProxyMode(-1));
    if ($(prefix + '-next')) $(prefix + '-next').addEventListener('click', () => stepProxyMode(1));
  }

  const topbar = document.querySelector('.topbar');
  function measureTopbar() {
    if (topbar) document.documentElement.style.setProperty('--topbar-h', topbar.offsetHeight + 'px');
  }
  if (topbar && window.ResizeObserver) new ResizeObserver(measureTopbar).observe(topbar);
  window.addEventListener('resize', measureTopbar);
  measureTopbar();
  syncProxyControls();

  // Replace the browsing context before changing sandbox privileges. A pending
  // resolution may never overwrite a newer strategy, removed pane or closed box.
  async function loadPane(pane) {
    detach(pane);
    if (lastSource === pane) lastSource = null;
    const iframe = make('iframe', 'sbs-iframe');
    iframe.title = pane.iframe.title;
    pane.src = frameSrc(pane.href);
    pane.proxied = pane.src !== pane.href;
    pane.cross = false;
    pane.badge.textContent = 'Loading';
    if (pane.proxied) iframe.setAttribute('sandbox', opaqueSandbox);
    pane.iframe.replaceWith(iframe);
    pane.iframe = iframe;
    iframe.addEventListener('load', () => {
      if (panes.includes(pane) && pane.iframe === iframe) attach(pane);
    });
    const mode = proxyMode;
    if (pane.proxied && ['origin', 'sub', 'sw'].includes(mode)) {
      try {
        const response = await fetch(frameSrc(pane.href, mode, true));
        if (!response.ok) throw new Error('Proxy resolution failed');
        const result = await response.json();
        const target = new URL(result.proxyUrl);
        if (pane.iframe !== iframe || !panes.includes(pane)) return;
        if (result.isolatedOrigin === true && target.origin !== location.origin && /^https?:$/.test(target.protocol)) {
          iframe.setAttribute('sandbox', 'allow-scripts allow-same-origin allow-forms allow-popups');
          if (!target.hash) target.hash = new URL(pane.href, location.href).hash;
          pane.src = target.href;
        }
      } catch (_) {
        // The normal route remains usable with opaque-origin isolation.
      }
    }
    if (pane.iframe !== iframe || !panes.includes(pane)) return;
    iframe.src = pane.src;
  }

  function addPane(frame) {
    const el = make('section', 'sbs-pane');
    const head = make('div', 'sbs-pane-head');
    const title = make('span', 'sbs-pane-title', frame.title);
    title.title = frame.src;
    const badge = make('span', 'sbs-pane-badge', 'Loading');
    // Icon labels keep the title readable with many panes open.
    const reload = make('button', 'mini-btn sbs-pane-reload', '↻');
    const open = make('a', 'mini-btn sbs-pane-open', '↗');
    open.href = frame.src;
    open.target = '_blank';
    open.rel = 'noopener';
    const remove = make('button', 'mini-btn sbs-pane-remove', '×');
    for (const [el, label] of [[reload, 'Reload'], [open, 'Open in new tab'], [remove, 'Remove pane']]) {
      el.title = label;
      el.setAttribute('aria-label', label);
    }
    head.append(title, badge, reload, open, remove);
    const wrap = make('div', 'sbs-frame-wrap');
    const iframe = make('iframe', 'sbs-iframe');
    iframe.title = frame.title;
    wrap.append(iframe);
    el.append(head, wrap);

    const pane = { el, iframe, badge, href: frame.src, src: '', proxied: false, remote: null, win: null, doc: null, cross: false, expectedTop: 0, ignoreUntil: 0, observer: null };
    reload.addEventListener('click', () => reloadPane(pane));
    remove.addEventListener('click', () => {
      detach(pane);
      el.remove();
      panes = panes.filter((p) => p !== pane);
      if (!panes.length) closeLightbox();
      else layout();
      syncProxyControls();
    });
    panes.push(pane);
    grid.append(el);
    loadPane(pane);
  }

  function detach(pane) {
    if (pane.observer) pane.observer.disconnect();
    pane.observer = null;
    pane.win = pane.doc = null;
    pane.remote = null;
  }

  function reloadPane(pane) {
    try {
      pane.iframe.contentWindow.location.reload();
    } catch (_) {
      pane.iframe.src = pane.src;
    }
  }

  // attach wires one loaded iframe document. It runs on every load event, so
  // navigation inside a frame keeps syncing. A cross-origin frame throws on
  // document access and is left alone, marked in its badge; a proxied one is
  // asked for its metrics and joins when its shim answers (onFrameMessage).
  function attach(pane) {
    detach(pane);
    if (lastSource === pane) lastSource = null; // a reloaded frame rejoins like any other
    let win = null;
    let doc = null;
    try {
      win = pane.iframe.contentWindow;
      doc = win.document;
      if (!doc || !doc.documentElement) throw new Error('no document');
    } catch (_) {
      pane.cross = true;
      refreshBadges();
      if (pane.proxied) post(pane, { sbs: 'hello' });
      return;
    }
    pane.cross = false;
    pane.win = win;
    pane.doc = doc;
    pane.ignoreUntil = 0;
    win.addEventListener('scroll', () => onScroll(pane), { passive: true });
    // Real input in a frame makes it the scroll source at once.
    for (const type of ['wheel', 'touchstart', 'pointerdown', 'keydown']) {
      doc.addEventListener(type, () => (pane.ignoreUntil = 0), { passive: true, capture: true });
    }
    // Grabbing the scrollbar thumb reaches the window as a mousedown.
    win.addEventListener('mousedown', () => (pane.ignoreUntil = 0), { passive: true, capture: true });
    win.addEventListener('keydown', onKey);
    const RO = win.ResizeObserver || window.ResizeObserver;
    if (RO) {
      pane.observer = new RO(() => {
        refreshBadges();
        realign(pane);
      });
      pane.observer.observe(doc.documentElement);
      if (doc.body) pane.observer.observe(doc.body);
    }
    refreshBadges();
    realign(pane);
  }

  // realign puts a frame back at the shared progress: when it loads after the
  // others have moved, and when its height changes (late images, diagrams).
  // The frame the user is scrolling is left alone.
  function realign(pane) {
    const m = metrics(pane);
    if (!syncOn || !m || pane === lastSource || currentRatio <= 0) return;
    const target = currentRatio * m.maxY;
    if (Math.abs(m.top - target) > 1) scrollPane(pane, m, target);
  }

  // metrics is a pane's scroll position, content height and scroll range:
  // read from the document of a same-origin frame, or last reported by the
  // shim of a proxied one.
  function metrics(pane) {
    if (pane.remote) return pane.remote;
    if (!pane.win || !pane.doc) return null;
    try {
      const se = pane.doc.scrollingElement || pane.doc.documentElement || pane.doc.body;
      return { se, top: se.scrollTop, height: se.scrollHeight, maxY: Math.max(0, se.scrollHeight - pane.win.innerHeight) };
    } catch (_) {
      return null;
    }
  }

  function post(pane, message) {
    try {
      // An opaque origin has no name to address: '*' is the only target.
      pane.iframe.contentWindow.postMessage(message, '*');
    } catch (_) {}
  }

  function scrollPane(pane, m, top) {
    pane.expectedTop = top;
    pane.ignoreUntil = performance.now() + ECHO_WINDOW_MS;
    if (pane.remote) {
      pane.remote.top = top;
      post(pane, { sbs: 'scrollTo', ratio: m.maxY > 0 ? top / m.maxY : 0 });
      return;
    }
    // 'instant' beats the page's own html { scroll-behavior: smooth }.
    pane.win.scrollTo({ top, left: m.se.scrollLeft, behavior: 'instant' });
  }

  // onFrameMessage takes what a proxied frame's shim reports. Only a message
  // from a proxied pane's own window counts, and only numbers are read from
  // it: the page behind it is untrusted.
  function onFrameMessage(e) {
    const d = e.data;
    if (!d || typeof d !== 'object' || lightbox.hidden) return;
    const pane = panes.find((p) => p.proxied && p.iframe.contentWindow === e.source);
    if (!pane) return;
    if (d.sbs === 'key') {
      if (d.key === 'Escape') closeLightbox();
      else if (d.key === 's') setSync(!syncOn);
      else if (d.key === '[' || d.key === ']') stepProxyMode(d.key === '[' ? -1 : 1);
      return;
    }
    if (d.sbs !== 'metrics') return;
    const num = (v) => (Number.isFinite(v) && v > 0 ? v : 0);
    pane.remote = { top: num(d.top), height: num(d.height), maxY: num(d.maxY) };
    pane.cross = false;
    // Reload returns to the page the frame is on now, if it is a proxied one.
    try {
      const at = new URL(d.href);
      if (at.origin === location.origin && at.pathname === proxyPath) pane.src = at.pathname + at.search + at.hash;
    } catch (_) {}
    refreshBadges();
    if (d.scrolled === true) {
      pane.ignoreUntil = 0; // the shim has already set its own echoes aside
      onScroll(pane);
    } else {
      realign(pane);
    }
  }

  function syncFrom(source, m) {
    const ratio = m.maxY > 0 ? Math.min(1, Math.max(0, m.top / m.maxY)) : 0;
    for (const other of panes) {
      if (other === source) continue;
      const om = metrics(other);
      if (om) scrollPane(other, om, ratio * om.maxY);
    }
    return ratio;
  }

  function onScroll(pane) {
    const m = metrics(pane);
    if (!m) return;
    const top = m.top;
    // A frame that was just scrolled by sync is not a source until its echo
    // window ends or real input arrives in it (see attach).
    if (performance.now() < pane.ignoreUntil) return;
    lastSource = pane;
    if (syncOn) setProgress(syncFrom(pane, m));
    else setProgress(m.maxY > 0 ? Math.min(1, Math.max(0, top / m.maxY)) : 0);
  }

  function setProgress(ratio) {
    currentRatio = ratio;
    progressEl.textContent = Math.round(ratio * 100) + '%';
  }

  function refreshBadges() {
    const measured = panes.map((p) => (p.cross ? null : metrics(p)));
    const ranges = measured.filter((m) => m && m.maxY > 0).map((m) => m.maxY);
    const shortest = ranges.length ? Math.min(...ranges) : 0;
    panes.forEach((pane, i) => {
      const m = measured[i];
      let text = 'Loading';
      if (pane.cross) text = 'Cross-origin';
      else if (m) text = m.height + 'px · ' + (m.maxY > 0 && shortest > 0 ? (m.maxY / shortest).toFixed(1) + 'x' : 'no scroll');
      if (pane.badge.textContent !== text) pane.badge.textContent = text;
      pane.badge.classList.toggle('is-cross', pane.cross);
    });
  }

  function setSync(on) {
    syncOn = on;
    syncBtn.textContent = 'Sync Scroll: ' + (on ? 'On' : 'Off');
    syncBtn.classList.toggle('is-active', on);
    syncBtn.setAttribute('aria-pressed', String(on));
    if (!on) return;
    const lead = panes.find((p) => metrics(p));
    if (lead) setProgress(syncFrom(lead, metrics(lead)));
  }

  // onKey serves the page window and every same-origin frame window, so Esc
  // and S work wherever the focus is.
  function onKey(e) {
    if (lightbox.hidden || e.defaultPrevented) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      closeLightbox();
      return;
    }
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const t = e.target;
    const typing = t && t.nodeType === 1 && (/^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || t.isContentEditable);
    if (!typing && proxyControlsEnabled && (e.key === '[' || e.key === ']')) {
      e.preventDefault();
      stepProxyMode(e.key === '[' ? -1 : 1);
    }
    if (!typing && (e.key === 's' || e.key === 'S')) {
      e.preventDefault();
      setSync(!syncOn);
    }
  }

  window.addEventListener('keydown', onKey);
  window.addEventListener('message', onFrameMessage);
  window.addEventListener('resize', () => {
    if (!lightbox.hidden) layout();
  });
  syncBtn.addEventListener('click', () => setSync(!syncOn));
  prevBtn.addEventListener('click', () => stepRow(-1));
  nextBtn.addEventListener('click', () => stepRow(1));
  $('sbs-close').addEventListener('click', closeLightbox);
  $('sbs-reload').addEventListener('click', () => panes.forEach(reloadPane));
  $('sbs-top').addEventListener('click', () => {
    for (const pane of panes) {
      const m = metrics(pane);
      if (m) scrollPane(pane, m, 0);
    }
    setProgress(0);
  });

  enhance();
})();
