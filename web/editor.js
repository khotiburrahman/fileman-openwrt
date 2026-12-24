(function () {
  const PAGE_LINES = 500;
  const WRAP_KEY = 'fm_editor_wrap';
  let state = { path: '', from: 1, to: 0, total: 0, eol: 'LF', dirty: false, lang: '' };
  let onSavedCb = null;

  const $ = (id) => document.getElementById(id);

  function escHtml(s) {
    return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  }

  const CONF_NAMES = new Set([
    'fstab', 'crontab', 'hosts', 'passwd', 'shadow', 'group', 'profile',
    'inittab', 'sysupgrade', 'opkg', 'firewall', 'network', 'wireless',
    'dhcp', 'system', 'dropbear', 'uhttpd', 'luci', 'sqm', 'dnsmasq',
    'resolv', 'sysctl', 'openclash', 'rc.local', 'env'
  ]);

  function detectLang(filePath, text) {
    const p = String(filePath || '').toLowerCase();
    const base = p.split('/').pop() || '';
    const m = base.match(/\.([a-z0-9]+)$/);
    const ext = m ? m[1] : '';

    if (ext === 'json') return 'json';
    if (ext === 'sh' || ext === 'bash' || ext === 'zsh') return 'bash';
    if (ext === 'go') return 'go';
    if (ext === 'html' || ext === 'htm' || ext === 'xml' || ext === 'svg') return 'html';
    if (ext === 'php' || ext === 'phtml') return 'php';
    if (ext === 'js' || ext === 'mjs' || ext === 'cjs' || ext === 'ts') return 'js';
    if (['conf', 'cfg', 'ini', 'uci', 'list', 'rules', 'service', 'timer', 'socket', 'toml', 'yaml', 'yml'].includes(ext)) return 'conf';
    if (CONF_NAMES.has(base)) return 'conf';

    if (text) {
      const head = text.slice(0, 600);
      const firstLine = head.split('\n')[0] || '';
      if (/^#!.*\b(sh|bash|ash)\b/.test(firstLine)) return 'bash';
      if (/^#!.*\bphp\b/.test(firstLine) || /^\s*<\?php\b/i.test(head)) return 'php';
      if (/^\s*[\[{]/.test(head)) return 'json';
      if (/^\s*(?:<!doctype html|<html)/i.test(head)) return 'html';
      if (/^\s*(?:config|option|list)\s+\S+/m.test(head) || /^\s*[A-Za-z0-9_.-]+\s*=/m.test(head) || /^\s*#/.test(head)) return 'conf';
    }
    return '';
  }

  const RE_CONF = /(#[^\n]*|;[^\n]*)|("(?:\\.|[^"\\])*"|'(?:[^']*)')|(\$\{[^}]+\}|\$[A-Za-z_]\w*)|(\[[^\]\n]+\]|\b(?:config|option|list|package|include|true|false|yes|no|on|off|null|enabled|disabled|interface|device|rule|zone|redirect|forwarding|defaults|global)\b)|^([A-Za-z_][A-Za-z0-9_.-]*)(?=\s*=)|\b(\d+(?:\.\d+){1,3}(?:\/\d+)?|\d+(?:\.\d+)?)\b/gm;

  const RE_BASH = /(#[^\n]*)|("(?:\\.|[^"\\])*"|'(?:[^']*)'|`[^`]*`)|(\$\{[^}]+\}|\$[A-Za-z_]\w*|\$[0-9@*#?$!-])|\b(if|then|elif|else|fi|for|in|do|done|while|until|case|esac|function|return|exit|local|export|readonly|unset|echo|printf|read|source|trap|shift|break|continue|eval|exec|set|true|false)\b|\b(\d+)\b/g;

  const RE_GO = /(\/\/[^\n]*|\/\*[\s\S]*?\*\/)|("(?:\\.|[^"\\])*"|`[^`]*`|'(?:\\.|[^'\\])*')|\b(package|import|func|var|const|type|struct|interface|map|chan|go|defer|return|if|else|for|range|switch|case|default|select|break|continue|fallthrough|goto|nil|true|false|iota|string|bool|byte|rune|error|any|int|int8|int16|int32|int64|uint|uint8|uint16|uint32|uint64|uintptr|float32|float64|make|len|cap|append|copy|delete|new|close|panic|recover)\b|\b(\d+(?:\.\d+)?)\b/g;

  const RE_JS = /(\/\/[^\n]*|\/\*[\s\S]*?\*\/)|("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`)|\b(const|let|var|function|return|if|else|for|of|in|while|do|switch|case|default|break|continue|try|catch|finally|throw|new|class|extends|super|this|async|await|import|export|from|typeof|instanceof|void|delete|null|undefined|true|false)\b|\b(\d+(?:\.\d+)?)\b/g;

  const RE_PHP = /(\/\/[^\n]*|#[^\n]*|\/\*[\s\S]*?\*\/)|(<\?(?:php|=)?|\?>)|("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')|(\$[A-Za-z_]\w*)|\b(function|return|if|elseif|else|for|foreach|as|while|do|switch|case|default|break|continue|try|catch|finally|throw|new|class|extends|implements|public|private|protected|static|const|var|use|namespace|require|require_once|include|include_once|echo|print|isset|empty|unset|array|true|false|null|match|fn)\b|\b(\d+(?:\.\d+)?)\b/g;

  const RE_HTML = /(<!--[\s\S]*?-->)|(<\/?[A-Za-z][A-Za-z0-9:-]*)|(\/?>)|("(?:[^"]*)"|'(?:[^']*)')|\s([A-Za-z_:][A-Za-z0-9_.:-]*)(?=\s*=)/g;

  const RE_JSON = /("(?:\\.|[^"\\])*")(?=\s*:)|("(?:\\.|[^"\\])*")|\b(true|false|null)\b|(-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)/g;

  function colorToken(m, lang) {
    if (lang === 'conf') {
      if (m[1]) return '<span class="tok-c">' + escHtml(m[1]) + '</span>';
      if (m[2]) return '<span class="tok-s">' + escHtml(m[2]) + '</span>';
      if (m[3]) return '<span class="tok-v">' + escHtml(m[3]) + '</span>';
      if (m[4]) return '<span class="tok-k">' + escHtml(m[4]) + '</span>';
      if (m[5]) return '<span class="tok-a">' + escHtml(m[5]) + '</span>';
      if (m[6]) return '<span class="tok-n">' + escHtml(m[6]) + '</span>';
      return escHtml(m[0]);
    }
    if (lang === 'json') {
      if (m[1]) return '<span class="tok-a">' + escHtml(m[1]) + '</span>';
      if (m[2]) return '<span class="tok-s">' + escHtml(m[2]) + '</span>';
      if (m[3]) return '<span class="tok-k">' + escHtml(m[3]) + '</span>';
      if (m[4]) return '<span class="tok-n">' + escHtml(m[4]) + '</span>';
      return escHtml(m[0]);
    }
    if (lang === 'html') {
      if (m[1]) return '<span class="tok-c">' + escHtml(m[1]) + '</span>';
      if (m[2]) return '<span class="tok-t">' + escHtml(m[2]) + '</span>';
      if (m[3]) return '<span class="tok-t">' + escHtml(m[3]) + '</span>';
      if (m[4]) return '<span class="tok-s">' + escHtml(m[4]) + '</span>';
      if (m[5]) return m[0].slice(0, m[0].length - m[5].length) + '<span class="tok-a">' + escHtml(m[5]) + '</span>';
      return escHtml(m[0]);
    }
    if (lang === 'bash') {
      if (m[1]) return '<span class="tok-c">' + escHtml(m[1]) + '</span>';
      if (m[2]) return '<span class="tok-s">' + escHtml(m[2]) + '</span>';
      if (m[3]) return '<span class="tok-v">' + escHtml(m[3]) + '</span>';
      if (m[4]) return '<span class="tok-k">' + escHtml(m[4]) + '</span>';
      if (m[5]) return '<span class="tok-n">' + escHtml(m[5]) + '</span>';
      return escHtml(m[0]);
    }
    if (lang === 'php') {
      if (m[1]) return '<span class="tok-c">' + escHtml(m[1]) + '</span>';
      if (m[2]) return '<span class="tok-t">' + escHtml(m[2]) + '</span>';
      if (m[3]) return '<span class="tok-s">' + escHtml(m[3]) + '</span>';
      if (m[4]) return '<span class="tok-v">' + escHtml(m[4]) + '</span>';
      if (m[5]) return '<span class="tok-k">' + escHtml(m[5]) + '</span>';
      if (m[6]) return '<span class="tok-n">' + escHtml(m[6]) + '</span>';
      return escHtml(m[0]);
    }
    if (m[1]) return '<span class="tok-c">' + escHtml(m[1]) + '</span>';
    if (m[2]) return '<span class="tok-s">' + escHtml(m[2]) + '</span>';
    if (m[3]) return '<span class="tok-k">' + escHtml(m[3]) + '</span>';
    if (m[4]) return '<span class="tok-n">' + escHtml(m[4]) + '</span>';
    return escHtml(m[0]);
  }

  function renderHighlight() {
    const pre = $('edHighlight');
    const ta = $('edText');
    if (!state.lang) {
      ta.classList.remove('has-hl');
      pre.hidden = true;
      pre.innerHTML = '';
      return;
    }
    pre.hidden = false;
    ta.classList.add('has-hl');
    const val = ta.value;
    const re = state.lang === 'html' ? RE_HTML
      : state.lang === 'bash' ? RE_BASH
      : state.lang === 'php' ? RE_PHP
      : state.lang === 'go' ? RE_GO
      : state.lang === 'json' ? RE_JSON
      : state.lang === 'conf' ? RE_CONF
      : RE_JS;
    const parts = [];
    let last = 0;
    re.lastIndex = 0;
    let m;
    while ((m = re.exec(val)) !== null) {
      if (m.index > last) parts.push(escHtml(val.slice(last, m.index)));
      parts.push(colorToken(m, state.lang));
      if (m[0].length === 0) re.lastIndex++;
      last = re.lastIndex;
    }
    if (last < val.length) parts.push(escHtml(val.slice(last)));
    if (val.endsWith('\n')) parts.push('\n');
    pre.innerHTML = parts.join('');
    syncScroll();
  }

  function syncScroll() {
    const ta = $('edText');
    const pre = $('edHighlight');
    pre.scrollTop = ta.scrollTop;
    pre.scrollLeft = ta.scrollLeft;
  }

  function applyWrap(enabled) {
    $('edWrap').checked = !!enabled;
    $('edText').classList.toggle('wrap', !!enabled);
    $('edHighlight').classList.toggle('wrap', !!enabled);
    syncScroll();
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
    $('edText').addEventListener('input', () => {
      state.dirty = true;
      updateMeta();
      renderHighlight();
    });
    $('edText').addEventListener('scroll', syncScroll, { passive: true });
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
    state = { path: filePath, from: 1, to: 0, total: 0, eol: 'LF', dirty: false, lang: '' };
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
    const txt = data.text || '';
    state.lang = detectLang(state.path, txt);
    $('edText').value = txt;
    $('edText').scrollTop = 0;
    $('edText').scrollLeft = 0;
    renderHighlight();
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
    const lg = state.lang ? ` | ${state.lang}` : '';
    $('edMeta').textContent = `${state.path} | ${state.total} baris | ${state.eol}${lg}${d}`;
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
    $('edHighlight').innerHTML = '';
    if (!fromHistory && history.state && history.state.overlay === 'editor') {
      history.back();
    }
  }

  window.FMEditor = { init, open, close };
})();
