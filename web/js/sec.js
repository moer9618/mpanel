// Security page: firewall management + SSH settings tabs.
const SecPage = {
  tab: 'fw',
  fw: null,
  ssh: null,
  sshLogins: [],
  ports: [],
  _panelPort: null,

  mount(el) {
    el.innerHTML = `
      <div class="pj-subtabs" id="sec-tabs" style="padding:0;margin-bottom:14px;justify-content:space-between">
        <div style="display:flex;gap:4px">
          <button class="pj-subtab active" data-tab="fw">防火墙</button>
          <button class="pj-subtab" data-tab="ssh">SSH 管理</button>
        </div>
        <button class="btn btn-sm" id="sec-refresh" style="height:30px;margin:6px 0"><img class="ibtn" src="icons/refresh.svg" width="13" height="13" alt=""></button>
      </div>
      <div id="sec-body"><div class="ldg" style="padding:30px">加载中…</div></div>`;

    document.getElementById('sec-refresh').onclick = () => this.load();
    document.getElementById('sec-tabs').querySelectorAll('[data-tab]').forEach(b => {
      b.onclick = () => {
        this.tab = b.dataset.tab;
        document.querySelectorAll('#sec-tabs .pj-subtab').forEach(x =>
          x.classList.toggle('active', x === b));
        this.load();
      };
    });
    this.load();
  },

  unmount() {},

  async load() {
    if (this.tab === 'fw') {
      try { this.fw = await API.get('/sec/firewall'); }
      catch (e) { this.fw = { type: 'error', error: e.message, rules: [] }; }
      try { this.ports = (await API.get('/sec/ports')).ports || []; }
      catch (e) { this.ports = []; }
      if (!this._panelPort) {
        API.get('/config').then(c => {
          const m = /:(\d+)$/.exec(c.listen || '');
          if (m) { this._panelPort = m[1]; this.render(); }
        }).catch(() => {});
      }
    } else {
      try { this.ssh = await API.get('/sec/ssh'); }
      catch (e) { this.ssh = { error: e.message }; }
      try { this.f2b = await API.get('/sec/fail2ban'); }
      catch (e) { this.f2b = null; }
    }
    this.render();
  },

  render() {
    const body = document.getElementById('sec-body');
    if (!body) return;
    body.innerHTML = this.tab === 'fw' ? this.fwHTML() : this.sshHTML();
    if (this.tab === 'fw') this.bindFW(); else this.bindSSH();
  },

  // ---------- firewall ----------

  // aaPanel 风格的常用端口预设
  presets() {
    const list = [
      ['SSH', 22, 'tcp'], ['HTTP', 80, 'tcp'], ['HTTPS', 443, 'tcp'],
      ['FTP', 21, 'tcp'], ['MySQL', 3306, 'tcp'], ['PostgreSQL', 5432, 'tcp'],
      ['Redis', 6379, 'tcp'],
    ];
    if (this._panelPort) list.push(['面板端口', this._panelPort, 'tcp']);
    return list;
  },

  // card(title, bodyHTML, headExtra, style) — 统一卡片骨架（委托 uiCard）
  card(title, body, headExtra = '', style = '') {
    return uiCard({ title, actions: headExtra, raw: true, body, style: `padding:0;overflow:hidden${style}` });
  },

  fwHTML() {
    const fw = this.fw;
    if (!fw) return '<div class="ldg" style="padding:30px">加载中…</div>';
    if (fw.type === 'error') return `<div class="error-text" style="padding:20px">${esc(fw.error)}</div>`;
    if (fw.type === 'none') {
      return `<div class="card" style="padding:40px;text-align:center">
        <div style="font-size:15px;font-weight:600;margin-bottom:8px">未检测到防火墙</div>
        <div class="muted" style="margin-bottom:16px">系统未安装 ufw 或 firewalld，建议先安装防火墙再管理规则</div>
        <button class="btn btn-primary" id="fw-go-soft">前往软件商店安装</button>
      </div>`;
    }
    const typeName = fw.type === 'ufw' ? 'UFW' : 'Firewalld';
    const typeDesc = fw.type === 'ufw' ? I18N.t('fw.ufw') : I18N.t('fw.firewalld');
    const allRules = fw.rules || [];
    const allowN = allRules.filter(r => r.action === 'allow').length;
    const denyN = allRules.filter(r => r.action !== 'allow').length;
    const fwPer = 9, fwPages = Math.max(1, Math.ceil(allRules.length / fwPer));
    const fwPg = Math.min(this._fwPage || 1, fwPages);
    this._fwPages = fwPages;
    // 端口是否在监听列表中（服务名/无法解析返回 null）
    const listenSet = new Set((this.ports || []).map(Number));
    const portListening = (t) => {
      const m = /^(\d+)(?::(\d+))?$/.exec(String(t || '').trim());
      if (!m) return null;
      const a = +m[1], b = m[2] ? +m[2] : a;
      for (const p of listenSet) if (p >= a && p <= b) return true;
      return false;
    };
    const rules = allRules.slice((fwPg - 1) * fwPer, fwPg * fwPer).map((r, i) => {
      const proto = (r.proto || '').toUpperCase() || 'ANY';
      const actMap = { allow: ['放行', 'ok'], deny: ['拒绝', 'err'], reject: ['拒绝', 'err'], limit: ['限制', 'warn'] };
      const [actLabel, actCls] = actMap[r.action] || [r.action, 'muted'];
      const target = `<span class="mono">${esc(r.target || r.text)}</span>${r.kind === 'service' ? ' <span class="muted fs12">服务</span>' : ''}`;
      const lst = portListening(r.target);
      const statusCell = lst === null
        ? '<span class="muted fs12">-</span>'
        : lst ? '<span class="pill ok">使用中</span>' : '<span class="pill warn">未监听</span>';
      return `<tr>
        <td class="mono fs12">${proto}</td>
        <td class="muted fs12">IPv4</td>
        <td>${target}</td>
        <td>${statusCell}</td>
        <td><span class="pill ${actCls}">${actLabel}</span></td>
        <td class="muted fs12">入站</td>
        <td class="mono muted fs12">全部</td>
        <td style="width:110px;white-space:nowrap"><button class="btn btn-sm" data-fedit="${(fwPg - 1) * fwPer + i}">编辑</button> <button class="btn btn-sm btn-danger" data-fdel="${esc(r.id)}">删除</button></td>
      </tr>`;
    }).join('');
    const presets = this.presets().map(([label, port]) =>
      `<button class="btn btn-sm" data-preset="${port}">${label} :${port}</button>`).join('');
    const listenChips = (this.ports || []).map(p =>
      `<span class="pill ${p === parseInt(this._panelPort || 0) ? 'warn' : 'muted'}" style="font-family:monospace">:${p}</span>`).join(' ');
    return `
      <div class="card" style="padding:0;overflow:hidden;margin-bottom:14px">
        <div class="card-h">
          <div><div class="card-t">${typeName}</div>
          <div class="card-sub">${typeDesc}</div></div>
          <span class="flex1"></span>
          <span class="pill ok fs13">${allowN} 放行</span>
          <span class="pill ${denyN ? 'err' : 'muted'} fs13">${denyN} 拒绝</span>
          <span class="pill ${fw.active ? 'ok' : 'muted'} fs13">${fw.active ? '运行中' : '未启用'}</span>
          ${fw.type === 'ufw' ? `<button class="btn btn-sm" id="fw-toggle">${fw.active ? '关闭防火墙' : '开启防火墙'}</button>` : ''}
          ${fw.type === 'firewalld' ? `<button class="btn btn-sm" id="fw-toggle">${fw.active ? '停止服务' : '启动服务'}</button>
            <button class="btn btn-sm" id="fw-reload">重载</button>` : ''}
        </div>
      </div>
      <div class="sec-fw-grid">
        <div>
          ${this.card('快速放行', `<div class="card-b">
            <div style="display:flex;gap:8px;flex-wrap:wrap">${presets}</div>
            <div class="muted" style="font-size:12px;margin-top:10px;line-height:1.6">一键放行常用端口（TCP）。放行前请确认面板端口和 SSH 端口已包含，避免把自己锁在外面。</div>
          </div>`)}
          ${this.card('监听端口', `<div class="card-b">
            <div style="display:flex;gap:6px;flex-wrap:wrap">${listenChips || '<span class="muted">无</span>'}</div>
            <div class="muted" style="font-size:12px;margin-top:10px;line-height:1.6">黄色为面板端口；未放行的监听端口外网将无法访问。</div>
          </div>`, '', ';margin-top:14px')}
        </div>
        ${this.card('防火墙规则', `<table class="tbl fw-tbl" style="table-layout:fixed;width:100%">
          <thead><tr><th>传输协议</th><th>网络协议</th><th>端口 / 服务</th><th>状态</th><th>策略</th><th>方向</th><th>地址</th><th>操作</th></tr></thead>
          <tbody>${rules || '<tr><td colspan="8" class="muted" style="text-align:center;padding:24px">暂无规则</td></tr>'}</tbody>
        </table>
        <div id="fw-pager"></div>`,
          `<span class="card-sub">${fw.rules ? fw.rules.length : 0} 条</span><span class="flex1"></span><button class="btn btn-sm btn-primary" id="fw-add-open">添加规则</button>`)}
      </div>`;
  },

  bindFW() {
    const fw = this.fw;
    const goSoft = document.getElementById('fw-go-soft');
    if (goSoft) goSoft.onclick = () => { navTo('softwares'); };
    const act = async (action, params) => {
      try {
        await API.post('/sec/firewall', { action, params: params || {} });
        toast('操作成功');
        await this.load();
      } catch (e) { toast(e.message, false); }
    };
    const tgl = document.getElementById('fw-toggle');
    if (tgl) tgl.onclick = () => {
      if (fw.type === 'ufw') {
        confirmDialog(fw.active ? '关闭防火墙' : '开启防火墙',
          fw.active ? '关闭防火墙将放开所有入站连接，确定继续？' : '开启防火墙后，未放行的端口将无法访问，注意别把面板端口/SSH 封掉！',
          () => act(fw.active ? 'disable' : 'enable'), fw.active);
      } else {
        act(fw.active ? 'disable' : 'enable');
      }
    };
    const rl = document.getElementById('fw-reload');
    if (rl) rl.onclick = () => act('reload');
    document.querySelectorAll('[data-preset]').forEach(b => {
      b.onclick = () => act('allow', { kind: 'port', port: b.dataset.preset, proto: 'tcp' });
    });
    document.querySelectorAll('[data-fdel]').forEach(b => {
      b.onclick = () => confirmDialog('删除规则', '确定删除该防火墙规则？', () => act('delete', { id: b.dataset.fdel }), true);
    });
    document.querySelectorAll('[data-fedit]').forEach(b => {
      b.onclick = () => {
        const r = fw.rules && fw.rules[parseInt(b.dataset.fedit)];
        if (r) this.fwRuleModal(r, act);
      };
    });
    const addOpen = document.getElementById('fw-add-open');
    if (addOpen) addOpen.onclick = () => this.fwRuleModal(null, act);
    const fp = document.getElementById('fw-pager');
    if (fp) {
      const all = fw.rules || [];
      renderPager(fp, { page: this._fwPage || 1, pages: this._fwPages || 1, total: all.length,
        onPage: (p) => { this._fwPage = p; this.render(); } });
    }
  },

  // 防火墙规则添加/编辑弹窗
  fwRuleModal(rule, act) {
    const fw = this.fw;
    const isEdit = !!rule;
    const body = document.createElement('div');
    body.innerHTML = `
      <div class="setting-item">
        <div class="setting-text"><div class="setting-name">类型</div></div>
        <div class="setting-segment"><select id="fw-kind" class="set-input" style="width:160px">
          <option value="port">端口</option><option value="service">服务</option>
        </select></div>
      </div>
      <div class="setting-item">
        <div class="setting-text"><div class="setting-name">端口 / 服务</div></div>
        <div class="setting-segment"><input id="fw-value" class="set-input" placeholder="80 或 ssh"></div>
      </div>
      <div class="setting-item" id="fw-proto-row">
        <div class="setting-text"><div class="setting-name">协议</div></div>
        <div class="setting-segment"><select id="fw-proto" class="set-input" style="width:160px">
          <option value="tcp">TCP</option><option value="udp">UDP</option>
        </select></div>
      </div>
      <div class="setting-item">
        <div class="setting-text"><div class="setting-name">行为</div></div>
        <div class="setting-segment"><select id="fw-act" class="set-input" style="width:160px">
          ${fw.type === 'ufw' ? '<option value="allow">放行</option><option value="deny">拒绝</option><option value="reject">拒绝(REJECT)</option><option value="limit">限制(LIMIT)</option>' : '<option value="allow">放行</option>'}
        </select></div>
      </div>`;
    const kindEl = body.querySelector('#fw-kind');
    kindEl.value = rule && rule.kind === 'service' ? 'service' : 'port';
    const toggleProto = () => { body.querySelector('#fw-proto-row').style.display = kindEl.value === 'service' ? 'none' : ''; };
    kindEl.onchange = toggleProto; toggleProto();
    if (rule) {
      body.querySelector('#fw-value').value = rule.target || rule.text || '';
      if (rule.proto) body.querySelector('#fw-proto').value = rule.proto;
      const actEl = body.querySelector('#fw-act');
      if ([...actEl.options].some(o => o.value === rule.action)) actEl.value = rule.action;
    }
    const hint = document.createElement('div');
    hint.className = 'muted'; hint.style.cssText = 'font-size:12px;margin-top:4px';
    hint.textContent = fw.type === 'ufw' ? '示例：端口 8080 + TCP + 放行；服务可填 ssh / http / https / mysql 等；端口支持范围如 8000:9000' : 'firewalld 仅支持放行端口/服务';
    body.appendChild(hint);
    openModal(rule ? '编辑规则' : '添加规则', body, true);
    const mb = document.querySelector('.modal-body');
    const saveBtn = document.createElement('button');
    saveBtn.className = 'btn btn-primary'; saveBtn.style.marginTop = '12px';
    saveBtn.textContent = rule ? '保存修改' : '添加';
    saveBtn.onclick = () => {
      const kind = kindEl.value;
      const value = body.querySelector('#fw-value').value.trim();
      const proto = body.querySelector('#fw-proto').value;
      const a = body.querySelector('#fw-act').value;
      if (!value) { toast('请输入端口或服务名', false); return; }
      const params = kind === 'service' ? { kind: 'service', value } : { kind: 'port', port: value, proto };
      if (isEdit) {
        API.post('/sec/firewall', { action: 'delete', params: { id: rule.id } })
          .then(() => { closeModal(); act(a, params); })
          .catch(e => toast('删除原规则失败: ' + e.message, false));
      } else {
        closeModal(); act(a, params);
      }
    };
    mb.appendChild(saveBtn);
  },

  // ---------- ssh ----------

  sshHTML() {
    const s = this.ssh;
    if (!s) return '<div class="ldg" style="padding:30px">加载中…</div>';
    if (s.error) return `<div class="error-text" style="padding:20px">${esc(s.error)}</div>`;
    if (!s.supported) return '<div class="muted" style="padding:30px">当前系统不支持 SSH 管理（仅 Linux）</div>';
    if (!s.installed) return `<div class="card" style="padding:40px;text-align:center">
      <div style="font-size:15px;font-weight:600;margin-bottom:8px">未检测到 SSH 服务端</div>
      <div class="muted" style="margin-bottom:16px">系统未安装 openssh-server，安装后可在此管理 SSH 配置</div>
      <button class="btn btn-primary" id="ssh-go-soft">前往软件商店安装</button>
    </div>`;
    const cfg = s.config || {};
    const cfgKeys = [['port', '端口'], ['permitrootlogin', 'Root 登录'], ['passwordauthentication', '密码认证'], ['pubkeyauthentication', '密钥认证'], ['maxauthtries', '最大尝试'], ['clientaliveinterval', '保活间隔']];
    const cfgRows = cfgKeys.filter(([k]) => cfg[k] !== undefined && cfg[k] !== '').map(([k, label]) =>
      `<div style="display:flex;justify-content:space-between;align-items:center;padding:7px 0;border-bottom:1px dashed #eef2f7"><span class="muted" style="font-size:12.5px">${label}</span><b class="mono" style="font-size:12.5px">${esc(String(cfg[k]))}</b></div>`).join('');
    const cfgPills = [['端口', s.port], ['Root 登录', cfg.permitrootlogin], ['密码认证', cfg.passwordauthentication]]
      .filter(x => x[1] !== undefined && x[1] !== '' && x[1] != null)
      .map(([k, v]) => `<span class="pill muted fs12">${k} <b style="color:var(--text)">${esc(String(v))}</b></span>`).join('');
    return `
      <div class="card card-flush" style="margin-bottom:14px">
        <div class="card-h">
          <div><span class="card-t">SSH 服务</span><span class="card-sub mono" style="font-size:11px">${esc(s.config_path || '')}</span></div>
          <span class="flex1"></span>
          ${cfgPills}
          <span class="pill ${s.port_open ? 'ok' : 'muted'} fs13">${I18N.t('sec.port')} ${s.port} ${s.port_open ? I18N.t('sec.reach') : I18N.t('sec.unreach')}</span>
          <span class="pill ${s.active ? 'ok' : 'err'} fs13">${s.active ? '运行中' : '已停止'}</span>
          <button class="btn btn-sm" id="ssh-restart">重启</button>
          ${s.active
            ? '<button class="btn btn-sm btn-danger" id="ssh-stop">停止</button>'
            : '<button class="btn btn-sm btn-primary" id="ssh-start">启动</button>'}
        </div>
      </div>
      <div class="card card-flush" style="margin-bottom:14px">
        <div class="card-h"><span class="card-t">SSH 配置</span><span class="flex1"></span><button class="btn btn-sm" id="ssh-cfg-edit">${I18N.t('sec.edit')}</button></div>
        <div class="card-b">
          ${cfgRows || '<div class="muted" style="font-size:12px;padding:6px 0">暂无可读配置项</div>'}
          <div class="muted" style="font-size:12px;margin-top:10px">修改前自动备份原配置；保存后执行 sshd -t 校验，失败自动回滚。</div>
        </div>
      </div>
      ${this.f2bHTML()}`;
  },

  // SSH 配置弹窗编辑（与内联表单同一套字段）
  async sshEditModal() {
    try {
      const s = await API.get('/sec/ssh');
      const c = s.config || {};
      const row = (label, key, type, opts, def) => `
        <div class="setting-item">
          <div class="setting-text"><div class="setting-name">${label}</div></div>
          <div class="setting-segment">
            ${type === 'select'
              ? `<select class="set-input" data-cfg="${key}" style="width:160px">
                   <option value="">默认</option>
                   ${opts.map(o => `<option value="${o[0]}" ${c[key] === o[0] ? 'selected' : ''}>${o[1]}</option>`).join('')}
                 </select>`
              : `<input class="set-input" data-cfg="${key}" value="${esc(c[key] || def || '')}" placeholder="${type === 'number' ? '数值' : '文本'}" style="width:200px">`}
          </div>
        </div>`;
      const fields = [
        row('监听端口', 'Port', 'number', null, s.port || 22),
        row('允许密码登录', 'PasswordAuthentication', 'select', [['yes','是'],['no','否']]),
        row('允许 Root 登录', 'PermitRootLogin', 'select', [['yes','是'],['no','否'],['prohibit-password','仅密钥'],['forced-commands-only','仅强制命令']]),
        row('允许公钥登录', 'PubkeyAuthentication', 'select', [['yes','是'],['no','否']]),
        row('最大认证尝试', 'MaxAuthTries', 'number'),
        row('允许空密码', 'PermitEmptyPasswords', 'select', [['yes','是'],['no','否']]),
        row('登录宽限时间(秒)', 'LoginGraceTime', 'number'),
        row('客户端保活间隔(秒)', 'ClientAliveInterval', 'number'),
        row('X11 转发', 'X11Forwarding', 'select', [['yes','是'],['no','否']]),
        row('允许用户', 'AllowUsers', 'text'),
        row('允许用户组', 'AllowGroups', 'text'),
      ];
      const body = document.createElement('div');
      body.style.cssText = 'max-height:60vh;overflow:auto';
      body.innerHTML = fields.join('');
      const err = document.createElement('div');
      err.className = 'error-text';
      err.id = 'ssh-modal-err';
      body.appendChild(err);
      openModal(I18N.t('sec.sshcfg'), body, true);
      const mb = document.querySelector('.modal-body');
      const saveBtn = document.createElement('button');
      saveBtn.className = 'btn btn-primary';
      saveBtn.style.marginTop = '12px';
      saveBtn.textContent = I18N.t('sec.save_reload');
      saveBtn.onclick = async () => {
        const cfg = {};
        body.querySelectorAll('[data-cfg]').forEach(el => {
          const v = el.value.trim();
          if (v !== '') cfg[el.dataset.cfg] = v;
        });
        try {
          const r = await API.put('/sec/ssh', { config: cfg });
          if (r.warning) toast(r.warning, false); else toast(I18N.t('sec.saved'));
          closeModal();
          await this.load();
        } catch (e) { err.textContent = e.message; }
      };
      mb.appendChild(saveBtn);
    } catch (e) { toast(e.message, false); }
  },

  // ---- Fail2Ban 可视化规则编辑 ----
  f2bKeyLabel(k) {
    const key = 'f2bkey.' + String(k).toLowerCase().replace(/[^a-z0-9]+/g, '_');
    const t = I18N.t(key);
    return t === key ? k : t;
  },

  parseIni(text) {
    const secs = []; let cur = null;
    for (const line of text.split('\n')) {
      const t = line.trim();
      if (!t || t.startsWith('#') || t.startsWith(';')) continue;
      const m = /^\[(.+)\]$/.exec(t);
      if (m) { cur = { name: m[1], pairs: [] }; secs.push(cur); continue; }
      const eq = t.indexOf('=');
      if (cur && eq > 0) cur.pairs.push({ k: t.slice(0, eq).trim(), v: t.slice(eq + 1).trim() });
    }
    return secs;
  },

  serializeIni(secs) {
    return secs.map(s => `[${s.name}]\n` +
      s.pairs.map(p => `${p.k} = ${p.v}`).join('\n')).join('\n\n') + '\n';
  },

  async f2bEditModal() {
    try {
      const d = await API.get('/sec/fail2ban/config');
      const secs = this.parseIni(d.config);
      const body = document.createElement('div');
      body.style.cssText = 'max-height:56vh;overflow:auto;padding-right:6px';
      const render = () => {
        body.innerHTML = secs.map((sec, si) => {
          if (sec.name !== 'DEFAULT') return ''; // jail 启停在主卡片操作
          const isDef = sec.name === 'DEFAULT';
          const rows = sec.pairs.map((p, pi) => {
            const isEnabled = p.k === 'enabled';
            return `<div style="display:flex;align-items:center;gap:10px;margin:6px 0">
              <span class="mono muted" style="width:130px;flex-shrink:0;font-size:12px" title="${esc(p.k)}">${esc(this.f2bKeyLabel(p.k))}</span>
              ${isEnabled
                ? `<select class="set-input f2b-in flex1" data-si="${si}" data-pi="${pi}" data-k="${esc(p.k)}">
                     <option value="true" ${p.v === 'true' ? 'selected' : ''}>${I18N.t('f2b.enable')}</option>
                     <option value="false" ${p.v !== 'true' ? 'selected' : ''}>${I18N.t('f2b.disable')}</option>
                   </select>`
                : `<input class="set-input f2b-in flex1" data-si="${si}" data-pi="${pi}" data-k="${esc(p.k)}" value="${esc(p.v)}">`}
            </div>`;
          }).join('');
          return `<div style="border:1px solid var(--border);border-radius:8px;padding:10px 14px;margin-bottom:10px">
            <div style="display:flex;align-items:center;gap:8px;margin-bottom:6px">
              <b class="mono fs13">[${esc(sec.name)}]</b>
              ${isDef ? '<span class="pill info">DEFAULT</span>' : ''}
              <span class="flex1"></span>
            </div>${rows || `<div class="muted fs12">${I18N.t('f2b.empty')}</div>`}
          </div>`;
        }).join('');
      };
      render();
      const note = document.createElement('div');
      note.className = 'muted';
      note.style.cssText = 'font-size:12px;margin-bottom:8px';
      note.textContent = I18N.t('f2b.edit_note');
      const bar = document.createElement('div');
      bar.style.cssText = 'display:flex;gap:8px;margin-top:10px';
      const saveBtn = document.createElement('button');
      saveBtn.className = 'btn btn-sm btn-primary';
      saveBtn.textContent = I18N.t('f2b.save');
      saveBtn.onclick = async () => {
        body.querySelectorAll('.f2b-in').forEach(el => {
          const p = secs[+el.dataset.si].pairs[+el.dataset.pi];
          if (p) p.v = el.value.trim();
        });
        try {
          await API.put('/sec/fail2ban/config', { config: this.serializeIni(secs) });
          toast(I18N.t('f2b.saved'));
          closeModal();
          await this.load();
        } catch (e) { toast(e.message, false); }
      };
      bar.appendChild(saveBtn);
      const wrap = document.createElement('div');
      wrap.appendChild(note); wrap.appendChild(body); wrap.appendChild(bar);
      openModal(I18N.t('f2b.title'), wrap, true);
    } catch (e) { toast(e.message, false); }
  },

  f2bHTML() {
    const f = this.f2b;
    if (!f) return '';
    if (!f.installed) {
      return `<div class="card" style="padding:18px 22px;margin-top:14px">
        <div style="display:flex;align-items:center;gap:14px">
          <div class="flex1">
            <div style="font-size:15px;font-weight:600">Fail2Ban 防护</div>
            <div class="muted" style="font-size:12.5px;margin-top:4px">SSH 等服务暴力破解防护，未安装</div>
          </div>
          <button class="btn btn-primary btn-sm" id="f2b-install">安装</button>
        </div></div>`;
    }
    const jails = (f.jails || []).map(j => `
      <div style="padding:10px 0;border-top:1px solid var(--border)">
        <div style="display:flex;align-items:center;gap:10px">
          <b class="mono fs13">${esc(j.name)}</b>
          <span class="pill ${(j.banned||[]).length ? 'err' : 'ok'}">${(j.banned||[]).length} 封禁</span>
          <span class="flex1"></span>
          <button class="btn btn-sm ${j.enabled ? '' : 'btn-primary'}" data-f2b-jail="${esc(j.name)}|${j.enabled ? '0' : '1'}">${j.enabled ? I18N.t('f2b.disable') : I18N.t('f2b.enable')}</button>
        </div>
        ${(j.banned||[]).length ? `<div style="display:flex;flex-wrap:wrap;gap:6px;margin-top:8px">${(j.banned||[]).slice(0, 50).map(ip =>
          `<span class="pill warn mono" style="display:inline-flex;align-items:center;gap:6px">${esc(ip)}
            <a href="#" class="link-btn" data-unban="${esc(j.name)}|${esc(ip)}" style="color:inherit">解封</a></span>`).join('')}${(j.banned||[]).length > 50 ? `<span class="muted" style="font-size:12px;align-self:center">等 ${(j.banned||[]).length} 个封禁 IP</span>` : ''}</div>` : ''}
      </div>`).join('');
    const totalBanned = (f.jails || []).reduce((n, j) => n + ((j.banned || []).length), 0);
    return `<div class="card card-flush" style="margin-top:14px">
      <div class="card-h">
        <div><span class="card-t">Fail2Ban 防护</span><span class="card-sub">暴力破解防护 · jail 列表</span></div>
        <span class="flex1"></span>
        <span class="pill ${f.active ? 'ok' : 'err'} fs13">${f.active ? '运行中' : '已停止'}</span>
        <span class="pill ${totalBanned ? 'warn' : 'muted'} fs13">${totalBanned} 个封禁 IP</span>
        <button class="btn btn-sm" id="f2b-edit">编辑规则</button>
        <button class="btn btn-sm" id="f2b-restart">重启</button>
        ${f.active
          ? '<button class="btn btn-sm btn-danger" id="f2b-stop">停止</button>'
          : '<button class="btn btn-sm btn-primary" id="f2b-start">启动</button>'}
      </div>
      <div class="card-b" style="padding-top:4px;padding-bottom:14px">${jails || '<div class="muted" style="padding:14px 0">' + I18N.t('f2b.nojails') + '</div>'}</div>
    </div>`;
  },

  bindSSH() {
    const s = this.ssh;
    const goSoft = document.getElementById('ssh-go-soft');
    if (goSoft) goSoft.onclick = () => { navTo('softwares'); };
    const cfgEdit = document.getElementById('ssh-cfg-edit');
    if (cfgEdit) cfgEdit.onclick = () => this.sshEditModal();
    const svc = async (action) => {
      try {
        await API.post('/sec/ssh/service', { action });
        toast('操作成功');
        await this.load();
      } catch (e) { toast(e.message, false); }
    };
    const start = document.getElementById('ssh-start');
    if (start) start.onclick = () => svc('start');
    const stop = document.getElementById('ssh-stop');
    if (stop) stop.onclick = () => {
      confirmDialog('停止 SSH', '停止 SSH 服务后将无法通过 SSH 登录服务器，确定继续？', () => svc('stop'), true);
    };
    const restart = document.getElementById('ssh-restart');
    if (restart) restart.onclick = () => {
      confirmDialog('重启 SSH', '重启 SSH 服务会断开当前所有 SSH 会话，确定继续？', () => svc('restart'), true);
    };
    const cancel = document.getElementById('ssh-cancel');
    if (cancel) cancel.onclick = () => this.render();
    const save = document.getElementById('ssh-save');
    if (save) save.onclick = async () => {
      const err = document.getElementById('ssh-err');
      err.textContent = '';
      const cfg = {};
      document.querySelectorAll('[data-cfg]').forEach(el => {
        const v = el.value.trim();
        if (v !== '') cfg[el.dataset.cfg] = v;
      });
      // empty values mean "leave default" — skip them
      try {
        const r = await API.put('/sec/ssh', { config: cfg });
        if (r.warning) toast(r.warning, false);
        else toast(I18N.t('f2b.saved'));
        await this.load();
      } catch (e) { err.textContent = e.message; }
    };
    // Fail2Ban
    const f2bAct = async (action) => {
      try { await API.post('/sec/fail2ban/action', { action }); toast('操作成功'); await this.load(); }
      catch (e) { toast(e.message, false); }
    };
    const f2bs = document.getElementById('f2b-start');
    if (f2bs) f2bs.onclick = () => f2bAct('start');
    const f2bp = document.getElementById('f2b-stop');
    if (f2bp) f2bp.onclick = () => f2bAct('stop');
    const f2br = document.getElementById('f2b-restart');
    if (f2br) f2br.onclick = () => f2bAct('restart');
    document.querySelectorAll('[data-unban]').forEach(a => {
      a.onclick = async (e) => {
        e.preventDefault();
        const [j, ip] = a.dataset.unban.split('|');
        try { await API.post('/sec/fail2ban/unban', { jail: j, ip }); toast('已解封 ' + ip); await this.load(); }
        catch (err) { toast(err.message, false); }
      };
    });
    const f2be = document.getElementById('f2b-edit');
    if (f2be) f2be.onclick = () => this.f2bEditModal();
    document.querySelectorAll('[data-f2b-jail]').forEach(b => {
      b.onclick = async () => {
        const [name, en] = b.dataset.f2bJail.split('|');
        try {
          await API.post('/sec/fail2ban/jail', { name, enabled: en === '1' });
          toast(en === '1' ? I18N.t('f2b.enabled_ok') : I18N.t('f2b.disabled_ok'));
          await this.load();
        } catch (e) { toast(e.message, false); }
      };
    });
    const f2bi = document.getElementById('f2b-install');
    if (f2bi) f2bi.onclick = async () => {
      try {
        await API.post('/softwares/fail2ban/action', { action: 'install' });
        toast('安装已开始，稍后自动刷新');
        setTimeout(() => this.load(), 8000);
      } catch (e) { toast(e.message, false); }
    };
  },
};
