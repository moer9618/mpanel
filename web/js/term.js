// TermEmu: a minimal VT100/xterm-compatible terminal emulator in vanilla JS.
// Supports printable chars, C0 controls, CSI cursor/erase/scroll/SGR,
// OSC ignore, and the common escape sequences shells emit.
// Not a full emulator: no alt-screen, no scrollback, no DCS.
'use strict';

const TERM_COLORS = [
  '#1d1f21', '#cc6666', '#b5bd68', '#f0c674', '#81a2be', '#b294bb',
  '#8abeb7', '#c5c8c6', '#666777', '#de9393', '#f0e68c', '#ffdead',
  '#aec6cf', '#d7af87', '#8dd3c7', '#ffffff',
];
const TERM_BRIGHT = [8, 9, 10, 11, 12, 13, 14, 15];

function xterm256Color(n) {
  if (n < 16) return TERM_COLORS[n];
  if (n < 232) {
    n -= 16;
    const r = Math.floor(n / 36), g = Math.floor((n % 36) / 6), b = n % 6;
    const v = (i) => i === 0 ? 0 : 55 + i * 40;
    return `rgb(${v(r)},${v(g)},${v(b)})`;
  }
  const g = 8 + (n - 232) * 10;
  return `rgb(${g},${g},${g})`;
}

class TermEmu {
  constructor(cols = 100, rows = 30) {
    this.cols = cols;
    this.rows = rows;
    this.r = 0; this.c = 0;
    this.saved = { r: 0, c: 0 };
    this.top = 0; this.bottom = rows - 1;
    this.fg = -1; this.bg = -1; this.bold = false; this.underline = false;
    this.state = 'ground';
    this.csiParams = [];
    this.csiPrivate = false;
    this.oscBuf = '';
    this.scrollback = []; // 上滚历史缓冲，渲染在屏幕上方
    this._resetScreen();
  }

  _resetScreen() {
    this.screen = [];
    for (let i = 0; i < this.rows; i++) this.screen.push(this._blankRow());
  }
  _blankRow() {
    const row = new Array(this.cols);
    for (let i = 0; i < this.cols; i++) {
      row[i] = { ch: ' ', fg: -1, bg: -1, bold: 0, ul: 0 };
    }
    return row;
  }
  _blankCell() {
    return { ch: ' ', fg: this.fg, bg: this.bg, bold: this.bold ? 1 : 0, ul: this.underline ? 1 : 0 };
  }

  resize(cols, rows) {
    const old = this.screen;
    this.cols = cols; this.rows = rows;
    this._resetScreen();
    for (let r = 0; r < Math.min(rows, old.length); r++) {
      for (let c = 0; c < Math.min(cols, old[r].length); c++) {
        this.screen[r][c] = old[r][c];
      }
    }
    this.r = Math.min(this.r, rows - 1);
    this.c = Math.min(this.c, cols - 1);
    this.bottom = rows - 1;
    this.top = 0;
  }

  reset() {
    this.r = this.c = 0;
    this.fg = this.bg = -1; this.bold = this.underline = false;
    this.top = 0; this.bottom = this.rows - 1;
    this.scrollback = [];
    this._resetScreen();
    this.state = 'ground';
  }

  write(data) {
    for (const ch of data) this._char(ch.codePointAt(0), ch);
  }

  _char(code, ch) {
    switch (this.state) {
      case 'ground':
        if (code === 0x1b) { this.state = 'esc'; return; }
        if (code === 0x9b) { this._csiStart(true); return; } // CSI as C1
        this._groundChar(code, ch);
        return;
      case 'esc':
        this.state = 'ground';
        if (ch === '[') { this._csiStart(false); return; }
        if (ch === ']') { this.state = 'osc'; this.oscBuf = ''; return; }
        if (ch === 'P' || ch === '_' || ch === '^') { this.state = 'dcs'; return; }
        this._esc(ch);
        return;
      case 'csi':
        if (ch >= '0' && ch <= '9' || ch === ';' || ch === '?' || ch === '>' ||
            ch === '!' || ch === ' ' || ch === '"' || ch === '\'' || ch === '$' ||
            ch === '*' || ch === '+' || ch === '-' || ch === '.' || ch === '/') {
          this._csiParam(ch);
          return;
        }
        this._csi(ch);
        return;
      case 'osc':
        if (ch === '\x07') { this.state = 'ground'; return; }
        if (ch === '\x1b') { this.state = 'osc_esc'; return; }
        this.oscBuf += ch;
        return;
      case 'osc_esc':
        this.state = (ch === '\\') ? 'ground' : 'osc';
        if (ch !== '\\') this.oscBuf += ch;
        return;
      case 'dcs':
        if (ch === '\x1b') this.state = 'dcs_esc';
        return;
      case 'dcs_esc':
        this.state = (ch === '\\') ? 'ground' : 'dcs';
        return;
      case 'esc2':
        this._esc2();
        return;
    }
  }

