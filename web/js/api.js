// API client: JWT in localStorage, JSON helpers, toast/modal utilities.
const API = {
  token: localStorage.getItem('panel_token') || '',
  username: localStorage.getItem('panel_user') || '',

  setToken(token, username) {
    this.token = token;
    this.username = username || '';
    localStorage.setItem('panel_token', token);
    localStorage.setItem('panel_user', this.username);
  },
  clearToken() {
    this.token = '';
    this.username = '';
    localStorage.removeItem('panel_token');
    localStorage.removeItem('panel_user');
  },

  async req(method, path, body, isForm) {
    const opts = { method, headers: {}, cache: 'no-store' };
    if (this.token) opts.headers['Authorization'] = 'Bearer ' + this.token;
    if (body !== undefined && !isForm) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    } else if (isForm) {
      opts.body = body;
    }
    const res = await fetch(API_BASE + path, opts);
    const text = await res.text();
    let data;
    try { data = JSON.parse(text); } catch { data = { raw: text }; }
    if (res.status === 401 && !path.startsWith('/auth/login')) {
      this.clearToken();
      history.replaceState(null, '', '/');
      // 会话被新登录替换时给出明确提示；普通 401 传 undefined 不清除已显示的提示
      const notice = data && data.code === 'session_replaced'
        ? '检测到您的账号已在其他设备登录，当前会话已失效，请重新登录'
        : undefined;
      App.showLogin(notice);
      throw new Error('unauthorized');
    }
    if (!res.ok) {
      const msg = (data && data.error) || res.statusText || ('HTTP ' + res.status);
      const e = new Error(msg);
      e.status = res.status;
      e.data = data;
      throw e;
    }
    return data;
  },
  get: (p) => API.req('GET', p),
  post: (p, b) => API.req('POST', p, b),
  put: (p, b) => API.req('PUT', p, b),
  del: (p) => API.req('DELETE', p),
  upload: (p, formData) => API.req('POST', p, formData, true),
};

// ---------- toast ----------
let toastTimer = null;
function toast(msg, ok = true) {
  const el = document.getElementById('toast');
  el.textContent = msg;
  el.className = 'toast ' + (ok ? 'ok' : 'err');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.add('hidden'), 2600);
}

// ---------- modal ----------
function openModal(title, bodyEl, persist, cls) {
  document.getElementById('modal-title').textContent = title;
  const body = document.getElementById('modal-body');
  body.innerHTML = '';
  body.appendChild(bodyEl);
  const m = document.getElementById('modal');
  m.dataset.persist = persist ? '1' : '';
  m.classList.remove('modal-lg');
  if (cls) m.classList.add(cls);
  m.classList.remove('hidden');
}
function closeModal() {
  const m = document.getElementById('modal');
  m.classList.add('hidden');
  m.classList.remove('modal-lg');
}
document.getElementById('modal-close').onclick = closeModal;
document.getElementById('modal').addEventListener('click', (e) => {
  // persist 弹窗（项目编辑/SDK 管理等表单）只允许点 × 关闭，防误触丢表单
  if (e.target.id === 'modal' && document.getElementById('modal').dataset.persist !== '1') closeModal();
});

// ---------- shared pagination bar (files-manager style) ----------
// renderPager(el, {page, pages, total, onPage}) — page/pages are 1-based.
// Renders: « ‹ 1 2 3 … n › » 共 X 项 · Y 页 跳至[n]页 GO
function renderPager(el, o) {
  const { page, pages, total, onPage } = o;
  el.classList.add('pager');
  if (pages <= 1) { el.innerHTML = ''; return; }
  const cur = page - 1; // 0-based internally
  let nums = [];
  if (pages <= 7) {
    nums = Array.from({ length: pages }, (_, i) => i);
  } else {
    const start = Math.max(0, Math.min(cur - 2, pages - 5));
    nums = Array.from({ length: 5 }, (_, i) => start + i);
    if (start > 0) nums.unshift(-1);
    if (start + 5 < pages) nums.push(-2);
  }
  const btn = (label, p, disabled, active) =>
    `<button class="pg ${active ? 'active' : ''}" data-pg="${p}" ${disabled ? 'disabled' : ''}>${label}</button>`;
  let html = btn('«', 0, cur === 0) + btn('‹', cur - 1, cur === 0);
  nums.forEach(n => {
    if (n === -1 || n === -2) html += '<span class="pg-dots">…</span>';
    else html += btn(String(n + 1), n, false, n === cur);
  });
  html += btn('›', cur + 1, cur >= pages - 1) + btn('»', pages - 1, cur >= pages - 1);
  html += `<span class="pg-info muted">共 ${total} 项 · ${pages} 页</span>`;
  html += `<span class="pg-jump">跳至 <input type="text" class="pg-num" value="${page}" spellcheck="false"> 页 <button class="pg" data-pggo>GO</button></span>`;
  el.innerHTML = html;
  el.querySelectorAll('[data-pg]').forEach(b => {
    b.onclick = () => onPage(parseInt(b.dataset.pg, 10) + 1);
  });
  const input = el.querySelector('.pg-num');
  const go = () => {
    const n = parseInt(input.value, 10);
    if (!isNaN(n) && n >= 1 && n <= pages && n !== page) onPage(n);
    else input.value = page;
  };
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); go(); } });
  input.addEventListener('blur', () => { if (parseInt(input.value, 10) !== page) input.value = page; });
  el.querySelector('[data-pggo]').onclick = go;
}

