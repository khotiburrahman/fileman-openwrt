(function () {
  const BATCH = 50;
  const BM_KEY = 'fm_bookmarks';
  const st = {
    path: '',
    navStack: [],
    offset: 0,
    total: 0,
    hasMore: false,
    loading: false,
    sort: 'name',
    dir: 'asc',
    filter: '',
    selected: new Set(),
    itemsByName: new Map(),
    settings: {
      show_hidden: true,
      hide_cols: false,
      theme: 'dark',
      chunk_size: 2000000,
      default_chmod: '0755',
      max_upload_size: 5000000000,
      enable_web_preview: true,
      php_bin: '',
      web_preview_ext: ['html', 'htm', 'php', 'svg']
    },
    modules: [],
    configPath: '/etc/fileman-openwrt/config.json'
  };

  const $ = (id) => document.getElementById(id);
  let toastTimer = null;
  let filterTimer = null;
  let tailTimer = null;

  function stopTail() {
    if (tailTimer) {
      clearInterval(tailTimer);
      tailTimer = null;
    }
  }

  function loadBookmarks() {
    try {
      const arr = JSON.parse(localStorage.getItem(BM_KEY) || '[]');
      return Array.isArray(arr) ? arr : [];
    } catch (_) {
      return [];
    }
  }

  function saveBookmarks(arr) {
    localStorage.setItem(BM_KEY, JSON.stringify(arr));
  }

  function addBookmark(relPath) {
    const clean = String(relPath || '').replace(/^\/+/, '');
    const list = loadBookmarks();
    if (!list.includes(clean)) {
      list.push(clean);
      saveBookmarks(list);
      toast('Bookmark ditambahkan: /' + clean);
    } else {
      toast('Sudah ada di bookmark');
    }
  }

  function toast(msg) {
    const el = $('toast');
    el.textContent = msg;
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { el.hidden = true; }, 2600);
  }

  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text);
    }
    return new Promise((resolve, reject) => {
      try {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.setAttribute('readonly', '');
        ta.style.cssText = 'position:fixed;left:-9999px;top:-9999px;opacity:0';
        document.body.appendChild(ta);
        ta.select();
        ta.setSelectionRange(0, text.length);
        const ok = document.execCommand('copy');
        document.body.removeChild(ta);
        if (ok) resolve();
        else reject(new Error('Gagal menyalin'));
      } catch (e) {
        reject(e);
      }
    });
  }

  async function copyCurrentPath() {
    const fullPath = '/' + String(st.path || '').replace(/^\/+/, '');
    try {
      await copyText(fullPath);
      toast('Path disalin: ' + fullPath);
    } catch (e) {
      toast('Gagal menyalin path');
    }
  }

  function fmtSize(n) {
    if (!n || n < 0) return '0 B';
    const u = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0;
    let v = n;
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
    return (i === 0 ? v : v.toFixed(2)) + ' ' + u[i];
  }

  function esc(s) {
    return String(s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  }

  function joinRel(dir, name) {
    return dir ? dir + '/' + name : name;
  }

  function iconId(it) {
    if (it.is_dir) return 'i-folder';
    const e = it.ext || '';
    if (['jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp', 'ico'].includes(e)) return 'i-img';
    if (['zip', 'tar', 'gz', 'tgz', 'bz2', 'xz'].includes(e)) return 'i-zip';
    if (['go', 'php', 'sh', 'js', 'css', 'html', 'json', 'conf', 'yaml', 'yml', 'lua', 'py', 'c', 'h'].includes(e)) return 'i-code';
    return 'i-file';
  }

  async function api(url, opts) {
    const res = await fetch(url, opts);
    let data = {};
    try { data = await res.json(); } catch (_) {}
    if (!res.ok) throw new Error(data.error || ('HTTP ' + res.status));
    return data;
  }

  function renderCrumbs() {
    const box = $('crumbs');
    box.innerHTML = '';
    const rootBtn = document.createElement('button');
    rootBtn.className = 'crumb';
    rootBtn.textContent = '/';
    rootBtn.onclick = () => openDir('');
    box.appendChild(rootBtn);
    if (!st.path) return;
    const parts = st.path.split('/').filter(Boolean);
    let acc = '';
    for (const part of parts) {
      acc = acc ? acc + '/' + part : part;
      const target = acc;
      const sep = document.createElement('span');
      sep.className = 'crumb-sep';
      sep.textContent = '/';
      box.appendChild(sep);
      const b = document.createElement('button');
      b.className = 'crumb';
      b.textContent = part;
      b.onclick = () => openDir(target);
      box.appendChild(b);
    }
    box.scrollLeft = box.scrollWidth;
  }

  function updateSelUI() {
    const count = st.selected.size;
    $('selCount').textContent = String(count);
    const dis = count === 0;
    $('btnBulkDel').disabled = dis;
    $('btnBulkZip').disabled = dis;
    $('btnBulkTar').disabled = dis;
    $('btnBulkCopy').disabled = dis;
    document.querySelectorAll('#fileList .row').forEach((row) => {
      const name = row.dataset.name;
      const checked = st.selected.has(name);
      row.classList.toggle('selected', checked);
      const cb = row.querySelector('input[type="checkbox"]');
      if (cb) cb.checked = checked;
    });
  }

  function updateSentinel() {
    const s = $('sentinel');
    if (st.loading) {
      s.textContent = 'Memuat...';
    } else if (st.total === 0) {
      s.textContent = '';
    } else if (st.hasMore) {
      s.textContent = `${st.offset} / ${st.total} (scroll untuk lanjut)`;
    } else {
      s.textContent = `${st.total} / ${st.total}`;
    }
  }

  function makeParentRow(parentPath) {
    const box = $('parentRow');
    box.innerHTML = '';
    if (parentPath === null || parentPath === undefined) return;
    const row = document.createElement('div');
    row.className = 'row parent';
    row.innerHTML = `
      <div class="cb-wrap"></div>
      <div class="row-main">
        <div class="row-title">
          <span class="ico dir"><svg width="18" height="18"><use href="/icons.svg#i-up"/></svg></span>
          <span class="name">..</span>
        </div>
      </div>`;
    row.querySelector('.row-main').onclick = () => goParent(parentPath);
    box.appendChild(row);
  }

  function makeItemRow(it) {
    const row = document.createElement('div');
    row.className = 'row' + (st.selected.has(it.name) ? ' selected' : '');
    row.dataset.name = it.name;

    const sizeTxt = it.is_dir ? 'Folder' : fmtSize(it.size);
    const symTxt = it.is_symlink ? ' → ' + esc(it.link_to || '') : '';
    const extraCols = st.settings.hide_cols ? '' : `
      <button type="button" class="meta-perm" data-perm="1">${esc(it.perms)}</button>
      <span>${esc(it.owner)}</span>`;

    row.innerHTML = `
      <label class="cb-wrap"><input type="checkbox" ${st.selected.has(it.name) ? 'checked' : ''}></label>
      <div class="row-main">
        <div class="row-title">
          <span class="ico ${it.is_dir ? 'dir' : ''}"><svg width="18" height="18"><use href="/icons.svg#${iconId(it)}"/></svg></span>
          <span class="name">${esc(it.name)}${symTxt}</span>
        </div>
        <div class="row-meta">
          <span>${esc(sizeTxt)}</span>
          <span>${esc(it.mod_text)}</span>
          ${extraCols}
        </div>
      </div>
      <button type="button" class="row-menu-btn" aria-label="Aksi">
        <svg width="18" height="18"><use href="/icons.svg#i-menu"/></svg>
      </button>`;

    const cb = row.querySelector('input[type="checkbox"]');
    cb.addEventListener('change', () => {
      if (cb.checked) st.selected.add(it.name);
      else st.selected.delete(it.name);
      updateSelUI();
    });

    const permBtn = row.querySelector('.meta-perm');
    if (permBtn) {
      permBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        openChmodModal(it);
      });
    }

    row.querySelector('.row-main').addEventListener('click', () => {
      if (it.is_dir) openDir(it.path);
      else openFileViewer(it);
    });

    row.querySelector('.row-menu-btn').addEventListener('click', (e) => {
      e.stopPropagation();
      openRowSheet(it);
    });
    return row;
  }

  function goParent(parentPath) {
    if (st.navStack.length >= 2 && st.navStack[st.navStack.length - 2] === parentPath) {
      history.back();
      return;
    }
    st.navStack = [parentPath];
    history.replaceState({ path: parentPath }, '', '#/' + parentPath);
    openDir(parentPath, true);
  }

  async function openDir(rel, fromHistory) {
    st.path = rel || '';
    st.offset = 0;
    st.total = 0;
    st.hasMore = false;
    st.selected.clear();
    st.itemsByName.clear();
    $('fileList').innerHTML = '';
    $('parentRow').innerHTML = '';
    renderCrumbs();
    updateSelUI();
    const targetHash = '#/' + st.path;
    if (!fromHistory && location.hash !== targetHash) {
      st.navStack.push(st.path);
      history.pushState({ path: st.path }, '', targetHash);
    } else if (fromHistory) {
      const idx = st.navStack.lastIndexOf(st.path);
      if (idx >= 0) st.navStack = st.navStack.slice(0, idx + 1);
      else st.navStack = [st.path];
    }
    await loadMore(true);
    window.scrollTo(0, 0);
  }

  async function reloadDir() {
    st.offset = 0;
    st.total = 0;
    st.hasMore = false;
    st.selected.clear();
    st.itemsByName.clear();
    $('fileList').innerHTML = '';
    updateSelUI();
    await loadMore(true);
  }

  async function loadMore(first) {
    if (st.loading) return;
    if (!first && !st.hasMore) return;
    st.loading = true;
    updateSentinel();
    try {
      const qs = new URLSearchParams({
        p: st.path,
        offset: String(st.offset),
        limit: String(BATCH),
        sort: st.sort,
        dir: st.dir,
        q: st.filter
      });
      const res = await fetch('/api/v1/fs/list?' + qs.toString());
      if (res.status === 304) {
        st.loading = false;
        updateSentinel();
        return;
      }
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || 'Gagal memuat folder');

      if (first) {
        makeParentRow(data.parent);
        $('sumSize').textContent = fmtSize(data.full_size);
        $('sumFiles').textContent = String(data.file_count);
        $('sumDirs').textContent = String(data.folder_count);
        if (!data.items.length) {
          $('fileList').innerHTML = '<div class="empty">Folder kosong</div>';
        }
      }
      const frag = document.createDocumentFragment();
      for (const it of data.items) {
        st.itemsByName.set(it.name, it);
        frag.appendChild(makeItemRow(it));
      }
      $('fileList').appendChild(frag);
      st.offset = data.next_offset;
      st.total = data.total;
      st.hasMore = data.has_more;
    } catch (e) {
      toast(e.message);
    } finally {
      st.loading = false;
      updateSentinel();
    }
  }

  function closeOverlays() {
    stopTail();
    $('backdrop').hidden = true;
    $('sheet').hidden = true;
    $('modal').hidden = true;
  }

  function showSheet(title, actions) {
    stopTail();
    $('backdrop').hidden = false;
    $('modal').hidden = true;
    const s = $('sheet');
    s.innerHTML = `<div class="sheet-title">${esc(title)}</div>`;
    for (const a of actions) {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'sheet-item' + (a.danger ? ' danger' : '');
      btn.textContent = a.label;
      btn.onclick = () => { closeOverlays(); a.run(); };
      s.appendChild(btn);
    }
    s.hidden = false;
  }

  function showModal(html, setup) {
    stopTail();
    $('backdrop').hidden = false;
    $('sheet').hidden = true;
    const m = $('modal');
    m.innerHTML = html;
    m.hidden = false;
    if (setup) setup(m);
  }

  function openGlobalSheet() {
    const acts = [
      { label: 'Bookmark folder', run: openBookmarksModal },
      { label: 'Search (nama file/folder)', run: openSearchModal },
      { label: 'Grep (cari isi file)', run: openGrepModal },
      { label: 'Upload file / folder / dari URL', run: openUploadModal },
      { label: 'New Item (File / Folder)', run: openNewItemModal },
      { label: 'New Symlink', run: openSymlinkModal },
      { label: 'Info Disk & RAM', run: openSysInfoModal },
      { label: 'Settings', run: openSettingsModal },
      { label: 'Help', run: openHelpModal }
    ];
    if (st.selected.size > 0) {
      acts.unshift({ label: `Batch Rename (${st.selected.size} dipilih)`, run: openBatchRenameModal });
    }
    for (const mod of st.modules) {
      acts.push({ label: mod.title, run: () => { location.href = mod.path; } });
    }
    showSheet('Menu Global', acts);
  }

  function openRowSheet(it) {
    const rawUrl = '/api/v1/raw?p=' + encodeURIComponent(it.path);
    const dlUrl = '/api/v1/dl?p=' + encodeURIComponent(it.path);
    const acts = [];
    if (it.is_dir) {
      acts.push({ label: 'Buka folder', run: () => openDir(it.path) });
      acts.push({ label: 'Bookmark folder ini', run: () => addBookmark(it.path) });
      acts.push({ label: 'Hitung ukuran (Du)', run: () => openDirSizeModal(it) });
      acts.push({ label: 'Download ZIP', run: () => { location.href = '/api/v1/dl-zip?p=' + encodeURIComponent(it.path); } });
      acts.push({ label: 'Rename', run: () => openRenameModal(it) });
      acts.push({ label: 'Copy / Move', run: () => openCopyMoveModal([it.path]) });
      acts.push({ label: 'Recursive chmod (rchmod)', run: () => openRChmodModal(it) });
      acts.push({ label: 'Direct link (buka URL)', run: () => { window.open('#/' + it.path, '_blank'); } });
      acts.push({ label: 'Delete', danger: true, run: () => confirmDelete([it.path]) });
    } else {
      acts.push({ label: 'Lihat / Edit', run: () => openFileViewer(it) });
      const webExts = (st.settings.web_preview_ext || []).map((x) => String(x).toLowerCase().replace(/^\./, ''));
      if (st.settings.enable_web_preview && webExts.includes((it.ext || '').toLowerCase())) {
        const cleanPath = it.path.replace(/^\/+/, '');
        let webUrl;
        if (cleanPath.startsWith('www/')) {
          const sub = cleanPath.slice(4).split('/').map(encodeURIComponent).join('/');
          webUrl = `${location.protocol}//${location.hostname}/${sub}`;
        } else {
          webUrl = '/api/v1/web/' + cleanPath.split('/').map(encodeURIComponent).join('/');
        }
        acts.push({ label: 'Buka sebagai Web', run: () => { window.open(webUrl, '_blank'); } });
      }
      acts.push({ label: 'Run / Jalankan', run: () => openRunModal(it) });
      acts.push({ label: 'Live Log (Tail)', run: () => openTailModal(it) });
      acts.push({ label: 'Checksum (MD5/SHA256)', run: () => openChecksumModal(it) });
      acts.push({ label: 'Backup / Restore', run: () => openBackupsModal(it) });
      acts.push({ label: 'Rename', run: () => openRenameModal(it) });
      acts.push({ label: 'Copy / Move', run: () => openCopyMoveModal([it.path]) });
      acts.push({ label: 'Chmod (' + it.perms + ')', run: () => openChmodModal(it) });
      acts.push({ label: 'Direct link (teks/raw)', run: () => { window.open(rawUrl, '_blank'); } });
      acts.push({ label: 'Download', run: () => { location.href = dlUrl; } });
      acts.push({ label: 'Delete', danger: true, run: () => confirmDelete([it.path]) });
    }
    showSheet(it.name, acts);
  }

  function openBookmarksModal() {
    const render = () => {
      const list = loadBookmarks();
      showModal(`
        <h3>Bookmark Folder</h3>
        <div class="modal-actions" style="margin:0 0 10px;justify-content:flex-start">
          <button class="chip-btn primary" id="bmAdd">+ Tambah /${esc(st.path)}</button>
        </div>
        <div class="hit-list" id="bmList"></div>
        <div class="modal-actions"><button class="chip-btn" id="mCancel">Tutup</button></div>`, (m) => {
        m.querySelector('#mCancel').onclick = closeOverlays;
        m.querySelector('#bmAdd').onclick = () => { addBookmark(st.path); render(); };
        const box = m.querySelector('#bmList');
        if (!list.length) {
          box.innerHTML = '<div class="hit-item"><small>Belum ada bookmark</small></div>';
          return;
        }
        for (const p of list) {
          const row = document.createElement('div');
          row.className = 'hit-item';
          row.style.cssText = 'display:flex;align-items:center;justify-content:space-between;gap:8px';
          const lbl = document.createElement('span');
          lbl.textContent = '/' + p;
          lbl.style.flex = '1';
          lbl.onclick = () => { closeOverlays(); openDir(p); };
          const del = document.createElement('button');
          del.className = 'chip-btn';
          del.textContent = 'Hapus';
          del.onclick = (e) => {
            e.stopPropagation();
            saveBookmarks(loadBookmarks().filter((x) => x !== p));
            render();
          };
          row.appendChild(lbl);
          row.appendChild(del);
          box.appendChild(row);
        }
      });
    };
    render();
  }

  function openSymlinkModal() {
    showModal(`
      <h3>Buat Symlink</h3>
      <div class="field"><label>Nama symlink (di /${esc(st.path)})</label><input id="slName" type="text" placeholder="link-saya"></div>
      <div class="field"><label>Target path</label><input id="slTarget" type="text" placeholder="/usr/bin/contoh"></div>
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Batal</button>
        <button class="chip-btn primary" id="mOk">Buat</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      m.querySelector('#slName').focus();
      m.querySelector('#mOk').onclick = async () => {
        try {
          await api('/api/v1/fs/symlink', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              parent: st.path,
              name: m.querySelector('#slName').value,
              target: m.querySelector('#slTarget').value
            })
          });
          closeOverlays();
          toast('Symlink dibuat');
          reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  async function openChecksumModal(it) {
    showModal(`<h3>Checksum: ${esc(it.name)}</h3><div id="ckBody" style="font-family:monospace;font-size:12px;word-break:break-all">Menghitung...</div><div class="modal-actions"><button class="chip-btn primary" id="mCancel">Tutup</button></div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
    });
    try {
      const d = await api('/api/v1/fs/checksum?p=' + encodeURIComponent(it.path));
      const box = $('ckBody');
      if (box) {
        box.innerHTML = `<b>Size:</b> ${fmtSize(d.size)}<br><br><b>MD5:</b><br>${esc(d.md5)}<br><br><b>SHA256:</b><br>${esc(d.sha256)}`;
      }
    } catch (e) { toast(e.message); closeOverlays(); }
  }

  async function openDirSizeModal(it) {
    showModal(`<h3>Ukuran Folder: ${esc(it.name)}</h3><div id="duBody" style="font-size:13px">Menghitung...</div><div class="modal-actions"><button class="chip-btn primary" id="mCancel">Tutup</button></div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
    });
    try {
      const d = await api('/api/v1/fs/du?p=' + encodeURIComponent(it.path));
      const box = $('duBody');
      if (box) {
        box.innerHTML = `<b>Total:</b> ${fmtSize(d.size)}<br><b>File:</b> ${d.files}<br><b>Subfolder:</b> ${d.dirs}`;
      }
    } catch (e) { toast(e.message); closeOverlays(); }
  }

  function openBatchRenameModal() {
    const names = Array.from(st.selected);
    showModal(`
      <h3>Batch Rename (${names.length} item)</h3>
      <div class="field"><label>Prefix (depan)</label><input id="brPre" type="text"></div>
      <div class="field"><label>Suffix (belakang)</label><input id="brSuf" type="text"></div>
      <div class="field"><label>Cari teks</label><input id="brFind" type="text"></div>
      <div class="field"><label>Ganti dengan</label><input id="brRep" type="text"></div>
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Batal</button>
        <button class="chip-btn primary" id="mOk">Terapkan</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      m.querySelector('#mOk').onclick = async () => {
        try {
          const d = await api('/api/v1/fs/batch-rename', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              dir: st.path,
              names,
              prefix: m.querySelector('#brPre').value,
              suffix: m.querySelector('#brSuf').value,
              find: m.querySelector('#brFind').value,
              replace: m.querySelector('#brRep').value
            })
          });
          closeOverlays();
          toast(`Berhasil: ${d.done}` + (d.errors && d.errors.length ? ` (gagal: ${d.errors.length})` : ''));
          reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  async function openSysInfoModal() {
    showModal(`<h3>Info Disk & RAM</h3><pre id="sysBody" style="font-size:11.5px;white-space:pre-wrap;overflow:auto;max-height:55vh;margin:0">Memuat...</pre><div class="modal-actions"><button class="chip-btn primary" id="mCancel">Tutup</button></div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
    });
    try {
      const d = await api('/api/v1/sys/info');
      const box = $('sysBody');
      if (box) {
        const total = d.mem_total_kb ? fmtSize(d.mem_total_kb * 1024) : '-';
        const avail = d.mem_avail_kb ? fmtSize(d.mem_avail_kb * 1024) : '-';
        box.textContent = `RAM Tersedia: ${avail} / ${total}\n\n${d.disk || '(df tidak tersedia)'}`;
      }
    } catch (e) { toast(e.message); closeOverlays(); }
  }

  function openTailModal(it) {
    showModal(`
      <h3>Tail: ${esc(it.name)}</h3>
      <pre id="tailOut" style="font-family:monospace;font-size:11px;white-space:pre-wrap;word-break:break-all;max-height:55vh;overflow:auto;background:var(--bg);padding:8px;border:1px solid var(--border);border-radius:6px;margin:0">Memuat...</pre>
      <div class="modal-actions" style="justify-content:space-between;align-items:center">
        <label style="font-size:12px;display:flex;align-items:center;gap:4px"><input type="checkbox" id="tailAuto" checked>Auto 2d</label>
        <button class="chip-btn primary" id="mCancel">Tutup</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      const out = m.querySelector('#tailOut');
      const auto = m.querySelector('#tailAuto');
      const refresh = async () => {
        try {
          const d = await api(`/api/v1/sys/tail?p=${encodeURIComponent(it.path)}&lines=100`);
          out.textContent = d.text || '';
          out.scrollTop = out.scrollHeight;
        } catch (e) {
          out.textContent = 'Error: ' + e.message;
          stopTail();
        }
      };
      refresh();
      tailTimer = setInterval(() => { if (auto.checked) refresh(); }, 2000);
    });
  }

  function openRunModal(it) {
    const runId = Date.now().toString(36) + Math.random().toString(36).slice(2, 6);
    let running = false;
    showModal(`
      <h3>Run: ${esc(it.name)}</h3>
      <div class="field"><label>Argumen (opsional)</label><input id="runArgs" type="text" placeholder="-v --status"></div>
      <pre id="runOut" style="font-family:monospace;font-size:11px;white-space:pre-wrap;word-break:break-all;max-height:46vh;overflow:auto;background:var(--bg);padding:8px;border:1px solid var(--border);border-radius:6px;margin:0 0 8px">(siap dijalankan)</pre>
      <div class="modal-actions">
        <button class="chip-btn" id="runKill" disabled>Stop / Kill</button>
        <button class="chip-btn primary" id="runGo">Jalankan</button>
        <button class="chip-btn" id="mCancel">Tutup</button>
      </div>`, (m) => {
      const out = m.querySelector('#runOut');
      const btnGo = m.querySelector('#runGo');
      const btnKill = m.querySelector('#runKill');
      m.querySelector('#mCancel').onclick = () => {
        if (running) fetch('/api/v1/exec/kill', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id: runId }) });
        closeOverlays();
      };
      btnKill.onclick = async () => {
        await fetch('/api/v1/exec/kill', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id: runId }) });
        toast('Sinyal kill dikirim');
      };
      btnGo.onclick = async () => {
        running = true;
        btnGo.disabled = true;
        btnKill.disabled = false;
        out.textContent = 'Menjalankan...';
        try {
          const res = await fetch('/api/v1/exec/run', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ id: runId, path: it.path, args: m.querySelector('#runArgs').value })
          });
          const d = await res.json();
          out.textContent = (d.output || '') + (d.error ? '\n[ERR] ' + d.error : '');
        } catch (e) {
          out.textContent = 'Error: ' + e.message;
        } finally {
          running = false;
          btnGo.disabled = false;
          btnKill.disabled = true;
        }
      };
    });
  }

  async function openDiffModal(it, backupName) {
    showModal(`
      <h3>Diff: ${esc(it.name)}</h3>
      <p style="font-size:11px;color:var(--muted);margin:0 0 8px">Backup: ${esc(backupName)}<br><span id="diffStat">Membandingkan...</span></p>
      <div class="diff-list" id="diffBody"></div>
      <div class="modal-actions">
        <button class="chip-btn" id="diffBack">Kembali</button>
        <button class="chip-btn primary" id="mCancel">Tutup</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      m.querySelector('#diffBack').onclick = () => openBackupsModal(it);
    });
    try {
      const d = await api(`/api/v1/editor/diff?p=${encodeURIComponent(it.path)}&backup=${encodeURIComponent(backupName)}`);
      const stat = $('diffStat');
      const body = $('diffBody');
      if (!stat || !body) return;
      stat.textContent = `+${d.added || 0} ditambahkan | -${d.removed || 0} dihapus`;
      if (!d.lines || !d.lines.length) {
        body.innerHTML = '<div class="diff-line">File kosong</div>';
        return;
      }
      if (d.added === 0 && d.removed === 0) {
        body.innerHTML = '<div class="diff-line" style="color:var(--muted)">Tidak ada perbedaan dengan file aktif.</div>';
        return;
      }
      const frag = document.createDocumentFragment();
      for (const ln of d.lines) {
        const div = document.createElement('div');
        div.className = 'diff-line' + (ln.type === 'add' ? ' diff-add' : ln.type === 'del' ? ' diff-del' : '');
        const pfx = ln.type === 'add' ? '+ ' : ln.type === 'del' ? '- ' : '  ';
        div.textContent = pfx + ln.text;
        frag.appendChild(div);
      }
      body.appendChild(frag);
    } catch (e) {
      toast(e.message);
      openBackupsModal(it);
    }
  }

  async function openBackupsModal(it) {
    showModal(`
      <h3>Backup: ${esc(it.name)}</h3>
      <div class="modal-actions" style="margin:0 0 8px;justify-content:flex-start">
        <button class="chip-btn primary" id="bkNew">+ Buat Backup Sekarang</button>
      </div>
      <div class="hit-list" id="bkList"><div class="hit-item">Memuat...</div></div>
      <div class="modal-actions"><button class="chip-btn" id="mCancel">Tutup</button></div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      const loadList = async () => {
        const box = m.querySelector('#bkList');
        try {
          const d = await api('/api/v1/editor/backups?p=' + encodeURIComponent(it.path));
          box.innerHTML = '';
          if (!d.backups || !d.backups.length) {
            box.innerHTML = '<div class="hit-item"><small>Belum ada file .bak untuk file ini</small></div>';
            return;
          }
          for (const b of d.backups) {
            const row = document.createElement('div');
            row.className = 'hit-item';
            row.style.cssText = 'display:flex;align-items:center;justify-content:space-between;gap:6px';
            const lbl = document.createElement('small');
            lbl.textContent = b;
            lbl.style.flex = '1';
            const btnWrap = document.createElement('div');
            btnWrap.style.cssText = 'display:flex;gap:4px;flex:0 0 auto';
            const df = document.createElement('button');
            df.className = 'chip-btn';
            df.textContent = 'Diff';
            df.onclick = () => openDiffModal(it, b);
            const rs = document.createElement('button');
            rs.className = 'chip-btn primary';
            rs.textContent = 'Restore';
            rs.onclick = async () => {
              if (!confirm('Timpa isi file dengan ' + b + '?')) return;
              try {
                await api('/api/v1/editor/restore', {
                  method: 'POST',
                  headers: { 'Content-Type': 'application/json' },
                  body: JSON.stringify({ path: it.path, backup: b })
                });
                closeOverlays();
                toast('Berhasil direstore');
                reloadDir();
              } catch (e) { toast(e.message); }
            };
            btnWrap.appendChild(df);
            btnWrap.appendChild(rs);
            row.appendChild(lbl);
            row.appendChild(btnWrap);
            box.appendChild(row);
          }
        } catch (e) { toast(e.message); }
      };
      m.querySelector('#bkNew').onclick = async () => {
        try {
          await api('/api/v1/editor/backup', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ path: it.path })
          });
          toast('Backup dibuat');
          loadList();
          reloadDir();
        } catch (e) { toast(e.message); }
      };
      loadList();
    });
  }

  function openGrepModal() {
    showModal(`
      <h3>Grep Isi File</h3>
      <div class="field"><label>Cari teks di /${esc(st.path)}</label><input id="grQ" type="search" placeholder="teks yang dicari..."></div>
      <div class="field-check"><input type="checkbox" id="grCase"><label for="grCase">Cocokkan huruf besar/kecil</label></div>
      <div class="modal-actions" style="margin-top:0;margin-bottom:8px">
        <button class="chip-btn primary" id="grGo">Cari</button>
      </div>
      <div class="hit-list" id="grRes"></div>
      <div class="modal-actions"><button class="chip-btn" id="mCancel">Tutup</button></div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      const run = async () => {
        const q = m.querySelector('#grQ').value.trim();
        if (!q) return;
        const box = m.querySelector('#grRes');
        box.innerHTML = '<div class="hit-item">Mencari...</div>';
        try {
          const cs = m.querySelector('#grCase').checked ? '1' : '0';
          const d = await api(`/api/v1/search/grep?p=${encodeURIComponent(st.path)}&q=${encodeURIComponent(q)}&case=${cs}&limit=80`);
          box.innerHTML = '';
          if (!d.hits.length) {
            box.innerHTML = '<div class="hit-item">Tidak ada hasil</div>';
            return;
          }
          for (const h of d.hits) {
            const el = document.createElement('div');
            el.className = 'hit-item';
            el.innerHTML = `<b>${esc(h.name)}:${h.line}</b><small>${esc(h.preview)}</small>`;
            el.onclick = () => {
              closeOverlays();
              window.FMEditor.open(h.path);
            };
            box.appendChild(el);
          }
        } catch (e) { toast(e.message); }
      };
      m.querySelector('#grGo').onclick = run;
      m.querySelector('#grQ').addEventListener('keydown', (e) => { if (e.key === 'Enter') run(); });
      m.querySelector('#grQ').focus();
    });
  }

  function openSortSheet() {
    const opts = [
      ['name', 'asc', 'Nama (A-Z)'],
      ['name', 'desc', 'Nama (Z-A)'],
      ['size', 'desc', 'Ukuran (Terbesar)'],
      ['size', 'asc', 'Ukuran (Terkecil)'],
      ['mtime', 'desc', 'Tanggal (Terbaru)'],
      ['mtime', 'asc', 'Tanggal (Terlama)'],
      ['perms', 'asc', 'Perms (0000-0777)'],
      ['owner', 'asc', 'Owner']
    ];
    showSheet('Urutkan daftar', opts.map(([s, d, lbl]) => ({
      label: (st.sort === s && st.dir === d ? '✓ ' : '') + lbl,
      run: () => {
        st.sort = s;
        st.dir = d;
        $('sortLabel').textContent = s.charAt(0).toUpperCase() + s.slice(1);
        reloadDir();
      }
    })));
  }

  async function selectAll() {
    try {
      const qs = new URLSearchParams({ p: st.path, q: st.filter });
      const data = await api('/api/v1/fs/names?' + qs.toString());
      st.selected = new Set(data.names || []);
      updateSelUI();
      toast(`Dipilih: ${st.selected.size} item`);
    } catch (e) { toast(e.message); }
  }

  async function invertSelection() {
    try {
      const qs = new URLSearchParams({ p: st.path, q: st.filter });
      const data = await api('/api/v1/fs/names?' + qs.toString());
      const next = new Set();
      for (const n of (data.names || [])) {
        if (!st.selected.has(n)) next.add(n);
      }
      st.selected = next;
      updateSelUI();
    } catch (e) { toast(e.message); }
  }

  function selectedPaths() {
    return Array.from(st.selected).map((n) => joinRel(st.path, n));
  }

  async function confirmDelete(paths) {
    if (!paths.length) return;
    if (!confirm(`Hapus ${paths.length} item secara permanen?`)) return;
    try {
      const data = await api('/api/v1/fs/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ paths })
      });
      toast(`Terhapus: ${data.deleted}` + (data.errors && data.errors.length ? ` (gagal: ${data.errors.length})` : ''));
      await reloadDir();
    } catch (e) { toast(e.message); }
  }

  function openNewItemModal() {
    showModal(`
      <h3>Buat Item Baru</h3>
      <div class="field"><label>Tipe</label>
        <select id="niKind"><option value="file">File</option><option value="dir">Folder</option></select>
      </div>
      <div class="field"><label>Nama</label><input id="niName" type="text" placeholder="contoh.conf"></div>
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Batal</button>
        <button class="chip-btn primary" id="mOk">Buat</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      m.querySelector('#niName').focus();
      m.querySelector('#mOk').onclick = async () => {
        try {
          await api('/api/v1/fs/create', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              parent: st.path,
              kind: m.querySelector('#niKind').value,
              name: m.querySelector('#niName').value
            })
          });
          closeOverlays();
          toast('Berhasil dibuat');
          reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  function openRenameModal(it) {
    showModal(`
      <h3>Rename</h3>
      <div class="field"><label>Nama baru</label><input id="rnName" type="text" value="${esc(it.name)}"></div>
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Batal</button>
        <button class="chip-btn primary" id="mOk">Simpan</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      const inp = m.querySelector('#rnName');
      inp.focus();
      inp.select();
      m.querySelector('#mOk').onclick = async () => {
        try {
          await api('/api/v1/fs/rename', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ path: it.path, new_name: inp.value })
          });
          closeOverlays();
          toast('Nama diubah');
          reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  function openCopyMoveModal(sources) {
    let dest = st.path;
    showModal(`
      <h3>Copy / Move (${sources.length} item)</h3>
      <div class="field"><label>Tujuan saat ini</label><input id="cmDest" type="text" value="/${esc(dest)}"></div>
      <div class="dir-picker" id="cmPicker"></div>
      <div class="field-check" style="margin-top:8px"><input type="checkbox" id="cmMove"><label for="cmMove">Pindahkan (Move), bukan salin</label></div>
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Batal</button>
        <button class="chip-btn primary" id="mOk">Proses</button>
      </div>`, (m) => {
      const inp = m.querySelector('#cmDest');
      const picker = m.querySelector('#cmPicker');
      async function loadDirs(rel) {
        try {
          const data = await api('/api/v1/fs/dirs?p=' + encodeURIComponent(rel));
          dest = data.path;
          inp.value = '/' + dest;
          picker.innerHTML = '';
          if (data.parent !== null && data.parent !== undefined) {
            const up = document.createElement('div');
            up.className = 'dir-opt';
            up.textContent = '.. (naik satu tingkat)';
            up.onclick = () => loadDirs(data.parent);
            picker.appendChild(up);
          }
          for (const d of data.dirs) {
            const row = document.createElement('div');
            row.className = 'dir-opt';
            row.textContent = '📁 ' + d.name;
            row.onclick = () => loadDirs(d.path);
            picker.appendChild(row);
          }
        } catch (e) { toast(e.message); }
      }
      loadDirs(dest);
      m.querySelector('#mCancel').onclick = closeOverlays;
      m.querySelector('#mOk').onclick = async () => {
        const cleanDest = inp.value.replace(/^\/+/, '');
        try {
          const data = await api('/api/v1/fs/copy', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              sources,
              dest: cleanDest,
              move: m.querySelector('#cmMove').checked
            })
          });
          closeOverlays();
          toast(`Selesai: ${data.done}` + (data.errors && data.errors.length ? ` (gagal: ${data.errors.length})` : ''));
          reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  function openPackModal(format) {
    const items = selectedPaths();
    if (!items.length) return;
    const ext = format === 'zip' ? '.zip' : (format === 'targz' ? '.tar.gz' : '.tar');
    showModal(`
      <h3>Buat Arsip (${format.toUpperCase()})</h3>
      <div class="field"><label>Nama file output</label><input id="arName" type="text" value="archive${ext}"></div>
      ${format !== 'zip' ? `<div class="field-check"><input type="checkbox" id="arGz" ${format === 'targz' ? 'checked' : ''}><label for="arGz">Kompres gzip (.tar.gz)</label></div>` : ''}
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Batal</button>
        <button class="chip-btn primary" id="mOk">Buat</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      m.querySelector('#mOk').onclick = async () => {
        let fmt = format;
        const gz = m.querySelector('#arGz');
        if (gz) fmt = gz.checked ? 'targz' : 'tar';
        try {
          const data = await api('/api/v1/archive/pack', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              dir: st.path,
              items,
              name: m.querySelector('#arName').value,
              format: fmt
            })
          });
          closeOverlays();
          toast(`Arsip dibuat: ${fmtSize(data.size)}`);
          reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  function permGridHTML(prefix, octal) {
    const v = parseInt(octal || '0644', 8);
    const roles = [['Owner', 6], ['Group', 3], ['Other', 0]];
    let html = '<div class="perm-grid"><div></div><div>R</div><div>W</div><div>X</div>';
    for (const [label, shift] of roles) {
      html += `<div>${label}</div>`;
      for (const bit of [4, 2, 1]) {
        const chk = ((v >> shift) & bit) ? 'checked' : '';
        html += `<label><input type="checkbox" class="${prefix}-bit" data-val="${bit << shift}" ${chk}></label>`;
      }
    }
    return html + '</div>';
  }

  function bindPermGrid(m, prefix, inputId) {
    const inp = m.querySelector('#' + inputId);
    const cbs = m.querySelectorAll('.' + prefix + '-bit');
    cbs.forEach((cb) => cb.addEventListener('change', () => {
      let val = 0;
      cbs.forEach((x) => { if (x.checked) val |= Number(x.dataset.val); });
      inp.value = '0' + val.toString(8).padStart(3, '0');
    }));
    inp.addEventListener('input', () => {
      const val = parseInt(inp.value, 8);
      if (isNaN(val)) return;
      cbs.forEach((x) => { x.checked = (val & Number(x.dataset.val)) !== 0; });
    });
  }

  function openChmodModal(it) {
    showModal(`
      <h3>Chmod: ${esc(it.name)}</h3>
      <div class="field"><label>Mode oktal</label><input id="chMode" type="text" value="${esc(it.perms)}"></div>
      ${permGridHTML('ch', it.perms)}
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Batal</button>
        <button class="chip-btn primary" id="mOk">Terapkan</button>
      </div>`, (m) => {
      bindPermGrid(m, 'ch', 'chMode');
      m.querySelector('#mCancel').onclick = closeOverlays;
      m.querySelector('#mOk').onclick = async () => {
        try {
          await api('/api/v1/perms/chmod', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ path: it.path, mode: m.querySelector('#chMode').value })
          });
          closeOverlays();
          toast('Izin diubah');
          reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  function openRChmodModal(it) {
    showModal(`
      <h3>Recursive chmod</h3>
      <p style="font-size:12px;color:var(--muted);margin:0 0 8px">Target: <b>${esc(it.path)}</b></p>
      <div class="field"><label>Mode Folder (oktal)</label><input id="rcDir" type="text" value="0755"></div>
      <div class="field"><label>Mode File (oktal)</label><input id="rcFile" type="text" value="0644"></div>
      <div class="field"><label>Ketik ulang nama target: <b>${esc(it.name)}</b></label><input id="rcConf" type="text" placeholder="${esc(it.name)}"></div>
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Batal</button>
        <button class="chip-btn primary" id="mOk">Terapkan</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      m.querySelector('#mOk').onclick = async () => {
        try {
          const data = await api('/api/v1/perms/rchmod', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              path: it.path,
              dir_mode: m.querySelector('#rcDir').value,
              file_mode: m.querySelector('#rcFile').value,
              confirm_name: m.querySelector('#rcConf').value
            })
          });
          closeOverlays();
          toast(`Diperbarui: ${data.updated} item`);
          reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  function openUploadModal() {
    showModal(`
      <h3>Upload ke /${esc(st.path)}</h3>
      <div class="field"><label>Pilih file (chunked)</label><input id="upFiles" type="file" multiple></div>
      <div class="field"><label>Atau pilih folder</label><input id="upFolder" type="file" webkitdirectory directory multiple></div>
      <div class="progress"><div id="upBar"></div></div>
      <div id="upStat" style="font-size:12px;color:var(--muted);margin-bottom:8px"></div>
      <div style="display:flex;gap:6px;margin-bottom:12px">
        <button class="chip-btn primary" id="upStart" style="flex:1;justify-content:center">Upload File</button>
        <button class="chip-btn primary" id="upFolderStart" style="flex:1;justify-content:center">Upload Folder</button>
      </div>
      <hr style="border:0;border-top:1px solid var(--border);margin:8px 0">
      <div class="field"><label>Atau unduh dari URL (HTTP/HTTPS)</label><input id="upUrl" type="text" placeholder="https://contoh.com/file.bin"></div>
      <div class="field"><label>Nama simpan (opsional)</label><input id="upUrlName" type="text"></div>
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Tutup</button>
        <button class="chip-btn primary" id="upUrlGo">Ambil URL</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      const bar = m.querySelector('#upBar');
      const stat = m.querySelector('#upStat');
      const uploadList = async (files, isFolder) => {
        if (!files.length) return toast(isFolder ? 'Pilih folder dulu' : 'Pilih file dulu');
        const chunkSize = st.settings.chunk_size || 2000000;
        try {
          for (const f of files) {
            let relDir = '';
            if (isFolder && f.webkitRelativePath) {
              const idx = f.webkitRelativePath.lastIndexOf('/');
              if (idx > 0) relDir = f.webkitRelativePath.slice(0, idx);
            }
            const label = relDir ? `${relDir}/${f.name}` : f.name;
            const total = Math.max(1, Math.ceil(f.size / chunkSize));
            const uid = Date.now().toString(36) + Math.random().toString(36).slice(2, 8);
            for (let i = 0; i < total; i++) {
              const start = i * chunkSize;
              const blob = f.slice(start, Math.min(f.size, start + chunkSize));
              const fd = new FormData();
              fd.append('p', st.path);
              if (relDir) fd.append('rel_dir', relDir);
              fd.append('name', f.name);
              fd.append('upload_id', uid);
              fd.append('index', String(i));
              fd.append('total', String(total));
              fd.append('chunk', blob, f.name);
              const res = await fetch('/api/v1/upload/chunk', { method: 'POST', body: fd });
              const data = await res.json();
              if (!res.ok || !data.ok) throw new Error(data.error || 'Upload gagal');
              const pct = Math.round(((i + 1) / total) * 100);
              bar.style.width = pct + '%';
              stat.textContent = `${label}: ${pct}% (${i + 1}/${total})`;
            }
          }
          toast('Upload selesai');
          closeOverlays();
          reloadDir();
        } catch (e) { toast(e.message); }
      };
      m.querySelector('#upStart').onclick = () => uploadList(m.querySelector('#upFiles').files, false);
      m.querySelector('#upFolderStart').onclick = () => uploadList(m.querySelector('#upFolder').files, true);
      m.querySelector('#upUrlGo').onclick = async () => {
        try {
          await api('/api/v1/upload/url', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              dir: st.path,
              url: m.querySelector('#upUrl').value,
              name: m.querySelector('#upUrlName').value
            })
          });
          toast('Download dari URL selesai');
          closeOverlays();
          reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  function openSearchModal() {
    showModal(`
      <h3>Search Rekursif</h3>
      <div class="field"><label>Kata kunci di /${esc(st.path)}</label><input id="srQ" type="search" placeholder="cari nama file/folder..."></div>
      <div class="modal-actions" style="margin-top:0;margin-bottom:8px">
        <button class="chip-btn primary" id="srGo">Cari</button>
      </div>
      <div class="hit-list" id="srRes"></div>
      <div class="modal-actions"><button class="chip-btn" id="mCancel">Tutup</button></div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      const run = async () => {
        const q = m.querySelector('#srQ').value.trim();
        if (!q) return;
        const box = m.querySelector('#srRes');
        box.innerHTML = '<div class="hit-item">Mencari...</div>';
        try {
          const data = await api(`/api/v1/search?p=${encodeURIComponent(st.path)}&q=${encodeURIComponent(q)}&limit=100`);
          box.innerHTML = '';
          if (!data.hits.length) {
            box.innerHTML = '<div class="hit-item">Tidak ada hasil</div>';
            return;
          }
          for (const h of data.hits) {
            const el = document.createElement('div');
            el.className = 'hit-item';
            el.innerHTML = `<b>${h.is_dir ? '📁 ' : ''}${esc(h.name)}</b><small>/${esc(h.path)}</small>`;
            el.onclick = () => {
              closeOverlays();
              if (h.is_dir) openDir(h.path);
              else openDir(h.dir);
            };
            box.appendChild(el);
          }
          if (data.truncated) {
            const note = document.createElement('div');
            note.className = 'hit-item';
            note.innerHTML = '<small>Hasil dibatasi 100 item pertama.</small>';
            box.appendChild(note);
          }
        } catch (e) { toast(e.message); }
      };
      m.querySelector('#srGo').onclick = run;
      m.querySelector('#srQ').addEventListener('keydown', (e) => { if (e.key === 'Enter') run(); });
      m.querySelector('#srQ').focus();
    });
  }

  async function openFileViewer(it) {
    try {
      const meta = await api('/api/v1/view/meta?p=' + encodeURIComponent(it.path));
      const rawUrl = '/api/v1/raw?p=' + encodeURIComponent(it.path);
      const dlUrl = '/api/v1/dl?p=' + encodeURIComponent(it.path);
      if (meta.kind === 'image') {
        showModal(`
          <h3>${esc(it.name)}</h3>
          <div class="viewer-box"><img id="vwImg" src="${rawUrl}" alt=""></div>
          <p style="font-size:12px;color:var(--muted);margin:6px 0">${fmtSize(meta.size)} • ketuk gambar untuk zoom</p>
          <div class="modal-actions">
            <a class="chip-btn" href="${dlUrl}">Download</a>
            <button class="chip-btn primary" id="mCancel">Tutup</button>
          </div>`, (m) => {
          m.querySelector('#vwImg').onclick = (e) => e.target.classList.toggle('zoomed');
          m.querySelector('#mCancel').onclick = closeOverlays;
        });
        return;
      }
      if (meta.kind === 'video' || meta.kind === 'audio') {
        const tag = meta.kind === 'video'
          ? `<video controls playsinline src="${rawUrl}"></video>`
          : `<audio controls src="${rawUrl}"></audio>`;
        showModal(`
          <h3>${esc(it.name)}</h3>
          <div class="viewer-box">${tag}</div>
          <div class="modal-actions">
            <a class="chip-btn" href="${dlUrl}">Download</a>
            <button class="chip-btn primary" id="mCancel">Tutup</button>
          </div>`, (m) => { m.querySelector('#mCancel').onclick = closeOverlays; });
        return;
      }
      if (meta.kind === 'archive') {
        const entries = meta.entries || [];
        const list = entries.map((e, i) => `
          <label class="arc-item">
            <input type="checkbox" class="arc-cb" data-idx="${i}" data-name="${esc(e.name)}" data-dir="${e.is_dir ? '1' : '0'}">
            <span>${e.is_dir ? '[D]' : '[F]'} ${esc(e.name)} <small style="color:var(--muted)">(${fmtSize(e.size)})</small></span>
          </label>`).join('');
        showModal(`
          <h3>${esc(it.name)}</h3>
          <div style="display:flex;gap:6px;margin-bottom:8px;align-items:center">
            <button type="button" class="chip-btn" id="arcAll">Pilih semua</button>
            <button type="button" class="chip-btn" id="arcNone">Reset</button>
            <span id="arcCount" style="font-size:11px;color:var(--muted);margin-left:auto">0 dipilih (semua)</span>
          </div>
          <div class="arc-list">${list || '<div>Kosong atau tidak terbaca</div>'}</div>
          <div class="modal-actions" style="flex-wrap:wrap">
            <button class="chip-btn" id="unHere">Ekstrak di sini</button>
            <button class="chip-btn primary" id="unDir">Ke subfolder</button>
            <button class="chip-btn" id="mCancel">Tutup</button>
          </div>`, (m) => {
          m.querySelector('#mCancel').onclick = closeOverlays;
          const cbs = Array.from(m.querySelectorAll('.arc-cb'));
          const updateCount = () => {
            const n = cbs.filter((c) => c.checked).length;
            m.querySelector('#arcCount').textContent = n ? `${n} dipilih` : '0 dipilih (semua)';
          };
          cbs.forEach((cb) => cb.addEventListener('change', () => {
            if (cb.dataset.dir === '1') {
              const prefix = cb.dataset.name.replace(/\/+$/, '') + '/';
              cbs.forEach((other) => {
                if (other !== cb && other.dataset.name.startsWith(prefix)) {
                  other.checked = cb.checked;
                }
              });
            }
            updateCount();
          }));
          m.querySelector('#arcAll').onclick = () => { cbs.forEach((c) => { c.checked = true; }); updateCount(); };
          m.querySelector('#arcNone').onclick = () => { cbs.forEach((c) => { c.checked = false; }); updateCount(); };

          const goUnpack = async (toFolder) => {
            const selected = cbs.filter((c) => c.checked).map((c) => c.dataset.name);
            try {
              const d = await api('/api/v1/archive/unpack', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ path: it.path, to_folder: toFolder, selected })
              });
              closeOverlays();
              toast(`Diekstrak: ${d.extracted} file`);
              reloadDir();
            } catch (e) { toast(e.message); }
          };
          m.querySelector('#unHere').onclick = () => goUnpack(false);
          m.querySelector('#unDir').onclick = () => goUnpack(true);
        });
        return;
      }
      if (meta.kind === 'pdf') {
        window.open(rawUrl, '_blank');
        return;
      }
      window.FMEditor.open(it.path);
    } catch (e) { toast(e.message); }
  }

  function openSettingsModal() {
    const s = st.settings;
    showModal(`
      <h3>Settings</h3>
      <p style="font-size:11px;color:var(--muted);margin:0 0 8px">File: ${esc(st.configPath)}</p>
      <div class="field-check"><input type="checkbox" id="stHidden" ${s.show_hidden ? 'checked' : ''}><label for="stHidden">Tampilkan hidden file (dotfile)</label></div>
      <div class="field-check"><input type="checkbox" id="stCols" ${s.hide_cols ? 'checked' : ''}><label for="stCols">Sembunyikan kolom Perms & Owner</label></div>
      <div class="field-check"><input type="checkbox" id="stErr" ${s.error_reporting ? 'checked' : ''}><label for="stErr">Error reporting</label></div>
      <div class="field-check"><input type="checkbox" id="stWebPrev" ${s.enable_web_preview ? 'checked' : ''}><label for="stWebPrev">Aktifkan "Buka sebagai Web" (HTML/PHP)</label></div>
      <div class="field"><label>PHP binary (kosong = auto-cari php-cgi/php)</label><input id="stPhpBin" type="text" value="${esc(s.php_bin || '')}" placeholder="php-cgi"></div>
      <div class="field"><label>Tema</label>
        <select id="stTheme">
          <option value="dark" ${s.theme === 'dark' ? 'selected' : ''}>Dark</option>
          <option value="light" ${s.theme === 'light' ? 'selected' : ''}>Light</option>
        </select>
      </div>
      <div class="field"><label>Default chmod</label><input id="stChmod" type="text" value="${esc(s.default_chmod)}"></div>
      <div class="field"><label>Root path</label><input id="stRoot" type="text" value="${esc(s.root_path || '/')}"></div>
      <div class="field"><label>Chunk size (bytes)</label><input id="stChunk" type="number" value="${esc(s.chunk_size)}"></div>
      <div class="modal-actions">
        <button class="chip-btn" id="mCancel">Batal</button>
        <button class="chip-btn primary" id="mOk">Simpan</button>
      </div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
      m.querySelector('#mOk').onclick = async () => {
        const next = Object.assign({}, st.settings, {
          show_hidden: m.querySelector('#stHidden').checked,
          hide_cols: m.querySelector('#stCols').checked,
          error_reporting: m.querySelector('#stErr').checked,
          enable_web_preview: m.querySelector('#stWebPrev').checked,
          php_bin: m.querySelector('#stPhpBin').value.trim(),
          theme: m.querySelector('#stTheme').value,
          default_chmod: m.querySelector('#stChmod').value,
          root_path: m.querySelector('#stRoot').value || '/',
          chunk_size: Number(m.querySelector('#stChunk').value) || 2000000
        });
        try {
          const data = await api('/api/v1/settings', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(next)
          });
          const rootChanged = (st.settings.root_path || '/') !== (data.settings.root_path || '/');
          st.settings = data.settings;
          document.documentElement.dataset.theme = st.settings.theme;
          closeOverlays();
          toast('Settings tersimpan');
          if (rootChanged) openDir('');
          else reloadDir();
        } catch (e) { toast(e.message); }
      };
    });
  }

  function openHelpModal() {
    showModal(`
      <h3>fileman-openwrt</h3>
      <p style="font-size:13px;color:var(--muted)">
        Manajer file ringan OpenWrt berbasis Go murni (mobile-only, tanpa login).<br><br>
        • Config: <code>${esc(st.configPath)}</code><br>
        • Scroll ke bawah untuk memuat batch berikutnya otomatis.<br>
        • Ketuk angka izin (<code>0755</code>/<code>0644</code>) untuk ubah <code>chmod</code> cepat.<br>
        • Gunakan tombol <code>≡</code> di tiap baris untuk aksi file/folder.<br>
        • Restart layanan: <code>/etc/init.d/fileman-openwrt restart</code>
      </p>
      <div class="modal-actions"><button class="chip-btn primary" id="mCancel">Tutup</button></div>`, (m) => {
      m.querySelector('#mCancel').onclick = closeOverlays;
    });
  }

  async function init() {
    window.FM = {
      toast,
      pushEditorState: () => {
        history.pushState({ path: st.path, overlay: 'editor' }, '', '#/' + st.path);
      }
    };
    window.FMEditor.init(() => reloadDir());

    try {
      const [cfgRes, modRes] = await Promise.all([
        api('/api/v1/settings'),
        api('/api/v1/modules')
      ]);
      st.settings = cfgRes.settings || st.settings;
      st.configPath = cfgRes.config_path || st.configPath;
      st.modules = modRes.modules || [];
      document.documentElement.dataset.theme = st.settings.theme || 'dark';
    } catch (_) {}

    $('backdrop').onclick = closeOverlays;
    $('btnCopyPath').onclick = copyCurrentPath;
    $('btnGlobalMenu').onclick = openGlobalSheet;
    $('btnSort').onclick = openSortSheet;
    $('btnSelectAll').onclick = selectAll;
    $('btnUnselectAll').onclick = () => { st.selected.clear(); updateSelUI(); };
    $('btnInvert').onclick = invertSelection;
    $('btnBulkDel').onclick = () => confirmDelete(selectedPaths());
    $('btnBulkZip').onclick = () => openPackModal('zip');
    $('btnBulkTar').onclick = () => openPackModal('tar');
    $('btnBulkCopy').onclick = () => openCopyMoveModal(selectedPaths());

    $('filterInput').addEventListener('input', (e) => {
      clearTimeout(filterTimer);
      filterTimer = setTimeout(() => {
        st.filter = e.target.value.trim();
        reloadDir();
      }, 220);
    });

    const io = new IntersectionObserver((entries) => {
      if (entries.some((en) => en.isIntersecting) && st.hasMore && !st.loading) {
        loadMore(false);
      }
    }, { rootMargin: '240px 0px' });
    io.observe($('sentinel'));

    window.addEventListener('scroll', () => {
      if (!st.hasMore || st.loading) return;
      const near = window.innerHeight + window.scrollY >= document.body.offsetHeight - 300;
      if (near) loadMore(false);
    }, { passive: true });

    const onNavBack = () => {
      if (!$('editorOverlay').hidden) {
        window.FMEditor.close(true);
        return;
      }
      if (!$('backdrop').hidden) {
        closeOverlays();
        return;
      }
      const hp = decodeURIComponent((location.hash || '').replace(/^#\/?/, ''));
      if (hp !== st.path) openDir(hp, true);
    };
    window.addEventListener('popstate', onNavBack);

    const hashPath = decodeURIComponent((location.hash || '').replace(/^#\/?/, ''));
    st.navStack = [hashPath];
    history.replaceState({ path: hashPath }, '', '#/' + hashPath);
    await openDir(hashPath, true);
  }

  init();
})();