  _esc(ch) {
    switch (ch) {
      case '7': this.saved = { r: this.r, c: this.c }; break;
      case '8': this.r = this.saved.r; this.c = this.saved.c; break;
      case 'D': this._lineFeed(); break;
      case 'E': this._lineFeed(); this.c = 0; break;
      case 'M': this._revIndex(); break;
      case 'c': this.reset(); break;
      case '(': case ')': case '#': case '%': this.state = 'esc2'; break;
      case '=': case '>': break; // keypad modes
    }
  }

  _esc2() { this.state = 'ground'; } // charset/designate: ignore

  _groundChar(code, ch) {
    if (code < 0x20) {
      switch (code) {
        case 0x08: if (this.c > 0) this.c--; this._wrapPending = false; break; // BS
        case 0x09: this.c = Math.min(this.cols - 1, (Math.floor(this.c / 8) + 1) * 8); this._wrapPending = false; break; // TAB
        case 0x0a: case 0x0b: case 0x0c: this._lineFeed(); break; // LF/VT/FF
        case 0x0d: this.c = 0; this._wrapPending = false; break;   // CR
        // BEL, SO, SI, etc: ignore
      }
      return;
    }
    if (code === 0x7f) return; // DEL
    // printable (incl. surrogate pairs handled as two writes of same cell)
    if (this._wrapPending) {
      this.c = 0;
      this._lineFeed();
    }
    if (this.c >= this.cols) {
      this.c = 0;
      this._lineFeed();
    }
    const cell = this.screen[this.r][this.c];
    cell.ch = ch;
    cell.fg = this.fg; cell.bg = this.bg;
    cell.bold = this.bold ? 1 : 0; cell.ul = this.underline ? 1 : 0;
    this.c++;
    if (this.c >= this.cols) {
      // pending wrap: stay at last col, wrap on next printable char
      this.c = this.cols - 1;
      this._wrapPending = true;
    }
  }

  _lineFeed() {
    if (this.r === this.bottom) {
      this._scrollUp(this.top, this.bottom);
    } else if (this.r < this.rows - 1) {
      this.r++;
    }
    this._wrapPending = false;
  }

  _revIndex() {
    if (this.r === this.top) {
      this._scrollDown(this.top, this.bottom);
    } else if (this.r > 0) {
      this.r--;
    }
    this._wrapPending = false;
  }

  _scrollUp(top, bottom) {
    // 全屏滚动时把顶部行存入 scrollback，供竖向滚动查看历史
    if (top === 0 && this.screen.length) {
      this.scrollback.push(this.screen[0].map(cell => ({ ...cell })));
      if (this.scrollback.length > 2000) this.scrollback.shift();
    }
    this.screen.splice(top, 1);
    this.screen.splice(bottom, 0, this._blankRow());
  }
  _scrollDown(top, bottom) {
    this.screen.splice(bottom, 1);
    this.screen.splice(top, 0, this._blankRow());
  }

  _csiStart(isPrivate) {
    this.state = 'csi';
    this.csiParams = [];
    this.csiPrivate = isPrivate;
    this._csiBuf = '';
  }

  _csiParam(ch) {
    if (ch === '?' || ch === '>' || ch === '!' || ch === ' ' || ch === '"' ||
        ch === '\'' || ch === '$' || ch === '*' || ch === '+' || ch === '-' ||
        ch === '.' || ch === '/') {
      this._csiBuf += ch;
      return;
    }
    if (ch === ';') {
      this._csiBuf += ch;
      return;
    }
    this._csiBuf += ch;
  }

