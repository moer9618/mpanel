// Project management page: aaPanel-style site detail — project tabs on top,
// each opening a full management view with 概览/日志/设置 sub-tabs.
const ProjPage = {
  timer: null,
  defaults: {},
  activeId: null,
  typeFilter: 'all', // all | html | python | node | go | java | custom
  subTab: 'overview', // overview | log | settings
  _detailKey: null,

  mount(el) {
    el.innerHTML = `
      <div class="pj-subtabs" id="pj-types" style="padding:0;margin-bottom:14px"></div>
      <div class="pj-grid" id="pj-grid"></div>`;

    this.load();
  },

  unmount() {
    if (this.timer) { clearInterval(this.timer); this.timer = null; }
    if (this._upTimer) { clearInterval(this._upTimer); this._upTimer = null; }
    closeModal();
  },

  async load() {
    try {
      const d = await API.get('/projects');
      this.defaults = d.defaults || {};
      this._list = d.projects || [];
      if (this.activeId && !this.filtered().find(p => p.id === this.activeId)) this.activeId = null;
      const vis = this.filtered();
      if (!this.activeId && vis.length) this.activeId = vis[0].id;
      this.renderTabs();
      this.renderGrid();
      this.refreshModal();
    } catch (e) {
      const t = document.getElementById('pj-grid');
      if (t) t.innerHTML = `<div class="muted" style="padding:16px">${esc(e.message)}</div>`;
    }
  },

  _list: [],

  statusPill(p) {
    if (p.status === 'running') return `<span class="pill ok">运行中 · <span class="pj-uptime" data-base="${p.uptime_sec || 0}" data-ts="${Date.now()}">${fmtUptime(p.uptime_sec || 0)}</span></span>`;
    if (p.status === 'exited') return `<span class="pill err" title="${esc(p.exit_error || '')}">已退出${p.exit_code != null ? ' · ' + p.exit_code : ''}</span>`;
    return `<span class="pill muted">未启动</span>`;
  },

  TYPE_NAMES: { html: 'HTML', python: 'Python', node: 'Node.js', go: 'Go', java: 'Java', custom: '自定义', proxy: '反向代理' },
  TYPE_ICONS: { html: 'sw-nginx', python: 'sw-python3', node: 'sw-nodejs', go: 'sw-golang', java: 'code', custom: 'code' },

  filtered() {
    if (this.typeFilter === 'all') return this._list;
    return this._list.filter(p => p.type === this.typeFilter);
  },

  renderTabs() {
    // type tabs
    const tbar = document.getElementById('pj-types');
    if (tbar) {
      const types = ['all', 'html', 'python', 'node', 'go', 'java', 'proxy', 'custom'];
      const count = (t) => t === 'all' ? this._list.length : this._list.filter(p => p.type === t).length;
      tbar.innerHTML = types.map(t => `
        <button class="pj-subtab ${this.typeFilter === t ? 'active' : ''}" data-pt="${t}">
          ${t === 'all' ? '全部' : this.TYPE_NAMES[t]}<span class="pj-ttab-n">${count(t)}</span>
        </button>`).join('') + `
        <span style="margin-left:auto;display:flex;gap:6px;align-items:center">
          <button class="pj-subtab" id="pj-new-top" style="border:none;background:none;cursor:pointer;font-size:13px;color:var(--primary-dk)">＋ 新建</button>
          <button class="pj-subtab" id="pj-refresh" style="border:none;background:none;cursor:pointer;display:flex;align-items:center" title="刷新"><img class="ibtn" src="icons/refresh.svg" width="14" height="14" alt=""></button>
          ${this.typeFilter !== 'all' ? `<button class="pj-subtab" id="pj-sdk-type" title="下载/配置 ${this.TYPE_NAMES[this.typeFilter]} 运行环境">⚙ SDK 管理</button>` : ''}
        </span>`;
      const newBtn = tbar.querySelector('#pj-new-top');
      if (newBtn) newBtn.onclick = () => this.editDialog(null, this.typeFilter === 'all' ? null : this.typeFilter);
      const refBtn = tbar.querySelector('#pj-refresh');
      if (refBtn) refBtn.onclick = () => this.load();
      tbar.querySelectorAll('[data-pt]').forEach(b => {
        b.onclick = () => {
          this.typeFilter = b.dataset.pt;
          const vis = this.filtered();
          this.activeId = vis.find(p => p.id === this.activeId) ? this.activeId : (vis[0] ? vis[0].id : null);
          this.subTab = 'overview';
          this._detailKey = null;
          // 轻量更新：类型栏只切 active class，避免 innerHTML 重建抖动
          if (this.typeFilter !== 'all' && !tbar.querySelector('#pj-sdk-type')) {
            this.renderTabs(); // 从 all 切走需补 SDK 按钮，整体重建一次
          } else {
            tbar.querySelectorAll('[data-pt]').forEach(x => x.classList.toggle('active', x.dataset.pt === this.typeFilter));
            const sb = tbar.querySelector('#pj-sdk-type');
            if (this.typeFilter === 'all' && sb) sb.remove();
            this.renderProjTabs();
          }
          closeModal();
          this.renderGrid();
          this.refreshModal();
        };
      });
      const sdkTypeBtn = tbar.querySelector('#pj-sdk-type');
      if (sdkTypeBtn) sdkTypeBtn.onclick = () => this.showSDKType(this.typeFilter);
    }

    this.renderProjTabs();
  },

  renderProjTabs() { this.renderGrid(); },

  renderGrid() {
    const grid = document.getElementById('pj-grid');
    if (!grid) return;
    const vis = this.filtered();
    if (!vis.length) {
      const isFiltered = this.typeFilter !== 'all';
      grid.innerHTML = `
        <div class="card" style="grid-column:1/-1;text-align:center;padding:60px 20px">
          <img src="icons/web.svg" width="48" height="48" alt="" style="opacity:.4;margin-bottom:14px">
          <div style="font-size:15px;font-weight:600;margin-bottom:6px">${isFiltered ? '该类型暂无项目' : '暂无项目'}</div>
          <div class="muted" style="margin-bottom:18px">${isFiltered ? `「${this.TYPE_NAMES[this.typeFilter]}」类型下暂无项目` : '点击「＋ 新建」注册第一个 Web 项目'}</div>
          <button class="btn btn-primary" id="pj-empty-new">${I18N.t('pj.newbtn').replace('{t}', isFiltered ? this.TYPE_NAMES[this.typeFilter] + ' ' : '')}</button>
        </div>`;
      const b = document.getElementById('pj-empty-new');
      if (b) b.onclick = () => this.editDialog(null, isFiltered ? this.typeFilter : null);
      return;
    }
    grid.innerHTML = vis.map(p => `
      <div class="card pj-card">
        <div style="display:flex;align-items:center;gap:2px">
          <img src="icons/${this.TYPE_ICONS[p.type] || 'code'}.svg" width="22" height="22" alt="" style="flex:none">
          <span class="pj-tab-dot ${p.status}"></span>
          <b style="font-size:15px">${esc(p.name)}</b>
          <span class="pill info">${esc(p.type)}</span>
          <span class="flex1"></span>
          ${this.statusPill(p)}
        </div>
        <div class="muted" style="font-size:12px;margin:10px 0;display:flex;gap:14px;flex-wrap:wrap;align-items:center">
          ${p.type === 'proxy'
            ? `<span>反代 ${esc(p.proxy_domain || '-')}</span>`
            : `<span>端口 ${p.port || '-'}</span>`}
          <span class="mono" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap;max-width:100%">${esc(p.work_dir)}</span>
        </div>
        <div style="display:flex;gap:8px;align-items:center">
          ${p.status === 'running'
            ? `<button class="btn btn-sm" data-pa="${p.id}" data-act="stop">停止</button>
               <button class="btn btn-sm" data-pa="${p.id}" data-act="restart">重启</button>`
            : `<button class="btn btn-sm btn-primary" data-pa="${p.id}" data-act="start">启动</button>`}
          <span class="flex1"></span>
          <button class="btn btn-sm" data-mgr="${p.id}">管理</button>
        </div>
      </div>`).join('');
    grid.querySelectorAll('[data-pa]').forEach(b => {
      b.onclick = () => this.action(b.dataset.pa, b.dataset.act);
    });
    grid.querySelectorAll('[data-mgr]').forEach(b => {
      b.onclick = () => {
        this.activeId = b.dataset.mgr;
        this.subTab = 'overview';
        this._detailKey = null;
        this._wantModal = true;
        this.renderDetail();
      };
    });
    // 运行时长前端秒级动态刷新
    if (this._upTimer) clearInterval(this._upTimer);
    this._upTimer = setInterval(() => {
      document.querySelectorAll('.pj-uptime').forEach(el => {
        const sec = (+el.dataset.base || 0) + Math.floor((Date.now() - (+el.dataset.ts || Date.now())) / 1000);
        el.textContent = fmtUptime(sec);
      });
    }, 1000);
  },

  // ---------- detail view ----------

  renderDetail() {
    const p = this.filtered().find(x => x.id === this.activeId);
    const host = document.querySelector('#pj-mgmt');
    const modalOpen = host && !document.getElementById('modal').classList.contains('hidden');
    if (!p) { this._wantModal = false; if (modalOpen) closeModal(); this._detailKey = null; return; }
    const key = `${p.id}|${p.status}|${p.deps_status}|${p.deps_done}|${this.subTab}`;
    // 弹窗已打开且内容未变：只更新状态位
    if (modalOpen && this._detailKey === key) { this.updateDetailBits(p); return; }
    // 未请求打开时不自动弹窗（轮询/标签切换不打扰）
    if (!modalOpen && !this._wantModal) return;
    this._wantModal = false;
    const wrap = document.createElement('div');
    wrap.id = 'pj-mgmt';
    wrap.innerHTML = this.detailHTML(p);
    openModal(`${p.name} · 管理`, wrap, true);
    this._detailKey = key;
    this.bindDetail(wrap, p);
  },

  // 弹窗打开时随数据刷新内容（轮询调用）
  refreshModal() {
    const host = document.querySelector('#pj-mgmt');
    if (!host || document.getElementById('modal').classList.contains('hidden')) { this._wantModal = false; return; }
    const p = this.filtered().find(x => x.id === this.activeId);
    if (!p) { this._wantModal = false; closeModal(); this._detailKey = null; return; }
    this.renderDetail();
  },

  detailHTML(p) {
    const subs = [['overview', '概览'], ['log', '日志'], ['ssl', '域名与证书'], ['settings', '设置']];
    return `
      <div class="card card-flush">
        <div style="display:flex;align-items:center;gap:12px;flex-wrap:wrap;padding:16px 20px;border-bottom:1px solid var(--border)">
          <b style="font-size:16px">${esc(p.name)}</b>
          <span class="pill info">${esc(p.type)}</span>
          <span id="pjd-status"></span>
          <span class="flex1"></span>
          <span id="pjd-actions"></span>
        </div>
        <div class="pj-subtabs">
          ${subs.map(([k, n]) => `<button class="pj-subtab ${this.subTab === k ? 'active' : ''}" data-sub="${k}">${n}</button>`).join('')}
        </div>
        <div class="pj-body" id="pjd-body"></div>
      </div>`;
  },

  bindDetail(el, p) {
    el.querySelectorAll('[data-sub]').forEach(b => {
      b.onclick = () => {
        this.subTab = b.dataset.sub;
        this._detailKey = null;
        this.renderDetail();
      };
    });
    this.renderBody(el.querySelector('#pjd-body'), p);
  },

  renderBody(body, p) {
    if (this.subTab === 'overview') {
      body.innerHTML = `
        <div style="padding:16px 20px">
          <div class="card-h" style="padding:0 0 10px;border-bottom:none"><span class="card-t">运行状态</span></div>
          <div class="info-list">
            ${p.type === 'proxy'
              ? `<div class="row"><span class="k">反代目标</span><span class="v mono">${esc(p.proxy_target || '-')}</span></div>
                 <div class="row"><span class="k">绑定地址</span><span class="v mono">${esc(p.proxy_domain || '-')}</span></div>`
              : `<div class="row"><span class="k">端口</span><span class="v mono">${p.port || '-'}</span></div>`}
            <div class="row"><span class="k">PID</span><span class="v mono" id="pjd-pid">${p.pid || '-'}</span></div>
            <div class="row"><span class="k">运行时长</span><span class="v mono" id="pjd-uptime">${p.status === 'running' ? (p.uptime_sec || 0) + 's' : '-'}</span></div>
            <div class="row"><span class="k">依赖</span><span class="v">${this.depsBadge(p)}</span></div>
          </div>
        </div>
        <div style="padding:0 20px 16px">
          <div class="card-h" style="padding:0 0 10px;border-bottom:none"><span class="card-t">配置信息</span></div>
          <div class="info-list">
            <div class="row"><span class="k">工作目录</span><span class="v mono">${esc(p.work_dir)}</span></div>
            <div class="row"><span class="k">启动命令</span><span class="v mono" style="word-break:break-all">${esc(p.command)}</span></div>
          </div>
        </div>
        ${p.deps_log ? `<div style="padding:0 20px 16px"><details><summary class="muted" style="font-size:12px;cursor:pointer">依赖安装日志</summary>
          <pre class="exec-out" style="max-height:180px;overflow:auto;margin-top:6px">${esc(p.deps_log)}</pre></details></div>` : ''}
        `;
    } else if (this.subTab === 'ssl') {
      body.innerHTML = this.sslHTML(p);
      this.bindSettings(body, p);
    } else if (this.subTab === 'log') {
      const lv = this.logView === 'proj' ? 'proj' : 'run';
      body.innerHTML = `
        <div class="pj-subtabs mb10">
          <button class="pj-subtab ${lv === 'run' ? 'active' : ''}" data-lv="run">运行日志</button>
          <button class="pj-subtab ${lv === 'proj' ? 'active' : ''}" data-lv="proj">项目日志</button>
        </div>
        <pre class="exec-out" id="pjd-logfull" style="max-height:56vh;overflow:auto;min-height:200px">加载中…</pre>`;
      body.querySelectorAll('[data-lv]').forEach(b => {
        b.onclick = () => {
          if (this.logView === b.dataset.lv) return;
          this.logView = b.dataset.lv;
          this._detailKey = null;
          this.renderDetail();
        };
      });
    } else {
      body.innerHTML = this.settingsHTML(p);
      this.bindSettings(body, p);
    }
    if (this.subTab === 'log') {
      if (this.logView === 'proj') this.refreshProjLog(p);
      else this.refreshLogTail(p.id);
    }
  },

  // 站点 nginx 配置编辑弹窗
  async nginxConfModal(id) {
    // 关闭配置弹窗后回到项目设置页
    const reopen = () => { this._wantModal = true; this._detailKey = null; this.renderDetail(); };
    try {
      const d = await API.get(`/projects/${id}/nginx-conf`);
      codeModal('Nginx 配置（' + d.path + '）', d.content, async (content) => {
        try {
          await API.put(`/projects/${id}/nginx-conf`, { content });
          toast('配置已保存');
          closeModal();
          reopen();
        } catch (e) { toast(e.message, false); }
      });
      // X 关闭也回设置页（一次性包装，自动还原）
      const mc = document.getElementById('modal-close');
      const orig = mc.onclick;
      mc.onclick = () => { mc.onclick = orig; if (orig) orig(); reopen(); };
    } catch (e) { toast(e.message, false); }
  },

  settingsHTML(p) {
    const types = ['html', 'python', 'node', 'go', 'java', 'proxy', 'custom'];
    const typeNames = { html: '静态网站 (HTML)', python: 'Python', node: 'Node.js', go: 'Go', java: 'Java', custom: '自定义', proxy: '反向代理' };
    return `
      <div style="padding:16px 20px;max-width:680px">
        <div class="card-h" style="padding:0 0 12px;border-bottom:none"><span class="card-t">基本信息</span></div>
        <div class="setting-item"><div class="setting-text"><div class="setting-name">项目名称</div></div>
          <div class="setting-segment"><input id="pjf-name" class="set-input" value="${esc(p.name)}"></div></div>
        <div class="setting-item"><div class="setting-text"><div class="setting-name">项目类型</div></div>
          <div class="setting-segment"><select id="pjf-type" class="set-input">${types.map(t =>
            `<option value="${t}" ${p.type === t ? 'selected' : ''}>${typeNames[t]}</option>`).join('')}</select></div></div>
        ${p.type !== 'proxy' ? `<div class="setting-item" style="padding:8px 0"><div class="setting-text"><div class="setting-name fs13">端口</div></div>
          <div class="setting-segment"><input id="pjf-port" type="number" class="set-input" style="width:90px;padding:6px 10px" min="0" max="65535" value="${p.port || 0}"></div></div>` : ''}
        ${p.type === 'proxy' ? `<div class="setting-item"><div class="setting-text"><div class="setting-name">反代目标</div><div class="setting-desc">后端服务地址，如 http://127.0.0.1:8080 或 unix:/path/to.sock</div></div>
          <div class="setting-segment"><input id="pjf-target" class="set-input mono" value="${esc(p.proxy_target || '')}" placeholder="http://127.0.0.1:8080"></div></div>` : ''}
        <div class="setting-item"><div class="setting-text"><div class="setting-name">工作目录</div><div class="setting-desc">项目文件所在的绝对路径</div></div>
          <div class="setting-segment"><input id="pjf-dir" class="set-input mono" value="${esc(p.work_dir)}"></div></div>
        ${p.type !== 'html' && p.type !== 'proxy' ? `<div class="setting-item"><div class="setting-text"><div class="setting-name">启动命令</div><div class="setting-desc">支持 {port} 占位符</div></div>
          <div class="setting-segment"><input id="pjf-cmd" class="set-input mono" value="${esc(p.command)}"></div></div>` : ''}
        ${p.type !== 'proxy' ? `<div class="setting-item"><div class="setting-text"><div class="setting-name">崩溃自动重启</div><div class="setting-desc">进程异常退出后 15 秒内自动拉起</div></div>
          <div class="setting-segment"><div class="switch ${p.auto_restart ? 'on' : ''}" id="pjf-autorestart"><div class="switch-knob"></div></div></div></div>` : ''}
        ${p.type === 'html' ? `<div class="setting-item"><div class="setting-text"><div class="setting-name">Nginx 配置</div><div class="setting-desc">本站点独立的 nginx 配置（.panel-nginx.conf），保存前自动校验</div></div>
          <div class="setting-segment"><button class="btn btn-sm" id="pjf-ngx">编辑配置</button></div></div>` : ''}
        <div class="setting-item"><div class="setting-text"></div>
          <div class="setting-segment"><button class="btn btn-primary" id="pjf-save">保存设置</button></div></div>
        <div class="error-text mt8" id="pjf-err"></div>

        <div class="card-h" style="padding:20px 0 12px;border-bottom:none"><span class="card-t">数据备份</span></div>
        <div class="setting-item"><div class="setting-text"><div class="setting-name">项目备份</div><div class="setting-desc">将工作目录打包为 tar.gz 存入备份目录</div></div>
          <div class="setting-segment"><button class="btn btn-sm btn-primary" id="pjf-backup">立即备份</button></div></div>
        <div id="pjf-backups" class="mb8"></div>

        <div class="card-h" style="padding:20px 0 12px;border-bottom:none"><span class="card-t" style="color:var(--danger)">危险操作</span></div>
        <div class="setting-item">
          <div class="setting-text">
            <div class="setting-name" style="color:var(--danger)">删除项目</div>
            <div class="setting-desc">删除项目注册信息（不影响文件），运行中的项目需先停止</div>
          </div>
          <div class="setting-segment"><button class="btn btn-danger btn-sm" id="pjf-del">删除</button></div>
        </div>
      </div>`;
  },

  // 域名与证书页签（aaPanel 风格独立页签）
  sslHTML(p) {
    return `
      <div style="padding:16px 20px;max-width:680px">
        <div class="card-h" style="padding:0 0 12px;border-bottom:none"><span class="card-t">域名与证书</span></div>
        <div class="setting-item">
          <div class="setting-text">
            <div class="setting-name">反向代理</div>
            <div class="setting-desc">绑定域名反代到本站点端口（写入全局 nginx，80 端口）；留空保存可移除</div>
          </div>
          <div class="setting-segment" style="gap:6px">
            <input id="pjf-proxyd" class="set-input" placeholder="如 www.example.com 或 1.2.3.4:8080" style="width:200px" value="${esc(p.proxy_domain || '')}">
            <button class="btn btn-sm" id="pjf-proxy">保存</button>
          </div>
        </div>
        <div class="setting-item">
          <div class="setting-text">
            <div class="setting-name">SSL 证书</div>
          </div>
          <div class="setting-segment" style="gap:6px">
            <input id="pjf-domain" class="set-input" placeholder="如 www.example.com 或 1.2.3.4:8080" style="width:200px">
            <button class="btn btn-sm btn-primary" id="pjf-ssl">申请证书</button>
            <button class="btn btn-sm" id="pjf-ssl-view">查看证书</button>
          </div>
        </div>
        <div class="setting-item">
          <div class="setting-text">
            <div class="setting-name">访问统计</div>
            <div class="setting-desc" id="pjf-acc">反代生效后统计 PV/UV</div>
          </div>
          <div class="setting-segment"></div>
        </div>
        <div class="setting-item">
          <div class="setting-text">
            <div class="setting-name">强制 HTTPS</div>
            <div class="setting-desc">开启后 80 端口自动 301 跳转到 443（需已签发证书）</div>
          </div>
          <div class="setting-segment"><div class="switch ${p.force_ssl ? 'on' : ''}" id="pjf-forcessl"><div class="switch-knob"></div></div></div>
        </div>
      </div>`;
  },

  // 编辑/查看证书与私钥（PEM 内容）
  sslEditModal(id) {
    API.get(`/projects/${id}/ssl-files`).then(d => {
      const wrap = document.createElement('div');
      wrap.innerHTML = `
        <div class="setting-item"><div class="setting-text"><div class="setting-name">证书（公钥）fullchain.pem</div></div></div>
        <textarea id="ssl-cert" class="set-input mono" rows="8" style="width:100%;font-size:11px" spellcheck="false">${esc(d.cert || '')}</textarea>
        <div class="setting-item mt10"><div class="setting-text"><div class="setting-name">私钥 key.pem</div></div></div>
        <textarea id="ssl-key" class="set-input mono" rows="8" style="width:100%;font-size:11px" spellcheck="false">${esc(d.key || '')}</textarea>
        <div class="error-text mt8" id="ssl-err"></div>
        <div class="setting-actions">
          <button class="btn" id="ssl-cancel">取消</button>
          <button class="btn btn-primary" id="ssl-save">保存</button>
        </div>`;
      openModal('编辑证书/私钥', wrap, true);
      wrap.querySelector('#ssl-cancel').onclick = closeModal;
      wrap.querySelector('#ssl-save').onclick = async () => {
        const err = wrap.querySelector('#ssl-err');
        err.textContent = '';
        try {
          await API.put(`/projects/${id}/ssl-files`, {
            cert: wrap.querySelector('#ssl-cert').value,
            key: wrap.querySelector('#ssl-key').value,
          });
          toast('证书已更新');
          closeModal();
        } catch (e) { err.textContent = e.message; }
      };
    }).catch(e => toast(e.message, false));
  },

  bindSettings(body, p) {
    const proxyBtn = body.querySelector('#pjf-proxy');
    if (proxyBtn) proxyBtn.onclick = async () => {
      const domain = (body.querySelector('#pjf-proxyd').value || '').trim();
      try {
        await API.post(`/projects/${p.id}/proxy`, { domain });
        toast(domain ? '反向代理已配置: ' + domain : '反向代理已移除');
      } catch (e) { toast(e.message, false); }
    };
    const sslBtn = body.querySelector('#pjf-ssl');
    if (sslBtn) sslBtn.onclick = async () => {
      const domain = (body.querySelector('#pjf-domain').value || '').trim();
      if (!domain) { toast('请输入域名', false); return; }
      try {
        toast('正在申请证书，请稍候…');
        const d = await API.post(`/projects/${p.id}/ssl`, { domain });
        toast(d && d.skipped ? (d.note || '证书仍有效，已跳过申请') : '证书已签发并写入 nginx 配置');
      } catch (e) { toast(e.message, false); }
    };
    const sslViewBtn = body.querySelector('#pjf-ssl-view');
    if (sslViewBtn) sslViewBtn.onclick = async () => {
      try {
        const d = await API.get(`/projects/${p.id}/ssl-expiry`);
        if (!d.installed) { toast('尚未安装证书', false); return; }
        const wrap = document.createElement('div');
        wrap.innerHTML = `<div class="info-list">
          <div class="row"><span class="k">域名</span><span class="v">${esc(d.domain || '-')}</span></div>
          <div class="row"><span class="k">颁发机构</span><span class="v">${esc(d.issuer || '-')}</span></div>
          <div class="row"><span class="k">生效时间</span><span class="v">${esc(d.not_before || '-')}</span></div>
          <div class="row"><span class="k">到期时间</span><span class="v">${esc(d.not_after || '-')}</span></div>
          <div class="row"><span class="k">剩余天数</span><span class="v" style="color:${d.expired ? 'var(--danger)' : d.days_left <= 30 ? 'var(--warn)' : 'inherit'}">${d.days_left} 天${d.expired ? '（已过期）' : ''}</span></div>
          <div class="row"><span class="k">证书路径</span><span class="v mono fs12">${esc(d.cert_path || '-')}</span></div>
        </div>
        <div style="margin-top:14px;text-align:right"><button class="btn btn-sm" id="ssl-edit-btn">编辑证书/私钥</button></div>`;
        openModal('证书信息', wrap, true);
        wrap.querySelector('#ssl-edit-btn').onclick = () => this.sslEditModal(p.id);
      } catch (e) { toast(e.message, false); }
    };
    // 项目类型下拉美化（与全局自定义下拉一致）
    const typeSelSet = body.querySelector('#pjf-type');
    if (typeSelSet) customSelect(typeSelSet, { search: false });
    // 开关样式：点击切换 .on
    const arSw = body.querySelector('#pjf-autorestart');
    if (arSw) arSw.onclick = () => arSw.classList.toggle('on');
    // 强制 HTTPS 开关：需已有域名反代，切换时重写 nginx 配置
    const forceChk = body.querySelector('#pjf-forcessl');
    if (forceChk) forceChk.onclick = async () => {
      const on = !forceChk.classList.contains('on');
      const domain = ((body.querySelector('#pjf-proxyd') || {}).value || p.proxy_domain || '').trim();
      if (on && !domain) {
        toast('请先配置反向代理域名', false);
        return;
      }
      try {
        await API.post(`/projects/${p.id}/proxy`, { domain, force_ssl: on });
        forceChk.classList.toggle('on');
        toast(on ? '已开启强制 HTTPS' : '已关闭强制 HTTPS');
      } catch (e) { toast(e.message, false); }
    };
    // 访问统计（反代 access_log 聚合）
    API.get(`/projects/${p.id}/access-stats`).then(d => {
      const el = body.querySelector('#pjf-acc');
      if (el) el.textContent = `今日 PV ${d.today_pv || 0} · UV ${d.uv || 0} · 总 PV ${d.pv || 0} · 4xx ${d.err_4xx || 0}`;
    }).catch(() => {});
    const ngxBtn = body.querySelector('#pjf-ngx');
    if (ngxBtn) ngxBtn.onclick = () => this.nginxConfModal(p.id);
    const saveBtn = body.querySelector('#pjf-save');
    if (saveBtn) saveBtn.onclick = async () => {
      const err = body.querySelector('#pjf-err');
      err.textContent = '';
      const newPort = parseInt((body.querySelector('#pjf-port') || { value: '0' }).value, 10) || 0;
      try {
        await API.put(`/projects/${p.id}`, {
          id: p.id,
          name: body.querySelector('#pjf-name').value.trim(),
          type: body.querySelector('#pjf-type').value,
          work_dir: body.querySelector('#pjf-dir').value.trim(),
          port: newPort,
          command: (body.querySelector('#pjf-cmd') || { value: '' }).value.trim(),
          proxy_target: (body.querySelector('#pjf-target') || { value: '' }).value.trim(),
          auto_restart: !!(body.querySelector('#pjf-autorestart') || { classList: { contains: () => false } }).classList.contains('on'),
        });
        // 端口/命令/目录变更需重启才生效；运行中自动重启
        if (p.status === 'running') {
          try { await API.post(`/projects/${p.id}/action`, { action: 'restart' }); toast('已保存并重启，端口/命令已生效'); }
          catch (e) { toast('已保存，但重启失败: ' + e.message, false); }
        } else {
          toast('已保存');
        }
        this._detailKey = null;
        this.load();
      } catch (e) {
        err.textContent = e.message;
      }
    };
    // 备份管理
    const bkBox = body.querySelector('#pjf-backups');
    const loadBks = async () => {
      if (!bkBox) return;
      try {
        const d = await API.get(`/projects/${p.id}/backups`);
        const list = d.backups || [];
        bkBox.innerHTML = list.length ? `<div class="table-wrap"><table class="tbl"><thead><tr><th>文件名</th><th>大小</th><th>时间</th><th></th></tr></thead><tbody>` +
          list.map(b => `<tr><td class="mono fs12">${esc(b.name)}</td><td>${(b.size/1048576).toFixed(1)} MB</td><td class="muted fs12">${esc(b.time)}</td>
            <td><a class="btn btn-sm" href="${API_BASE}/projects/${p.id}/backup/${encodeURIComponent(b.name)}" download>下载</a>
            <button class="btn btn-sm btn-danger" data-bkdel="${esc(b.name)}">删除</button></td></tr>`).join('') + '</tbody></table></div>'
          : '<div class="empty-tip" style="padding:6px 0;font-size:12px">暂无备份</div>';
        bkBox.querySelectorAll('[data-bkdel]').forEach(b => {
          b.onclick = async () => {
            if (!await confirmDialog('删除备份', `确定删除 ${b.dataset.bkdel}？`)) return;
            try { await API.del(`/projects/${p.id}/backup/${encodeURIComponent(b.dataset.bkdel)}`); toast('已删除'); loadBks(); }
            catch (e) { toast(e.message, false); }
          };
        });
      } catch (e) {}
    };
    loadBks();
    const bkBtn = body.querySelector('#pjf-backup');
    if (bkBtn) bkBtn.onclick = async () => {
      bkBtn.disabled = true; bkBtn.textContent = '备份中…';
      try {
        const d = await API.post(`/projects/${p.id}/backup`);
        toast(`备份完成 ${(d.size/1048576).toFixed(1)} MB`);
        loadBks();
      } catch (e) { toast(e.message, false); }
      bkBtn.disabled = false; bkBtn.textContent = '立即备份';
    };
    const delBtn = body.querySelector('#pjf-del');
    if (delBtn) delBtn.onclick = () => {
      confirmDialog('删除项目', `确定删除项目 "${p.name}"？仅删除注册信息，不影响文件。`, async () => {
        try {
          await API.del(`/projects/${p.id}`);
          toast('已删除');
          this.activeId = null;
          this._detailKey = null;
          this.load();
        } catch (e) { toast(e.message, false); }
      }, true);
    };
  },

  updateDetailBits(p) {
    const st = document.getElementById('pjd-status');
    if (st) st.innerHTML = this.statusPill(p);
    const up = document.getElementById('pjd-uptime');
    if (up) up.textContent = p.status === 'running' ? (p.uptime_sec || 0) + 's' : '-';
    const pid = document.getElementById('pjd-pid');
    if (pid) pid.textContent = p.pid || '-';

    const acts = document.getElementById('pjd-actions');
    if (acts) {
      const running = p.status === 'running';
      acts.innerHTML = (running
        ? `<button class="btn btn-sm btn-danger" data-a="stop">停止</button>
           <button class="btn btn-sm" data-a="restart">重启</button>`
        : `<button class="btn btn-sm btn-primary" data-a="start">启动</button>`) +
        `${p.type === 'proxy'
          ? (p.proxy_domain ? `<a class="btn btn-sm" href="http://${esc(p.proxy_domain)}" target="_blank" rel="noopener">访问</a>` : '')
          : (p.port > 0 ? `<a class="btn btn-sm" href="http://${location.hostname}:${p.port}" target="_blank" rel="noopener">访问 :${p.port}</a>` : '')}
         <button class="btn btn-sm" id="pj-deps-btn" title="安装/重装项目依赖（requirements.txt / package.json / go.mod 等）">依赖</button>
         <button class="btn btn-sm" id="pj-sdk-btn">SDK</button>`;
      acts.querySelectorAll('[data-a]').forEach(b => {
        b.onclick = () => this.action(p.id, b.dataset.a);
      });
      const depsBtn = acts.querySelector('#pj-deps-btn');
      if (depsBtn) depsBtn.onclick = async () => {
        try {
          await API.post(`/projects/${p.id}/action`, { action: 'deps' });
          toast('依赖安装已开始，完成后查看概览页');
          this._detailKey = null;
          this.load();
        } catch (e) { toast(e.message, false); }
      };
      const sdkBtn = acts.querySelector('#pj-sdk-btn');
      if (sdkBtn) sdkBtn.onclick = () => this.showSDK(p);
    }
  },

  depsBadge(p) {
    if (p.deps_status === 'running') return '<span class="pill warn">安装中…</span>';
    if (p.deps_status === 'error') return '<span class="pill err">安装失败</span>';
    if (p.deps_done) return '<span class="pill ok">已安装</span>';
    return '<span class="pill muted">未安装</span>';
  },

  // 项目日志：依赖安装日志 + 依赖状态（运行输出在“运行日志”页签）
  refreshProjLog(p) {
    const full = document.getElementById('pjd-logfull');
    if (!full || this.subTab !== 'log' || this.logView !== 'proj') return;
    const status = { running: '安装中', ok: '成功', error: '失败' }[p.deps_status] || (p.deps_done ? '已安装' : '未安装');
    let out = `[依赖状态] ${status}\n`;
    out += p.deps_log && p.deps_log.trim() ? p.deps_log : '(暂无项目日志)';
    full.textContent = out;
    full.scrollTop = full.scrollHeight;
  },

  async refreshLogTail(id) {
    try {
      const d = await API.get(`/projects/${id}/log`);
      const out = d.output || '';
      const full = document.getElementById('pjd-logfull');
      if (full && this.subTab === 'log') {
        full.textContent = out || '(暂无输出)';
        full.scrollTop = full.scrollHeight;
      }
    } catch (e) { /* project may have no run record yet */ }
  },

  async action(id, act) {
    try {
      await API.post(`/projects/${id}/action`, { action: act });
      toast(act === 'stop' ? '已停止' : '操作完成');
      this._detailKey = null;
      // 状态异步更新（kill 后 Wait 协程才置 exited），延迟刷新拿到新状态
      setTimeout(() => this.load(), act === 'stop' || act === 'restart' ? 800 : 300);
    } catch (e) { toast(e.message, false); }
  },

  // ---------- SDK 管理 ----------

  // project type → runtime type used by the SDK catalog (html uses system nginx)
  sdkTypeOf(t) { return t; },

  // 项目级 SDK 管理：当前项目可单独指定运行时
  showSDK(p) {
    const apiType = this.sdkTypeOf(p.type);
    if (!['html', 'python', 'node', 'go', 'java'].includes(apiType)) {
      toast('该项目类型不支持 SDK 管理', false);
      return;
    }
    this.sdkModal({
      title: `SDK 管理 · ${p.name}`,
      apiType,
      labelType: this.TYPE_NAMES[p.type] || p.type,
      current: p.sdk || '',
      currentNote: p.sdk ? '' : '（未指定，跟随类型默认）',
      useLabel: '用于此项目',
      onUse: async (ref) => {
        await API.put(`/projects/${p.id}`, {
          id: p.id, name: p.name, type: p.type, work_dir: p.work_dir,
          port: p.port, command: p.command, sdk: ref,
        });
        p.sdk = ref;
        toast('已切换 SDK，重启项目后生效');
        this.load();
      },
    });
  },

  // 类型级 SDK 管理：设置该类型项目的默认运行时
  showSDKType(projType) {
    const apiType = this.sdkTypeOf(projType);
    if (!['html', 'python', 'node', 'go', 'java'].includes(apiType)) {
      toast('该项目类型不支持 SDK 管理', false);
      return;
    }
    this.sdkModal({
      title: `SDK 管理 · ${this.TYPE_NAMES[projType]}`,
      apiType,
      labelType: this.TYPE_NAMES[projType],
      defaultFor: projType, // enables 设为默认/清除默认
    });
  },

  async sdkModal(opts) {
    const { apiType } = opts;
    const wrap = document.createElement('div');
    // #sdk-log 放在重绘区域外，避免每次 render 重建导致输出框闪烁
    wrap.innerHTML = `<div id="sdk-modal-body"><div class="ldg" style="padding:20px;text-align:center">加载中…</div></div>
      <pre class="exec-out hidden" id="sdk-log" style="max-height:180px;overflow:auto;margin-top:12px"></pre>`;
    openModal(opts.title, wrap, true);

    let pollTimer = null;
    let typeDefault = '';
    const stopPoll = () => { if (pollTimer) { clearInterval(pollTimer); pollTimer = null; } };

    let lastSig = '';
    const render = (d) => {
      const inst = d.installed || [];
      const avail = d.available || [];
      const downloading = d.downloading || [];
      const cur = opts.defaultFor ? typeDefault : (opts.current || '');
      const curRef = cur ? `${apiType}/${cur.includes('/') ? cur.split('/')[1] : cur}` : '';
      const verOf = (ref) => ref.includes('/') ? ref.split('/')[1] : ref;

      // 数据未变化时跳过 DOM 重建，避免轮询导致界面闪烁
      const sig = JSON.stringify([
        inst, d.system, downloading, cur, typeDefault,
        avail.map(a => a.version + (a.installed ? ':i' : '')),
      ]);
      if (sig === lastSig) return;
      lastSig = sig;

      const body = wrap.querySelector('#sdk-modal-body');
      body.innerHTML = `
        <div class="muted" style="margin-bottom:12px">
          当前 SDK：<b style="color:var(--primary-dk)">${cur ? esc(cur) : '系统默认'}</b>
          ${opts.currentNote ? `<span class="muted fs12">${esc(opts.currentNote)}</span>` : ''}
          <span style="margin-left:12px">类型：${esc(opts.labelType)}</span>
          ${opts.defaultFor && typeDefault ? `<button class="btn btn-sm" id="sdk-clear" style="margin-left:10px">清除默认</button>` : ''}
        </div>
        <div class="muted" style="font-size:12.5px;margin-bottom:6px">已安装</div>
        <div class="sdk-list">
          ${inst.map(v => {
            const ref = `${apiType}/${v}`;
            const active = verOf(curRef) === v || cur === ref;
            return `<div class="sdk-row">
              <span class="mono">${esc(v)}</span>
              <span class="flex1"></span>
              ${active ? '<span class="pill ok">' + (opts.defaultFor ? '默认' : '使用中') + '</span>'
                : `<button class="btn btn-sm" data-use="${esc(v)}">${opts.defaultFor ? '设为默认' : (opts.useLabel || '使用')}</button>`}
              <button class="btn btn-sm btn-danger" data-del="${esc(v)}">删除</button>
            </div>`;
          }).join('')}
          ${d.system ? `<div class="sdk-row">
            <span class="mono">${esc(d.system)}</span>
            <span class="muted fs12">系统环境</span>
            <span class="flex1"></span>
            <span class="pill ok">系统</span>
          </div>` : ''}
          ${!inst.length && !d.system ? '<div class="muted" style="padding:8px 0">暂无已安装版本</div>' : ''}
        </div>
        <div class="muted" style="font-size:12.5px;margin:14px 0 6px">可下载</div>
        <div class="sdk-list">
          ${avail.filter(a => !a.installed).map(a => {
            const dl = downloading.includes(`${apiType}/${a.version}`);
            return `<div class="sdk-row">
              <span>${esc(a.name || a.version)} <span class="muted mono">${esc(a.version)}</span></span>
              <span class="flex1"></span>
              ${dl ? '<span class="pill warn">下载中…</span>'
                   : `<button class="btn btn-sm btn-primary" data-dl="${esc(a.version)}">下载</button>`}
            </div>`;
          }).join('') || '<div class="muted" style="padding:8px 0">无可用版本</div>'}
        </div>
        ${opts.defaultFor ? '<div class="muted" style="font-size:12px;margin-top:10px">设为默认后，该类型下未单独指定 SDK 的项目启动时将使用此运行时</div>' : ''}`;

      wrap.querySelectorAll('[data-use]').forEach(b => {
        b.onclick = async () => {
          const ref = `${apiType}/${b.dataset.use}`;
          try {
            if (opts.defaultFor) {
              await API.put('/sdk/default', { type: opts.defaultFor, sdk: ref });
              toast(I18N.t('sdk.setdef').replace('{t}', opts.labelType));
            } else {
              await opts.onUse(ref);
            }
            refresh();
          } catch (e) { toast(e.message, false); }
        };
      });
      const clr = wrap.querySelector('#sdk-clear');
      if (clr) clr.onclick = async () => {
        try {
          await API.put('/sdk/default', { type: opts.defaultFor, sdk: '' });
          toast('已清除默认 SDK');
          refresh();
        } catch (e) { toast(e.message, false); }
      };
      wrap.querySelectorAll('[data-del]').forEach(b => {
        b.onclick = () => {
          confirmDialog(I18N.t('sdk.del'), I18N.t('sdk.delconfirm').replace('{ref}', apiType + '/' + b.dataset.del), async () => {
            try {
              await API.post('/sdk/delete', { type: apiType, version: b.dataset.del });
              toast('已删除');
              refresh();
            } catch (e) { toast(e.message, false); }
          }, true);
        };
      });
      wrap.querySelectorAll('[data-dl]').forEach(b => {
        b.onclick = async () => {
          try {
            await API.post('/sdk/download', { type: apiType, version: b.dataset.dl });
            toast('下载已开始');
            startPoll();
            refresh();
          } catch (e) { toast(e.message, false); }
        };
      });
    };

    const refreshLog = async () => {
      const d = await API.get(`/sdk?type=${apiType}`).catch(() => null);
      if (!d) return;
      const dl = d.downloading || [];
      const logEl = wrap.querySelector('#sdk-log');
      if (dl.length) {
        const [t, v] = dl[0].split('/');
        const lg = await API.get(`/sdk/log?type=${t}&version=${v}`).catch(() => null);
        if (lg && logEl) {
          logEl.classList.remove('hidden');
          logEl.textContent = lg.output || '';
          logEl.scrollTop = logEl.scrollHeight;
        }
      } else if (logEl) {
        logEl.classList.add('hidden');
      }
    };

    const refresh = async () => {
      try {
        const [d, def] = await Promise.all([
          API.get(`/sdk?type=${apiType}`),
          opts.defaultFor ? API.get(`/sdk/default?type=${opts.defaultFor}`).catch(() => null) : Promise.resolve(null),
        ]);
        if (def) typeDefault = def.sdk || '';
        render(d);
        refreshLog();
      } catch (e) {
        wrap.innerHTML = `<div class="error-text" style="padding:16px">${esc(e.message)}</div>`;
      }
    };

    const startPoll = () => {
      if (pollTimer) return;
      pollTimer = setInterval(async () => {
        if (!document.contains(wrap)) { stopPoll(); return; }
        await refresh();
        const d = await API.get(`/sdk?type=${apiType}`).catch(() => null);
        if (d && !(d.downloading || []).length) { stopPoll(); refresh(); }
      }, 2500);
    };

    await refresh();
  },

  editDialog(p, presetType) {
    if (p) return this.editExisting(p);
    this.createDialog(presetType || null);
  },

  // ---------- create dialog: per-type fields ----------

  dirField(desc) {
    return `<div class="setting-item"><div class="setting-text"><div class="setting-name">项目目录</div><div class="setting-desc">${desc || '项目文件所在的绝对路径'}</div></div>
      <div class="setting-segment"><input id="pjf-dir" class="set-input mono" placeholder="/var/www/site" autocomplete="off"></div></div>`;
  },
  optField(id, name, desc, ph, type = 'text') {
    return `<div class="setting-item"><div class="setting-text"><div class="setting-name">${name}</div>${desc ? `<div class="setting-desc">${desc}</div>` : ''}</div>
      <div class="setting-segment"><input id="${id}" class="set-input mono" type="${type}" placeholder="${ph || ''}" autocomplete="off" spellcheck="false"></div></div>`;
  },
  selField(id, name, desc, options) {
    return `<div class="setting-item"><div class="setting-text"><div class="setting-name">${name}</div>${desc ? `<div class="setting-desc">${desc}</div>` : ''}</div>
      <div class="setting-segment"><select id="${id}" class="set-input">${options.map(o => `<option value="${o.v}">${o.n}</option>`).join('')}</select></div></div>`;
  },

  dynFieldsHTML(type) {
    const d = this.dirField();
    switch (type) {
      case 'html':
        return this.dirField('项目文件所在的绝对路径；留空将按绑定域名/项目名自动创建子目录')
          + this.optField('pj-domain', '绑定域名/IP', '可选；填写后自动按域名建目录并记录关联', 'www.example.com 或 1.2.3.4');
      case 'python':
        return d + this.optField('pj-entry', '入口文件', 'Python 入口脚本', 'app.py')
          + this.optField('pj-args', '额外参数', '可选，如 -m flask run 或 --port 5000', '--host 0.0.0.0');
      case 'node':
        return d + this.selField('pj-mode', '启动方式', '', [
          { v: '0', n: 'npm start（package.json scripts）' },
          { v: '1', n: 'node 入口文件' },
          { v: '2', n: 'npm run 脚本名' },
        ]) + this.optField('pj-arg', '文件 / 脚本名', 'node 模式填入口文件，npm run 模式填脚本名', 'server.js / build');
      case 'go':
        return d + this.selField('pj-mode', '运行方式', '', [
          { v: '0', n: 'go run .（源码运行）' },
          { v: '1', n: '运行已编译二进制' },
        ]) + this.optField('pj-gobin', '二进制路径', '仅“运行二进制”时需要', './app 或 /opt/app/bin/app');
      case 'java':
        return d + this.optField('pj-jar', 'JAR 文件', '必填，如 app.jar 或 /opt/app/app.jar', 'app.jar')
          + this.optField('pj-jvm', 'JVM 参数', '可选，如 -Xmx512m -Dspring.profile=prod', '-Xmx512m');
      case 'proxy':
        return this.optField('pj-target', '反代目标', '后端服务地址，如 http://127.0.0.1:8080 或 unix:/path/to.sock', 'http://127.0.0.1:8080')
          + this.optField('pj-domain', '绑定域名', '必填；写入全局 nginx 反代配置', 'www.example.com');
      default:
        return d + this.optField('pj-cmd-x', '启动命令', '必填，支持 {port} 占位符', 'java -jar app.jar');
    }
  },

  composeCmd(type, wrap) {
    const v = (s) => ((wrap.querySelector(s) || {}).value || '').trim();
    switch (type) {
      case 'html':
        return v('#pj-cmd-x') || 'nginx';
      case 'python':
        return `python3 ${v('#pj-entry') || 'app.py'}${v('#pj-args') ? ' ' + v('#pj-args') : ''}`;
      case 'node': {
        const m = v('#pj-mode') || '0';
        if (m === '0') return 'npm start';
        if (m === '1') return `node ${v('#pj-arg') || 'server.js'}`;
        return `npm run ${v('#pj-arg') || 'start'}`;
      }
      case 'go':
        return (v('#pj-mode') || '0') === '0' ? 'go run .' : (v('#pj-gobin') || './app');
      case 'proxy':
        return 'nginx 反向代理';
      case 'java': {
        const jar = v('#pj-jar');
        if (!jar) return '';
        const jvm = v('#pj-jvm');
        return `java ${jvm ? jvm + ' ' : ''}-jar ${jar}`;
      }
      default:
        return v('#pj-cmd-x');
    }
  },

  createDialog(initType) {
    const types = ['html', 'python', 'node', 'go', 'java', 'proxy', 'custom'];
    const hasPreset = !!initType; // from a type tab → hide the type picker
    let curType = initType || 'html';
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="setting-item"><div class="setting-text"><div class="setting-name">项目名称</div></div>
        <div class="setting-segment"><input id="pj-name" class="set-input" placeholder="如 my-site"></div></div>
      ${hasPreset ? '' : `<div class="setting-item"><div class="setting-text"><div class="setting-name">项目类型</div></div>
        <div class="setting-segment"><select id="pj-type" class="set-input">${types.map(t =>
          `<option value="${t}" ${t === curType ? 'selected' : ''}>${this.TYPE_NAMES[t]}</option>`).join('')}</select></div></div>`}
      <div class="setting-item" id="pj-port-item"><div class="setting-text"><div class="setting-name">端口</div><div class="setting-desc">应用监听端口，注入环境变量 PORT；0 表示不设置</div></div>
        <div class="setting-segment"><input id="pj-port" type="number" class="set-input" style="width:110px" min="0" max="65535" value="8080"></div></div>
      <div id="pj-dyn"></div>
      <div class="setting-item"><div class="setting-text"><div class="setting-name">启动命令预览</div><div class="setting-desc">根据上方配置自动生成</div></div>
        <div class="setting-segment"><code id="pj-preview" class="mono" style="font-size:12px;color:var(--primary-dk)"></code></div></div>
      <div class="error-text" id="pj-err" style="margin:8px 0"></div>
      <div class="setting-actions">
        <button class="btn" id="pj-cancel">取消</button>
        <button class="btn btn-primary" id="pj-ok">创建</button>
      </div>`;
    openModal(`新建${hasPreset ? this.TYPE_NAMES[curType] + ' ' : ''}项目`, wrap, true);

    const dyn = wrap.querySelector('#pj-dyn');
    const preview = wrap.querySelector('#pj-preview');
    const err = wrap.querySelector('#pj-err');
    const typeSel = wrap.querySelector('#pj-type');
    if (typeSel) customSelect(typeSel, { search: false });

    const updatePreview = () => {
      const port = (wrap.querySelector('#pj-port').value || '0').trim();
      const cmd = this.composeCmd(curType, wrap);
      preview.textContent = cmd ? cmd.replaceAll('{port}', port || '0') : '（请填写必填项）';
    };
    const refresh = () => {
      // proxy 类型端口由 proxy_target 决定，隐藏端口项
      const portItem = wrap.querySelector('#pj-port-item');
      if (portItem) portItem.style.display = curType === 'proxy' ? 'none' : '';
      dyn.innerHTML = this.dynFieldsHTML(curType);
      attachDirPicker(dyn.querySelector('#pjf-dir'));
      dyn.querySelectorAll('input,select').forEach(i => i.addEventListener('input', updatePreview));
      updatePreview();
    };
    if (typeSel) typeSel.onchange = () => { curType = typeSel.value; refresh(); };
    wrap.querySelector('#pj-port').addEventListener('input', updatePreview);
    refresh();

    wrap.querySelector('#pj-cancel').onclick = closeModal;
    wrap.querySelector('#pj-ok').onclick = async () => {
      err.textContent = '';
      const name = wrap.querySelector('#pj-name').value.trim();
      const dir = (wrap.querySelector('#pjf-dir') || {}).value?.trim() || '';
      const domain = (wrap.querySelector('#pj-domain') || {}).value?.trim() || '';
      const target = (wrap.querySelector('#pj-target') || {}).value?.trim() || '';
      const portNum = parseInt(wrap.querySelector('#pj-port').value, 10) || 0;
      const cmd = this.composeCmd(curType, wrap).replaceAll('{port}', String(portNum));
      if (!name) { err.textContent = '请输入项目名称'; return; }
      if (!dir && curType !== 'html' && curType !== 'proxy') { err.textContent = '请输入项目目录'; return; }
      if (curType === 'proxy' && !target) { err.textContent = '请输入反代目标地址'; return; }
      if (curType === 'proxy' && !domain) { err.textContent = '请输入绑定域名'; return; }
      if (!cmd && curType !== 'proxy') { err.textContent = curType === 'java' ? '请填写 JAR 文件' : '请填写启动命令'; return; }
      try {
        const created = await API.post('/projects', {
          name, type: curType, work_dir: dir,
          port: curType === 'proxy' ? 0 : portNum,
          command: curType === 'proxy' ? '' : cmd,
          proxy_domain: domain,
          proxy_target: target,
        });
        closeModal();
        toast('项目「' + name + '」创建成功');
        if (domain && created && created.id) {
          try { await API.post(`/projects/${created.id}/proxy`, { domain }); }
          catch (e) { toast('域名已记录，反代配置失败: ' + e.message, false); }
        }
        if (created && created.id) {
          try { await API.post(`/projects/${created.id}/action`, { action: 'start' }); } catch (e) {}
        }
        this.activeId = created && created.id ? created.id : null;
        this.typeFilter = curType;
        this.subTab = 'overview';
        this._detailKey = null;
        this.load();
      } catch (e) {
        err.textContent = e.message;
      }
    };
    setTimeout(() => wrap.querySelector('#pj-name').focus(), 50);
  },

  editExisting(p) {
    const isEdit = true;
    const types = ['html', 'python', 'node', 'go', 'java', 'proxy', 'custom'];
    const typeNames = this.TYPE_NAMES;
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="setting-item"><div class="setting-text"><div class="setting-name">项目名称</div></div>
        <div class="setting-segment"><input id="pj-name" class="set-input" value="${esc(p ? p.name : '')}" placeholder="如 my-site"></div></div>
      <div class="setting-item"><div class="setting-text"><div class="setting-name">项目类型</div></div>
        <div class="setting-segment"><select id="pj-type" class="set-input">${types.map(t =>
          `<option value="${t}" ${p.type === t ? 'selected' : ''}>${typeNames[t]}</option>`).join('')}</select></div></div>
      <div class="setting-item"><div class="setting-text"><div class="setting-name">工作目录</div><div class="setting-desc">项目文件所在的绝对路径</div></div>
        <div class="setting-segment"><input id="pj-dir" class="set-input mono" value="${esc(p ? p.work_dir : '')}" placeholder="/var/www/my-site"></div></div>
      <div class="setting-item"><div class="setting-text"><div class="setting-name">端口</div><div class="setting-desc">应用监听端口，注入环境变量 PORT；0 表示不设置</div></div>
        <div class="setting-segment"><input id="pj-port" type="number" class="set-input" style="width:110px" min="0" max="65535" value="${p ? p.port : 8080}"></div></div>
      <div class="setting-item"><div class="setting-text"><div class="setting-name">启动命令</div><div class="setting-desc">支持 {port} 占位符；留空使用类型默认命令</div></div>
        <div class="setting-segment"><input id="pj-cmd" class="set-input mono" value="${esc(p.command)}" placeholder="${esc(this.defaults[p.type] || '')}"></div></div>
      <div class="setting-actions">
        <button class="btn" id="pj-cancel">取消</button>
        <button class="btn btn-primary" id="pj-ok">${isEdit ? '保存' : '创建'}</button>
      </div>`;
    openModal(isEdit ? '编辑项目' : '新建项目', wrap, true);
    attachDirPicker(wrap.querySelector('#pj-dir'));

    const typeSel = wrap.querySelector('#pj-type');
    customSelect(typeSel, { search: false });
    const cmdIn = wrap.querySelector('#pj-cmd');
    typeSel.onchange = () => {
      if (!isEdit && !cmdIn.value) cmdIn.value = this.defaults[typeSel.value] || '';
      cmdIn.placeholder = this.defaults[typeSel.value] || '';
    };

    wrap.querySelector('#pj-cancel').onclick = closeModal;
    wrap.querySelector('#pj-ok').onclick = async () => {
      const body = {
        name: wrap.querySelector('#pj-name').value.trim(),
        type: typeSel.value,
        work_dir: wrap.querySelector('#pj-dir').value.trim(),
        port: parseInt(wrap.querySelector('#pj-port').value, 10) || 0,
        command: cmdIn.value.trim(),
      };
      try {
        if (isEdit) {
          body.id = p.id;
          await API.put(`/projects/${p.id}`, body);
        } else {
          const created = await API.post('/projects', body);
          this.activeId = created && created.id ? created.id : null;
          this.subTab = 'overview';
        }
        closeModal();
        toast(isEdit ? '已保存' : '已创建');
        this._detailKey = null;
        this.load();
      } catch (e) {
        toast(e.message, false);
      }
    };
    setTimeout(() => wrap.querySelector('#pj-name').focus(), 50);
  },
};
