(function () {
  const PAGE_LINES = 500;
  const WRAP_KEY = 'fm_editor_wrap';
  let state = { path: '', from: 1, to: 0, total: 0, eol: 'LF', dirty: false };
  let onSavedCb = null;

  const $ = (id) => document.getElementById(id);

  function applyWrap(enabled) {
    $('edWrap').checked = !!enabled;
    $('edText').classList.toggle('wrap', !!enabled);
  }

  function init(onSaved) {
    onSavedCb = onSaved;
    applyWrap(localStorage.getItem(WRAP_KEY) === '1');
    $('edWrap').addEventListener('change', (e) => {
      const on = e.target.checked;
      localStorage.setItem(WRAP_KEY, on ? '1' : '0');
      applyWrap(on);
    });
    $('edBack').addEventListener('click', () => close(false));
    $('edBackup').addEventListener('click', doBackup);
    $('edSave').addEventListener('click', doSave);
    $('edFindToggle').addEventListener('click', () => {
      $('edFindBar').hidden = !$('edFindBar').hidden;
      if (!$('edFindBar').hidden) $('edFindQ').focus();
      else $('edHits').hidden = true;
    });
    $('edFindGo').addEventListener('click', doFind);
    $('edFindQ').addEventListener('keydown', (e) => {
      if (e.key === 'Enter') doFind();
    });
    $('edText').addEventListener('input', () => { state.dirty = true; updateMeta(); });
    $('edPrev').addEventListener('click', () => {
      if (state.dirty && !confirm('Perubahan belum disimpan. Lanjut?')) return;
      loadRange(Math.max(1, state.from - PAGE_LINES));
    });
    $('edNext').addEventListener('click', () => {
      if (state.dirty && !confirm('Perubahan belum disimpan. Lanjut?')) return;
      loadRange(state.to + 1);
    });
  }

  async function open(filePath) {
    state = { path: filePath, from: 1, to: 0, total: 0, eol: 'LF', dirty: false };
    $('edHits').hidden = true;
    $('edHits').innerHTML = '';
    $('edFindBar').hidden = true;
    const ok = await loadRange(1);
    if (ok) {
      $('editorOverlay').hidden = false;
      if (window.FM && window.FM.pushEditorState) window.FM.pushEditorState();
      const qp = new URLSearchParams(location.search).get('find');
      if (qp) {
        $('edFindBar').hidden = false;
        $('edFindQ').value = qp;
        doFind();
      }
    }
  }

  async function loadRange(from) {
    const u = `/api/v1/editor/read?p=${encodeURIComponent(state.path)}&from=${from}&lines=${PAGE_LINES}`;
    const res = await fetch(u);
    const data = await res.json();
    if (!res.ok) {
      window.FM.toast(data.error || 'Gagal membuka file');
      return false;
    }
    if (data.is_binary) {
      window.FM.toast('File biner tidak bisa diedit sebagai teks');
      return false;
    }
    state.from = data.from;
    state.to = data.to;
    state.total = data.total_lines;
    state.eol = data.eol || 'LF';
    state.dirty = false;
    $('edText').value = data.text || '';
    $('edText').scrollTop = 0;
    const paged = state.total > PAGE_LINES;
    $('edPager').hidden = !paged;
    $('edPrev').disabled = state.from <= 1;
    $('edNext').disabled = state.to >= state.total;
    $('edRange').textContent = `Baris ${state.from}-${Math.max(state.from, state.to)} / ${state.total}`;
    updateMeta();
    return true;
  }

  function updateMeta() {
    const d = state.dirty ? ' • belum disimpan' : '';
    $('edMeta').textContent = `${state.path} | ${state.total} baris | ${state.eol}${d}`;
  }

  async function doSave() {
    const isPaged = state.total > PAGE_LINES;
    const payload = {
      path: state.path,
      mode: isPaged ? 'range' : 'full',
      text: $('edText').value,
      from: state.from,
      to: state.to,
      eol: state.eol
    };
    const res = await fetch('/api/v1/editor/save', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    const data = await res.json();
    if (!res.ok || !data.ok) {
      window.FM.toast(data.error || 'Gagal menyimpan');
      return;
    }
    state.dirty = false;
    window.FM.toast('Tersimpan');
    await loadRange(state.from);
    if (onSavedCb) onSavedCb();
  }

  async function doBackup() {
    const res = await fetch('/api/v1/editor/backup', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path: state.path })
    });
    const data = await res.json();
    if (!res.ok || !data.ok) {
      window.FM.toast(data.error || 'Backup gagal');
      return;
    }
    window.FM.toast('Backup dibuat: ' + data.backup);
    if (onSavedCb) onSavedCb();
  }

  async function doFind() {
    const q = $('edFindQ').value;
    if (!q) return;
    const u = `/api/v1/editor/search?p=${encodeURIComponent(state.path)}&q=${encodeURIComponent(q)}&case=${$('edFindCase').checked ? 1 : 0}&word=${$('edFindWord').checked ? 1 : 0}`;
    const res = await fetch(u);
    const data = await res.json();
    if (!res.ok || !data.ok) {
      window.FM.toast(data.error || 'Pencarian gagal');
      return;
    }
    const box = $('edHits');
    box.innerHTML = '';
    box.hidden = false;
    if (!data.hits || !data.hits.length) {
      box.innerHTML = '<div class="ed-hit">Tidak ditemukan</div>';
      return;
    }
    for (const h of data.hits) {
      const el = document.createElement('div');
      el.className = 'ed-hit';
      el.textContent = `L${h.line}:${h.col}  ${h.preview}`;
      el.addEventListener('click', async () => {
        const targetStart = Math.max(1, h.line - 20);
        if (h.line < state.from || h.line > state.to) {
          if (state.dirty && !confirm('Perubahan belum disimpan. Lompat ke baris ini?')) return;
          await loadRange(targetStart);
        }
        const lines = $('edText').value.split('\n');
        const idx = Math.max(0, h.line - state.from);
        let pos = 0;
        for (let i = 0; i < idx && i < lines.length; i++) pos += lines[i].length + 1;
        $('edText').focus();
        $('edText').setSelectionRange(pos, pos + (lines[idx] ? lines[idx].length : 0));
      });
      box.appendChild(el);
    }
  }

  function close(fromHistory) {
    if (state.dirty && !confirm('Perubahan belum disimpan. Tutup editor?')) {
      if (fromHistory && window.FM && window.FM.pushEditorState) {
        window.FM.pushEditorState();
      }
      return;
    }
    $('editorOverlay').hidden = true;
    $('edText').value = '';
    if (!fromHistory && history.state && history.state.overlay === 'editor') {
      history.back();
    }
  }

  window.FMEditor = { init, open, close };
})();
