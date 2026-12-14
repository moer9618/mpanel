// WAF 防火墙独立页面：概览/防护事件/黑白名单/地区限制/封禁/自定义规则/攻击报表/网站统计/全局设置
const WafPage = {
  projects: [], selId: null, tab: 'overview', cfg: {}, stats: null, aclTab: 'block', aclPage: 0,

  TABS: [
    ['overview', '概览'], ['events', '防护事件'],
    ['acl', '黑白名单'], ['region', '地区限制'], ['ban', '封禁'],
    ['custom', '自定义规则'], ['report', '攻击报表'], ['stats', '网站统计'], ['global', '全局设置'],
  ],

  mount(el) {
    el.innerHTML = `
      <div class="card" style="padding:14px 20px;margin-bottom:14px">
        <div class="setting-item"><div class="setting-text"><div class="setting-name">选择站点</div><div class="setting-desc">WAF 规则按站点独立配置，仅 HTML 项目</div></div>
          <div class="setting-segment">
            <span style="position:relative;display:inline-block">
              <button class="set-input" id="waf-site-btn" style="width:280px"><span id="waf-site-name" class="mono" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap">选择站点</span></button>
              <div id="waf-site-menu" class="hidden" style="position:absolute;top:calc(100% + 6px);left:0;z-index:60;width:280px;background:var(--card,#fff);border:1px solid var(--border);border-radius:10px;box-shadow:0 10px 34px rgba(0,0,0,.14);padding:8px">
                <input id="waf-site-q" class="set-input" placeholder="搜索站点…" style="width:100%;margin-bottom:6px" autocomplete="off">
                <div id="waf-site-list" style="max-height:280px;overflow:auto"></div>
              </div>
            </span>
            <button class="btn btn-sm" id="waf-refresh">刷新</button>
          </div></div>
      </div>
      <div class="pj-subtabs" id="waf-tabs" style="margin-bottom:12px"></div>
      <div id="waf-body"></div>`;
    this.loadSites().then(() => {
      const btn = el.querySelector('#waf-site-btn');
      const menu = el.querySelector('#waf-site-menu');
      const q = el.querySelector('#waf-site-q');
      const close = () => menu.classList.add('hidden');
      btn.onclick = (e) => { e.stopPropagation(); menu.classList.toggle('hidden'); if (!menu.classList.contains('hidden')) { this.renderSiteMenu(); q.value=''; q.focus(); } };
      q.addEventListener('input', () => this.renderSiteMenu(q.value.trim()));
      q.addEventListener('click', (e) => e.stopPropagation());
      this._outside = (e) => {
        if (!e.target.closest('#waf-site-menu') && e.target.id !== 'waf-site-btn') close();
        document.querySelectorAll('.wf-dd-menu').forEach(m => { if (!m.contains(e.target)) m.classList.add('hidden'); });
      };
      document.addEventListener('click', this._outside);
      const rf = el.querySelector('#waf-refresh');
      if (rf) rf.onclick = () => this.loadAll();
      if (this.projects.length) { this.selId = this.projects[0].id; this.syncSiteBtn(); this.loadAll(); }
      else document.getElementById('waf-body').innerHTML = '<div class="card muted" style="padding:30px;text-align:center">暂无项目，请先创建网站</div>';
    });
  },
  unmount() {
    if (this._outside) { document.removeEventListener('click', this._outside); this._outside = null; }
    if (this._attackChart) { this._attackChart.dispose(); this._attackChart = null; }
    if (this._statsCharts) { this._statsCharts.forEach(c => { try { c.dispose(); } catch (e) {} }); this._statsCharts = null; }
  },

  siteLabel(p) {
    // proxy 类型端口无意义，显示绑定的反代地址（含自定义端口）
    if (p.type === 'proxy') return esc(p.name) + (p.proxy_domain ? ` <span class="muted fs11">${esc(p.proxy_domain)}</span>` : '');
    return esc(p.name) + (p.port ? ` <span class="muted fs11">:${p.port}</span>` : '');
  },

  syncSiteBtn() {
    const p = this.projects.find(x => x.id === this.selId);
    const el = document.getElementById('waf-site-name');
    if (el) el.innerHTML = p ? this.siteLabel(p) : '选择站点';
  },

  renderSiteMenu(filter) {
    const list = document.getElementById('waf-site-list');
    if (!list) return;
    const f = (filter || '').toLowerCase();
    const items = this.projects.filter(p => !f || (p.name || '').toLowerCase().includes(f) || String(p.port || '').includes(f));
    list.innerHTML = items.length ? items.map(p => `
      <button class="waf-site-item" data-id="${p.id}" style="display:flex;align-items:center;gap:8px;width:100%;padding:8px 10px;border:none;background:${p.id === this.selId ? 'var(--primary-soft,#eef4ff)' : 'transparent'};border-radius:8px;cursor:pointer;text-align:left;font-size:13px">
        <span style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${this.siteLabel(p)}</span>
        ${p.id === this.selId ? '<span style="color:var(--primary)">✓</span>' : ''}
      </button>`).join('')
      : '<div class="muted" style="padding:14px;text-align:center;font-size:12px">无匹配站点</div>';
    list.querySelectorAll('[data-id]').forEach(b => {
      b.onclick = () => {
        this.selId = b.dataset.id;
        this.syncSiteBtn();
        document.getElementById('waf-site-menu').classList.add('hidden');
        this.loadAll();
      };
    });
  },

  async loadSites() {
    const d = await API.get('/projects');
    // html 项目自带 nginx；配置了反代域名的应用项目走全局 nginx，同样可统计/防护
    this.projects = (d.projects || []).filter(p => p.type === 'html' || p.proxy_domain);
  },

  // wafPayload 返回全量 WAF 字段——后端 SetWAF 整体覆盖，缺字段会被清零
  wafPayload() {
    const c = this.cfg || {};
    return {
      ban_time: c.ban_time || 0,
      block: c.block || '', allow: c.allow || '', custom: c.custom || '',
      region: c.region || '', region_md: c.region_md || 'block',
      action: c.action || localStorage.getItem('waf.action.' + this.selId) || '',
    };
  },

  async loadAll() {
    this.renderTabs();
    await this.loadData();
    this.render();
  },

  async loadData() {
    try {
      const reqs = [
        API.get(`/projects/${this.selId}/waf`),
        API.get(`/projects/${this.selId}/waf/stats?limit=50`).catch(() => null),
        API.get(`/projects/${this.selId}/stats`).catch(() => null),
      ];
      const bansP = this.tab === 'acl' ? API.get(`/projects/${this.selId}/waf/bans`).catch(() => null) : Promise.resolve(undefined);
      const gcfgP = (this.tab === 'global' || this.tab === 'ban' || this.tab === 'overview')
        ? API.get('/waf/global').catch(() => null) : Promise.resolve(undefined);
      const [w, st, ss, bans, gcfg] = await Promise.all([...reqs, bansP, gcfgP]);
      this.cfg = w || {};
      this.stats = st || {};
      this.siteStats = ss || {};
      if (bans !== undefined) this.bans = (bans && bans.bans) || [];
      if (gcfg !== undefined && gcfg) this.gcfg = gcfg;
    } catch (e) {
      this.cfg = {}; this.stats = {};
    }
  },

  renderTabs() {
    const bar = document.getElementById('waf-tabs');
    if (!bar) return;
    bar.innerHTML = this.TABS.map(([k, label]) =>
      `<button class="pj-subtab ${this.tab === k ? 'active' : ''}" data-waf-tab="${k}">${label}</button>`).join('');
    bar.querySelectorAll('[data-waf-tab]').forEach(b => {
      b.onclick = async () => { this.tab = b.dataset.wafTab; this.renderTabs(); await this.loadData(); this.render(); };
    });
  },

  // 分页表格容器 + 渲染函数注册（render 后统一 dataPager）
  pgTbl(id, headers, data, rowFn, pageSize = 13) {
    this._pgDefs = this._pgDefs || {};
    this._pgDefs[id] = { headers, data, rowFn, pageSize };
    return `<div class="tbl-pg" id="${id}"></div>`;
  },
  tbl(headers, rows, empty) {
    return `<div class="table-wrap"><table><thead><tr>${headers.map(h => `<th>${h}</th>`).join('')}</tr></thead>
      <tbody>${rows.length ? rows.map(r => `<tr>${r.map(c => `<td>${c}</td>`).join('')}</tr>`).join('') : `<tr><td colspan="${headers.length}" class="muted" style="text-align:center;padding:20px">${empty || '暂无数据'}</td></tr>`}</tbody></table></div>`;
  },

  // ===== 黑白名单：行数据与局部刷新 =====
  // geoCell 由 render() 注入（依赖其闭包内的 this._ipGeo）
  aclItems() {
    const c = this.cfg || {};
    const field = this.aclTab === 'block' ? 'block' : 'allow';
    const manual = (c[field] || '').split(',').map(x => x.trim()).filter(Boolean);
    // 黑名单合并展示封禁记录（自动/手动，含时间与操作者）
    const auto = field === 'block' ? (this.bans || []).filter(b => !manual.includes(b.ip)) : [];
    return { field, manual, items: manual.map(ip => ({ ip, manual: true }))
      .concat(auto.map(b => ({ ip: b.ip, rec: b }))) };
  },

  aclRowsHtml(geoCell) {
    const { manual, items } = this.aclItems();
    const fmtDur = (d) => d > 0 ? (d >= 86400 ? Math.round(d / 86400) + '天' : d >= 3600 ? Math.round(d / 3600) + '小时' : Math.round(d / 60) + '分钟') : '永久';
    const fmtTs = (t) => t ? new Date(t * 1000).toLocaleString() : '-';
    const PS = 13;
    const pages = Math.ceil(items.length / PS);
    if (this.aclPage >= pages) this.aclPage = Math.max(0, pages - 1);
    const slice = items.slice(this.aclPage * PS, (this.aclPage + 1) * PS);
    const rows = slice.map((it, i) => {
      const idx = this.aclPage * PS + i;
      const r = it.rec || {};
      const hasMeta = !!r.at; // 无元数据的存量封禁：时间字段显示 -
      const unbanTxt = it.manual ? '-'
        : r.active !== false
          ? (hasMeta ? (r.dur > 0 ? fmtTs(r.at + r.dur) + '（预计）' : '永久') : '-')
          : (r.unban_at ? fmtTs(r.unban_at) + '（' + (r.unban_by === 'manual' ? '手动' : '自动') + '）' : '已解封');
      const statusCell = it.manual ? '-' : (r.active !== false
        ? '<span style="color:var(--danger);font-size:12px">封禁中</span>'
        : '<span class="muted" style="font-size:12px">已解封</span>');
      const act = it.manual
        ? `<button class="link-btn" style="color:var(--danger)" data-acl-del="${manual.indexOf(it.ip)}">${this.aclTab === 'block' ? '解封' : '删除'}</button>`
        : r.active !== false
          ? `<button class="link-btn" style="color:var(--primary)" data-ban-unban="${esc(it.ip)}">解封</button>`
          : `<button class="link-btn" style="color:var(--danger)" data-ban-do="${esc(it.ip)}">封禁</button>`;
      return `<tr><td class="muted">${idx + 1}</td><td class="mono">${esc(it.ip)}</td><td>${it.manual ? '-' : geoCell(it.ip)}</td><td class="muted" style="font-size:12px;white-space:normal">${it.manual || !hasMeta ? '-' : fmtTs(r.at)}</td><td class="muted" style="font-size:12px">${it.manual || !hasMeta ? '-' : fmtDur(r.dur)}</td><td class="muted" style="font-size:12px;white-space:normal">${it.manual ? '-' : unbanTxt}</td><td class="muted" style="font-size:12px">${it.manual ? '-' : esc(r.operator || '系统')}</td><td>${statusCell}</td><td>${act}</td></tr>`;
    }).join('');
    return rows || '<tr><td colspan="9" class="muted" style="text-align:center;padding:20px">暂无记录</td></tr>';
  },

  // refreshAcl 只重取封禁列表并局部刷新表格+分页，不重建整个 tab
  async refreshAcl(geoCell) {
    try {
      const d = await API.get(`/projects/${this.selId}/waf/bans`);
      this.bans = d.bans || [];
    } catch (e) { /* 保留旧数据继续渲染 */ }
    const tb = document.getElementById('waf-acl-tbody');
    if (tb) {
      tb.innerHTML = this.aclRowsHtml(geoCell || ((ip) => `<span class="muted">${esc(ip)}</span>`));
      this.bindAclRowActions();
    }
    this.renderAclPager();
  },

  renderAclPager() {
    const pagerEl = document.getElementById('waf-acl-pager');
    if (!pagerEl) return;
    const { field, manual } = this.aclItems();
    const total = manual.length + (field === 'block' ? (this.bans || []).length : 0);
    const pages = Math.ceil(total / 13);
    if (pages > 1) {
      renderPager(pagerEl, {
        page: this.aclPage + 1, pages, total,
        onPage: (p) => { this.aclPage = p - 1; this.refreshAcl(this._geoCellFn); },
      });
    } else {
      pagerEl.innerHTML = '';
    }
  },

  // busyBtn 包装异步按钮：防重复点击 + 处理中状态；成功路径通常已重建 DOM
  busyBtn(btn, fn) {
    return async () => {
      if (btn.disabled) return;
      btn.disabled = true;
      const old = btn.innerHTML;
      btn.textContent = '处理中…';
      try { await fn(); }
      catch (e) { toast(e.message || '操作失败', false); }
      finally { if (btn.isConnected) { btn.disabled = false; btn.innerHTML = old; } }
    };
  },

  bindAclRowActions() {
    document.querySelectorAll('[data-acl-del]').forEach(b => {
      b.onclick = this.busyBtn(b, async () => {
        const idx = +b.dataset.aclDel;
        const field = this.aclTab === 'block' ? 'block' : 'allow';
        const cur = (this.cfg[field] || '').split(',').map(x => x.trim()).filter(Boolean);
        const removedIp = cur[idx];
        cur.splice(idx, 1);
        this.cfg[field] = cur.join(',');
        // 必须全量字段：后端 SetWAF 是整体覆盖，缺字段会被清零
        await API.put(`/projects/${this.selId}/waf`, { ...this.wafPayload(), [field]: cur.join(',') });
        // 黑名单：立即从封禁名单移除（白名单仅保存配置）
        if (field === 'block' && removedIp) {
          try { await API.post(`/projects/${this.selId}/waf/unban`, { ip: removedIp }); } catch (e) { /* 不在自动封禁名单中 */ }
        }
        toast(field === 'block' ? '已解封' : '已删除');
        await this.refreshAcl(this._geoCellFn);
      });
    });
    document.querySelectorAll('[data-ban-unban]').forEach(b => {
      b.onclick = this.busyBtn(b, async () => {
        const ip = b.dataset.banUnban;
        await API.post(`/projects/${this.selId}/waf/unban`, { ip });
        toast('已解封: ' + ip);
        await this.refreshAcl(this._geoCellFn);
      });
    });
    document.querySelectorAll('[data-ban-do]').forEach(b => {
      b.onclick = async () => {
        const ip = b.dataset.banDo;
        const ok = await confirmDialog('封禁 IP', `确定封禁 ${ip}？该 IP 将被禁止访问本站。`, null, true);
        if (!ok) return;
        await this.busyBtn(b, async () => {
          await API.post(`/projects/${this.selId}/waf/ban`, { ip });
          toast('已封禁: ' + ip);
          await this.refreshAcl(this._geoCellFn);
        })();
      };
    });
  },

  render() {
    const body = document.getElementById('waf-body');
    if (!body || !this.selId) return;
    if (this.tab !== 'overview' && this._attackChart) { this._attackChart.dispose(); this._attackChart = null; }
    if (this.tab !== 'stats' && this._statsCharts) { this._statsCharts.forEach(c => { try { c.dispose(); } catch (e) {} }); this._statsCharts = null; }
    const c = this.cfg, st = this.stats || {};
    const g = this.gcfg || {};
    // 生效值：封禁时长 0 时继承全局默认
    const banDur = c.ban_time || g.ban_time || 0;
    const wafOn = () => !!(c.block || c.allow || c.custom || c.region) || banDur !== 0;
    const ips = st.ips || [], blocked = st.blocked || [], statuses = st.status || [], urls = st.urls || [];
    const totalReq = statuses.reduce((a, s) => a + s.count, 0);
    const blockedCount = blocked.length;
    const sst = this.siteStats || {};
    const methodBadge = (m) => `<span class="mono muted" style="font-size:11px;border:1px solid var(--border);border-radius:4px;padding:0 5px">${esc(m || '-')}</span>`;
    const statusBadge = (s) => {
      const color = s === '403' ? 'var(--danger)' : s === '503' ? '#d97706' : s === '444' ? '#64748b' : 'var(--text)';
      const label = { '403': '拒绝', '503': '限流/封禁', '444': '连接关闭' }[s] || '';
      return `<span style="color:${color};font-weight:600">${esc(s)}</span>${label ? `<div class="muted" style="font-size:11px;line-height:1.2">${label}</div>` : ''}`;
    };
    const uaCell = (ua) => `<span class="muted" title="${esc(ua || '')}">${esc((ua || '-').length > 36 ? ua.slice(0, 36) + '…' : (ua || '-'))}</span>`;
    const geoCell = (ip) => {
      const g = (this._ipGeo || {})[ip];
      if (g === null || g === undefined) return '<span class="muted">查询中…</span>';
      return `<span class="muted" title="${esc(ip)}">${esc(g.name || g.cc || '未知')}</span>`;
    };
    this._geoCellFn = geoCell; // 供 aclRowsHtml/refreshAcl 在 tab 重建后复用
    const fmtLogTime = (t) => {
      if (!t) return '-';
      const m = String(t).match(/(\d{2})\/(\w{3})\/(\d{4}):(\d{2}:\d{2}:\d{2})/);
      if (!m) return t;
      const months = { Jan: '01', Feb: '02', Mar: '03', Apr: '04', May: '05', Jun: '06', Jul: '07', Aug: '08', Sep: '09', Oct: '10', Nov: '11', Dec: '12' };
      return `${m[3]}-${months[m[2]] || '00'}-${m[1]} ${m[4]}`;
    };
    // 拦截统计聚合（状态码 / 来源 IP / 目标路径）
    const blkStatus = {}, blkIp = {}, blkUrl = {};
    (blocked || []).forEach(b => {
      blkStatus[b.status] = (blkStatus[b.status] || 0) + 1;
      if (b.ip) blkIp[b.ip] = (blkIp[b.ip] || 0) + 1;
      const u = (b.url || '').split('?')[0];
      if (u) blkUrl[u] = (blkUrl[u] || 0) + 1;
    });
    const blkTotal = Math.max(1, blocked.length);
    const blkStatusRows = Object.entries(blkStatus).sort((a, b) => b[1] - a[1]);
    const topBlkIps = Object.entries(blkIp).sort((a, b) => b[1] - a[1]).slice(0, 5);
    const views = {
      overview: () => `
        <div class="grid" style="grid-template-columns:repeat(auto-fit,minmax(180px,1fr));gap:12px;margin-bottom:14px">
          <div class="card" style="padding:16px">
            <div class="muted fs12">WAF 状态</div>
            <div style="display:flex;align-items:center;justify-content:space-between;margin-top:6px">
              <span style="font-size:20px;font-weight:700;color:${wafOn() ? 'var(--ok)' : 'var(--muted)'}">${wafOn() ? '已启用' : '未启用'}</span>
              <div class="switch ${wafOn() ? 'on' : ''}" id="wf-master" style="flex-shrink:0"><div class="switch-knob"></div></div>
            </div>
          </div>
          ${[['自动封禁', banDur ? `${g.ban_per_min || 300} 次/分 · ${banTimeText(banDur)}` : '未启用', banDur !== 0],
             ['黑名单', (c.block || '').split(',').filter(Boolean).length + ' 个 IP', !!c.block],
             ['白名单', (c.allow || '').split(',').filter(Boolean).length + ' 个 IP', !!c.allow],
             ['拦截事件', blockedCount + ' 条', blockedCount > 0],
             ['总请求', totalReq + ' 次', true]]
            .map(([t, v, warn]) => `<div class="card" style="padding:16px"><div class="muted fs12">${t}</div><div style="font-size:20px;font-weight:700;margin-top:6px;color:${warn ? 'var(--danger)' : 'var(--text)'}">${v}</div></div>`).join('')}
        </div>
        <div class="card card-flush">
          <div class="card-h"><span class="card-t">攻击来源分布</span><span class="card-sub">按国家/地区聚合 · 最近拦截</span><span class="flex1"></span><button class="btn btn-sm" id="waf-view-events">查看全部</button></div>
          <div style="display:flex;height:600px">
            <div id="waf-attack-map" style="flex:1;min-width:0;height:100%;background:radial-gradient(900px 420px at 50% 0%, rgba(59,130,246,.10), transparent 65%)"></div>
          </div>
        </div>`,

      events: () => `
        <div class="card card-flush">
          <div class="card-h"><span class="card-t">防护事件</span><span class="card-sub">403/503/444 拦截记录</span></div>
          ${this.pgTbl('pg-events', ['时间', 'IP', '归属地', '方法', '请求路径', '状态码', '用户代理'], blocked, (sl) => sl.map(b => [esc(fmtLogTime(b.time)), esc(b.ip), geoCell(b.ip), methodBadge(b.method), esc(b.url || '-'), statusBadge(b.status), uaCell(b.user_agent)]))}
        </div>`,

      acl: () => `
        <div class="card card-flush">
          <div class="card-h"><span class="card-t">黑白名单</span><span class="card-sub">自动封禁来自 Fail2Ban</span>
            <span class="wf-dd">
              <button type="button" class="btn btn-sm wf-dd-btn" id="wf-acl-type-btn">
                <span id="wf-acl-type-label">${this.aclTab === 'block' ? '黑名单' : '白名单'}</span>
                <span style="color:var(--muted);font-size:10px">▾</span>
              </button>
              <div id="wf-acl-type-menu" class="wf-dd-menu hidden">
                ${[['block', '黑名单'], ['allow', '白名单']].map(([v, label]) => `
                  <button type="button" class="wf-dd-opt ${this.aclTab === v ? 'active' : ''}" data-acl-tab="${v}">
                    <span style="width:14px;flex-shrink:0">${this.aclTab === v ? '✓' : ''}</span>${label}
                  </button>`).join('')}
              </div>
            </span>
            <span class="flex1"></span>
            <input id="wf-acl-new" class="set-input mono" style="width:160px" placeholder="输入 IP">
            <button class="btn btn-sm" id="wf-acl-add">添加</button>
            <button class="btn btn-sm btn-primary" data-waf-save>保存</button></div>
          <table class="tbl acl-tbl"><thead><tr><th style="width:50px">序号</th><th>IP 地址</th><th>位置</th><th>封禁时间</th><th>封禁时长</th><th>解封时间</th><th>操作者</th><th>状态</th><th style="width:120px">操作</th></tr></thead>
          <tbody id="waf-acl-tbody">${this.aclRowsHtml(geoCell)}</tbody></table>
          <div id="waf-acl-pager"></div>
        </div>`,

      region: () => `
        <div class="card card-flush">
          <div class="card-h"><span class="card-t">地区黑名单</span><span class="flex1"></span><button class="btn btn-sm btn-primary" data-waf-save>保存</button></div>
          <div class="card-b">
            <div class="setting-item"><div class="setting-text"><div class="setting-name">地区限制模式</div><div class="setting-desc">禁止名单=拦截所选地区；仅允许=只放行所选地区</div></div>
              <div class="setting-segment">
                <div class="seg-btns" id="wf-region-md">
                  <button type="button" class="seg-btn ${c.region_md !== 'allow' ? 'active' : ''}" data-md="block">禁止访问名单</button>
                  <button type="button" class="seg-btn ${c.region_md === 'allow' ? 'active' : ''}" data-md="allow">仅允许名单</button>
                </div>
              </div></div>
            <div class="setting-item"><div class="setting-text"><div class="setting-name" id="wf-region-label">${c.region_md === 'allow' ? '允许访问的国家/地区' : '禁止访问的国家/地区'}</div><div class="setting-desc">ISO 国家码，逗号分隔；命中返回 403</div></div>
              <div class="setting-segment"><input id="wf-region" class="set-input mono" style="width:280px" value="${esc(c.region || '')}" placeholder="CN,US"><button class="btn btn-sm" id="wf-region-pick" style="margin-left:6px">选择</button></div></div>
          </div>
        </div>`,

      ban: () => {
        const banEff = c.ban_time || g.ban_time || 0;
        const banSrc = c.ban_time ? '本站' : (g.ban_time ? '全局默认' : '无');
        return `
        <div class="card card-flush">
          <div class="card-h"><span class="card-t">自动封禁</span><span class="flex1"></span><button class="btn btn-sm btn-primary" data-waf-save>保存</button></div>
          <div class="card-b">
            <div class="muted" style="font-size:12px;margin-bottom:10px">同一 IP 每分钟请求 ${g.ban_per_min || 300} 次（不含静态资源）触发封禁 ${banTimeText(banEff)}（${banSrc}）；阈值与拦截动作在全局设置</div>
            <div class="setting-item"><div class="setting-text"><div class="setting-name">封禁时长</div><div class="setting-desc">${c.ban_time ? '本站已单独设置' : '0 = 跟随全局默认' + (g.ban_time ? '（' + banTimeText(g.ban_time) + '）' : '（不封禁）')}</div></div>
              <div class="setting-segment">${banTimeDD('wf-bantime', c.ban_time ?? 0, '跟随全局')}</div></div>
          </div>
        </div>`;
      },

      custom: () => `
        <div class="card card-flush">
          <div class="card-h"><span class="card-t">自定义规则</span><span class="card-sub">注入站点 nginx server 块</span><span class="flex1"></span><button class="btn btn-sm btn-primary" data-waf-save>保存</button></div>
          <div class="card-b">
            <textarea id="wf-custom" class="set-input mono" style="width:100%;height:200px;font-size:12.5px" placeholder="deny 1.2.3.4;&#10;limit_except GET POST { deny all; }">${esc(c.custom || '')}</textarea>
            <div class="muted" style="font-size:12px;margin-top:8px">支持任意 nginx server 级指令，如 deny/allow、rewrite、if 等；保存前请确认语法正确</div>
          </div>
        </div>`,

      report: () => `
        <div style="display:grid;grid-template-columns:1fr 1fr;gap:14px">
          <div class="card card-flush">
            <div class="card-h"><span class="card-t">状态码分布</span></div>
            ${this.pgTbl('pg-status', ['状态码', '次数'], statuses, (sl) => sl.map(s => [`<span style="color:${s.name.startsWith('2') ? 'var(--ok)' : s.name.startsWith('4') || s.name.startsWith('5') ? 'var(--danger)' : 'var(--text)'}">${s.name}</span>`, s.count]))}
          </div>
          <div class="card card-flush">
            <div class="card-h"><span class="card-t">热门访问路径</span></div>
            ${this.pgTbl('pg-urls', ['路径', '次数'], urls, (sl) => sl.map(u => [esc(u.name), u.count]))}
          </div>
          <div class="card card-flush">
            <div class="card-h"><span class="card-t">访问 IP 排行</span></div>
            ${this.pgTbl('pg-ips', ['IP', '归属地', '次数'], ips, (sl) => sl.map(i => [`<span class="mono">${esc(i.name)}</span>`, `<span class="muted">${esc((this._ipInfo || {})[i.name] || '查询中…')}</span>`, i.count]))}
          </div>
          <div class="card card-flush">
            <div class="card-h"><span class="card-t">拦截统计</span><span class="card-sub">最近日志窗口</span></div>
            <div class="card-b">
              <div style="display:flex;align-items:baseline;gap:14px">
                <span style="font-size:30px;font-weight:700;line-height:1;color:${blockedCount ? 'var(--danger)' : 'var(--ok)'}">${blockedCount}</span>
                <span class="muted" style="font-size:12px;line-height:1.5">次被拦截请求<br>涉及 ${Object.keys(blkIp).length} 个 IP · ${Object.keys(blkUrl).length} 个路径</span>
              </div>
              ${blkStatusRows.length ? `<div style="margin-top:16px;display:flex;flex-direction:column;gap:10px">
                ${blkStatusRows.map(([s, n]) => {
                  const pct = n / blkTotal * 100;
                  const color = s === '403' ? 'var(--danger)' : s === '503' ? '#d97706' : s === '444' ? '#64748b' : 'var(--text)';
                  const label = { '403': '拒绝', '503': '限流/封禁', '444': '连接关闭' }[s] || '其他';
                  return `<div>
                    <div style="display:flex;justify-content:space-between;font-size:12px;margin-bottom:3px"><span><b style="color:${color}">${esc(s)}</b>&nbsp;${label}</span><span class="muted">${n} · ${pct.toFixed(0)}%</span></div>
                    <div style="height:6px;background:#eef2f7;border-radius:3px;overflow:hidden"><div style="height:100%;width:${pct}%;background:${color};border-radius:3px"></div></div>
                  </div>`;
                }).join('')}
              </div>` : '<div class="muted" style="margin-top:14px;font-size:12px">暂无拦截记录</div>'}
              ${topBlkIps.length ? `<div style="margin-top:16px;padding-top:12px;border-top:1px dashed var(--border)">
                <div class="muted" style="font-size:12px;margin-bottom:6px">Top 拦截来源 IP</div>
                ${topBlkIps.map(([ip, n], i) => `<div style="display:flex;align-items:center;gap:8px;font-size:12.5px;padding:3px 0">
                  <span class="muted" style="width:16px">${i + 1}</span><span class="mono" style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(ip)}</span>
                  <span class="muted" style="font-size:11px">${esc((this._ipInfo || {})[ip] || '')}</span><b>${n}</b></div>`).join('')}
              </div>` : ''}
            </div>
          </div>
        </div>`,

      stats: () => {
        const avg = (sst.uv || 0) ? ((sst.pv || 0) / sst.uv).toFixed(1) : '0';
        const kpis = [
          ['PV 总请求', (sst.pv || 0).toLocaleString(), '全部访问请求', 'icons/net.svg', '#3b82f6', '#eff6ff'],
          ['UV 独立访客', (sst.uv || 0).toLocaleString(), '按 IP 去重', 'icons/home.svg', '#10b981', '#ecfdf5'],
          ['人均访问', avg, 'PV / UV', 'icons/arrow-up.svg', '#f59e0b', '#fffbeb'],
          ['流量', fmtBytes(sst.bytes || 0), '响应字节合计', 'icons/db.svg', '#8b5cf6', '#f5f3ff'],
          ['实时访客', (sst.uv60 || 0).toLocaleString(), '近 60 秒独立 IP', 'icons/home.svg', '#06b6d4', '#ecfeff'],
          ['慢请求', (sst.slow60 || 0).toLocaleString(), '近 60 秒超时/慢响应', 'icons/clock.svg', '#ef4444', '#fef2f2'],
        ];
        return `
        <div class="grid" style="grid-template-columns:repeat(auto-fill,minmax(240px,1fr));margin:18px 0 14px">
          ${kpis.map(([t, v, d, icon, accent, soft]) => `<div class="card stat-card" style="--accent:${accent};--accent-soft:${soft};padding:18px 20px;min-height:112px"><span class="kpi-icon"><img src="${icon}" width="26" height="26" alt=""></span><div class="kpi-body"><div class="kpi-label">${t}</div><div class="big" style="font-size:24px">${v}</div><div class="sub" style="margin-top:4px">${d}</div></div></div>`).join('')}
        </div>
        <div style="display:grid;grid-template-columns:1fr 1fr;gap:14px;margin-bottom:14px">
          <div class="card card-flush"><div class="card-h"><span class="card-t">QPS</span><span class="card-sub">最近 60 秒</span></div><div id="waf-st-qps" style="height:280px"></div></div>
          <div class="card card-flush"><div class="card-h"><span class="card-t">访问来源</span><span class="card-sub">Top 10</span></div><div id="waf-st-refs" style="height:280px"></div></div>
        </div>
        <div style="display:grid;grid-template-columns:1fr 1fr;gap:14px">
          <div class="card card-flush"><div class="card-h"><span class="card-t">客户端</span><span class="card-sub">Top 10</span></div><div id="waf-st-agents" style="height:280px"></div></div>
          <div class="card card-flush"><div class="card-h"><span class="card-t">访问 IP</span><span class="card-sub">含归属地</span></div>
            ${this.pgTbl('pg-st-ip', ['IP','归属地','次数'], sst.ips||[], (sl) => sl.map(i => [`<span class="mono">${esc(i.name)}</span>`, `<span class="muted">${esc((this._ipInfo||{})[i.name]||'…')}</span>`, i.count]))}</div>
        </div>`;
      },
      global: () => {
        const g = this.gcfg || {};
        const gOn = g.enabled !== false;
        const gAct = g.action || 'deny';
        return `
        <div class="card card-flush">
          <div class="card-h"><span class="card-t">WAF 全局设置</span><span class="card-sub">作用于所有站点的封禁策略与拦截动作；各站点限流请到站点页单独配置</span><span class="flex1"></span><button class="btn btn-sm btn-primary" id="wg-save">保存</button></div>
          <div class="card-b">
            <div class="setting-item"><div class="setting-text"><div class="setting-name">WAF 总开关</div><div class="setting-desc">关闭后所有站点不再下发限流/黑白名单/地区规则</div></div>
              <div class="setting-segment"><div class="switch ${gOn ? 'on' : ''}" id="wg-on" style="cursor:pointer"><div class="switch-knob"></div></div></div></div>
            <div class="setting-item"><div class="setting-text"><div class="setting-name">拦截动作</div><div class="setting-desc">命中规则时的响应方式（限流拒绝）</div></div>
              <div class="setting-segment">
                <div class="seg-btns" id="wg-action">
                  <button type="button" class="seg-btn ${gAct === 'deny' ? 'active' : ''}" data-act="deny">拒绝访问 (403)</button>
                  <button type="button" class="seg-btn ${gAct === '503' ? 'active' : ''}" data-act="503">返回 503</button>
                  <button type="button" class="seg-btn ${gAct === '444' ? 'active' : ''}" data-act="444">断开连接 (444)</button>
                </div>
              </div></div>
            <div class="setting-item"><div class="setting-text"><div class="setting-name">自动封禁</div><div class="setting-desc">同一 IP 每分钟请求数（不含静态资源）达到阈值后封禁；封禁时长为站点未配置时的默认值</div></div>
              <div class="setting-segment">
                <input id="wg-banpermin" type="number" class="set-input" style="width:90px" min="1" value="${g.ban_per_min || 300}"><span class="muted">次/分钟请求</span>
                ${banTimeDD('wg-bantime', g.ban_time ?? 0)}
              </div></div>
            <div class="muted" style="font-size:12px;margin-top:10px">WAF 针对 HTTP 层攻击（注入、CC、恶意路径）；端口级防护请使用安全页的系统防火墙与 Fail2Ban。</div>
          </div>
        </div>
        <div class="card card-flush" style="margin-top:14px">
          <div class="card-h"><span class="card-t">GeoIP 数据库</span><span class="flex1"></span><button class="btn btn-sm" id="wf-geoip-dl">下载/更新</button></div>
          <div class="card-b"><span class="muted fs12" id="wf-geoip-status">检测中…</span></div>
        </div>`;
      },
    };

    this._pgDefs = {};
    body.innerHTML = (views[this.tab] || views.overview)();
    Object.entries(this._pgDefs || {}).forEach(([id, d]) => {
      const el = body.querySelector('#' + id);
      if (!el) return;
      const renderRows = (sl) => {
        const off = (el._pgPage || 0) * d.pageSize;
        return `<div class="table-wrap"><table class="tbl"><thead><tr><th style="width:44px">序号</th>${d.headers.map(h => `<th>${h}</th>`).join('')}</tr></thead><tbody>${d.rowFn(sl).map((r, i) => `<tr><td class="muted">${off + i + 1}</td>${r.map(c => `<td>${c}</td>`).join('')}</tr>`).join('') || `<tr><td colspan="${d.headers.length + 1}" class="muted" style="text-align:center;padding:16px">暂无数据</td></tr>`}</tbody></table></div>`;
      };
      if (d.data.length > d.pageSize) dataPager(el, d.data, renderRows, d.pageSize);
      else el.innerHTML = renderRows(d.data);
    });
    body.querySelectorAll('[data-waf-save]').forEach(b => {
      b.onclick = () => this.save();
    });
    const ve = body.querySelector('#waf-view-events');
    if (ve) ve.onclick = () => { this.tab = 'events'; this.renderTabs(); this.render(); };
    // 黑白名单交互
    const aclBtn = body.querySelector('#wf-acl-type-btn');
    const aclMenu = body.querySelector('#wf-acl-type-menu');
    if (aclBtn && aclMenu) {
      aclBtn.onclick = (e) => {
        e.stopPropagation();
        document.querySelectorAll('.wf-dd-menu').forEach(m => { if (m !== aclMenu) m.classList.add('hidden'); });
        aclMenu.classList.toggle('hidden');
      };
      aclMenu.querySelectorAll('[data-acl-tab]').forEach(b => {
        b.onclick = () => { this.aclTab = b.dataset.aclTab; this.aclPage = 0; this.render(); };
      });
    }
    const addBtn = body.querySelector('#wf-acl-add');
    if (addBtn) addBtn.onclick = async () => {
      const ip = body.querySelector('#wf-acl-new').value.trim();
      if (!ip) { toast('请输入 IP', false); return; }
      const field = this.aclTab === 'block' ? 'block' : 'allow';
      // 黑名单走封禁记录接口：自带封禁时间/时长/操作者元数据，操作列显示"解封"；
      // 不再写 cfg.block（那是无元数据的纯配置串，会导致时间列全空）
      if (field === 'block') {
        const inCfg = (this.cfg.block || '').split(',').map(x => x.trim()).includes(ip);
        const inBans = (this.bans || []).some(b => b.ip === ip);
        if (inCfg || inBans) { toast('已存在', false); return; }
        await this.busyBtn(addBtn, async () => {
          await API.post(`/projects/${this.selId}/waf/ban`, { ip });
          toast('已封禁: ' + ip);
          const inp = body.querySelector('#wf-acl-new');
          if (inp) inp.value = '';
          await this.refreshAcl(this._geoCellFn);
        })();
        return;
      }
      const cur = (this.cfg[field] || '').split(',').map(x => x.trim()).filter(Boolean);
      if (cur.includes(ip)) { toast('已存在', false); return; }
      await this.busyBtn(addBtn, async () => {
        cur.push(ip);
        this.cfg[field] = cur.join(',');
        // 必须全量字段：后端 SetWAF 是整体覆盖，缺字段会被清零
        await API.put(`/projects/${this.selId}/waf`, { ...this.wafPayload(), [field]: cur.join(',') });
        toast('已添加');
        const inp = body.querySelector('#wf-acl-new');
        if (inp) inp.value = '';
        await this.refreshAcl(this._geoCellFn);
      })();
    };
    const master = body.querySelector('#wf-master');
    if (master) master.onclick = async () => {
      const on = !master.classList.contains('on');
      master.classList.toggle('on', on);
      master.style.pointerEvents = 'none'; master.style.opacity = '.6';
      try {
        const c = this.cfg || {};
        const g = this.gcfg || {};
        const payload = on
          ? { ...this.wafPayload(), ban_time: c.ban_time || g.ban_time || 600 }
          : { ban_time: 0, block: '', allow: '', custom: '', region: '', region_md: 'block', action: '' };
        await API.put(`/projects/${this.selId}/waf`, payload);
        toast(on ? 'WAF 已启用' : 'WAF 已关闭');
        await this.loadData(); this.render();
      } catch (e) {
        master.classList.toggle('on', !on);
        toast(e.message, false);
      }
      master.style.pointerEvents = ''; master.style.opacity = '';
    };
    // IP 归属地（report 页）
    if (this.tab === 'report' && ips.length) {
      const need = ips.slice(0, 50).map(i => i.name).filter(ip => !(this._ipInfo || {})[ip]);
      if (need.length) {
        API.post('/waf/ipinfo', { ips: need }).then(d => {
          const info = d.info || {};
          need.forEach(ip => { info[ip] = info[ip] || '未知'; });
          this._ipInfo = Object.assign(this._ipInfo || {}, info);
          this.render();
        }).catch(() => {
          need.forEach(ip => { (this._ipInfo = this._ipInfo || {})[ip] = '查询失败'; });
          this.render();
        });
      }
    }
    // 攻击报表图表
    if (this.tab === 'report' && typeof echarts !== 'undefined') {
      this.renderCharts(statuses, urls, ips);
    }
    // geoip 状态与下载
    const geoSt = body.querySelector('#wf-geoip-status');
    if (geoSt) {
      API.get('/geoip').then(d => {
        geoSt.textContent = d.installed ? `已安装 · ${(d.size / 1048576).toFixed(1)} MB · ${esc(d.path)}` : '未安装，点击右上角下载 db-ip 国家库';
      }).catch(() => { geoSt.textContent = '状态获取失败'; });
    }
    const actGrp = body.querySelector('#wf-action');
    if (actGrp) {
      actGrp.querySelectorAll('.seg-btn').forEach(b => {
        b.onclick = async () => {
          actGrp.querySelectorAll('.seg-btn').forEach(x => x.classList.toggle('active', x === b));
          localStorage.setItem('waf.action.' + this.selId, b.dataset.act);
          try {
            const cc = this.cfg || {};
            await API.put(`/projects/${this.selId}/waf`, {
              ban_time: cc.ban_time || 0,
              block: cc.block || '', allow: cc.allow || '', custom: cc.custom || '',
              region: cc.region || '', region_md: cc.region_md || 'block', action: b.dataset.act,
            });
            toast('拦截动作已生效');
          } catch (e) { toast(e.message, false); }
        };
      });
    }
    const mdGrp = body.querySelector('#wf-region-md');
    if (mdGrp) {
      this._regionMd = c.region_md === 'allow' ? 'allow' : 'block';
      mdGrp.querySelectorAll('.seg-btn').forEach(b => {
        b.onclick = () => {
          mdGrp.querySelectorAll('.seg-btn').forEach(x => x.classList.toggle('active', x === b));
          this._regionMd = b.dataset.md;
          const lb = document.getElementById('wf-region-label');
          if (lb) lb.textContent = this._regionMd === 'allow' ? '允许访问的国家/地区' : '禁止访问的国家/地区';
        };
      });
    }
    const rpBtn = body.querySelector('#wf-region-pick');
    if (rpBtn) rpBtn.onclick = async () => {
      const ri = document.getElementById('wf-region'); const codes = await regionPicker(ri ? ri.value : '');
      if (codes !== undefined) { const i = document.getElementById('wf-region'); if (i) i.value = codes; }
    };
    const geoDl = body.querySelector('#wf-geoip-dl');
    if (geoDl) geoDl.onclick = async () => {
      geoDl.disabled = true; geoDl.textContent = '下载中…';
      try {
        const d = await API.post('/geoip/download', {});
        toast('GeoIP 数据库已更新');
        if (geoSt) geoSt.textContent = `已安装 · ${(d.size / 1048576).toFixed(1)} MB`;
      } catch (e) { toast(e.message, false); geoDl.textContent = '下载/更新'; }
      geoDl.disabled = false;
    };
    // acl 分页 + 行操作（封禁/解封/删除）
    if (this.tab === 'acl') {
      this.renderAclPager();
      this.bindAclRowActions();
    }
    // 封禁时长下拉
    bindBanTimeDD(body, 'wf-bantime');
    // 全局设置：开关 / 拦截动作 / 保存 / 封禁时长下拉
    const wgOn = body.querySelector('#wg-on');
    if (wgOn) wgOn.onclick = () => wgOn.classList.toggle('on');
    const wgAct = body.querySelector('#wg-action');
    if (wgAct) wgAct.querySelectorAll('.seg-btn').forEach(b => {
      b.onclick = () => wgAct.querySelectorAll('.seg-btn').forEach(x => x.classList.toggle('active', x === b));
    });
    bindBanTimeDD(body, 'wg-bantime');
    const wgSave = body.querySelector('#wg-save');
    if (wgSave) wgSave.onclick = async () => {
      const num = (id, dft) => { const el = document.getElementById(id); const v = el ? parseInt(el.value, 10) : NaN; return isNaN(v) ? dft : v; };
      try {
        await API.put('/waf/global', {
          enabled: !wgOn || wgOn.classList.contains('on'),
          action: ((wgAct && wgAct.querySelector('.seg-btn.active')) || {}).dataset?.act || 'deny',
          ban_time: num('wg-bantime', 0),
          ban_per_min: num('wg-banpermin', 300),
        });
        toast('全局设置已保存，站点重启生效中');
        this.loadData();
      } catch (e) { toast(e.message, false); }
    };
    if (this.tab === 'stats') this.renderStatsCharts(sst);
    if (this.tab === 'overview') this.renderAttackMap();
    if (this.tab === 'overview' || this.tab === 'events' || this.tab === 'acl') this.ensureAttackGeo();
  },

  renderCharts(statuses, urls, ips) {
    if (typeof echarts === 'undefined') {
      ['waf-chart-status', 'waf-chart-urls', 'waf-chart-ips'].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.innerHTML = '<div class="muted" style="padding:30px;text-align:center;font-size:12px">图表库未加载（vendor/echarts.min.js）</div>';
      });
      return;
    }
    const empty = (id) => {
      const el = document.getElementById(id);
      if (el) el.innerHTML = '<div class="muted" style="padding:30px;text-align:center;font-size:12px">暂无数据</div>';
    };
    const mk = (id, opt, hasData) => {
      const el = document.getElementById(id);
      if (!el) return;
      if (!hasData) { empty(id); return; }
      try {
        const ch = echarts.init(el);
        ch.setOption(opt);
      } catch (e) { empty(id); }
    };
    const statusColor = (n) => n.startsWith('2') ? '#22c55e' : n.startsWith('3') ? '#3b82f6' : n.startsWith('4') ? '#f59e0b' : n.startsWith('5') ? '#ef4444' : '#94a3b8';
    mk('waf-chart-status', {
      tooltip: { trigger: 'item' },
      legend: { bottom: 0, textStyle: { fontSize: 11 } },
      series: [{
        type: 'pie', radius: ['40%', '68%'], center: ['50%', '44%'],
        itemStyle: { borderRadius: 6, borderColor: '#fff', borderWidth: 2 },
        label: { show: false },
        data: statuses.map(s => ({ name: s.name, value: s.count, itemStyle: { color: statusColor(s.name) } })),
      }],
    }, statuses.length > 0);
    const barOpt = (names, counts) => ({
      tooltip: { trigger: 'axis' },
      grid: { left: 8, right: 30, top: 10, bottom: 10, containLabel: true },
      xAxis: { type: 'value', splitLine: { lineStyle: { color: '#f1f5f9' } } },
      yAxis: { type: 'category', inverse: true, data: names, axisLabel: { fontSize: 11 }, axisLine: { show: false }, axisTick: { show: false } },
      series: [{ type: 'bar', data: counts, barWidth: 14, itemStyle: { borderRadius: [0, 4, 4, 0], color: '#3b82f6' },
        label: { show: true, position: 'right', fontSize: 11, color: '#64748b' } }],
    });
    mk('waf-chart-urls', barOpt(urls.slice(0, 10).map(u => u.name.length > 28 ? u.name.slice(0, 28) + '…' : u.name), urls.slice(0, 10).map(u => u.count)), urls.length > 0);
    mk('waf-chart-ips', barOpt(ips.slice(0, 10).map(i => i.name), ips.slice(0, 10).map(i => i.count)), ips.length > 0);
  },

  renderStatsCharts(sst) {
    if (this._statsCharts) { this._statsCharts.forEach(c => { try { c.dispose(); } catch (e) {} }); this._statsCharts = null; }
    const qpsEl = document.getElementById('waf-st-qps');
    if (qpsEl) {
      const q = sst.qps == null ? 0 : Number(sst.qps).toFixed(2);
      const rc = sst.recent60 || 0;
      qpsEl.innerHTML = `<div style="text-align:center;padding-top:64px"><div style="font-size:42px;font-weight:700;color:#1e293b">${q}</div><div class="muted" style="margin-top:6px">req/s · 最近 60 秒 ${rc} 次请求</div></div>`;
    }
    if (typeof echarts === 'undefined') {
      ['waf-st-refs', 'waf-st-agents'].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.innerHTML = '<div class="muted" style="padding:30px;text-align:center;font-size:12px">图表库未加载</div>';
      });
      return;
    }
    const empty = (id) => { const el = document.getElementById(id); if (el) el.innerHTML = '<div class="muted" style="padding:30px;text-align:center;font-size:12px">暂无数据</div>'; };
    const mk = (id, opt, hasData) => {
      const el = document.getElementById(id); if (!el) return;
      if (!hasData) { empty(id); return; }
      try { const ch = echarts.init(el); ch.setOption(opt); (this._statsCharts = this._statsCharts || []).push(ch); } catch (e) { empty(id); }
    };
    const refs = (sst.refs || []).slice(0, 10), agents = (sst.agents || []).slice(0, 10);
    const cut = (s, n) => (s || '').length > n ? s.slice(0, n) + '…' : (s || '-');
    const barOpt = (names, counts) => ({ tooltip: { trigger: 'axis' }, grid: { left: 8, right: 30, top: 10, bottom: 10, containLabel: true }, xAxis: { type: 'value', splitLine: { lineStyle: { color: '#f1f5f9' } } }, yAxis: { type: 'category', inverse: true, data: names, axisLabel: { fontSize: 11 }, axisLine: { show: false }, axisTick: { show: false } }, series: [{ type: 'bar', data: counts, barWidth: 14, itemStyle: { borderRadius: [0, 4, 4, 0], color: '#3b82f6' }, label: { show: true, position: 'right', fontSize: 11, color: '#64748b' } }] });
    mk('waf-st-refs', { tooltip: { trigger: 'item' }, legend: { bottom: 0, textStyle: { fontSize: 11 }, type: 'scroll' }, series: [{ type: 'pie', radius: ['38%', '64%'], center: ['50%', '44%'], itemStyle: { borderRadius: 6, borderColor: '#fff', borderWidth: 2 }, label: { show: false }, data: refs.map(r => ({ name: cut(r.name, 18), value: r.count })) }] }, refs.length > 0);
    mk('waf-st-agents', barOpt(agents.map(a => cut(a.name, 24)), agents.map(a => a.count)), agents.length > 0);
  },

  attackAgg() {
    const st = this.stats || {};
    const blocked = st.blocked || [];
    // 来源统计：blocked 事件按条计数 + stats.ips Top IP 按请求数计数（去重合并）
    const ipW = {};
    blocked.forEach(b => { const ip = b.ip || ''; if (ip) ipW[ip] = (ipW[ip] || 0) + 1; });
    (st.ips || []).forEach(i => { const ip = i.name || ''; if (ip) ipW[ip] = (ipW[ip] || 0) + (i.count || 1); });
    const byIp = {}, byCountry = {}, meta = {};
    Object.entries(ipW).forEach(([ip, count]) => {
      byIp[ip] = count;
      const g = (this._ipGeo || {})[ip];
      if (g && g.cc) {
        const key = g.cc;
        byCountry[key] = (byCountry[key] || 0) + count;
        meta[key] = { name: g.name || g.cc, lat: g.lat, lon: g.lon };
      }
    });
    return { byIp, byCountry, meta };
  },

  async ensureAttackGeo() {
    const st = this.stats || {};
    const ips = [...new Set([...(st.blocked || []).map(b => b.ip), ...(st.ips || []).map(i => i.name), ...(this.bans || []).map(b => b.ip)].filter(Boolean))].slice(0, 200);
    const cache = this._ipGeo = this._ipGeo || {};
    const need = ips.filter(ip => !(ip in cache));
    if (!need.length) return;
    need.forEach(ip => { cache[ip] = null; });
    try {
      const d = await API.post('/waf/ipinfo', { ips: need });
      const geo = d.geo || {};
      need.forEach(ip => { cache[ip] = geo[ip] || {}; });
    } catch (e) {
      need.forEach(ip => { cache[ip] = {}; });
    }
    // 归属地数据到达后刷新当前视图（概览地图 / 事件表格的 geo 列）
    this.render();
  },

  renderAttackMap() {
    const mapEl = document.getElementById('waf-attack-map');
    const listEl = document.getElementById('waf-attack-list');
    if (!mapEl) return;
    if (this._attackChart) { this._attackChart.dispose(); this._attackChart = null; }
    const { byIp, byCountry, meta } = this.attackAgg();
    const countries = Object.entries(byCountry).map(([cc, count]) => ({ cc, count, ...(meta[cc] || {}) })).sort((a, b) => b.count - a.count);
    const ips = Object.entries(byIp).map(([ip, count]) => ({ ip, count, geo: (this._ipGeo || {})[ip] || {} })).sort((a, b) => b.count - a.count).slice(0, 12);
    if (listEl) {
      listEl.innerHTML = `
        <div style="padding:12px 14px;border-bottom:1px solid var(--border)">
          <div class="muted" style="font-size:12px;margin-bottom:8px">攻击国家/地区 TOP</div>
          ${countries.slice(0, 8).map(c => `<div style="display:flex;justify-content:space-between;gap:8px;font-size:12.5px;padding:4px 0"><span>${esc(c.name || c.cc)}</span><b>${c.count}</b></div>`).join('') || '<div class="muted fs12">暂无</div>'}
        </div>
        <div style="padding:12px 14px">
          <div class="muted" style="font-size:12px;margin-bottom:8px">攻击 IP TOP</div>
          ${ips.map(i => `<div style="display:flex;justify-content:space-between;gap:8px;font-size:12.5px;padding:4px 0"><span class="mono" title="${esc(i.ip)}">${esc(i.ip)}</span><span class="muted">${esc((i.geo || {}).name || '未知')}</span><b>${i.count}</b></div>`).join('') || '<div class="muted fs12">暂无</div>'}
        </div>`;
    }
    if (typeof echarts === 'undefined') { mapEl.innerHTML = '<div class="muted" style="padding:30px;text-align:center;font-size:12px">图表库未加载</div>'; return; }
    if (!countries.length) { mapEl.innerHTML = '<div class="muted" style="padding:30px;text-align:center;font-size:12px">暂无攻击数据</div>'; return; }
    const render = () => {
      if (this._attackChart) { this._attackChart.dispose(); this._attackChart = null; }
      const ch = echarts.init(mapEl, null, { renderer: 'canvas' });
      this._attackChart = ch;
      const pts = countries.filter(c => c.lat != null && c.lon != null)
        .map(c => ({ name: c.name || c.cc, count: c.count, value: [c.lon, c.lat, c.count] }));
      const sg = this._serverGeo;
      const hasSrv = sg && sg.ok && sg.lat != null && sg.lon != null;
      const series = [];
      if (hasSrv && pts.length) {
        // 攻击源 → 服务器的粒子汇聚线
        series.push({
          type: 'lines', coordinateSystem: 'geo', geoIndex: 0, zlevel: 1,
          effect: { show: true, period: 4.5, trailLength: 0.55, symbol: 'circle', symbolSize: 3.5, color: '#f43f5e' },
          lineStyle: { color: 'rgba(244,63,94,.30)', width: 1, curveness: 0.25 },
          data: pts.map(p => ({ coords: [[p.value[0], p.value[1]], [sg.lon, sg.lat]] })),
        });
      }
      series.push({
        type: 'effectScatter',
        coordinateSystem: 'geo',
        geoIndex: 0,
        zlevel: 2,
        rippleEffect: { brushType: 'stroke', scale: 3.2 },
        symbolSize: (val) => Math.max(8, Math.min(26, 8 + Math.sqrt((val && val[2]) || 0) * 3)),
        itemStyle: { color: '#f43f5e', shadowBlur: 10, shadowColor: 'rgba(244,63,94,.7)' },
        data: pts.map(p => ({ name: p.name, value: [p.value[0], p.value[1], p.count, p.name] })),
      });
      if (hasSrv) {
        // 服务器位置（绿色标记）
        series.push({
          type: 'scatter', coordinateSystem: 'geo', geoIndex: 0, zlevel: 3,
          symbolSize: 16,
          itemStyle: { color: '#22c55e', borderColor: '#fff', borderWidth: 2, shadowBlur: 12, shadowColor: 'rgba(34,197,94,.6)' },
          label: { show: true, position: 'right', formatter: sg.name || '服务器', fontSize: 11, color: '#16a34a', fontWeight: 600 },
          data: [{ name: sg.name || '服务器', value: [sg.lon, sg.lat] }],
        });
      }
      ch.setOption({
        backgroundColor: 'transparent',
        tooltip: {
          trigger: 'item',
          formatter: (p) => p.seriesType === 'effectScatter'
            ? `${esc(p.data.value[3] || p.name)}<br/>次数 ${p.data.value[2]}` : '',
        },
        geo: {
          map: 'world', roam: true, zoom: 1,
          left: 0, right: 0, top: 0, bottom: 0,
          aspectScale: 0.75,
          itemStyle: { areaColor: '#16202e', borderColor: '#2b3a52', borderWidth: 0.6 },
          emphasis: { itemStyle: { areaColor: '#24344d' }, label: { show: false } },
          select: { disabled: true },
        },
        series,
      });
    };
    if (this._worldReady && this._serverGeo !== undefined) { render(); return; }
    Promise.all([this.loadWorldMap(), this.loadServerGeo()])
      .then(() => { if (document.getElementById('waf-attack-map')) render(); });
  },

  async loadServerGeo() {
    if (this._serverGeo !== undefined) return;
    try {
      this._serverGeo = await API.get('/server-geo') || { ok: false };
    } catch (e) { this._serverGeo = { ok: false }; }
  },

  async loadWorldMap() {
    if (this._worldReady || typeof echarts === 'undefined') return;
    try {
      const r = await fetch('vendor/world.geo.json');
      const geo = await r.json();
      echarts.registerMap('world', geo);
      this._worldReady = true;
    } catch (e) { /* 地图数据加载失败时保留空白 */ }
  },

  async save() {
    const c = this.cfg || {};
    const g = (id) => { const el = document.getElementById(id); return el ? el.value : null; };
    const num = (id, key) => { const v = g(id); return v === null ? (c[key] || 0) : (parseInt(v, 10) || 0); };
    const str = (id, key) => { const v = g(id); return v === null ? (c[key] || '') : v.trim(); };
    try {
      // 0 = 跟随全局默认；全量字段提交（后端 SetWAF 整体覆盖）
      const payload = {
        ban_time: g('wf-bantime') === null ? (c.ban_time || 0) : (parseInt(g('wf-bantime'), 10) || 0),
        block: str('wf-block', 'block'),
        allow: str('wf-allow', 'allow'),
        custom: g('wf-custom') === null ? (c.custom || '') : g('wf-custom'),
        region: (g('wf-region') === null ? (c.region || '') : g('wf-region')).trim().toUpperCase(),
        region_md: this._regionMd || c.region_md || 'block',
        action: (document.querySelector('#wf-action .seg-btn.active') || {}).dataset?.act || localStorage.getItem('waf.action.' + this.selId) || 'deny',
      };
      await API.put(`/projects/${this.selId}/waf`, payload);
      toast('WAF 配置已保存并重启生效');
      this.loadData();
    } catch (e) { toast(e.message, false); }
  },
};
// ===== 封禁时长下拉（复用组件）=====
const BAN_TIME_OPTS = [[0, '不封禁'], [600, '10 分钟'], [3600, '1 小时'], [86400, '1 天'], [604800, '1 周'], [-1, '永久封禁']];
// banTimeText(v)：封禁秒数 → 展示文案（0/未配置 = 不封禁）
function banTimeText(v) {
  if (!v) return '不封禁';
  const o = BAN_TIME_OPTS.find(x => x[0] === v);
  return o ? o[1] : v + ' 秒';
}
// banTimeDD(idp, cur, zeroLabel) → HTML；隐藏 input id=idp，按钮/菜单 id=idp-btn/-menu，标签 id=idp-label
// zeroLabel：0 值的显示文案（站点用「跟随全局」，全局用「不封禁」）
function banTimeDD(idp, cur, zeroLabel) {
  const opts = BAN_TIME_OPTS.map(o => o[0] === 0 ? [0, zeroLabel || '不封禁'] : o);
  const curLabel = (opts.find(o => o[0] === cur) || [cur, cur + ' 秒'])[1];
  return `<input id="${idp}" type="hidden" value="${cur}">
  <span class="wf-dd">
    <button type="button" class="set-input wf-dd-btn" id="${idp}-btn" style="min-width:120px">
      <span id="${idp}-label">${curLabel}</span>
    </button>
    <div id="${idp}-menu" class="wf-dd-menu hidden up">
      ${opts.map(([v, l]) => `<button type="button" class="wf-dd-opt ${v === cur ? 'active' : ''}" data-ban-time="${v}" data-ban-label="${l}"><span style="width:14px;flex-shrink:0">${v === cur ? '✓' : ''}</span>${l}</button>`).join('')}
    </div>
  </span>`;
}
// bindBanTimeDD(body, idp)：绑定开合与选项（选中只更新隐藏 input 与按钮文字，不重绘）
function bindBanTimeDD(body, idp) {
  const btn = body.querySelector('#' + idp + '-btn');
  const menu = body.querySelector('#' + idp + '-menu');
  if (!btn || !menu) return;
  btn.onclick = (e) => {
    e.stopPropagation();
    document.querySelectorAll('.wf-dd-menu').forEach(m => { if (m !== menu) m.classList.add('hidden'); });
    menu.classList.toggle('hidden');
  };
  menu.querySelectorAll('[data-ban-time]').forEach(b => {
    b.onclick = () => {
      const hid = document.getElementById(idp);
      if (hid) hid.value = b.dataset.banTime;
      const lbl = document.getElementById(idp + '-label');
      if (lbl) lbl.textContent = b.dataset.banLabel || b.textContent.trim();
      menu.querySelectorAll('.wf-dd-opt').forEach(o => {
        const on = o === b;
        o.classList.toggle('active', on);
        const ck = o.querySelector('span');
        if (ck) ck.textContent = on ? '✓' : '';
      });
      menu.classList.add('hidden');
    };
  });
}