// ---------- 版本选择弹窗 ----------
// 返回所选版本字符串，'' = 最新不锁定，null = 取消
function pickVersion(vers) {
  return new Promise((resolve) => {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="setting-item"><div class="setting-text"><div class="setting-name">选择版本</div>
        <div class="setting-desc">共 ${vers.length} 个可用版本，默认安装最新</div></div>
        <div class="setting-segment"><select id="ver-sel" class="set-input w100">
          <option value="">最新（不锁定版本）</option>
          ${vers.map(v => `<option value="${esc(v)}">${esc(v)}</option>`).join('')}
        </select></div></div>
      <div class="setting-actions">
        <button class="btn" id="ver-cancel">取消</button>
        <button class="btn btn-primary" id="ver-ok">下一步</button>
      </div>`;
    openModal('选择安装版本', wrap, true);
    wrap.querySelector('#ver-cancel').onclick = () => { closeModal(); resolve(null); };
    wrap.querySelector('#ver-ok').onclick = () => {
      const v = wrap.querySelector('#ver-sel').value;
      closeModal();
      resolve(v);
    };
  });
}

// ---------- sidebar collapse toggle / mobile drawer ----------
(function () {
  const MOBILE = 860;
  const apply = () => document.body.classList.toggle('nav-collapsed', localStorage.getItem('nav.collapsed') === '1');
  apply();
  const btn = document.getElementById('nav-toggle');

  // 移动端抽屉遮罩
  const backdrop = document.createElement('div');
  backdrop.className = 'nav-backdrop';
  document.body.appendChild(backdrop);
  backdrop.onclick = () => document.body.classList.remove('nav-open');

  const isMobile = () => window.innerWidth <= MOBILE;
  if (btn) btn.onclick = () => {
    if (isMobile()) {
      document.body.classList.toggle('nav-open');
      return;
    }
    const c = document.body.classList.toggle('nav-collapsed');
    localStorage.setItem('nav.collapsed', c ? '1' : '0');
    // 侧栏宽度过渡 ~200ms：中途和结束各触发一次 resize，让 ECharts 平滑重绘
    setTimeout(() => window.dispatchEvent(new Event('resize')), 100);
    setTimeout(() => window.dispatchEvent(new Event('resize')), 230);
  };
  // 移动端点导航后自动收起抽屉
  document.querySelectorAll('.nav-menu a').forEach(a => {
    a.addEventListener('click', () => { if (isMobile()) document.body.classList.remove('nav-open'); });
  });
  // 视口变宽时清理抽屉状态
  window.addEventListener('resize', () => { if (!isMobile()) document.body.classList.remove('nav-open'); });
})();


// ---------- unified hover tooltip (replaces native title) ----------
(function () {
  let tip = null, cur = null;
  function ensure() {
    if (!tip) {
      tip = document.createElement('div');
      tip.className = 'global-tip';
      document.body.appendChild(tip);
    }
    return tip;
  }
  function hide() { if (tip) tip.style.display = 'none'; cur = null; }
  function show(el) {
    const t = ensure();
    const txt = el.dataset.tipFull || '';
    if (!txt) return;
    t.textContent = txt;
    t.style.display = 'block';
    const r = el.getBoundingClientRect();
    const tw = t.offsetWidth, th = t.offsetHeight;
    let x = r.left + r.width / 2 - tw / 2;
    let y = r.bottom + 6;
    if (y + th > window.innerHeight - 8) y = r.top - th - 6; // 下方放不下翻到上方
    x = Math.max(8, Math.min(x, window.innerWidth - tw - 8));
    t.style.left = x + 'px';
    t.style.top = y + 'px';
    cur = el;
  }
  document.addEventListener('mouseover', (e) => {
    const el = e.target.closest('[title],[data-tip-full]');
    if (!el) return;
    if (el.hasAttribute('title')) {           // 迁移 title → data，抑制原生 tooltip
      el.dataset.tipFull = el.getAttribute('title');
      el.removeAttribute('title');
    }
    if (el !== cur) show(el);
  });
  document.addEventListener('mouseout', (e) => {
    if (cur && !(e.relatedTarget && cur.contains(e.relatedTarget))) hide();
  });
  window.addEventListener('scroll', hide, true);
})();

// ---------- directory picker (独立浮层，可在模态框之上打开) ----------
function pickDir(startPath, onPick) {
  const ov = document.createElement('div');
  ov.className = 'modal dir-picker';
  ov.innerHTML = `
    <div class="modal-box" style="width:min(560px,92vw)">
      <div class="modal-head"><span>选择目录</span>
        <button class="modal-close" data-x title="关闭"><img src="icons/x.svg" width="16" height="16" alt=""></button></div>
      <div class="dp-path" id="dp-path">/</div>
      <div class="dp-list" id="dp-list"><div class="ldg" style="padding:16px;text-align:center">加载中…</div></div>
      <div style="padding:12px 18px;border-top:1px solid var(--border);display:flex;justify-content:flex-end;gap:8px">
        <button class="btn" data-cancel>取消</button>
        <button class="btn btn-primary" data-ok>选择此目录</button>
      </div>
    </div>`;
  document.body.appendChild(ov);
  const close = () => ov.remove();
  ov.addEventListener('click', (e) => { if (e.target === ov) close(); }); // 点击遮罩关闭
  ov.querySelector('[data-x]').onclick = close;
  ov.querySelector('[data-cancel]').onclick = close;
  ov.querySelector('[data-ok]').onclick = () => { onPick(cur); close(); };

  let cur = startPath || '/';
  let rootDir = '/';
  const pathEl = ov.querySelector('#dp-path');
  const listEl = ov.querySelector('#dp-list');

  const load = async () => {
    pathEl.textContent = cur;
    listEl.innerHTML = '<div class="ldg" style="padding:16px;text-align:center">加载中…</div>';
    try {
      const d = await API.get('/files/list?path=' + encodeURIComponent(cur));
      if (d.root) rootDir = d.root;
      const dirs = (d.entries || []).filter(e => e.is_dir);
      let html = '';
      // 上一级：由当前路径和文件根自行计算（后端 parent 为相对路径且根下一级为空）
      const root = (rootDir || '/').replace(/\/+$/, '') || '/';
      if (cur !== root) {
        const p = cur.replace(/\/+$/, '');
        let up = p.slice(0, p.lastIndexOf('/')) || '/';
        if (!(up === root || up.startsWith(root + '/') || root === '/')) up = root;
        html += `<div class="dp-item dp-up" data-p="${esc(up)}"><img src="icons/arrow-up.svg" width="15" height="15" alt=""><span>上一级</span></div>`;
      }
      const base = cur.replace(/\/+$/, '');
      html += dirs.map(e => `
        <div class="dp-item" data-p="${esc(base + '/' + e.name)}">
          <img src="icons/folder.svg" width="16" height="16" alt=""><span>${esc(e.name)}</span>
        </div>`).join('');
      listEl.innerHTML = html || '<div class="muted" style="padding:16px;text-align:center">（无子目录）</div>';
      listEl.querySelectorAll('.dp-item').forEach(it => {
        it.onclick = () => { cur = it.dataset.p; load(); };
      });
    } catch (e) {
      // 路径不存在等错误：自动回退到文件根目录重试一次
      if (cur !== rootDir) { cur = rootDir; load(); return; }
      listEl.innerHTML = `<div class="error-text" style="padding:16px">${esc(e.message)}</div>`;
    }
  };
  // 先取文件根，钳制起始路径后再加载
  API.get('/config').then(c => {
    rootDir = (c.file_root || '/').replace(/\/+$/, '') || '/';
    const inside = cur === rootDir || cur.startsWith(rootDir + '/') || rootDir === '/';
    if (!inside) cur = rootDir;
    load();
  }).catch(() => load());
}

// 给路径输入框挂载「文件夹图标」选择按钮
function attachDirPicker(input) {
  if (!input || input.dataset.pickerBound) return;
  input.dataset.pickerBound = '1';
  const wrap = document.createElement('span');
  wrap.className = 'path-input';
  input.parentNode.insertBefore(wrap, input);
  wrap.appendChild(input);
  const btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'path-btn';
  btn.title = '选择目录';
  btn.innerHTML = '<img src="icons/folder.svg" width="16" height="16" alt="">';
  btn.onclick = () => pickDir(input.value, (v) => {
    input.value = v;
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.dispatchEvent(new Event('change', { bubbles: true }));
    input.focus();
  });
  wrap.appendChild(btn);
}

// pick the OS badge icon: distro brand icons by name, platform fallback
function osIconFor(info) {
  const s = `${info.os || ''} ${info.os_version || ''} ${info.platform || ''}`.toLowerCase();
  if (info.platform === 'windows' || s.includes('windows')) return 'os-windows';
  if (info.platform === 'darwin' || s.includes('darwin') || s.includes('mac os')) return 'os-apple';
  if (s.includes('debian')) return 'os-debian';
  if (s.includes('ubuntu')) return 'os-ubuntu';
  if (s.includes('alpine')) return 'os-alpine';
  if (s.includes('fedora')) return 'os-fedora';
  if (s.includes('arch')) return 'os-arch';
  if (s.includes('suse')) return 'os-opensuse';
  return 'os-server'; // generic rack icon (also covers CentOS/RHEL per reference)
}

// ---------- misc ----------
function esc(s) {
  return String(s == null ? '' : s)
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}
function fmtBytes(n) {
  if (n == null) return '-';
  const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i === 0 ? n : n.toFixed(1)) + ' ' + u[i];
}
function fmtBps(n) {
  if (n == null) return '-';
  const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let i = 0, v = n;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return v.toFixed(1) + ' ' + u[i] + '/s';
}
function fmtUptime(sec) {
  sec = Math.floor(sec);
  const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600),
        m = Math.floor(sec % 3600 / 60), s = sec % 60;
  const en = window.I18N && I18N.lang === 'en';
  if (d > 0) return en ? `${d}d ${h}h` : `${d}天 ${h}小时`;
  if (h > 0) return en ? `${h}h ${m}m` : `${h}小时 ${m}分`;
  if (m > 0) return en ? `${m}m ${s}s` : `${m}分 ${s}秒`;
  return en ? `${s}s` : `${s}秒`;
}
function fmtDuration(sec) {
  if (sec == null) return '-';
  const en = window.I18N && I18N.lang === 'en';
  if (sec < 60) return Math.floor(sec) + (en ? 's' : '秒');
  if (sec < 3600) return Math.floor(sec / 60) + (en ? 'm' : '分');
  if (sec < 86400) return Math.floor(sec / 3600) + (en ? 'h' : '小时');
  return Math.floor(sec / 86400) + (en ? 'd' : '天');
}

// ===== nginx 语法高亮代码编辑器 =====
const NGX_KW = /\b(server_name|listen|server|location|events|http|upstream|root|index|include|pid|error_log|access_log|worker_connections|types|type|try_files|proxy_pass|sendfile|sendfile_max_chunk|gzip|ssl|client_max_body_size|keepalive_timeout|charset|allow|deny|autoindex|daemon|user|worker_processes|events|mime)\b/g;
function hlNginx(src) {
  return esc(src)
    .replace(/#[^\n]*/g, m => `<span class="tok-cm">${m}</span>`)
    .replace(/("[^"\n]*"|'[^'\n]*'|&quot;[^&\n]*&quot;|&#39;[^&\n]*&#39;)/g, '<span class="tok-str">$1</span>')
    .replace(/\b\d+\b/g, '<span class="tok-num">$&</span>')
    .replace(NGX_KW, '<span class="tok-kw">$&</span>');
}

// codeModal：带语法高亮的代码编辑弹窗，onSave(content) 保存回调
function codeModal(title, content, onSave, hlFn) {
  const body = document.createElement('div');
  body.innerHTML = `
    <div class="code-ed">
      <pre class="code-hl" id="ce-hl" aria-hidden="true"></pre>
      <textarea class="code-ta" id="ce-ta" spellcheck="false"></textarea>
    </div>`;
  const hl = body.querySelector('#ce-hl');
  const ta = body.querySelector('#ce-ta');
  const render = () => { hl.innerHTML = (hlFn || hlNginx)(ta.value) + '\n'; };
  ta.value = content;
  ta.addEventListener('input', render);
  ta.addEventListener('scroll', () => { hl.scrollTop = ta.scrollTop; hl.scrollLeft = ta.scrollLeft; });
  render();
  openModal(title, body, true);
  const mb = document.querySelector('.modal-body');
  const save = document.createElement('button');
  save.className = 'btn btn-primary'; save.style.marginTop = '10px';
  save.textContent = '保存';
  save.onclick = () => onSave(ta.value);
  mb.appendChild(save);
}

// ===== formModal：弹窗表单通用组件 =====
// fields: [{key,label,desc,type,value,placeholder,options,required,width}]
// type: text|password|number|select|textarea|checkbox
// onSubmit(values) — values 为 {key: value}；返回 false 阻止关闭
function formModal(title, fields, onSubmit) {
  const body = document.createElement('div');
  body.innerHTML = fields.map(f => {
    let input;
    if (f.type === 'select') {
      input = `<select id="fm-${f.key}" class="set-input">${(f.options || []).map(o =>
        `<option value="${esc(o.value)}" ${o.value === f.value ? 'selected' : ''}>${esc(o.label)}</option>`).join('')}</select>`;
    } else if (f.type === 'textarea') {
      input = `<textarea id="fm-${f.key}" class="set-input mono" style="width:100%;height:${f.height || 160}px;font-size:12.5px;resize:vertical">${esc(f.value || '')}</textarea>`;
    } else {
      input = `<input id="fm-${f.key}" type="${f.type || 'text'}" class="set-input" style="width:${f.width || 220}px" value="${esc(f.value || '')}" placeholder="${esc(f.placeholder || '')}" ${f.required ? 'required' : ''}>`;
    }
    return `<div class="setting-item"><div class="setting-text"><div class="setting-name">${esc(f.label)}</div>${f.desc ? `<div class="setting-desc">${esc(f.desc)}</div>` : ''}</div>
      <div class="setting-segment">${input}</div></div>`;
  }).join('') + `<div class="error-text mt8" id="fm-err"></div>`;
  openModal(title, body, true);
  const collect = () => {
    const vals = {};
    fields.forEach(f => {
      const el = body.querySelector('#fm-' + f.key);
      vals[f.key] = el ? el.value : '';
    });
    return vals;
  };
  const mb = document.querySelector('.modal-body');
  const save = document.createElement('button');
  save.className = 'btn btn-primary'; save.style.marginTop = '10px';
  save.textContent = '保存';
  save.onclick = async () => {
    const err = body.querySelector('#fm-err');
    for (const f of fields) {
      if (f.required && !collect()[f.key]) { err.textContent = `请填写${f.label}`; return; }
    }
    try {
      const r = await onSubmit(collect());
      if (r !== false) closeModal();
    } catch (e) { err.textContent = e.message || String(e); }
  };
  mb.appendChild(save);
  const first = body.querySelector('input,select,textarea');
  if (first) setTimeout(() => first.focus(), 50);
  return { getValues: collect };
}

// ===== 客户端表格分页 =====
// dataPager(el, data, renderRows, pageSize, onRender)
// renderRows(slice) 返回 HTML；分页状态存 el._pgPage
function dataPager(el, data, renderRows, pageSize = 50) {
  const total = data.length;
  const pages = Math.max(1, Math.ceil(total / pageSize));
  if (!el._pgPage || el._pgPage >= pages) el._pgPage = 0;
  const slice = data.slice(el._pgPage * pageSize, (el._pgPage + 1) * pageSize);
  el.innerHTML = renderRows(slice) + '<div class="dp-pager"></div>';
  renderPager(el.querySelector('.dp-pager'), {
    page: el._pgPage + 1, pages, total,
    onPage: (p) => { el._pgPage = p - 1; dataPager(el, data, renderRows, pageSize); },
  });
}

// ===== 自定义下拉组件 =====
// customSelect(sel, opts) 把原生 select 增强为自定义下拉
// opts.search=false 时不显示搜索框；保留原 select（隐藏），同步 value
function customSelect(sel, opts) {
  if (sel._csInit) return;
  sel._csInit = true;
  const showSearch = !opts || opts.search !== false;
  const wrap = document.createElement('div');
  wrap.className = 'cs-wrap';
  sel.parentNode.insertBefore(wrap, sel);
  wrap.appendChild(sel);
  sel.classList.add('cs-native');
  const btn = document.createElement('div');
  btn.className = 'cs-btn set-input';
  btn.innerHTML = '<span class="cs-label"></span><span class="cs-arrow">▾</span>';
  const panel = document.createElement('div');
  panel.className = 'cs-panel';
  const search = document.createElement('input');
  search.className = 'cs-search set-input';
  search.placeholder = '搜索…';
  if (!showSearch) search.style.display = 'none';
  const list = document.createElement('div');
  list.className = 'cs-list';
  panel.appendChild(search); panel.appendChild(list);
  wrap.appendChild(btn); wrap.appendChild(panel);

  const sync = () => {
    const o = sel.options[sel.selectedIndex];
    btn.querySelector('.cs-label').textContent = o ? o.textContent : '';
  };
  const render = (kw) => {
    kw = (kw || '').toLowerCase();
    list.innerHTML = '';
    [...sel.options].forEach(o => {
      if (kw && !o.textContent.toLowerCase().includes(kw) && !o.value.toLowerCase().includes(kw)) return;
      const it = document.createElement('div');
      it.className = 'cs-item' + (o.value === sel.value ? ' active' : '');
      it.textContent = o.textContent;
      it.onclick = () => { sel.value = o.value; sel.dispatchEvent(new Event('change')); sync(); close(); };
      list.appendChild(it);
    });
    if (!list.children.length) list.innerHTML = '<div class="cs-empty muted">无匹配项</div>';
  };
  const open = () => {
    document.querySelectorAll('.cs-panel.open').forEach(p => { if (p !== panel) p.classList.remove('open'); });
    panel.classList.add('open');
    search.value = ''; render('');
    if (showSearch) setTimeout(() => search.focus(), 30);
  };
  const close = () => panel.classList.remove('open');
  btn.onclick = (e) => { e.stopPropagation(); panel.classList.contains('open') ? close() : open(); };
  search.oninput = () => render(search.value);
  search.onclick = (e) => e.stopPropagation();
  document.addEventListener('click', (e) => { if (!wrap.contains(e.target)) close(); });
  sel.addEventListener('change', sync);
  sel._csSync = sync; // 供外部在程序化赋值 value 后手动刷新按钮文案
  sync();
}

// ===== UI 共享组件 =====
// uiCard({title, sub, actions, body, raw, cls}) → 标准 card-flush 卡片
// raw=true 时 body 直接作为卡片内容（表格等），否则包 .card-b
function uiCard(o) {
  o = o || {};
  const hasHead = o.title !== undefined || o.sub !== undefined || o.actions;
  const head = hasHead
    ? `<div class="card-h"><span class="card-t">${o.title || ''}</span>${o.sub ? `<span class="card-sub">${o.sub}</span>` : ''}${(o.actions || '').includes('flex1') ? '' : '<span class="flex1"></span>'}${o.actions || ''}</div>`
    : '';
  const inner = o.raw ? (o.body || '') : `<div class="card-b">${o.body || ''}</div>`;
  return `<div class="card card-flush${o.cls ? ' ' + o.cls : ''}"${o.style ? ` style="${o.style}"` : ''}>${head}${inner}</div>`;
}

// kpiCards(items, minW, cols) → stat-card 网格 HTML；cols>0 时固定列数
function kpiCards(items, minW = 180, cols = 0) {
  const tpl = cols > 0 ? `repeat(${cols},1fr)` : `repeat(auto-fill,minmax(${minW}px,1fr))`;
  return `<div class="grid" style="grid-template-columns:${tpl};gap:12px">` +
    (items || []).map(([t, v, d, icon, accent, soft]) =>
      `<div class="card stat-card" style="--accent:${accent || '#2563eb'};--accent-soft:${soft || '#eff6ff'};padding:16px 18px;min-height:96px"><span class="kpi-icon"><img src="${icon || 'icons/db.svg'}" width="26" height="26" alt=""></span><div class="kpi-body"><div class="kpi-label">${t}</div><div class="big" style="font-size:22px">${v ?? '-'}</div>${d ? `<div class="sub" style="margin-top:4px">${d}</div>` : ''}</div></div>`).join('') +
    `</div>`;
}

// dataTable(el, o) → table-wrap + table.tbl + 可选分页
// o.head:   表头单元格 HTML 数组
// o.rows:   行数据数组；配合 o.rowFn(row)=>'<td>…</td>' 或直接给单元格数组 [[td,td,...]]
// o.pageSize: >0 且行数超过时自动分页（复用 renderPager，页码状态存 el._dtPage）
// o.empty:  空态文案；o.after(el): 渲染后回调（绑定事件等）
function dataTable(el, o) {
  o = o || {};
  const head = o.head || [];
  const rows = o.rows || [];
  const PS = o.pageSize || 0;
  el.innerHTML = `<div class="table-wrap"><table class="tbl"><thead><tr>${head.map(h => `<th>${h}</th>`).join('')}</tr></thead><tbody class="dt-body"></tbody></table></div><div class="dt-pager"></div>`;
  const tbody = el.querySelector('.dt-body');
  const pagerEl = el.querySelector('.dt-pager');
  const cellHtml = (r) => {
    if (o.rowFn) return o.rowFn(r);
    if (typeof r === 'string') return r; // 已是完整 <td>… 序列
    return (r || []).map(c => `<td>${c}</td>`).join('');
  };
  const draw = (slice) => {
    tbody.innerHTML = slice.map(r => `<tr>${cellHtml(r)}</tr>`).join('') ||
      `<tr><td colspan="${head.length || 1}" class="muted" style="text-align:center;padding:20px">${o.empty || '暂无数据'}</td></tr>`;
  };
  if (PS > 0 && rows.length > PS) {
    const pages = Math.ceil(rows.length / PS);
    let pg = el._dtPage || 0;
    if (pg >= pages) pg = pages - 1;
    draw(rows.slice(pg * PS, (pg + 1) * PS));
    renderPager(pagerEl, {
      page: pg + 1, pages, total: rows.length,
      onPage: (p) => { el._dtPage = p - 1; dataTable(el, o); },
    });
  } else {
    draw(rows);
  }
  if (o.after) o.after(el, tbody);
}

// formModal({title, fields:[{key,label,type,value,placeholder,options,desc,width}], onSave(values), persist})
// 统一"标签+控件"弹窗表单；type: text|password|number|select|textarea
// onSave 返回 false 可阻止关闭；字段值通过 data-fk 读取
function formModal(o) {
  o = o || {};
  const wrap = document.createElement('div');
  wrap.innerHTML = (o.fields || []).map(f => {
    const ctrl = f.type === 'select'
      ? `<select class="set-input" data-fk="${f.key}" style="width:${f.width || 200}px">${(f.options || []).map(op => `<option value="${esc(op[0])}" ${String(op[0]) === String(f.value ?? '') ? 'selected' : ''}>${esc(op[1] ?? op[0])}</option>`).join('')}</select>`
      : f.type === 'textarea'
        ? `<textarea class="set-input" data-fk="${f.key}" style="width:${f.width || 320}px;height:90px" placeholder="${esc(f.placeholder || '')}">${esc(f.value ?? '')}</textarea>`
        : `<input class="set-input" data-fk="${f.key}" type="${f.type || 'text'}" value="${esc(f.value ?? '')}" placeholder="${esc(f.placeholder || '')}" style="width:${f.width || 200}px">`;
    return `<div class="setting-item"><div class="setting-text"><div class="setting-name">${f.label}</div>${f.desc ? `<div class="setting-desc">${f.desc}</div>` : ''}</div><div class="setting-segment">${ctrl}</div></div>`;
  }).join('');
  const actions = document.createElement('div');
  actions.className = 'setting-actions';
  actions.style.marginTop = '14px';
  actions.innerHTML = `<button class="btn" id="fm-cancel">取消</button><button class="btn btn-primary" id="fm-ok">${o.okText || '保存'}</button>`;
  wrap.appendChild(actions);
  openModal(o.title || '编辑', wrap, o.persist !== false);
  wrap.querySelector('#fm-cancel').onclick = closeModal;
  wrap.querySelector('#fm-ok').onclick = async () => {
    const vals = {};
    wrap.querySelectorAll('[data-fk]').forEach(el => {
      vals[el.dataset.fk] = el.type === 'checkbox' ? el.checked : el.value;
    });
    if (o.onSave) {
      const r = await o.onSave(vals, wrap);
      if (r === false) return; // 阻止关闭
    }
    closeModal();
  };
  return wrap;
}