  _csi(final) {
    const raw = this._csiBuf || '';
    this.state = 'ground';
    // split params on ';', params may have ':' subparams — take int before ':'
    const parts = raw.split(';').map(p => {
      const i = p.indexOf(':');
      const s = (i >= 0 ? p.slice(0, i) : p).trim();
      if (s === '' || s === '?' || !/^\d*$/.test(s)) return 0;
      return parseInt(s, 10);
    });
    const priv = raw.startsWith('?') || raw.startsWith('>');
    const p1 = parts[0] || 0, p2 = parts[1] || 0;

    if (priv) { this._csiPrivate(final, raw); return; }

    switch (final) {
      case '@': { // insert blank chars
        const n = p1 || 1;
        const row = this.screen[this.r];
        for (let i = 0; i < n && this.c < this.cols; i++) {
          row.splice(this.c, 0, this._blankCell());
          row.pop();
        }
        break;
      }
      case 'P': { // delete chars
        const n = p1 || 1;
        const row = this.screen[this.r];
        for (let i = 0; i < n && this.c < this.cols; i++) {
          row.splice(this.c, 1);
          row.push(this._blankCell());
        }
        break;
      }
      case 'X': { // erase chars
        const n = p1 || 1;
        const row = this.screen[this.r];
        for (let i = 0; i < n && this.c + i < this.cols; i++) {
          row[this.c + i] = this._blankCell();
        }
        break;
      }
      case 'b': { // REP: repeat last char
        const n = p1 || 1;
        const last = this.screen[this.r][Math.max(0, this.c - 1)];
        for (let i = 0; i < n && this.c < this.cols; i++) {
          this.screen[this.r][this.c] = { ...last };
          this.c++;
        }
        break;
      }
      case 'A': this.r = Math.max(this.top, this.r - (p1 || 1)); break;
      case 'B': this.r = Math.min(this.bottom, this.r + (p1 || 1)); break;
      case 'C': this.c = Math.min(this.cols - 1, this.c + (p1 || 1)); break;
      case 'D': this.c = Math.max(0, this.c - (p1 || 1)); break;
      case 'E': this.r = Math.min(this.bottom, this.r + (p1 || 1)); this.c = 0; break;
      case 'F': this.r = Math.max(this.top, this.r - (p1 || 1)); this.c = 0; break;
      case 'G': case '`': this.c = Math.min(this.cols - 1, Math.max(0, (p1 || 1) - 1)); break;
      case 'd': this.r = Math.min(this.rows - 1, Math.max(0, (p1 || 1) - 1)); break;
      case 'H': case 'f': {
        const r = Math.min(this.rows - 1, Math.max(0, (p1 || 1) - 1));
        const c = Math.min(this.cols - 1, Math.max(0, (p2 || 1) - 1));
        this.r = r; this.c = c;
        break;
      }
      case 'J': {
        const m = p1 || 0;
        if (m === 3) {
          this.scrollback = []; // ED3: 清除滚动历史
        } else if (m === 2) {
          this._resetScreen();
        } else if (m === 0) {
          // cursor to end
          for (let c = this.c; c < this.cols; c++) this.screen[this.r][c] = this._blankCell();
          for (let r = this.r + 1; r < this.rows; r++) this.screen[r] = this._blankRow();
        } else if (m === 1) {
          for (let r = 0; r < this.r; r++) this.screen[r] = this._blankRow();
          for (let c = 0; c <= this.c && c < this.cols; c++) this.screen[this.r][c] = this._blankCell();
        }
        break;
      }
      case 'K': {
        const m = p1 || 0;
        const row = this.screen[this.r];
        if (m === 0) {
          for (let c = this.c; c < this.cols; c++) row[c] = this._blankCell();
        } else if (m === 1) {
          for (let c = 0; c <= this.c && c < this.cols; c++) row[c] = this._blankCell();
        } else {
          this.screen[this.r] = this._blankRow();
        }
        break;
      }
      case 'L': { // insert lines
        const n = p1 || 1;
        for (let i = 0; i < n && this.r <= this.bottom; i++) {
          this.screen.splice(this.bottom, 1);
          this.screen.splice(this.r, 0, this._blankRow());
        }
        break;
      }
      case 'M': { // delete lines
        const n = p1 || 1;
        for (let i = 0; i < n && this.r <= this.bottom; i++) {
          this.screen.splice(this.r, 1);
          this.screen.splice(this.bottom, 0, this._blankRow());
        }
        break;
      }
      case 'S': { // scroll up n
        const n = p1 || 1;
        for (let i = 0; i < n; i++) this._scrollUp(this.top, this.bottom);
        break;
      }
      case 'T': { // scroll down n
        const n = p1 || 1;
        for (let i = 0; i < n; i++) this._scrollDown(this.top, this.bottom);
        break;
      }
      case 'r': {
        const t = Math.min(this.rows - 1, Math.max(0, (p1 || 1) - 1));
        const b = Math.min(this.rows - 1, Math.max(0, (p2 || this.rows) - 1));
        if (t < b) { this.top = t; this.bottom = b; this.r = 0; this.c = 0; }
        break;
      }
      case 's': this.saved = { r: this.r, c: this.c }; break;
      case 'u': this.r = this.saved.r; this.c = this.saved.c; break;
      case 'm': this._sgr(parts); break;
      case 'h': case 'l': break; // modes: ignore (no alt screen)
      case 'n': break; // DSR: ignore
      default: break;
    }
    this._wrapPending = false;
  }