// ===== 地区可视化选择器 =====
// 常用国家/地区表（ISO 3166-1 alpha-2 + 中文名）
const WAF_REGIONS = [
  ['CN','中国'],['US','美国'],['JP','日本'],['KR','韩国'],['GB','英国'],['DE','德国'],['FR','法国'],
  ['RU','俄罗斯'],['IN','印度'],['SG','新加坡'],['HK','中国香港'],['TW','中国台湾'],['MO','中国澳门'],
  ['CA','加拿大'],['AU','澳大利亚'],['NL','荷兰'],['IT','意大利'],['ES','西班牙'],['PT','葡萄牙'],
  ['CH','瑞士'],['SE','瑞典'],['NO','挪威'],['DK','丹麦'],['FI','芬兰'],['PL','波兰'],['CZ','捷克'],
  ['AT','奥地利'],['BE','比利时'],['IE','爱尔兰'],['GR','希腊'],['TR','土耳其'],['IL','以色列'],
  ['AE','阿联酋'],['SA','沙特'],['QA','卡塔尔'],['TH','泰国'],['VN','越南'],['MY','马来西亚'],
  ['ID','印度尼西亚'],['PH','菲律宾'],['PK','巴基斯坦'],['BD','孟加拉'],['LK','斯里兰卡'],
  ['NZ','新西兰'],['MX','墨西哥'],['BR','巴西'],['AR','阿根廷'],['CL','智利'],['CO','哥伦比亚'],
  ['ZA','南非'],['EG','埃及'],['NG','尼日利亚'],['KE','肯尼亚'],['UA','乌克兰'],['RO','罗马尼亚'],
  ['HU','匈牙利'],['BG','保加利亚'],['HR','克罗地亚'],['SK','斯洛伐克'],['SI','斯洛文尼亚'],
  ['EE','爱沙尼亚'],['LV','拉脱维亚'],['LT','立陶宛'],['IS','冰岛'],['LU','卢森堡'],['MT','马耳他'],
];
// 中国省份（存为 CN-XX 扩展码，需城市级库生效）
const CN_PROVS = [
  ['CN-11','北京'],['CN-12','天津'],['CN-13','河北'],['CN-14','山西'],['CN-15','内蒙古'],
  ['CN-21','辽宁'],['CN-22','吉林'],['CN-23','黑龙江'],['CN-31','上海'],['CN-32','江苏'],
  ['CN-33','浙江'],['CN-34','安徽'],['CN-35','福建'],['CN-36','江西'],['CN-37','山东'],
  ['CN-41','河南'],['CN-42','湖北'],['CN-43','湖南'],['CN-44','广东'],['CN-45','广西'],
  ['CN-46','海南'],['CN-50','重庆'],['CN-51','四川'],['CN-52','贵州'],['CN-53','云南'],
  ['CN-54','西藏'],['CN-61','陕西'],['CN-62','甘肃'],['CN-63','青海'],['CN-64','宁夏'],['CN-65','新疆'],
];

