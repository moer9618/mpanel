// App bootstrap: login flow, hash router, page lifecycle.
const App = {
  pages: {
    dashboard: { title: '仪表盘', obj: DashboardPage },
    files: { title: '文件管理', obj: FilesPage },
    processes: { title: '进程管理', obj: ProcessesPage },
    services: { title: '服务管理', obj: ServicesPage },
    softwares: { title: '软件商店', obj: SoftPage },
    dbs: { title: '数据库', obj: DBsPage },
    sec: { title: '安全', obj: SecPage },
    projects: { title: '项目管理', obj: ProjPage },
    waf: { title: 'WAF 防火墙', obj: WafPage },
    docker: { title: 'Docker', obj: DockerPage },
    terminal: { title: 'Web 终端', obj: TerminalPage },
    cron: { title: '定时任务', obj: CronPage },
    logs: { title: '日志', obj: LogsPage },
    settings: { title: '系统设置', obj: SettingsPage },
  },
  current: null,

  init() {
    I18N.init().then(() => {
      I18N.apply(document);
      const t = document.getElementById('page-title');
      const key = this.pageFromPath();
      if (t && this.pages[key]) t.textContent = I18N.t('page.' + key);
      this.syncCaptchaRow(); // init 完成后 captcha 标志才就绪，重新同步显隐
    });
    document.getElementById('login-form').onsubmit = (e) => this.doLogin(e);
    // sidebar user dropdown
    document.getElementById('sb-user').onclick = (e) => {
      e.stopPropagation();
      document.getElementById('sb-menu').classList.toggle('show');
    };
    document.getElementById('sb-logout').onclick = () => this.logout();
    document.addEventListener('click', () => {
      document.getElementById('sb-menu').classList.remove('show');
    });
    window.addEventListener('popstate', () => this.route());
    this.initNavOrder();
    this.initIdleLogout();

    if (API.token) {
      this.showApp();
      this.route();
    } else {
      this.showLogin();
    }
    this.hideSplash();
  },

  // 启动加载页淡出移除（boot.js 的 load 兜底也会处理 JS 异常场景）
  hideSplash() {
    const s = document.getElementById('boot-splash');
    if (s) {
      s.classList.add('hide');
      setTimeout(() => s.remove(), 350);
    }
  },

  showLogin(notice) {
    const lv = document.getElementById('login-view');
    const wasHidden = lv.classList.contains('hidden');
    lv.classList.remove('hidden');
    document.getElementById('app-view').classList.add('hidden');
    const n = document.getElementById('login-notice');
    // 仅在显式传入 notice 时更新：并发 401 中普通失效不应清掉
    // "异地登录"提示（clearToken 后的 missing-token 401 会走这条路径）
    if (n && notice !== undefined) {
      const t = document.getElementById('login-notice-text');
      if (t) t.textContent = notice || '';
      n.classList.toggle('hidden', !notice);
      // 最长显示 5 秒后自动隐藏；用户也可点 × 提前关闭
      clearTimeout(this._noticeTimer);
      if (notice) this._noticeTimer = setTimeout(() => n.classList.add('hidden'), 5000);
    }
    const nc = document.getElementById('login-notice-close');
    if (nc && !nc._bound) {
      nc._bound = true;
      nc.onclick = () => { n && n.classList.add('hidden'); };
    }
    this.syncCaptchaRow();
    if (typeof I18N !== 'undefined') I18N.apply(lv);
    // 仅在登录页刚显示时聚焦，避免后台 401 抢走用户正在输入的焦点
    if (wasHidden) setTimeout(() => {
      const ae = document.activeElement;
      if (!ae || ae === document.body) document.getElementById('login-user').focus();
    }, 50);
  },

  syncCaptchaRow() {
    const cap = document.getElementById('login-captcha');
    if (!cap) return;
    const on = typeof I18N !== 'undefined' && !!I18N.captcha;
    cap.style.display = on ? 'flex' : 'none';
    document.getElementById('captcha-code').required = on;
    if (on && !this._captchaId && !API.token) this.loadCaptcha();
  },

  async loadCaptcha() {
    try {
      const d = await API.get('/captcha');
      this._captchaId = d.captcha_id;
      document.getElementById('captcha-img').src = 'data:image/png;base64,' + d.image_base64;
      document.getElementById('captcha-img').onclick = () => this.loadCaptcha();
    } catch (e) { /* ignore */ }
  },

  showApp() {
    document.getElementById('login-view').classList.add('hidden');
    document.getElementById('app-view').classList.remove('hidden');
    const n = document.getElementById('login-notice');
    if (n) {
      n.classList.add('hidden');
      const t = document.getElementById('login-notice-text');
      if (t) t.textContent = '';
    }
    const name = API.username || '-';
    document.getElementById('sb-name').textContent = name;
    document.getElementById('sb-avatar').textContent = (name[0] || 'A').toUpperCase();
    this.loadSysChip();
  },

  // 系统信息 chip：登录后全局显示在顶栏，任意页面可见（静态信息只取一次）
  loadSysChip() {
    if (this._sysChipLoaded) return;
    this._sysChipLoaded = true;
    API.get('/system/info').then(info => {
      const el = document.getElementById('top-sys');
      if (!el || !info) return;
      const icon = osIconFor(info);
      // platform 是发行版名（debian/ubuntu…），os 恒为 linux；优先显示发行版
      const base = (info.platform && info.platform.toLowerCase() !== (info.os || '').toLowerCase())
        ? info.platform : (info.os || info.platform || '-');
      const osRaw = `${base} ${info.os_version || ''}`.trim();
      const osName = osRaw.charAt(0).toUpperCase() + osRaw.slice(1);
      el.innerHTML = `<span class="sys-chip">
        <img src="icons/${icon}.svg" width="18" height="18" alt="">
        <span class="sys-text">${esc(osName)}</span>
      </span>`;
    }).catch(() => {});
  },

  async doLogin(e) {
    e.preventDefault();
    const user = document.getElementById('login-user').value.trim();
    const pass = document.getElementById('login-pass').value;
    const errEl = document.getElementById('login-error');
    errEl.textContent = '';
    // 请求期间禁用提交按钮：网络慢时重复点击会触发第二次登录，
    // 服务端会签发新会话把第一个 token 踢掉（表现为"已在别处登录"）
    const btn = document.querySelector('#login-form button[type="submit"]');
    if (btn) btn.disabled = true;
    try {
      const body = { username: user, password: pass };
      if (this._captchaId) {
        body.captcha_id = this._captchaId;
        body.captcha_code = document.getElementById('captcha-code').value.trim();
      }
      const d = await API.req('POST', '/auth/login', body);
      API.setToken(d.token, d.username);
      // 去掉安全入口前缀：/<sec>/<page> 归一化为 /<page>；
      // entrance 中间件凭登录时下发的 panel_auth cookie 放行根路径
      history.replaceState(null, '', '/' + this.pageFromPath());
      this._captchaId = null;
      document.getElementById('login-pass').value = '';
      this.showApp();
      const cur = location.pathname.replace(/\/+$/, '') || '/';
      if (cur !== '/dashboard') {
        navTo('dashboard');
      } else {
        this.route();
      }
    } catch (err) {
      errEl.textContent = err.message;
      this._captchaId = null;
      if (I18N.captcha) this.loadCaptcha(); // 验证码一次性，失败后刷新；未开启时不请求
    } finally {
      if (btn) btn.disabled = false;
    }
  },

  // 20 分钟无操作自动退出登录；任何鼠标/键盘/触摸/滚动活动都会重置计时
  initIdleLogout() {
    const IDLE_MS = 20 * 60 * 1000;
    let timer = null;
    const arm = () => {
      clearTimeout(timer);
      timer = setTimeout(() => {
        if (API.token) {
          toast('长时间无操作，已自动退出登录', false);
          this.logout();
        }
      }, IDLE_MS);
    };
    ['mousemove', 'mousedown', 'keydown', 'touchstart', 'scroll', 'wheel', 'click'].forEach(ev =>
      window.addEventListener(ev, arm, { passive: true }));
    arm();
  },

  async logout() {
    // 先等登出接口返回，确保 panel_auth cookie 已清除，再整页刷新：
    // 开启安全入口时服务端直接返回 404，与"未登录访问 /"的表现一致
    try { await API.post('/auth/logout'); } catch (e) { /* ignore */ }
    API.clearToken();
    this._captchaId = null;
    location.reload();
  },

  // ---- 可拖拽排序的侧边栏导航 ----
  initNavOrder() {
    const nav = document.querySelector('.sidebar nav.nav-menu');
    if (!nav) return;
    this.applyNavOrder();

    const save = () => {
      const order = [...nav.querySelectorAll('a')].map(a => a.dataset.nav);
      localStorage.setItem('nav.order', JSON.stringify(order));
    };

    nav.querySelectorAll('a').forEach(a => {
      // 路径路由：拦截点击走 pushState，避免整页刷新
      a.addEventListener('click', (e) => {
        e.preventDefault();
        navTo(a.dataset.nav);
      });
      a.draggable = true;
      a.addEventListener('dragstart', (e) => {
        this._dragNav = a;
        a.classList.add('dragging');
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', a.dataset.nav);
      });
      a.addEventListener('dragend', () => {
        a.classList.remove('dragging');
        nav.querySelectorAll('a.drag-over').forEach(x => x.classList.remove('drag-over'));
        this._dragNav = null;
      });
      a.addEventListener('dragover', (e) => {
        e.preventDefault();
        e.dataTransfer.dropEffect = 'move';
        const r = a.getBoundingClientRect();
        const before = e.clientY < r.top + r.height / 2;
        a.classList.toggle('drag-over', before);
        a.classList.toggle('drag-over-b', !before);
      });
      a.addEventListener('dragleave', () => {
        a.classList.remove('drag-over', 'drag-over-b');
      });
      a.addEventListener('drop', (e) => {
        e.preventDefault();
        if (!this._dragNav || this._dragNav === a) return;
        const r = a.getBoundingClientRect();
        const before = e.clientY < r.top + r.height / 2;
        nav.insertBefore(this._dragNav, before ? a : a.nextSibling);
        save();
      });
    });
  },

  applyNavOrder() {
    const nav = document.querySelector('.sidebar nav.nav-menu');
    if (!nav) return;
    let order = [];
    try { order = JSON.parse(localStorage.getItem('nav.order') || '[]'); } catch (e) { /* ignore */ }
    const links = [...nav.querySelectorAll('a')];
    const byKey = new Map(links.map(a => [a.dataset.nav, a]));
    // append saved-order items first, unknown/new items keep relative order after
    const ordered = [];
    order.forEach(k => { const a = byKey.get(k); if (a) { ordered.push(a); byKey.delete(k); } });
    byKey.forEach(a => ordered.push(a));
    ordered.forEach(a => nav.appendChild(a));
  },

  // secPrefix 返回安全入口路径前缀（由后端注入 meta[name=sec-path]），无则 ''
  secPrefix() {
    const m = document.querySelector('meta[name="sec-path"]');
    const v = m ? (m.content || '').trim().replace(/^\/+|\/+$/g, '') : '';
    return /^[A-Za-z0-9_-]+$/.test(v) ? v : '';
  },

  // pageFromPath 从当前 URL 解析页面 key：去安全入口前缀，兼容旧 #/x hash 路由
  pageFromPath() {
    const h = location.hash || '';
    if (h.indexOf('#/') === 0) {
      const target = '/' + h.slice(2).split('?')[0];
      history.replaceState(null, '', target === '/' ? '/' : target);
    }
    let path = location.pathname || '/';
    const sp = this.secPrefix();
    if (sp) {
      const pre = '/' + sp;
      if (path === pre) path = '/';
      else if (path.indexOf(pre + '/') === 0) path = path.slice(pre.length) || '/';
    }
    return path.replace(/^\/+|\/+$/g, '').split('/')[0] || 'dashboard';
  },

  route() {
    const page = this.pageFromPath();
    const def = this.pages[page];
    if (!def) {
      history.replaceState(null, '', '/dashboard');
      this.route();
      return;
    }

    // unmount current
    if (this.current && this.current.obj.unmount) this.current.obj.unmount();

    // nav highlight
    document.querySelectorAll('.sidebar nav a').forEach(a => {
      a.classList.toggle('active', a.dataset.nav === page);
    });
    document.getElementById('page-title').textContent = I18N.t('page.' + page) || def.title;

    const container = document.getElementById('page-content');
    container.innerHTML = '';
    def.obj.mount(container);
    this.current = def;
  },
};

// navTo(path) 前端路由跳转：pushState + 重渲染当前页
function navTo(page) {
  history.pushState(null, '', '/' + page);
  App.route();
}

// confirmDialog shows a styled confirmation modal (replaces window.confirm).
function confirmDialog(title, message, onOk, danger) {
  const wrap = document.createElement('div');
  wrap.innerHTML = `
    <div style="margin-bottom:16px;word-break:break-all">${esc(message)}</div>
    <div style="text-align:right">
      <button class="btn" id="cf-cancel">取消</button>
      <button class="btn ${danger ? 'btn-danger' : 'btn-primary'}" id="cf-ok">确定</button>
    </div>`;
  openModal(title, wrap);
  // 同时返回 Promise<boolean>：兼容 await confirmDialog(...) 与回调两种用法
  return new Promise(resolve => {
    wrap.querySelector('#cf-cancel').onclick = () => { closeModal(); resolve(false); };
    wrap.querySelector('#cf-ok').onclick = () => { closeModal(); resolve(true); if (onOk) onOk(); };
  });
}

document.addEventListener('DOMContentLoaded', () => App.init());
