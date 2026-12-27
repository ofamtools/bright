// The picker of the index: walk through folders, mark folders and documents,
// and add them. Folders are scanned, documents are added one by one.
(() => {
  const dialog = document.getElementById('index-picker');
  const openBtn = document.getElementById('index-browse-btn');
  const index = window.__MD_INDEX__;
  if (!dialog || !openBtn || !index) return;

  const $ = (id) => document.getElementById(id);
  const crumbsEl = $('picker-crumbs');
  const filterEl = $('picker-filter');
  const listEl = $('picker-list');
  const noteEl = $('picker-note');
  const recursiveEl = $('picker-recursive');
  const addBtn = $('picker-add');
  const LAST_DIR = 'md-live-picker-dir';

  const marked = new Map(); // path -> entry; kept while walking to other folders
  let listing = { path: '', entries: [], otherFiles: 0 };
  let cursor = 0;
  let request = 0;
  let busy = false;

  function make(tag, cls, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    if (tag === 'button') el.type = 'button';
    return el;
  }

  const isPath = (text) => /^(\/|~(\/|$))/.test(text);

  function remembered() {
    try { return localStorage.getItem(LAST_DIR) || ''; } catch { return ''; }
  }

  async function openFolder(dir) {
    const mine = ++request;
    try {
      const resp = await fetch(index.apiUrl('/api/index/browse?dir=' + encodeURIComponent(dir || '')));
      const data = await resp.json();
      if (mine !== request) return false;
      if (!resp.ok) {
        noteEl.textContent = data.error || 'This folder can not be opened';
        return false;
      }
      listing = data;
      cursor = 0;
      filterEl.value = '';
      try { localStorage.setItem(LAST_DIR, data.path); } catch { /* not remembered */ }
      render();
      return true;
    } catch (err) {
      if (mine === request) noteEl.textContent = err instanceof Error ? err.message : 'This folder can not be opened';
      return false;
    }
  }

  function shown() {
    const text = filterEl.value.trim().toLowerCase();
    if (!text || isPath(text)) return listing.entries;
    return listing.entries.filter((e) => e.name.toLowerCase().includes(text));
  }

  function renderCrumbs() {
    crumbsEl.replaceChildren();
    const crumb = (label, dir) => {
      const btn = make('button', 'picker-crumb', label);
      btn.addEventListener('click', () => { openFolder(dir); filterEl.focus(); });
      crumbsEl.append(btn);
    };
    const home = listing.home || '';
    const inHome = home && (listing.path === home || listing.path.startsWith(home + '/'));
    let at = inHome ? home : '';
    crumb(inHome ? '~' : '/', at || '/');
    for (const part of listing.path.slice(at.length).split('/').filter(Boolean)) {
      at += '/' + part;
      crumb(part, at);
    }
  }

  function toggle(entry) {
    if (marked.has(entry.path)) marked.delete(entry.path);
    else marked.set(entry.path, entry);
    render();
  }

  function render() {
    renderCrumbs();
    const sources = new Set((index.snapshot().sources || []).map((s) => s.path));
    const rows = shown();
    cursor = Math.max(0, Math.min(cursor, rows.length - 1));
    listEl.replaceChildren(...rows.map((entry, i) => {
      const row = make('div', 'picker-row' + (i === cursor ? ' is-current' : ''));
      const check = make('input');
      check.type = 'checkbox';
      check.checked = marked.has(entry.path);
      check.setAttribute('aria-label', 'Mark ' + entry.name);
      check.addEventListener('change', () => { cursor = i; toggle(entry); filterEl.focus(); });
      const name = make('button', 'picker-name', (entry.dir ? '📁 ' : '📄 ') + entry.name + (entry.dir ? '/' : ''));
      name.title = entry.path;
      name.addEventListener('click', () => {
        cursor = i;
        if (entry.dir) openFolder(entry.path);
        else toggle(entry);
        filterEl.focus();
      });
      row.append(check, name);
      if (sources.has(entry.path)) row.append(make('span', 'source-kind', 'in the index'));
      return row;
    }));
    if (!rows.length) listEl.append(make('p', 'index-empty', filterEl.value ? 'Nothing here matches.' : 'No folders or documents here.'));
    listEl.querySelector('.is-current')?.scrollIntoView({ block: 'nearest' });

    const other = listing.otherFiles;
    noteEl.textContent = other ? other + (other === 1 ? ' other file here is' : ' other files here are') + ' not Markdown, Mermaid or HTML' : '';
    addBtn.textContent = marked.size ? 'Add ' + marked.size + ' marked' : 'Add this folder';
    addBtn.disabled = busy;
  }

  async function addMarked() {
    if (busy) return;
    const chosen = marked.size ? Array.from(marked.values()) : [{ path: listing.path, dir: true }];
    busy = true;
    let added = 0;
    for (const entry of chosen) {
      addBtn.disabled = true;
      addBtn.textContent = 'Adding ' + (added + 1) + ' of ' + chosen.length + '…';
      const ok = entry.dir
        ? await index.postJSON('/api/index/scan', { dir: entry.path, recursive: recursiveEl.checked })
        : await index.postJSON('/api/index/add', { path: entry.path, mode: 'file' });
      if (!ok) break; // postJSON says why; what is left stays marked
      marked.delete(entry.path);
      added++;
    }
    busy = false;
    render();
    if (added === chosen.length) {
      dialog.close();
      index.showToast('Added ' + added + (added === 1 ? ' source' : ' sources') + ' · ' + index.snapshot().count + ' documents');
    }
  }

  openBtn.addEventListener('click', async () => {
    dialog.showModal();
    filterEl.focus();
    const last = remembered();
    if (!(await openFolder(last)) && last) openFolder('');
  });
  $('picker-close').addEventListener('click', () => dialog.close());
  addBtn.addEventListener('click', addMarked);
  filterEl.addEventListener('input', () => { cursor = 0; render(); });

  filterEl.addEventListener('keydown', (ev) => {
    if (ev.isComposing) return;
    const rows = shown();
    const current = rows[cursor];
    if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
      cursor += ev.key === 'ArrowDown' ? 1 : -1;
      render();
    } else if (ev.key === 'Enter' && (ev.metaKey || ev.ctrlKey)) {
      addMarked();
    } else if (ev.key === 'Enter' && isPath(filterEl.value.trim())) {
      openFolder(filterEl.value.trim());
    } else if (ev.key === 'Enter' && current) {
      if (current.dir) openFolder(current.path);
      else toggle(current);
    } else if (ev.key === ' ' && filterEl.value === '' && current) {
      toggle(current);
    } else if (ev.key === 'Backspace' && filterEl.value === '' && listing.parent) {
      openFolder(listing.parent);
    } else {
      return;
    }
    ev.preventDefault();
  });
})();
