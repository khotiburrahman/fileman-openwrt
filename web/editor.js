(function () {
  const PAGE_LINES = 10000;
  const WRAP_KEY = 'fm_editor_wrap';
  const HL_VP_THRESHOLD = 600;
  const HL_BUF_ROWS = 100;
  const HL_EDGE_ROWS = 25;

  let state = { path: '', from: 1, to: 0, total: 0, eol: 'LF', dirty: false, lang: '' };
  let onSavedCb = null;

  let hlCache = {
    text: '',
    lines: [],
    lang: '',
    wrap: false,
    width: 0,
    cols: 48,
    colsMeasured: false,
    lineH: 16.675,
    padTop: 10,
    padBottom: 10,
    cumRows: null,
    totalRows: 0,
    winStart: -1,
    winEnd: -1,
    winStartRow: 0,
    winEndRow: 0,
    beforeStr: null,
    afterStr: null,
    beforeNode: null,
    midNode: null,
    afterNode: null,
    rafId: 0,
    rafForce: false
  };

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

  function resetHlCache() {
    if (hlCache.rafId) {
      cancelAnimationFrame(hlCache.rafId);
      hlCache.rafId = 0;
    }
    hlCache.rafForce = false;
    hlCache.text = '';
    hlCache.lines = [];
    hlCache.lang = '';
    hlCache.width = 0;
    hlCache.colsMeasured = false;
    hlCache.cumRows = null;
    hlCache.totalRows = 0;
    hlCache.winStart = -1;
    hlCache.winEnd = -1;
    hlCache.winStartRow = 0;
    hlCache.winEndRow = 0;
    hlCache.beforeStr = null;
    hlCache.afterStr = null;
    hlCache.beforeNode = null;
    hlCache.midNode = null;
    hlCache.afterNode = null;
  }

  function ensureHlNodes(pre) {
    if (
      hlCache.beforeNode &&
      hlCache.midNode &&
      hlCache.afterNode &&
      hlCache.beforeNode.parentNode === pre &&
      hlCache.midNode.parentNode === pre &&
      hlCache.afterNode.parentNode === pre
    ) {
      return;
    }
    pre.textContent = '';
    hlCache.beforeNode = document.createTextNode('');
    hlCache.midNode = document.createElement('span');
    hlCache.afterNode = document.createTextNode('');
    pre.appendChild(hlCache.beforeNode);
    pre.appendChild(hlCache.midNode);
    pre.appendChild(hlCache.afterNode);
    hlCache.beforeStr = '';
    hlCache.afterStr = '';
  }

  function getCharWidth(ta, cs) {
    const probe = document.createElement('span');
    probe.textContent = 'MMMMMMMMMM';
    probe.style.cssText = 'position:absolute;visibility:hidden;pointer-events:none;white-space:pre;left:-9999px;top:0;padding:0;border:0;margin:0;';
    probe.style.fontFamily = cs.fontFamily;
    probe.style.fontSize = cs.fontSize;
    probe.style.fontWeight = cs.fontWeight;
    probe.style.fontStyle = cs.fontStyle;
    probe.style.letterSpacing = cs.letterSpacing;
    ta.parentNode.appendChild(probe);
    const w = probe.getBoundingClientRect().width / 10;
    ta.parentNode.removeChild(probe);
    return w > 0 ? w : 7;
  }

  function estLineRows(line, cols) {
    if (line.length <= cols && line.indexOf('\t') === -1) return 1;
    let rows = 1;
    let col = 0;
    let i = 0;
    const n = line.length;
    while (i < n) {
      const ch = line.charCodeAt(i);
      if (ch === 9) {
        const step = 2 - (col % 2);
        if (col + step > cols) {
          rows++;
          col = step;
        } else {
          col += step;
        }
        i++;
      } else if (ch === 32) {
        col++;
        if (col > cols) {
          rows++;
          col = 1;
        }
        i++;
      } else {
        let j = i + 1;
        while (j < n && line.charCodeAt(j) !== 32 && line.charCodeAt(j) !== 9) j++;
        const wlen = j - i;
        if (col > 0 && col + wlen > cols) {
          rows++;
          col = 0;
        }
        if (wlen > cols) {
          rows += Math.floor((wlen - 1) / cols);
          col = ((wlen - 1) % cols) + 1;
        } else {
          col += wlen;
        }
        i = j;
      }
    }
    return rows;
  }

  function findLineByRow(cum, targetRow) {
    let lo = 0;
    let hi = cum.length - 2;
    if (hi <= 0 || targetRow <= 0) return 0;
    const total = cum[cum.length - 1];
    if (targetRow >= total) return hi;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (cum[mid] <= targetRow) lo = mid;
      else hi = mid - 1;
    }
    return lo;
  }

  function rebuildMetrics(ta, val, isWrap) {
    const textChanged = val !== hlCache.text;
    if (textChanged) {
      hlCache.text = val;
      hlCache.lines = val.split('\n');
    }
    const cs = getComputedStyle(ta);
    const fontSize = parseFloat(cs.fontSize) || 11.5;
    const lh = parseFloat(cs.lineHeight);
    hlCache.lineH = lh > 0 ? lh : fontSize * 1.45;
    hlCache.padTop = parseFloat(cs.paddingTop) || 0;
    hlCache.padBottom = parseFloat(cs.paddingBottom) || 0;
    const padLeft = parseFloat(cs.paddingLeft) || 0;
    const padRight = parseFloat(cs.paddingRight) || 0;
    const width = ta.clientWidth;
    const wrapChanged = isWrap !== hlCache.wrap;
    const widthChanged = width > 0 && Math.abs(width - hlCache.width) > 1;

    if (isWrap && (textChanged || wrapChanged || widthChanged || !hlCache.cumRows)) {
      if (width > 0 && (widthChanged || wrapChanged || !hlCache.colsMeasured)) {
        const cw = getCharWidth(ta, cs);
        const innerW = Math.max(40, width - padLeft - padRight);
        hlCache.cols = Math.max(10, Math.floor(innerW / cw));
        hlCache.width = width;
        hlCache.colsMeasured = true;
      }
      const lines = hlCache.lines;
      const n = lines.length;
      const cum = new Int32Array(n + 1);
      const cols = hlCache.cols;
      let acc = 0;
      for (let i = 0; i < n; i++) {
        cum[i] = acc;
        acc += estLineRows(lines[i], cols);
      }
      cum[n] = acc;
      hlCache.cumRows = cum;
      hlCache.totalRows = acc;
    } else if (!isWrap) {
      hlCache.cumRows = null;
      hlCache.totalRows = hlCache.lines.length;
      if (width > 0) hlCache.width = width;
    }
    hlCache.wrap = isWrap;
  }

  function highlightText(val, lang) {
    const re = lang === 'html' ? RE_HTML
      : lang === 'bash' ? RE_BASH
      : lang === 'php' ? RE_PHP
      : lang === 'go' ? RE_GO
      : lang === 'json' ? RE_JSON
      : lang === 'conf' ? RE_CONF
      : RE_JS;
    const parts = [];
    let last = 0;
    re.lastIndex = 0;
    let m;
    while ((m = re.exec(val)) !== null) {
      if (m.index > last) parts.push(escHtml(val.slice(last, m.index)));
      parts.push(colorToken(m, lang));
      if (m[0].length === 0) re.lastIndex++;
      last = re.lastIndex;
    }
    if (last < val.length) parts.push(escHtml(val.slice(last)));
    return parts.join('');
  }

  function scheduleHighlight(force) {
    if (force) hlCache.rafForce = true;
    if (hlCache.rafId) return;
    hlCache.rafId = requestAnimationFrame(() => {
      const f = hlCache.rafForce;
      hlCache.rafId = 0;
      hlCache.rafForce = false;
      renderHighlight(f);
    });
  }

  function renderHighlight(force) {
    const pre = $('edHighlight');
    const ta = $('edText');
    if (!state.lang) {
      ta.classList.remove('has-hl');
      pre.hidden = true;
      pre.innerHTML = '';
      resetHlCache();
      return;
    }
    pre.hidden = false;
    ta.classList.add('has-hl');
    ensureHlNodes(pre);

    const val = ta.value;
    const isWrap = ta.classList.contains('wrap');
    const needRebuild = force || val !== hlCache.text || state.lang !== hlCache.lang || isWrap !== hlCache.wrap;
    if (needRebuild) {
      rebuildMetrics(ta, val, isWrap);
      hlCache.lang = state.lang;
    }

    const lines = hlCache.lines;
    const n = lines.length;
    const lineH = hlCache.lineH;
    const padTop = hlCache.padTop;
    const padBottom = hlCache.padBottom;
    const totalRows = hlCache.totalRows;

    let start = 0;
    let end = n;
    let visStartRow = 0;
    let visEndRow = totalRows;

    if (n > HL_VP_THRESHOLD) {
      const viewH = ta.clientHeight > 0 ? ta.clientHeight : 800;
      const contentH = Math.max(lineH, ta.scrollHeight - padTop - padBottom);
      const approxActualRows = contentH / lineH;
      const ratio = (approxActualRows > 0 && totalRows > 0 && ta.scrollHeight > 0)
        ? (totalRows / approxActualRows)
        : 1;
      const rawTopRow = Math.max(0, (ta.scrollTop - padTop) / lineH);
      const rawBotRow = Math.max(rawTopRow + 1, (ta.scrollTop - padTop + viewH) / lineH);
      visStartRow = Math.max(0, Math.floor(rawTopRow * ratio));
      visEndRow = Math.min(totalRows, Math.ceil(rawBotRow * ratio));

      if (
        !needRebuild &&
        hlCache.winStart >= 0 &&
        visStartRow >= (hlCache.winStart === 0 ? 0 : hlCache.winStartRow + HL_EDGE_ROWS) &&
        visEndRow <= (hlCache.winEnd === n ? totalRows : hlCache.winEndRow - HL_EDGE_ROWS)
      ) {
        syncScrollPos();
        return;
      }

      const bufStartRow = Math.max(0, visStartRow - HL_BUF_ROWS);
      const bufEndRow = Math.min(totalRows, visEndRow + HL_BUF_ROWS);
      if (isWrap && hlCache.cumRows) {
        start = findLineByRow(hlCache.cumRows, bufStartRow);
        end = Math.min(n, findLineByRow(hlCache.cumRows, bufEndRow) + 1);
        hlCache.winStartRow = hlCache.cumRows[start];
        hlCache.winEndRow = hlCache.cumRows[end];
      } else {
        start = Math.max(0, Math.floor(bufStartRow));
        end = Math.min(n, Math.ceil(bufEndRow) + 1);
        hlCache.winStartRow = start;
        hlCache.winEndRow = end;
      }
    } else {
      hlCache.winStartRow = 0;
      hlCache.winEndRow = totalRows;
    }

    const beforeStr = start > 0 ? lines.slice(0, start).join('\n') + '\n' : '';
    const midRaw = lines.slice(start, end).join('\n') + (end < n ? '\n' : '');
    const afterRaw = end < n ? lines.slice(end).join('\n') : '';
    const trailingExtra = val.endsWith('\n') ? '\n' : '';

    const nextBefore = beforeStr;
    const nextAfter = end < n ? afterRaw + trailingExtra : '';
    const midSuffix = end >= n ? trailingExtra : '';

    if (hlCache.beforeStr !== nextBefore) {
      hlCache.beforeNode.nodeValue = nextBefore;
      hlCache.beforeStr = nextBefore;
    }
    hlCache.midNode.innerHTML = highlightText(midRaw, state.lang) + midSuffix;
    if (hlCache.afterStr !== nextAfter) {
      hlCache.afterNode.nodeValue = nextAfter;
      hlCache.afterStr = nextAfter;
    }

    hlCache.winStart = start;
    hlCache.winEnd = end;
    syncScrollPos();
  }

  function syncScrollPos() {
    const ta = $('edText');
    const pre = $('edHighlight');
    pre.scrollTop = ta.scrollTop;
    pre.scrollLeft = ta.scrollLeft;
  }

  function syncScroll() {
    syncScrollPos();
    if (state.lang && hlCache.lines.length > HL_VP_THRESHOLD) {
      scheduleHighlight(false);
    }
  }

  function applyWrap(enabled) {
    $('edWrap').checked = !!enabled;
    $('edText').classList.toggle('wrap', !!enabled);
    $('edHighlight').classList.toggle('wrap', !!enabled);
    hlCache.colsMeasured = false;
    if (state.lang) renderHighlight(true);
    else syncScrollPos();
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
      scheduleHighlight(true);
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
    window.addEventListener('resize', () => {
      if ($('editorOverlay').hidden || !state.lang) return;
      if (hlCache.wrap) hlCache.colsMeasured = false;
      scheduleHighlight(true);
    }, { passive: true });
  }

  async function open(filePath) {
    state = { path: filePath, from: 1, to: 0, total: 0, eol: 'LF', dirty: false, lang: '' };
    $('edHits').hidden = true;
    $('edHits').innerHTML = '';
    $('edFindBar').hidden = true;
    const ok = await loadRange(1);
    if (ok) {
      $('editorOverlay').hidden = false;
      if (state.lang) {
        hlCache.colsMeasured = false;
        scheduleHighlight(true);
      }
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
    resetHlCache();
    $('edText').value = txt;
    $('edText').scrollTop = 0;
    $('edText').scrollLeft = 0;
    renderHighlight(true);
    const paged = state.total > PAGE_LINES || state.from > 1 || state.to < state.total;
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
    const isPaged = state.total > PAGE_LINES || state.from > 1 || state.to < state.total;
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
        if (state.lang && hlCache.lines.length > HL_VP_THRESHOLD) {
          scheduleHighlight(false);
        }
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
    resetHlCache();
    $('editorOverlay').hidden = true;
    $('edText').value = '';
    $('edHighlight').innerHTML = '';
    if (!fromHistory && history.state && history.state.overlay === 'editor') {
      history.back();
    }
  }

  window.FMEditor = { init, open, close };
})();
