// File manager page — aaPanel style.
const FilesPage = {
  cwd: '',       // path relative to file root
  entries: [],
  filter: '',
  searching: false, // true while showing recursive search results
  page: 0,
  PAGE_SIZE: 18,
  timer: null,
  _searchTimer: null,

  mount(el) {
    el.innerHTML = `
      <div class="toolbar">
        <button class="btn btn-sm" id="f-up" title="上级目录"><img class="ibtn" src="icons/arrow-up.svg" width="14" height="14" alt="">上级</button>
        <button class="btn btn-sm" id="f-home" title="根目录"><img class="ibtn" src="icons/home.svg" width="14" height="14" alt="">根目录</button>
        <button class="btn btn-sm" id="f-refresh" title="刷新"><img class="ibtn" src="icons/refresh.svg" width="14" height="14" alt="">刷新</button>
        <span class="toolbar-sep"></span>
        <input type="text" id="f-path" placeholder="输入路径跳转" spellcheck="false" style="width:280px">
        <button class="btn btn-sm" id="f-goto">GO</button>
        <span class="spacer"></span>
        <input type="text" id="f-search" placeholder="搜索文件名" spellcheck="false" style="width:200px">
        <label class="search-deep"><input type="checkbox" id="f-deep">包含子目录</label>
      </div>
      <div class="toolbar">
        <button class="btn btn-sm btn-primary" id="f-mkdir"><img class="ibtn" src="icons/plus.svg" width="14" height="14" alt="">新建目录</button>
        <button class="btn btn-sm" id="f-newfile"><img class="ibtn" src="icons/file.svg" width="14" height="14" alt="">新建文件</button>
        <button class="btn btn-sm" id="f-paste" style="display:none">粘贴</button>
        <label class="btn btn-sm" style="margin:0"><img class="ibtn" src="icons/upload.svg" width="14" height="14" alt="">上传文件<input type="file" id="f-upload" multiple hidden></label>
        <button class="btn btn-sm" id="f-term">终端</button>
        <button class="btn btn-sm" id="f-recycle" title="回收站"><img class="ibtn" src="icons/trash.svg" width="14" height="14" alt="">回收站</button>
        <button class="btn btn-sm" id="f-shares" title="分享管理"><img class="ibtn" src="icons/download.svg" width="14" height="14" alt="">分享</button>
      </div>
      <div class="crumbs" id="f-crumbs"></div>
      <div class="table-wrap"><table>
        <thead><tr>
          <th>文件名</th><th style="width:90px">大小</th><th style="width:80px">权限</th>
          <th style="width:90px">用户</th><th style="width:90px">组</th>
          <th style="width:150px">修改时间</th>
        </tr></thead>
        <tbody id="f-list"></tbody>
      </table></div>
      <div class="pager" id="f-pager"></div>`;

    const $ = (id) => el.querySelector(id);
    $('#f-up').onclick = () => this.up();
    $('#f-home').onclick = () => { this.cwd = ''; this.load(); };
    $('#f-refresh').onclick = () => this.load();
    $('#f-goto').onclick = () => { this.cwd = $('#f-path').value.trim().replace(/^\/+/, ''); this.load(); };
    $('#f-path').addEventListener('keydown', (e) => { if (e.key === 'Enter') { this.cwd = e.target.value.trim().replace(/^\/+/, ''); this.load(); } });
    this._els = { search: $('#f-search'), deep: $('#f-deep') };
    this._els.search.addEventListener('input', () => this.onSearchInput());
    this._els.deep.addEventListener('change', () => this.onSearchInput());
    $('#f-mkdir').onclick = () => this.mkdir();
    $('#f-newfile').onclick = () => this.newFile();
    $('#f-upload').onchange = (e) => this.uploadFiles(e.target.files);
    $('#f-upload').addEventListener('click', () => $('#f-upload').value = '');
    $('#f-term').onclick = () => {
      window._termCwd = this.cwd || '';
      navTo('terminal');
    };
    $('#f-recycle').onclick = () => this.recycleDialog();
    $('#f-shares').onclick = () => this.sharesDialog();
    $('#f-paste').onclick = () => this.paste();

    // drag files anywhere over the page -> show upload overlay
    const overlay = document.createElement('div');
    overlay.className = 'drop-overlay hidden';
    overlay.innerHTML = `<div class="drop-overlay-box">
      <img src="icons/upload.svg" width="44" height="44" alt="">
      <div>松开以上传到当前目录</div></div>`;
    document.body.appendChild(overlay);
    this.overlay = overlay;

    let dragDepth = 0;
    const hasFiles = (e) => e.dataTransfer && [...e.dataTransfer.types].includes('Files');
    el.addEventListener('dragenter', (e) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      dragDepth++;
      overlay.classList.remove('hidden');
    });
    el.addEventListener('dragover', (e) => {
      if (hasFiles(e)) e.preventDefault();
    });
    el.addEventListener('dragleave', (e) => {
      if (!hasFiles(e)) return;
      if (--dragDepth <= 0) { dragDepth = 0; overlay.classList.add('hidden'); }
    });
    el.addEventListener('drop', (e) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      dragDepth = 0;
      overlay.classList.add('hidden');
      if (e.dataTransfer.files.length) this.uploadFiles(e.dataTransfer.files);
    });

    // right-click context menu (Windows style)
    el.querySelector('.table-wrap').addEventListener('contextmenu', (e) => {
      e.preventDefault();
      const tr = e.target.closest('#f-list tr');
      if (tr && tr.dataset.i != null && this._pageEntries) {
        const ent = this._pageEntries[parseInt(tr.dataset.i, 10)];
        if (ent) {
          this.showMenu(e.clientX, e.clientY, this.fileMenuItems(ent));
          return;
        }
      }
      this.showMenu(e.clientX, e.clientY, this.emptyMenuItems());
    });
    if (!this._menuBound) {
      this._menuBound = true;
      document.addEventListener('click', () => this.closeMenu());
      document.addEventListener('keydown', (e) => { if (e.key === 'Escape') this.closeMenu(); });
      window.addEventListener('blur', () => this.closeMenu());
      window.addEventListener('scroll', () => this.closeMenu(), true);
    }

    this.cwd = localStorage.getItem('files.cwd') || '';
    this.load();
  },

  unmount() {
    if (this.timer) { clearInterval(this.timer); this.timer = null; }
    if (this._searchTimer) { clearTimeout(this._searchTimer); this._searchTimer = null; }
    this.closeMenu();
    if (this.overlay) { this.overlay.remove(); this.overlay = null; }
  },

  onSearchInput() {
    const q = this._els.search.value.trim();
    this.filter = q.toLowerCase();
    this.page = 0;
    if (!q) {
      this.searching = false;
      if (this._searchTimer) { clearTimeout(this._searchTimer); this._searchTimer = null; }
      this.load();
      return;
    }
    if (!this._els.deep.checked) {
      this.searching = false;
      if (this._searchTimer) { clearTimeout(this._searchTimer); this._searchTimer = null; }
      this.renderList();
      return;
    }
    if (this._searchTimer) clearTimeout(this._searchTimer);
    this._searchTimer = setTimeout(() => this.doSearch(q), 300);
  },

  async doSearch(q) {
    try {
      const d = await API.get('/files/search?path=' + encodeURIComponent(this.cwd) + '&q=' + encodeURIComponent(q));
      if (this._els.search.value.trim().toLowerCase() !== q.toLowerCase()) return; // stale
      this.searching = true;
      this.entries = d.entries || [];
      this.page = 0;
      this.renderList();
    } catch (e) {
      toast(e.message, false);
    }
  },

  clearSearch() {
    this.searching = false;
    this.filter = '';
    if (this._els) { this._els.search.value = ''; this._els.deep.checked = false; }
  },

  async load() {
    try {
      const d = await API.get('/files/list?path=' + encodeURIComponent(this.cwd));
      document.getElementById('f-path').value = this.cwd;
      this.page = 0;
      this.searching = false;
      this.entries = d.entries || [];
      try { localStorage.setItem('files.cwd', this.cwd); } catch (_) {}
      this.renderCrumbs(d.root);
      this.renderList();
      const pb = document.getElementById('f-paste');
      if (pb) pb.style.display = this._copy ? '' : 'none';
    } catch (e) {
      toast(e.message, false);
    }
  },

  renderCrumbs(root) {
    const el = document.getElementById('f-crumbs');
    const parts = this.cwd ? this.cwd.split('/').filter(Boolean) : [];
    let html = `<a data-p=""><img class="ibtn-sm" src="icons/home.svg" width="13" height="13" alt="">${esc(root || '/')}</a>`;
    let acc = '';
    parts.forEach(p => {
      acc = acc ? acc + '/' + p : p; // cwd 是相对 file_root 的路径，不带前导斜杠
      html += `<span class="sep">/</span><a data-p="${esc(acc)}">${esc(p)}</a>`;
    });
    el.innerHTML = html;
    el.querySelectorAll('a').forEach(a => {
      a.onclick = () => { this.cwd = a.dataset.p; this.load(); };
    });
  },

  // full path of an entry for operations (search results carry .path)
  entryPath(e) {
    return this.searching ? (e.path || e.name) : this.join(this.cwd, e.name);
  },

  // display name: search results show path relative to cwd
  entryDisplay(e) {
    if (!this.searching) return e.name;
    let disp = e.path || e.name;
    if (this.cwd && disp.startsWith(this.cwd + '/')) disp = disp.slice(this.cwd.length + 1);
    return disp;
  },

  renderList() {
    const tb = document.getElementById('f-list');
    const q = this.filter;
    const all = (!this.searching && q) ? this.entries.filter(e => e.name.toLowerCase().includes(q)) : this.entries;
    const pages = Math.max(1, Math.ceil(all.length / this.PAGE_SIZE));
    if (this.page >= pages) this.page = pages - 1;
    const entries = all.slice(this.page * this.PAGE_SIZE, (this.page + 1) * this.PAGE_SIZE);
    if (!entries.length) {
      tb.innerHTML = `<tr><td colspan="6" class="muted empty-tip" style="padding:0">${this.searching || q ? '没有匹配的文件' : '空目录'}</td></tr>`;
      this.renderPager(all.length);
      return;
    }
    this.renderPager(all.length);
    this._pageEntries = entries;
    tb.innerHTML = entries.map((e, i) => {
      const icon = e.is_symlink ? 'link' : e.is_dir ? 'folder' : 'file';
      const link = e.is_symlink ? ' <span class="pill muted">链接</span>' : '';
      const p = this.entryPath(e);
      const disp = this.entryDisplay(e);
      const nameHtml = e.is_dir
        ? `<a href="#" data-open="${esc(p)}" class="fname"><img class="ficon" src="icons/${icon}.svg" width="16" height="16" alt="">${esc(disp)}</a>${link}`
        : `<span class="fname"><img class="ficon" src="icons/${icon}.svg" width="16" height="16" alt="">${esc(disp)}</span>${link}`;
      const perm = e.perm ? e.perm.replace(/^0/, '') : '-';
      const mtime = (e.mod_time || '').slice(0, 16).replace('T', ' ');
      return `<tr data-i="${i}">
        <td>${nameHtml}</td>
        <td>${e.is_dir ? '-' : fmtBytes(e.size)}</td>
        <td class="mono">${esc(perm)}</td>
        <td>${esc(e.owner || '-')}</td>
        <td>${esc(e.group || '-')}</td>
        <td class="muted">${esc(mtime)}</td>
      </tr>`;
    }).join('');

    tb.querySelectorAll('[data-open]').forEach(a => {
      a.onclick = (ev) => {
        ev.preventDefault();
        this.cwd = a.dataset.open;
        this.clearSearch();
        this.load();
      };
    });
  },

  // ---------- 右键菜单 ----------

  showMenu(x, y, items) {
    this.closeMenu();
    const m = document.createElement('div');
    m.className = 'ctx-menu';
    items.forEach(it => {
      if (it === '-') {
        const sep = document.createElement('div');
        sep.className = 'ctx-sep';
        m.appendChild(sep);
        return;
      }
      const d = document.createElement('div');
      d.className = 'ctx-item' + (it.danger ? ' ctx-danger' : '');
      d.innerHTML = (it.icon
        ? `<img class="ctx-ico" src="icons/${it.icon}.svg" width="14" height="14" alt="">`
        : '') + esc(it.label);
      d.onclick = () => { this.closeMenu(); it.fn(); };
      m.appendChild(d);
    });
    document.body.appendChild(m);
    const r = m.getBoundingClientRect();
    m.style.left = Math.max(4, Math.min(x, window.innerWidth - r.width - 8)) + 'px';
    m.style.top = Math.max(4, Math.min(y, window.innerHeight - r.height - 8)) + 'px';
    this.menuEl = m;
  },

  closeMenu() {
    if (this.menuEl) { this.menuEl.remove(); this.menuEl = null; }
  },

  fileMenuItems(ent) {
    const p = this.entryPath(ent);
    const items = [];
    if (ent.is_dir && this._copy) items.push({ label: '粘贴到此处', icon: 'download', fn: () => this.paste(p) });
    if (!ent.is_dir) {
      items.push({ label: '下载', icon: 'download', fn: () => this.download(p) });
      items.push({ label: '编辑', icon: 'pencil', fn: () => this.editFile(p) });
    }
    items.push({ label: '权限', icon: 'lock', fn: () => this.chmod(p, ent.name, ent.perm) });
    items.push({ label: '重命名', icon: 'rename', fn: () => this.rename(p, ent.name) });
    items.push({ label: '压缩', icon: 'box', fn: () => this.compressDialog(p) });
    if (!ent.is_dir && /\.(zip|7z|tar|tar\.gz|tgz|rar)$/i.test(ent.name)) {
      items.push({ label: '解压/解密', icon: 'download', fn: () => this.extractDialog(p) });
    }
    items.push({ label: '分享', icon: 'download', fn: () => this.shareDialog(p, ent.is_dir) });
    items.push({ label: '复制', icon: ent.is_dir ? 'folder' : 'file', fn: () => { this._copy = { path: p, name: ent.name, is_dir: ent.is_dir }; const pb = document.getElementById('f-paste'); if (pb) pb.style.display = ''; toast('已复制：' + ent.name); } });
    items.push({ label: '属性', icon: 'file', fn: () => this.propertiesDialog(p) });
    items.push('-');
    items.push({ label: '删除', icon: 'trash', danger: true, fn: () => this.remove(p, ent.is_dir) });
    return items;
  },

  emptyMenuItems() {
    const items = [];
    if (this._copy) items.push({ label: '粘贴', icon: 'download', fn: () => this.paste() });
    items.push(
      { label: '新建文件', icon: 'file', fn: () => this.newFile() },
      { label: '新建目录', icon: 'folder', fn: () => this.mkdir() },
      { label: '上传文件', icon: 'upload', fn: () => document.getElementById('f-upload').click() },
      '-',
      { label: '刷新', icon: 'refresh', fn: () => this.load() },
    );
    return items;
  },

  renderPager(total) {
    const el = document.getElementById('f-pager');
    if (!el) return;
    const pages = Math.ceil(total / this.PAGE_SIZE);
    if (pages <= 1) { el.innerHTML = ''; return; }
    renderPager(el, { page: this.page + 1, pages, total, onPage: (p) => { this.page = p - 1; this.renderList(); } });
  },

  join(base, name) {
    return base ? base.replace(/\/+$/, '') + '/' + name : name;
  },

  up() {
    const parts = this.cwd.split('/').filter(Boolean);
    parts.pop();
    this.cwd = parts.join('/');
    this.load();
  },

  // nameDialog shows a custom input modal (replaces window.prompt).
  nameDialog(title, def, cb) {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <label style="margin-top:0">名称</label>
      <input type="text" id="nd-name" value="${esc(def || '')}" spellcheck="false" class="w100">
      <div class="error-text" id="nd-err"></div>
      <div style="margin-top:14px;text-align:right">
        <button class="btn" id="nd-cancel">取消</button>
        <button class="btn btn-primary" id="nd-ok">确定</button>
      </div>`;
    openModal(title, wrap, true);
    const inp = wrap.querySelector('#nd-name');
    const err = wrap.querySelector('#nd-err');
    const submit = () => {
      const v = inp.value.trim();
      if (!v) { err.textContent = '名称不能为空'; inp.focus(); return; }
      if (v.includes('/') || v.includes('\\')) { err.textContent = '名称不能包含路径分隔符'; inp.focus(); return; }
      closeModal();
      cb(v);
    };
    wrap.querySelector('#nd-cancel').onclick = closeModal;
    wrap.querySelector('#nd-ok').onclick = submit;
    inp.addEventListener('keydown', (e) => { if (e.key === 'Enter') submit(); });
    setTimeout(() => { inp.focus(); inp.select(); }, 50);
  },

  mkdir() {
    this.nameDialog('新建目录', '', (name) => {
      API.post('/files/mkdir', { path: this.join(this.cwd, name) })
        .then(() => { toast('已创建'); this.load(); })
        .catch(e => toast(e.message, false));
    });
  },

  newFile() {
    this.nameDialog('新建文件', '', (name) => {
      this.editFile(this.join(this.cwd, name), true);
    });
  },

  _langOf(path) {
    const name = (path.split('/').pop() || '').toLowerCase();
    if (name === 'dockerfile') return 'sh';
    const ext = name.includes('.') ? name.split('.').pop() : '';
    const map = { js: 'c', mjs: 'c', cjs: 'c', jsx: 'c', ts: 'c', tsx: 'c', json: 'c', go: 'c', rs: 'c', java: 'c', c: 'c', h: 'c', cpp: 'c', cc: 'c', cxx: 'c', cs: 'c', php: 'c', sql: 'c', css: 'css', scss: 'css', less: 'css', html: 'html', htm: 'html', xml: 'html', vue: 'html', svg: 'html', py: 'py', rb: 'py', sh: 'sh', bash: 'sh', zsh: 'sh', yml: 'yaml', yaml: 'yaml', ini: 'ini', conf: 'ini', cfg: 'ini', env: 'ini', toml: 'ini', properties: 'ini' };
    return map[ext] || 'text';
  },

  _highlightCode(text, lang) {
    const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;');
    let src = esc(text);
    if (lang === 'html') {
      return src
        .replace(/(&lt;!--[\s\S]*?-->)/g, m => `<span class="tok-c">${m}</span>`)
        .replace(/(&lt;\/?)([a-zA-Z][\w:-]*)/g, (m, a, b) => a + `<span class="tok-t">${b}</span>`)
        .replace(/([a-zA-Z_:][\w:.-]*)(=)("[^"]*"|'[^']*')/g, (m, a, eq, v) => `<span class="tok-v">${a}</span>${eq}<span class="tok-s">${v}</span>`);
    }
    if (lang === 'css') {
      return src
        .replace(/(\/\*[\s\S]*?\*\/)/g, m => `<span class="tok-c">${m}</span>`)
        .replace(/([a-zA-Z-]+)(\s*:)/g, (m, a, c) => `<span class="tok-f">${a}</span>${c}`)
        .replace(/#[0-9a-fA-F]{3,8}\b/g, m => `<span class="tok-n">${m}</span>`)
        .replace(/"[^"]*"|'[^']*'/g, m => `<span class="tok-s">${m}</span>`);
    }
    const stash = [];
    const put = (cls, m) => { stash.push(`<span class="tok-${cls}">${m}</span>`); return `\u0000S${stash.length - 1}S\u0000`; };
    const rep = (re, cls) => { if (re) src = src.replace(re, m => put(cls, m)); };
    const strings = [/"(?:\\.|[^"\\\n])*"/g, /'(?:\\.|[^'\\\n])*'/g, /`(?:\\.|[^`\\])*`/g];
    const kwC = /\b(?:const|let|var|function|return|if|else|for|while|do|switch|case|break|continue|new|delete|typeof|instanceof|in|of|try|catch|finally|throw|class|extends|super|this|null|undefined|true|false|void|yield|async|await|import|export|from|default|static|get|set|public|private|protected|package|interface|implements|enum|struct|func|go|defer|chan|select|map|fn|mut|impl|trait|where|unsafe|mod|use|pub|crate|self|Self|macro_rules|println|print|echo|require|include|namespace|final|abstract|synchronized|volatile|transient|native|throws|def|elif|except|with|as|pass|raise|global|nonlocal|assert|del|lambda|match|loop|move|ref|dyn|union|extern|resume)\b/g;
    const kwPy = /\b(?:def|class|return|if|elif|else|for|while|in|not|and|or|is|None|True|False|import|from|as|with|try|except|finally|raise|lambda|yield|global|nonlocal|pass|break|continue|assert|del|print)\b/g;
    const kwSh = /\b(?:if|then|else|elif|fi|for|while|do|done|case|esac|function|in|select|until|echo|cd|export|local|return|exit|set|unset|shift|read|test|trap|source|alias|sudo|apt|yum|dnf|brew|node|npm|python3?|go|docker|git|mkdir|rm|cp|mv|cat|grep|sed|awk|curl|wget)\b/g;
    let comments = [], kw = null;
    if (lang === 'c' || lang === 'py' || lang === 'sql') {
      comments = lang === 'py' ? [/(#[^\n]*)/g] : lang === 'sql' ? [/(--[^\n]*)/g, /\/\*[\s\S]*?\*\//g] : [/(\/\/[^\n]*)/g, /\/\*[\s\S]*?\*\//g];
      kw = lang === 'py' ? kwPy : kwC;
    } else if (lang === 'sh' || lang === 'yaml' || lang === 'ini') {
      comments = lang === 'ini' ? [/(#[^\n]*|;[^\n]*)/g] : [/(#[^\n]*)/g];
      kw = lang === 'sh' ? kwSh : null;
    }
    strings.forEach(re => rep(re, 's'));
    comments.forEach(re => rep(re, 'c'));
    if (kw) rep(kw, 'k');
    rep(/\b\d+(?:\.\d+)?\b/g, 'n');
    return src.replace(/\u0000S(\d+)S\u0000/g, (m, i) => stash[i]);
  },

  async editFile(path, isNew) {
    let content = '';
    if (!isNew) {
      try {
        const d = await API.get('/files/read?path=' + encodeURIComponent(path));
        content = d.content;
        if (d.truncated) toast('文件过大，仅显示前 2MB', false);
      } catch (e) {
        toast(e.message + '（仅支持文本文件编辑）', false);
        return;
      }
    }
    const lang = this._langOf(path);
    const useHl = lang !== 'text' && content.length <= 200000;
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="muted mono" style="margin-bottom:8px;word-break:break-all">${esc(path)}</div>
      ${useHl ? `<div class="code-editor"><pre id="ed-hl" class="code-hl"></pre><textarea id="ed-text" class="code-input" spellcheck="false"></textarea></div>` : `<textarea id="ed-text" style="width:100%;height:55vh"></textarea>`}
      <div style="margin-top:10px;text-align:right">
        <button class="btn" id="ed-cancel">取消</button>
        <button class="btn btn-primary" id="ed-save">保存</button>
      </div>`;
    openModal(isNew ? '新建文件' : '编辑文件', wrap, true);
    const ta = wrap.querySelector('#ed-text');
    ta.value = content;
    const hl = wrap.querySelector('#ed-hl');
    if (hl) {
      const renderHl = () => { hl.innerHTML = this._highlightCode(ta.value, lang); };
      renderHl();
      ta.addEventListener('input', renderHl);
      ta.addEventListener('scroll', () => { hl.scrollTop = ta.scrollTop; hl.scrollLeft = ta.scrollLeft; });
    }
    wrap.querySelector('#ed-cancel').onclick = closeModal;
    wrap.querySelector('#ed-save').onclick = async () => {
      try {
        await API.put('/files/write', { path, content: ta.value });
        toast('已保存');
        closeModal();
        this.load();
      } catch (e) { toast(e.message, false); }
    };
  },

  rename(path, name) {
    this.nameDialog('重命名', name, (to) => {
      if (to === name) return;
      const parent = path.split('/').slice(0, -1).join('/');
      const toPath = (parent ? parent + '/' : '') + to;
      API.post('/files/rename', { from: path, to: toPath })
        .then(() => { toast('已重命名'); this.load(); })
        .catch(e => toast(e.message, false));
    });
  },

  chmod(path, name, perm) {
    // octal digits -> per-who rwx bits
    const digits = (perm || '0644').replace(/^0/, '').padStart(3, '0').slice(-3);
    const bits = [4, 2, 1];
    const has = (d, b) => (parseInt(d, 8) & b) !== 0;
    const row = (label, who, idx) => `<div class="perm-row"><span class="perm-who">${label}</span>` +
      ['r', 'w', 'x'].map((k, i) =>
        `<label class="perm-check"><input type="checkbox" data-who="${who}" data-bit="${bits[i]}" ${has(digits[idx], bits[i]) ? 'checked' : ''}>${k}</label>`
      ).join('') + '</div>';
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="muted mono" style="margin-bottom:10px;word-break:break-all">${esc(path)}</div>
      <div class="perm-grid">
        ${row('所有者', 'u', 0)}
        ${row('组用户', 'g', 1)}
        ${row('其他人', 'o', 2)}
      </div>
      <div style="margin-top:12px;text-align:right">
        <button class="btn" id="pm-cancel">取消</button>
        <button class="btn btn-primary" id="pm-save">保存</button>
      </div>`;
    openModal('修改权限 - ' + name, wrap, true);
    wrap.querySelector('#pm-cancel').onclick = closeModal;
    wrap.querySelector('#pm-save').onclick = async () => {
      let mode = 0;
      wrap.querySelectorAll('.perm-check input').forEach(cb => {
        if (cb.checked) mode += parseInt(cb.dataset.bit) * (cb.dataset.who === 'u' ? 64 : cb.dataset.who === 'g' ? 8 : 1);
      });
      try {
        await API.post('/files/chmod', { path, mode: mode.toString(8) });
        toast('权限已更新');
        closeModal();
        this.load();
      } catch (e) { toast(e.message, false); }
    };
  },

  async remove(path, isDir) {
    confirmDialog('移入回收站', `将 ${path}${isDir ? '（目录）' : ''} 移入回收站？30 天后自动彻底删除`, async () => {
      try {
        await API.del('/files/delete?path=' + encodeURIComponent(path));
        toast('已移入回收站'); this.load();
      } catch (e) {
        if (e.message.includes('not empty')) {
          confirmDialog('移入回收站', '目录非空，是否递归移入回收站？', async () => {
            try {
              await API.del('/files/delete?path=' + encodeURIComponent(path) + '&force=true');
              toast('已移入回收站'); this.load();
            } catch (e2) { toast(e2.message, false); }
          });
        } else {
          toast(e.message, false);
        }
      }
    }, true);
  },

  paste(dir) {
    if (!this._copy) return;
    const src = this._copy;
    API.post('/files/copy', { from: src.path, dir: dir || this.cwd })
      .then(() => { toast('已粘贴'); this.load(); })
      .catch(e => toast(e.message, false));
  },

  async propertiesDialog(path) {
    const wrap = document.createElement('div');
    wrap.innerHTML = `<div class="ldg" style="padding:20px;text-align:center">加载中…</div>`;
    openModal('属性', wrap, true);
    try {
      const e = await API.get('/files/stat?path=' + encodeURIComponent(path));
      const fmtSize = (n) => (n == null ? '-' : fmtBytes(n));
      const mtime = e.mod_time ? new Date(e.mod_time).toLocaleString() : '-';
      const type = e.is_symlink ? '符号链接' : (e.is_dir ? '文件夹' : '文件');
      const owner = (e.owner || '-') + (e.uid != null && e.uid >= 0 ? ` (UID: ${e.uid})` : '');
      const group = (e.group || '-') + (e.gid != null && e.gid >= 0 ? ` (GID: ${e.gid})` : '');
      wrap.innerHTML = `
        <div class="info-list" style="margin-top:4px">
          <div class="row"><span class="k">完整路径</span><span class="v mono" style="word-break:break-all">${esc(e.abs || ('/' + (e.path || path)))}</span></div>
          <div class="row"><span class="k">类型</span><span class="v">${type}</span></div>
          <div class="row"><span class="k">大小</span><span class="v">${fmtSize(e.size)}</span></div>
          <div class="row"><span class="k">权限</span><span class="v mono">${esc(e.mode || '')} (${esc(e.perm || '')})</span></div>
          <div class="row"><span class="k">所有者</span><span class="v">${esc(owner)}</span></div>
          <div class="row"><span class="k">组</span><span class="v">${esc(group)}</span></div>
          <div class="row"><span class="k">修改时间</span><span class="v">${esc(mtime)}</span></div>
        </div>`;
    } catch (err) {
      wrap.innerHTML = `<div class="muted" style="padding:20px;text-align:center">${esc(err.message || String(err))}</div>`;
    }
  },

  async download(path) {
    try {
      const res = await fetch(API_BASE + '/files/download?path=' + encodeURIComponent(path), {
        headers: { 'Authorization': 'Bearer ' + API.token },
      });
      if (!res.ok) throw new Error((await res.json()).error || 'download failed');
      const blob = await res.blob();
      const a = document.createElement('a');
      a.href = URL.createObjectURL(blob);
      a.download = path.split('/').pop();
      a.click();
      URL.revokeObjectURL(a.href);
    } catch (e) { toast(e.message, false); }
  },

  recycleDialog() {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div style="display:flex;gap:8px;margin-bottom:10px;flex-wrap:wrap">
        <input id="rc-q" class="set-input" placeholder="搜索名称/原路径" spellcheck="false" style="flex:1;min-width:180px">
        <select id="rc-sort" class="set-input" style="width:170px">
          <option value="time_desc">删除时间 新→旧</option>
          <option value="time_asc">删除时间 旧→新</option>
          <option value="name">名称</option>
          <option value="size_desc">大小 大→小</option>
        </select>
        <button class="btn btn-sm btn-danger" id="rc-empty">清空回收站</button>
      </div>
      <div id="rc-list" class="ldg" style="padding:8px 0;text-align:center">加载中…</div>`;
    openModal('回收站（30 天自动彻底删除）', wrap, true, 'modal-lg');
    const box = wrap.querySelector('#rc-list');
    const q = wrap.querySelector('#rc-q');
    const sortSel = wrap.querySelector('#rc-sort');
    const emptyBtn = wrap.querySelector('#rc-empty');
    let items = [];
    let page = 0;
    const PAGE = 15;
    const render = () => {
      const kw = (q.value || '').trim().toLowerCase();
      let list = items.filter(it => !kw || (it.name || '').toLowerCase().includes(kw) || (it.orig_path || '').toLowerCase().includes(kw));
      const mode = sortSel.value;
      list = [...list].sort((a, b) => {
        if (mode === 'time_asc') return (a.deleted_at || 0) - (b.deleted_at || 0);
        if (mode === 'name') return (a.name || '').localeCompare(b.name || '');
        if (mode === 'size_desc') return (b.size || 0) - (a.size || 0);
        return (b.deleted_at || 0) - (a.deleted_at || 0);
      });
      if (!list.length) { box.innerHTML = '<div class="empty-tip">没有匹配的回收站项目</div>'; box._dtPage = 0; return; }
      const now = Date.now() / 1000;
      dataTable(box, {
        head: ['名称', '原路径', '大小', '删除时间', '操作'],
        rows: list,
        pageSize: PAGE,
        rowFn: (it) => {
          const dt = it.deleted_at ? new Date(it.deleted_at * 1000).toLocaleString() : '-';
          const age = it.deleted_at ? Math.max(0, Math.floor((now - it.deleted_at) / 86400)) : 0;
          return `<td class="mono" title="${esc(it.name)}">${esc(it.name)}${it.is_dir ? ' /' : ''}</td><td class="mono muted" title="${esc(it.orig_path)}">${esc(it.orig_path)}</td><td>${fmtBytes(it.size || 0)}</td><td class="muted">${esc(dt)}<div class="muted fs11">${age} 天前</div></td><td><button class="btn btn-sm" data-rc-restore="${esc(it.id)}">恢复</button> <button class="btn btn-sm btn-danger" data-rc-del="${esc(it.id)}">删除</button></td>`;
        },
        after: (el, tbody) => {
          tbody.querySelectorAll('[data-rc-restore]').forEach(b => b.onclick = async () => {
            try { await API.post('/files/recycle/restore', { id: b.dataset.rcRestore }); toast('已恢复'); load(); this.load(); } catch (e) { toast(e.message, false); }
          });
          tbody.querySelectorAll('[data-rc-del]').forEach(b => b.onclick = async () => {
            confirmDialog('彻底删除', '确定彻底删除该回收站项目？此操作不可恢复。', async () => {
              try { await API.post('/files/recycle/delete', { id: b.dataset.rcDel }); toast('已彻底删除'); load(); } catch (e) { toast(e.message, false); }
            }, true);
          });
        },
      });
    };
    const load = async () => {
      try {
        const d = await API.get('/files/recycle');
        items = d.items || [];
        if (!items.length) { box.innerHTML = '<div class="muted" style="padding:20px;text-align:center">回收站为空</div>'; return; }
        render();
      } catch (e) { box.innerHTML = `<div class="muted" style="padding:20px;text-align:center">${esc(e.message)}</div>`; }
    };
    q.addEventListener('input', () => { box._dtPage = 0; render(); });
    sortSel.addEventListener('change', () => { box._dtPage = 0; render(); });
    emptyBtn.onclick = () => {
      confirmDialog('清空回收站', '确定彻底删除回收站中的所有项目？此操作不可恢复。', async () => {
        try { await API.post('/files/recycle/empty'); items = []; page = 0; box.innerHTML = '<div class="muted" style="padding:20px;text-align:center">回收站为空</div>'; toast('回收站已清空'); } catch (e) { toast(e.message, false); }
      }, true);
    };
    load();
  },

  shareDialog(path, isDir) {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="muted mono" style="margin-bottom:10px;word-break:break-all">${esc(path)}${isDir ? '（目录，将打包 zip 下载）' : ''}</div>
      <label style="margin-top:0">分享时长</label>
      <select id="fs-dur" class="set-input">
        <option value="1">1 小时</option>
        <option value="24" selected>24 小时</option>
        <option value="168">7 天</option>
        <option value="720">30 天</option>
        <option value="0">永久</option>
        <option value="custom">自定义…</option>
      </select>
      <div id="fs-custom" style="display:none;margin-top:8px">
        <label>自定义小时数</label>
        <input id="fs-hours" type="number" class="set-input" min="1" max="8760" value="48">
      </div>
      <div class="error-text mt8" id="fs-err"></div>
      <div style="margin-top:14px;text-align:right"><button class="btn" id="fs-cancel">取消</button><button class="btn btn-primary" id="fs-ok">生成链接</button></div>`;
    openModal('分享', wrap, true);
    this.load();
    const dur = wrap.querySelector('#fs-dur');
    const cust = wrap.querySelector('#fs-custom');
    dur.onchange = () => { cust.style.display = dur.value === 'custom' ? 'block' : 'none'; };
    wrap.querySelector('#fs-cancel').onclick = closeModal;
    wrap.querySelector('#fs-ok').onclick = async () => {
      const err = wrap.querySelector('#fs-err'); err.textContent = '';
      const hours = parseFloat(dur.value === 'custom' ? wrap.querySelector('#fs-hours').value : dur.value);
      if (hours < 0 || hours > 8760) { err.textContent = '时长需在 0~8760 小时之间（0=永久）'; return; }
      try {
        const d = await API.post('/files/share', { path, hours });
        const url = location.origin + d.url;
        wrap.innerHTML = `
          <div class="muted mb8">分享链接（${isDir ? '目录 zip' : '文件'}，${hours > 0 ? hours + ' 小时后失效' : '永久有效'}）：</div>
          <input class="set-input" id="fs-link" readonly value="${esc(url)}" onclick="this.select()">
          <div style="margin-top:14px;text-align:right"><button class="btn" id="fs-copy">复制链接</button><button class="btn" id="fs-close">关闭</button></div>`;
        wrap.querySelector('#fs-copy').onclick = async () => {
          try { await navigator.clipboard.writeText(url); toast('已复制'); } catch (e) { toast('复制失败，请手动复制', false); }
        };
        wrap.querySelector('#fs-close').onclick = closeModal;
      } catch (e) { err.textContent = e.message; }
    };
  },

  sharesDialog() {
    const wrap = document.createElement('div');
    wrap.innerHTML = `<div id="fs-list" class="ldg" style="padding:16px;text-align:center">加载中…</div>`;
    openModal('分享管理', wrap, true, 'modal-lg');
    const box = wrap.querySelector('#fs-list');
    const load = async () => {
      try {
        const d = await API.get('/files/shares');
        const items = d.items || [];
        if (!items.length) { box.innerHTML = '<div class="empty-tip">暂无分享</div>'; return; }
        dataTable(box, {
          head: ['名称', '类型', '过期时间', '链接', '操作'],
          rows: items,
          rowFn: (it) => {
            const exp = it.expires_at ? new Date(it.expires_at * 1000).toLocaleString() : '永久';
            const url = location.origin + API_BASE + '/files/share/' + it.token;
            return `<td class="mono" title="${esc(it.path)}">${esc(it.name || it.path)}${it.is_dir ? ' /' : ''}</td><td>${it.is_dir ? '目录' : '文件'}</td><td class="muted">${esc(exp)}</td><td class="mono" style="font-size:12px;word-break:break-all"><a href="${esc(url)}" target="_blank" rel="noopener">${esc(url)}</a></td><td><button class="btn btn-sm btn-danger" data-fs-del="${esc(it.token)}">撤销</button></td>`;
          },
          empty: '暂无分享',
          after: (el, tbody) => {
            tbody.querySelectorAll('[data-fs-del]').forEach(b => b.onclick = async () => {
              try { await API.del('/files/share/' + b.dataset.fsDel); toast('已撤销'); load(); } catch (e) { toast(e.message, false); }
            });
          },
        });
      } catch (e) { box.innerHTML = `<div class="muted" style="padding:20px;text-align:center">${esc(e.message)}</div>`; }
    };
    load();
  },

  compressDialog(path) {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="muted mono" style="margin-bottom:10px;word-break:break-all">${esc(path)}</div>
      <label style="margin-top:0">压缩格式</label>
      <select id="fz-format" class="set-input"><option value="zip">ZIP（可加密）</option><option value="7z">7z（可加密）</option><option value="tar.gz">tar.gz（不加密）</option><option value="tar">tar（不加密）</option></select>
      <label>密码（可选，仅 zip/7z）</label>
      <input id="fz-pass" type="password" class="set-input" placeholder="留空不加密" autocomplete="new-password" data-1p-ignore="true" data-lpignore="true" spellcheck="false">
      <div class="muted" style="font-size:12px;margin-top:6px">压缩包将生成在该文件/目录的同级目录</div>
      <div class="error-text mt8" id="fz-err"></div>
      <div style="margin-top:14px;text-align:right"><button class="btn" id="fz-cancel">取消</button><button class="btn btn-primary" id="fz-ok">开始压缩</button></div>`;
    openModal('压缩', wrap, true);
    this.load();
    wrap.querySelector('#fz-cancel').onclick = closeModal;
    wrap.querySelector('#fz-ok').onclick = async () => {
      const err = wrap.querySelector('#fz-err'); err.textContent = '';
      try {
        const d = await API.post('/files/compress', { path, format: wrap.querySelector('#fz-format').value, password: wrap.querySelector('#fz-pass').value });
        toast('已压缩到 ' + ((d.path || '').split('/').pop() || 'archive'));
        closeModal(); this.clearSearch(); this.load();
      } catch (e) { err.textContent = e.message; }
    };
  },

  extractDialog(path) {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="muted mono" style="margin-bottom:10px;word-break:break-all">${esc(path)}</div>
      <label style="margin-top:0">解压方式</label>
      <select id="fz-mode" class="set-input"><option value="new">创建新目录解压（同名文件夹，重名自动 -extracted-N）</option><option value="current">解压到当前文件夹（覆盖同名文件）</option></select>
      <label>解压密码（可选）</label>
      <input id="fz-pass" type="password" class="set-input" placeholder="加密压缩包必填" autocomplete="new-password" data-1p-ignore="true" data-lpignore="true" spellcheck="false">
      <div class="muted" style="font-size:12px;margin-top:6px">新建目录模式不会覆盖已有目录；当前文件夹模式会覆盖同名文件；tar 系列不支持密码</div>
      <div class="error-text mt8" id="fz-err"></div>
      <div style="margin-top:14px;text-align:right"><button class="btn" id="fz-cancel">取消</button><button class="btn btn-primary" id="fz-ok">开始解压</button></div>`;
    openModal('解压/解密', wrap, true);
    this.load();
    wrap.querySelector('#fz-cancel').onclick = closeModal;
    wrap.querySelector('#fz-ok').onclick = async () => {
      const err = wrap.querySelector('#fz-err'); err.textContent = '';
      try {
        const d = await API.post('/files/extract', { path, password: wrap.querySelector('#fz-pass').value, mode: wrap.querySelector('#fz-mode').value, overwrite: wrap.querySelector('#fz-mode').value === 'current' });
        toast('已解压到 ' + ((d.path || '').split('/').pop() || '目录'));
        closeModal(); this.clearSearch(); this.load();
      } catch (e) { err.textContent = e.message; }
    };
  },

  // uploadFiles shows a preview/confirm dialog first; actual upload starts
  // only after the user clicks 上传.
  uploadFiles(fileList) {
    const files = [...fileList];
    if (!files.length) return;
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="muted mb10">共 ${files.length} 个文件，将上传到：<span class="mono">${esc(this.cwd || '/')}</span></div>
      <div id="up-preview" style="max-height:300px;overflow:auto;border:1px solid var(--border);border-radius:6px"></div>
      <div style="margin-top:12px;text-align:right">
        <button class="btn" id="up-cancel">取消</button>
        <button class="btn btn-primary" id="up-start"><img class="ibtn" src="icons/upload.svg" width="14" height="14" alt="">上传</button>
      </div>`;
    const listEl = wrap.querySelector('#up-preview');
    files.forEach(f => {
      const d = document.createElement('div');
      d.className = 'hist-item';
      d.style.display = 'flex';
      d.style.alignItems = 'center';
      d.style.gap = '8px';
      d.innerHTML = `<img src="icons/file.svg" width="15" height="15" alt=""><span style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(f.name)}">${esc(f.name)}</span><span class="muted mono">${fmtBytes(f.size)}</span>`;
      listEl.appendChild(d);
    });
    openModal('上传文件', wrap, true);
    wrap.querySelector('#up-cancel').onclick = closeModal;
    wrap.querySelector('#up-start').onclick = () => {
      closeModal();
      this.doUpload(files);
    };
  },

  async doUpload(files) {
    // 同名文件/目录已存在时先让用户确认是否覆盖
    const existing = new Map((this.entries || []).map(e => [e.name, e]));
    const conflicts = files.filter(f => existing.has(f.name));
    if (conflicts.length) {
      const names = conflicts.slice(0, 10).map(f => '· ' + f.name).join('\n');
      const more = conflicts.length > 10 ? `\n…等 ${conflicts.length} 个` : '';
      const ok = await confirmDialog('文件已存在',
        `当前目录已存在同名${conflicts.some(f => existing.get(f.name).is_dir) ? '文件/目录' : '文件'}，覆盖后原文件将被替换：\n${names}${more}`);
      if (!ok) { this.load(); return; }
    }
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div id="up-info" class="muted mb10"></div>
      <div class="progress" style="height:10px"><div id="up-fill" style="width:0%"></div></div>
      <div id="up-detail" class="sub mt8"></div>
      <div id="up-list" style="margin-top:10px;max-height:160px;overflow:auto"></div>`;
    openModal('文件上传', wrap, true);
    const fill = wrap.querySelector('#up-fill');
    const info = wrap.querySelector('#up-info');
    const detail = wrap.querySelector('#up-detail');
    const listEl = wrap.querySelector('#up-list');

    let done = 0, failed = 0;
    const row = (name, cls, text) => {
      const d = document.createElement('div');
      d.className = 'hist-item';
      d.innerHTML = `<span class="${cls === 'ok' ? '' : 'link-danger'}">${esc(name)}</span> <span class="muted">${esc(text)}</span>`;
      listEl.appendChild(d);
      listEl.scrollTop = listEl.scrollHeight;
    };

    for (const f of files) {
      info.textContent = `正在上传 ${done + failed + 1}/${files.length}: ${f.name}`;
      detail.textContent = '';
      fill.style.width = '0%';
      try {
        await this.uploadOne(f, (pct, speed, loaded, total) => {
          fill.style.width = pct.toFixed(1) + '%';
          detail.textContent = `${pct.toFixed(1)}% · ${fmtBps(speed)} · ${fmtBytes(loaded)} / ${fmtBytes(total)}`;
        });
        done++;
        row(f.name, 'ok', '已完成');
      } catch (e) {
        // 同名文件：确认后覆盖重传
        if (/already exists/i.test(e.message)) {
          const yes = await App.confirm(`文件 ${f.name} 已存在，是否覆盖？`, '覆盖上传');
          if (yes) {
            try {
              await this.uploadOne(f, (pct) => { fill.style.width = pct.toFixed(1) + '%'; }, true);
              done++;
              row(f.name, 'ok', '已覆盖');
              continue;
            } catch (e2) {
              failed++;
              row(f.name, 'err', e2.message);
              continue;
            }
          }
        }
        failed++;
        row(f.name, 'err', e.message);
      }
    }

    info.textContent = `完成：成功 ${done} 个，失败 ${failed} 个`;
    fill.style.width = '100%';
    detail.textContent = failed ? '部分文件上传失败' : '全部上传完成';
    toast(failed ? `${failed} 个文件上传失败` : '文件上传完成', !failed);
    this.load();
  },

  // uploadOne uploads a single file via XHR to get upload progress events.
  uploadOne(f, onProgress, overwrite = false) {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open('POST', API_BASE + '/files/upload?path=' + encodeURIComponent(this.cwd) + (overwrite ? '&overwrite=1' : ''));
      xhr.setRequestHeader('Authorization', 'Bearer ' + API.token);
      let lastT = 0, lastL = 0, speed = 0;
      xhr.upload.onprogress = (e) => {
        if (!e.lengthComputable) return;
        const now = performance.now();
        if (lastT > 0 && now > lastT) {
          const inst = (e.loaded - lastL) / ((now - lastT) / 1000);
          speed = speed ? speed * 0.7 + inst * 0.3 : inst; // EMA smoothing
        }
        lastT = now;
        lastL = e.loaded;
        onProgress(e.loaded / e.total * 100, speed, e.loaded, e.total);
      };
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) return resolve();
        let msg = 'HTTP ' + xhr.status;
        try { msg = JSON.parse(xhr.responseText).error || msg; } catch (_) {}
        reject(new Error(msg));
      };
      xhr.onerror = () => reject(new Error('网络错误'));
      const fd = new FormData();
      fd.append('file', f);
      xhr.send(fd);
    });
  },
};