// regionPicker(current) → Promise<codes string>
function regionPicker(current) {
  const sel = new Set(String(current || '').split(',').map(x => x.trim().toUpperCase()).filter(Boolean));
  const body = document.createElement('div');
  body.innerHTML = `
    <input id="rp-q" class="set-input" style="width:100%;margin-bottom:10px" placeholder="搜索国家/地区…">
    <div id="rp-list" style="max-height:300px;overflow:auto;border:1px solid var(--border);border-radius:8px;padding:8px"></div>
    <div class="mt10"><div class="muted" style="font-size:12px;margin-bottom:6px">中国省份（需城市级数据库生效）</div>
      <div id="rp-cn" style="max-height:140px;overflow:auto;border:1px solid var(--border);border-radius:8px;padding:8px"></div></div>
    <div class="muted" style="font-size:12px;margin-top:8px">已选 <b id="rp-count">${sel.size}</b> 项</div>`;
  const listEl = body.querySelector('#rp-list');
  const cnEl = body.querySelector('#rp-cn');
  const cnt = body.querySelector('#rp-count');
  const mk = (code, name, parent) => {
    const lab = document.createElement('label');
    lab.style.cssText = 'display:flex;align-items:center;gap:8px;padding:4px 6px;border-radius:6px;cursor:pointer;font-size:13px';
    lab.innerHTML = `<input type="checkbox" ${sel.has(code) ? 'checked' : ''}> <b style="width:44px">${code}</b> ${esc(name)}`;
    lab.querySelector('input').onchange = (e) => {
      e.target.checked ? sel.add(code) : sel.delete(code);
      cnt.textContent = sel.size;
    };
    return lab;
  };
  const render = (q) => {
    q = (q || '').toLowerCase();
    listEl.innerHTML = '';
    WAF_REGIONS.filter(r => !q || r[1].includes(q) || r[0].toLowerCase().includes(q))
      .forEach(r => listEl.appendChild(mk(r[0], r[1])));
    cnEl.innerHTML = '';
    CN_PROVS.filter(r => !q || r[1].includes(q)).forEach(r => cnEl.appendChild(mk(r[0], r[1])));
  };
  render('');
  body.querySelector('#rp-q').oninput = (e) => render(e.target.value);
  return new Promise(resolve => {
    openModal('选择国家/地区', body, true);
    const mb = document.querySelector('.modal-body');
    const ok = document.createElement('button');
    ok.className = 'btn btn-primary'; ok.style.marginTop = '12px'; ok.textContent = '确定';
    ok.onclick = () => { closeModal(); resolve([...sel].join(',')); };
    const cancel = document.createElement('button');
    cancel.className = 'btn'; cancel.style.marginTop = '12px'; cancel.textContent = '取消';
    cancel.onclick = closeModal;
    mb.appendChild(cancel); mb.appendChild(ok);
  });
}