  _csiPrivate(final, raw) {
    // ignore private modes; handle a few cursor saves
    if (final === 's') this.saved = { r: this.r, c: this.c };
    if (final === 'u') { this.r = this.saved.r; this.c = this.saved.c; }
    if (final === 'r') { this.top = 0; this.bottom = this.rows - 1; this.r = 0; this.c = 0; }
  }

  _sgr(params) {
    if (params.length === 0) params = [0];
    for (let i = 0; i < params.length; i++) {
      let p = params[i];
      if (p === 0) { this.fg = this.bg = -1; this.bold = this.underline = false; }
      else if (p === 1) this.bold = true;
      else if (p === 2) this.bold = false;
      else if (p === 4) this.underline = true;
      else if (p === 24) this.underline = false;
      else if (p === 22) { this.bold = false; this.underline = false; }
      else if (p === 39) this.fg = -1;
      else if (p === 49) this.bg = -1;
      else if (p >= 30 && p <= 37) this.fg = p - 30;
      else if (p >= 40 && p <= 47) this.bg = p - 40;
      else if (p >= 90 && p <= 97) this.fg = TERM_BRIGHT[p - 90];
      else if (p >= 100 && p <= 107) this.bg = TERM_BRIGHT[p - 100];
      else if (p === 38 || p === 48) {
        const isFg = p === 38;
        const mode = params[++i] || 0;
        if (mode === 5) {
          const n = params[++i] || 0;
          if (isFg) this.fg = 256 + n; else this.bg = 256 + n;
        } else if (mode === 2) {
          const rr = params[++i] || 0, gg = params[++i] || 0, bb = params[++i] || 0;
          const key = 1000000 + rr * 65536 + gg * 256 + bb;
          if (isFg) this.fg = key; else this.bg = key;
        }
      }
    }
  }

  // Render to HTML string. Groups consecutive cells with identical style.
  // 输出 = scrollback 历史行 + 当前屏幕行，超出容器高度时出现竖向滚动条。
  renderHTML() {
    const parts = [];
    const sbLen = this.scrollback.length;
    const totalRows = sbLen + this.rows;
    for (let ri = 0; ri < totalRows; ri++) {
      const row = ri < sbLen ? this.scrollback[ri] : this.screen[ri - sbLen];
      const r = ri; // 绝对行号；光标只在屏幕区
      let line = '';
      let cur = null;
      const flush = () => {
        if (cur) { line += '</span>'; cur = null; }
      };
      for (let c = 0; c < this.cols; c++) {
        const cell = row[c];
        const ch = cell.ch === ' ' ? ' ' : escHtml(cell.ch);
        // cursor cell renders inline — always perfectly aligned with text
        if (ri === sbLen + this.r && c === this.c) {
          flush();
          line += `<span class="term-cur">${ch === ' ' ? '&nbsp;' : ch}</span>`;
          continue;
        }
        const style = cellStyle(cell);
        if (style !== cur) {
          flush();
          if (style) { line += `<span style="${style}">`; cur = style; }
        }
        line += ch;
      }
      flush();
      parts.push(line === '' ? '&nbsp;' : line);
    }
    return parts.join('\n');
  }
}

function escHtml(s) {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

function _colorCss(v) {
  if (v == null || v < 0) return null;
  if (v < 16) return TERM_COLORS[v];
  if (v < 512) return xterm256Color(v - 256);   // stored as 256 + index
  if (v >= 1000000) {                          // stored as 1000000 + r<<16|g<<8|b
    const rgb = v - 1000000;
    return `rgb(${(rgb >> 16) & 255},${(rgb >> 8) & 255},${rgb & 255})`;
  }
  return null;
}

function cellStyle(cell) {
  let style = '';
  const fg = _colorCss(cell.fg);
  const bg = _colorCss(cell.bg);
  if (fg) style += `color:${fg};`;
  if (bg) style += `background-color:${bg};`;
  if (cell.bold) style += 'font-weight:bold;';
  if (cell.ul) style += 'text-decoration:underline;';
  return style;
}
