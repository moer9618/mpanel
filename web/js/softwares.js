// Software store page: catalog grid with install/uninstall + log viewer.
const SoftPage = {
  timer: null,
  _logTimer: null,

  mount(el) {
    // 重置检索状态：输入框随 mount 重建，_kw 必须同步清空否则残留上次关键词
    this._kw = '';
    this.page = 0;
    el.innerHTML = `
      <div class="pj-subtabs" id="soft-tabs" style="padding:0;margin-bottom:14px;justify-content:space-between">
        <div style="display:flex;gap:4px">
          <button class="pj-subtab active" data-tab="store">软件商店</button>
          <button class="pj-subtab" data-tab="installed">已安装</button>
        </div>
        <div style="display:flex;gap:8px;align-items:center;padding:6px 0">
          <input type="text" id="soft-search" class="set-input" style="width:180px;height:30px;font-size:12.5px" placeholder="搜索软件…">
          <button class="btn btn-sm" id="soft-refresh" style="height:30px"><img class="ibtn" src="icons/refresh.svg" width="13" height="13" alt=""></button>
        </div>
      </div>
      <div class="soft-grid" id="soft-grid"><div class="ldg" style="padding:30px">加载中…</div></div>
      <div class="pager" id="soft-pager"></div>`;

    document.getElementById('soft-refresh').onclick = () => this.load();
    document.getElementById('soft-search').oninput = (e) => {
      this._kw = e.target.value.trim().toLowerCase();
      this.page = 0;
      this.render();
    };
    document.getElementById('soft-tabs').querySelectorAll('[data-tab]').forEach(b => {
      b.onclick = () => {
        this.tab = b.dataset.tab;
        document.querySelectorAll('#soft-tabs .pj-subtab').forEach(x =>
          x.classList.toggle('active', x === b));
        this.page = 0;
        this.render();
      };
    });
    this.load();
  },

  unmount() {
    if (this.timer) { clearInterval(this.timer); this.timer = null; }
    if (this._logTimer) { clearInterval(this._logTimer); this._logTimer = null; }
  },

  async load() {
    // 以输入框当前值为准，防止 _kw 与可见输入不同步
    const inp = document.getElementById('soft-search');
    if (inp) this._kw = inp.value.trim().toLowerCase();
    try {
      const d = await API.get('/softwares');
      const list = d.softwares || [];
      this._list = list;
      this.checkTaskTransitions(list);
      this.render();
    } catch (e) {
      const grid = document.getElementById('soft-grid');
      if (grid) grid.innerHTML = `<div class="muted" style="padding:30px">${esc(e.message)}</div>`;
    }
  },

  // 任务状态迁移检测：running→done/error 时弹 toast 提示
  checkTaskTransitions(list) {
    const prev = this._prevTasks || {};
    const next = {};
    for (const sw of list) {
      const t = sw.task;
      if (!t) continue;
      next[sw.id] = t.status;
      if (prev[sw.id] !== 'running') continue;
      const verb = I18N.t(t.action === 'install' ? 'common.install' : 'common.uninstall');
      if (t.status === 'done') {
        toast(I18N.t('toast.ok').replace('{v}', verb).replace('{n}', sw.name));
      } else if (t.status === 'error') {
        const tail = (t.output || '').trim().split('\n').filter(Boolean).pop() || '';
        toast(I18N.t('toast.fail').replace('{v}', verb).replace('{n}', sw.name) + (tail ? ' — ' + tail.slice(0, 80) : ''), false);
      }
    }
    this._prevTasks = next;
  },

  _list: [],
  tab: 'store',
  _kw: '',
  page: 0,
  PAGE_SIZE: 20,

  render() {
    const grid = document.getElementById('soft-grid');
    if (!grid) return;
    const kw = this._kw;
    // 「已安装」页显示商店目录里已安装的软件（含仅 SDK 方式安装的运行时）
    let all = this.tab === 'installed' ? this._list.filter(sw => sw.installed || sw.sdk_version) : this._list;
    if (kw) {
      all = all.filter(sw =>
        (sw.name + ' ' + sw.desc + ' ' + sw.id).toLowerCase().includes(kw));
    }
    if (!all.length) {
      this._showEmpty(grid, this._kw
        ? `没有匹配 "${esc(kw)}" 的软件`
        : (this.tab === 'installed' ? '暂无已安装的软件' : '暂无软件'));
      return;
    }
    const list = this._pageSlice(all);
    grid.innerHTML = list.map(sw => this.card(sw)).join('');
    grid.querySelectorAll('[data-id][data-act]').forEach(b => {
      b.onclick = () => this.action(b.dataset.id, b.dataset.act);
    });
    grid.querySelectorAll('[data-log]').forEach(b => {
      b.onclick = () => this.showLog(b.dataset.log);
    });
    grid.querySelectorAll('[data-nginxconf]').forEach(b => {
      b.onclick = () => this.nginxConfModal();
    });
    this.renderPager(all.length, '软件');
  },

  // 全局 nginx 配置编辑（软件商店安装的 nginx）
  async nginxConfModal() {
    try {
      const d = await API.get('/softwares/nginx/conf');
      codeModal('Nginx 配置（' + d.path + '）', d.content, async (content) => {
        try {
          await API.put('/softwares/nginx/conf', { content });
          toast('配置已保存并通过校验');
          closeModal();
        } catch (e) { toast(e.message, false); }
      });
    } catch (e) { toast(e.message, false); }
  },

  _pageSlice(all) {
    const pages = Math.ceil(all.length / this.PAGE_SIZE);
    if (this.page >= pages) this.page = Math.max(0, pages - 1);
    return all.slice(this.page * this.PAGE_SIZE, (this.page + 1) * this.PAGE_SIZE);
  },

  _showEmpty(grid, msg) {
    grid.innerHTML = `<div class="muted" style="padding:30px">${msg}</div>`;
    document.getElementById('soft-pager').innerHTML = '';
  },

  renderPager(total, unit) {
    const el = document.getElementById('soft-pager');
    if (!el) return;
    const pages = Math.ceil(total / this.PAGE_SIZE);
    if (pages <= 1) { el.innerHTML = ''; return; }
    renderPager(el, { page: this.page + 1, pages, total, onPage: (p) => { this.page = p - 1; this.render(); } });
  },

  card(sw) {
    const running = sw.task && sw.task.status === 'running';
    const sdkVer = sw.sdk_version || '';
    const statusHtml = running
      ? `<span class="pill warn">${sw.task.action === 'install' ? '安装中' : '卸载中'}</span>`
      : sw.installed
        ? `<span class="pill ok">已安装</span>`
        : sdkVer
          ? `<span class="pill info" title="由项目 SDK 提供，仅服务项目进程">已安装（SDK）</span>`
          : `<span class="pill muted">未安装</span>`;
    let verText = sw.installed && sw.version ? sw.version : '';
    if (sdkVer) verText = verText ? verText + ' · SDK ' + sdkVer : 'SDK ' + sdkVer;
    const ver = verText
      ? `<div class="soft-ver muted" title="${esc(verText)}">${esc(verText)}</div>` : '';
    const btn = running
      ? `<button class="btn btn-sm" disabled>${sw.task.action === 'install' ? '安装中…' : '卸载中…'}</button>`
      : sw.installed
        ? `<button class="btn btn-sm btn-danger" data-id="${sw.id}" data-act="uninstall">卸载</button>`
        : `<button class="btn btn-sm btn-primary" data-id="${sw.id}" data-act="install">${sdkVer ? '安装系统版' : '安装'}</button>`;
    return `<div class="card soft-card">
      <div class="soft-icon"><img src="icons/${sw.icon}.svg" width="34" height="34" alt=""></div>
      <div class="soft-info">
        <div class="soft-name">${esc(sw.name)}</div>
        <div class="soft-desc muted" title="${esc(sw.desc)}">${esc(sw.desc)}</div>
        <div class="soft-meta">${statusHtml}${ver}</div>
        <div class="soft-actions">
          ${btn}
          <button class="btn btn-sm" data-log="${sw.id}">日志</button>
          ${sw.id === 'nginx' && (sw.installed || sw.sdk_version) ? '<button class="btn btn-sm" data-nginxconf="1">配置</button>' : ''}
        </div>
      </div>
    </div>`;
  },

  async action(id, act) {
    const verb = act === 'install' ? '安装' : '卸载';
    let version = '';
    if (act === 'install') {
      try {
        const d = await API.get(`/softwares/${id}/versions`);
        const vers = d.versions || [];
        if (vers.length > 1) {
          const picked = await pickVersion(vers); // '' = 最新不锁定，null = 取消
          if (picked === null) return;
          version = picked;
        }
      } catch (e) { /* versions unsupported → install without pin */ }
    }
    confirmDialog(`${verb}软件`, `确定${verb}该软件${version ? `（版本 ${esc(version)}）` : ''}？安装/卸载过程可能需要几分钟。`, async () => {
      try {
        await API.post(`/softwares/${id}/action`, { action: act, version });
        toast(`${verb}已开始，进度见日志`);
        this.load();
      } catch (e) {
        toast(e.message, false);
      }
    }, act === 'uninstall');
  },

  async showLog(id) {
    if (this._logTimer) { clearInterval(this._logTimer); this._logTimer = null; }
    const render = async () => {
      try {
        const d = await API.get(`/softwares/${id}/log`);
        const wrap = document.createElement('div');
        const statusMap = { running: I18N.t('log.running'), done: I18N.t('log.done2'), error: I18N.t('log.error'), idle: I18N.t('log.idle') };
        const actionMap = { install: I18N.t('common.install'), uninstall: I18N.t('common.uninstall') };
        const st = statusMap[d.status] || d.status || I18N.t('log.idle');
        const act = d.action ? (actionMap[d.action] || d.action) : '';
        wrap.innerHTML = `<pre class="exec-out" style="max-height:50vh;overflow:auto">${esc(d.output || '(无输出)') || '(无输出)'}</pre>
          <div class="muted mt8">${I18N.t('log.status')}: ${esc(st)}${act ? ' · ' + esc(act) : ''}</div>`;
        openModal('安装日志', wrap);
        const pre = wrap.querySelector('pre');
        pre.scrollTop = pre.scrollHeight;
        if (d.status === 'running') {
          this._logTimer = setTimeout(render, 2000);
        }
      } catch (e) {
        toast(e.message, false);
      }
    };
    render();
  },
};
