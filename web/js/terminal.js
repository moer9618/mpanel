// Web terminal page: TermEmu + WebSocket bridge to the PTY backend.
const TerminalPage = {
  emu: null,
  ws: null,
  dirty: false,
  renderTimer: null,
  cols: 100,
  rows: 30,

  mount(el) {
    // 文件管理“在此打开终端”会写入 window._termCwd
    this._cwd = window._termCwd || '';
    window._termCwd = '';
    el.innerHTML = `
      <div class="term-wrap">
        <div class="term-toolbar">
          <span id="term-status" class="term-status off">未连接</span>
          <span class="muted fs12">shell 在服务器上以当前面板用户身份运行</span>
          <span class="spacer flex1"></span>
          <button class="btn btn-sm" id="term-reconnect">重新连接</button>
        </div>
        <div id="term-screen" tabindex="0"></div>
        <input id="term-input" style="position:absolute;opacity:0;pointer-events:none" autocomplete="off">
      </div>`;
    const screen = el.querySelector('#term-screen');
    const input = el.querySelector('#term-input');
    this.screen = screen;
    this.input = input;

    this._measure();
    this.emu = new TermEmu(this.cols, this.rows);
    this._scheduleRender();

    screen.addEventListener('click', () => {
      // 用户选中文本时不抢焦点，保留选区
      const sel = window.getSelection();
      if (sel && sel.toString() && screen.contains(sel.anchorNode)) return;
      input.focus();
    });
    screen.addEventListener('keydown', (e) => this._onKeydown(e));
    input.addEventListener('keydown', (e) => this._onKeydown(e));
    input.addEventListener('input', () => this._onInput());
    input.addEventListener('compositionend', () => this._onInput());
    input.addEventListener('paste', (e) => {
      e.preventDefault();
      const text = e.clipboardData.getData('text');
      if (text) this._sendText(text);
      input.value = '';
    });

    el.querySelector('#term-reconnect').onclick = () => this.connect();
    window.addEventListener('resize', () => this._onResize());

    this.connect();
    setTimeout(() => input.focus(), 100);

    // 终端风格的块光标闪烁（~530ms），通过 class 控制 .term-cur 显隐
    this._blinkTimer = setInterval(() => {
      if (this.screen) this.screen.classList.toggle('cur-off');
    }, 530);
  },

  unmount() {
    this.disconnect();
    if (this.renderTimer) { clearTimeout(this.renderTimer); this.renderTimer = null; }
    if (this._blinkTimer) { clearInterval(this._blinkTimer); this._blinkTimer = null; }
  },

  _measure() {
    // approximate cell size for 14px monospace
    const probe = document.createElement('span');
    probe.style.cssText = 'position:absolute;visibility:hidden;font:14px Consolas,monospace';
    probe.textContent = 'MMMMMMMMMM';
    document.body.appendChild(probe);
    const cw = probe.offsetWidth / 10 || 8.4;
    const ch = 19;
    probe.remove();
    const rect = this.screen.getBoundingClientRect();
    this.cw = cw; this.ch = ch;
    // subtract #term-screen padding (10px sides, 8px top/bottom)
    this.cols = Math.max(40, Math.floor((rect.width - 20) / cw));
    this.rows = Math.max(10, Math.floor((rect.height - 16) / ch));
    this.padL = 10; this.padT = 8; // match #term-screen padding
  },

  connect() {
    this.disconnect();
    this.emu = new TermEmu(this.cols, this.rows);
    this._scheduleRender();
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    // 凭据走登录时下发的 panel_auth cookie（浏览器 WS 握手自动携带），
    // token 不放 URL，避免进入访问日志。
    let url = `${proto}//${location.host}${API_BASE}/ws/terminal`;
    if (this._cwd) url += `&cwd=${encodeURIComponent(this._cwd)}`;
    this.setStatus('连接中…', '');
    this.decoder = new TextDecoder();
    try {
      this.ws = new WebSocket(url);
      this.ws.binaryType = 'arraybuffer';
    } catch (e) {
      this.setStatus('连接失败', 'off');
      return;
    }
    this.ws.onopen = () => {
      this.setStatus('已连接', 'on');
      this._sendResize();
      this.emu && this.emu.write('\x1b[?25h');
    };
    this.ws.onclose = (ev) => {
      this.setStatus('已断开', 'off');
      // 1008 = 服务端因会话失效主动断开（被新登录踢出/登出/改密）
      if (ev && ev.code === 1008 && API.token && window.App && App.showLogin) {
        API.clearToken();
        App.showLogin('您的会话已失效（可能是账号在其他设备登录或已登出），请重新登录');
      }
    };
    this.ws.onerror = () => this.setStatus('连接错误', 'off');
    this.ws.onmessage = (ev) => {
      const bytes = new Uint8Array(ev.data);
      this.emu.write(this.decoder.decode(bytes, { stream: true }));
      this._scheduleRender();
    };
  },

  disconnect() {
    if (this.ws) {
      try { this.ws.close(); } catch {}
      this.ws = null;
    }
  },

  setStatus(text, cls) {
    const el = document.querySelector('#term-status');
    if (el) { el.textContent = text; el.className = 'term-status ' + cls; }
  },

  _send(data) {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(data);
    }
  },
  _sendText(text) {
    const bytes = new TextEncoder().encode(text);
    this._send(bytes.buffer);
  },
  _sendResize() {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ type: 'resize', cols: this.cols, rows: this.rows }));
    }
  },

  _scheduleRender() {
    this.dirty = true;
    if (!this.renderTimer) {
      this.renderTimer = setTimeout(() => {
        this.renderTimer = null;
        if (!this.dirty || !this.emu || !this.screen) return;
        // 存在文本选区时暂停重绘，避免 innerHTML 重建清掉选择
        const sel = window.getSelection();
        if (sel && sel.toString() && this.screen.contains(sel.anchorNode)) {
          this.renderTimer = setTimeout(() => { this.renderTimer = null; this._scheduleRender(); }, 200);
          return;
        }
        this.dirty = false;
        // 仅当用户原本停留在底部附近时才跟随到底；上翻查看历史时保持位置
        const nearBottom = this.screen.scrollHeight - this.screen.scrollTop - this.screen.clientHeight < 60;
        this.screen.innerHTML = this.emu.renderHTML();
        // pre-wrap：超长行自动换行，无横向滚动条；竖向滚动条查看历史
        this.screen.style.whiteSpace = 'pre-wrap';
        this.screen.style.overflowX = 'hidden';
        if (nearBottom) this.screen.scrollTop = this.screen.scrollHeight;
      }, 30);
    }
  },

  _onResize() {
    if (!this.screen) return;
    const oldC = this.cols, oldR = this.rows;
    this._measure();
    if (this.cols !== oldC || this.rows !== oldR) {
      this.emu.resize(this.cols, this.rows);
      this._sendResize();
      this._scheduleRender();
    }
  },

  _onInput(e) {
    if (e && e.isComposing) return; // wait for compositionend
    const v = this.input.value;
    if (v) {
      this._sendText(v);
      this.input.value = '';
    }
  },

  _onKeydown(e) {
    // let the hidden input handle printable chars; handle control keys here
    const k = e.key;
    let seq = null;
    if (k === 'Enter') seq = '\r';
    else if (k === 'Backspace') seq = '\x7f';
    else if (k === 'Tab') seq = '\t';
    else if (k === 'Escape') seq = '\x1b';
    else if (k === 'ArrowUp') seq = '\x1b[A';
    else if (k === 'ArrowDown') seq = '\x1b[B';
    else if (k === 'ArrowRight') seq = '\x1b[C';
    else if (k === 'ArrowLeft') seq = '\x1b[D';
    else if (k === 'Home') seq = '\x1b[H';
    else if (k === 'End') seq = '\x1b[F';
    else if (k === 'PageUp') seq = '\x1b[5~';
    else if (k === 'PageDown') seq = '\x1b[6~';
    else if (k === 'Delete') seq = '\x1b[3~';
    else if (k === 'Insert') seq = '\x1b[2~';
    else if (k.length === 1 && e.ctrlKey && !e.altKey && !e.shiftKey) {
      const code = k.toUpperCase().charCodeAt(0);
      if (code >= 64 && code <= 95) seq = String.fromCharCode(code - 64);
    } else if (k.length === 1 && e.altKey) {
      seq = '\x1b' + k;
    } else if (k.length === 1 && !e.ctrlKey && !e.metaKey && e.target === this.screen) {
      // screen focused: forward printable char directly (IME goes via hidden input)
      e.preventDefault();
      this._sendText(k);
      return;
    }
    if (seq !== null) {
      e.preventDefault();
      e.stopPropagation();
      this._sendText(seq);
      return;
    }
  },
};
