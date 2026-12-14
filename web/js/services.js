// systemd service management page.
const ServicesPage = {
  timer: null,
  filter: '',
  stateFilter: '',
  page: 1,
  pageSize: 15,

  mount(el) {
    el.innerHTML = `
      <div class="toolbar">
        <input type="text" id="s-filter" placeholder="过滤服务名 / 描述">
        <select id="s-state" style="width:auto">
          <option value="">全部状态</option>
          <option value="active">运行中</option>
          <option value="inactive">已停止</option>
          <option value="failed">失败</option>
        </select>
        <span class="spacer"></span>
        <button class="btn btn-sm" id="s-refresh">刷新</button>
      </div>
      <div id="s-error" class="error-text"></div>
      <div id="s-table"></div>
      <div class="pager" id="s-pager"></div>`;

    const stateSel = el.querySelector('#s-state');
    stateSel.style.width = '140px';
    customSelect(stateSel, { search: false });
    el.querySelector('#s-filter').addEventListener('input', (e) => { this.filter = e.target.value.toLowerCase(); this.page = 1; this.render(); });
    stateSel.addEventListener('change', (e) => { this.stateFilter = e.target.value; this.page = 1; this.render(); });
    el.querySelector('#s-refresh').onclick = () => this.load();

    this.load();
  },

  unmount() {
    if (this.timer) { clearInterval(this.timer); this.timer = null; }
  },

  async load() {
    try {
      this.svcs = await API.get('/services');
      document.getElementById('s-error').textContent = '';
      this.render();
    } catch (e) {
      document.getElementById('s-error').textContent = e.message;
    }
  },

  // 常见服务描述翻译（按 unit 名前缀匹配），未收录回退原文
  descLabel(s) {
    const name = (s.name || '').replace(/\.service$/, '');
    const base = name.split(/[@+\-]/)[0];
    const map = {
      sshd: 'svcdesc.sshd', cron: 'svcdesc.cron', dbus: 'svcdesc.dbus',
      systemd_resolved: 'svcdesc.resolved', systemd_networkd: 'svcdesc.networkd',
      getty: 'svcdesc.getty', rsyslog: 'svcdesc.rsyslog', nginx: 'svcdesc.nginx',
      apache2: 'svcdesc.apache', mysql: 'svcdesc.mysql', mariadb: 'svcdesc.mariadb',
      redis: 'svcdesc.redis', 'redis-server': 'svcdesc.redis', docker: 'svcdesc.docker',
      containerd: 'svcdesc.containerd', postgresql: 'svcdesc.postgres', mongod: 'svcdesc.mongo',
      vsftpd: 'svcdesc.vsftpd', 'pure-ftpd': 'svcdesc.vsftpd', fail2ban: 'svcdesc.fail2ban',
      'unattended-upgrades': 'svcdesc.unattended', polkit: 'svcdesc.polkit',
      'accounts-daemon': 'svcdesc.accounts', ModemManager: 'svcdesc.modem',
      wpa_supplicant: 'svcdesc.wpa', bluetooth: 'svcdesc.bluetooth', cups: 'svcdesc.cups',
      'avahi-daemon': 'svcdesc.avahi', smbd: 'svcdesc.samba', nmbd: 'svcdesc.samba',
      memcached: 'svcdesc.memcached', elasticsearch: 'svcdesc.elastic', ufw: 'svcdesc.ufw',
      ssh: 'svcdesc.sshd', lighttpd: 'svcdesc.lighttpd', php: 'svcdesc.php',
    };
    const key = map[base] || map[name];
    if (key) {
      const t = I18N.t(key);
      if (t !== key) return t;
    }
    return s.description;
  },

  statePill(kind, v) {
    const colors = {
      load:   { loaded: 'info', 'not-found': 'bad', error: 'bad', masked: 'warn' },
      active: { active: 'ok', inactive: 'muted', failed: 'bad', activating: 'info', deactivating: 'warn' },
      sub:    { running: 'ok', exited: 'muted', dead: 'muted', failed: 'bad', start: 'info',
                'start-pre': 'info', 'auto-restart': 'info', stopped: 'warn', listening: 'ok' },
    }[kind] || {};
    const cls = colors[v] || 'muted';
    return `<span class="pill ${cls}">${esc(this.svcLabel(v))}</span>`;
  },

  svcLabel(v) {
    const key = 'svc.' + String(v).replace(/-/g, '_').replace(/\./g, '_');
    const t = I18N.t(key);
    return t === key ? v : t; // 未收录的状态显示原值
  },

  render() {
    const tb = document.getElementById('s-table');
    if (!this.svcs || !tb) return;
    const f = this.filter || '', st = this.stateFilter || '';
    const list = this.svcs.filter(s => {
      if (st === 'active' && s.active !== 'active') return false;
      if (st === 'inactive' && s.active !== 'inactive') return false;
      if (st === 'failed' && s.sub !== 'failed' && s.active !== 'failed') return false;
      if (f && !(s.name.toLowerCase().includes(f) || s.description.toLowerCase().includes(f))) return false;
      return true;
    });
    const pages = Math.max(1, Math.ceil(list.length / this.pageSize));
    if (this.page > pages) this.page = pages;
    if (this.page < 1) this.page = 1;
    const pager = document.getElementById('s-pager');
    if (pager) {
      if (pages > 1) {
        renderPager(pager, { page: this.page, pages, total: list.length, onPage: (p) => { this.page = p; this.render(); } });
      } else {
        pager.innerHTML = `<span class="muted">共 ${list.length} 条</span>`;
      }
    }
    const paged = list.slice((this.page - 1) * this.pageSize, this.page * this.pageSize);
    dataTable(tb, {
      head: ['服务', '描述', '加载', '状态', '子状态', '操作'],
      rows: paged,
      rowFn: (s) => `
        <td class="mono">${esc(s.name)}</td>
        <td>${esc(this.descLabel(s))}</td>
        <td>${this.statePill('load', s.load)}</td>
        <td>${this.statePill('active', s.active)}</td>
        <td>${this.statePill('sub', s.sub)}</td>
        <td><div class="file-actions">
          <button class="btn btn-sm${s.active === 'active' ? ' btn-danger' : ' btn-primary'}" data-a="${s.active === 'active' ? 'stop' : 'start'}" data-n="${esc(s.name)}">${s.active === 'active' ? '停止' : '启动'}</button>
          <button class="btn btn-sm" data-a="restart" data-n="${esc(s.name)}">重启</button>
          <button class="btn btn-sm" data-a="reload" data-n="${esc(s.name)}">重载</button>
          <button class="btn btn-sm" data-a="${s.enabled === 'enabled' ? 'disable' : 'enable'}" data-n="${esc(s.name)}">${s.enabled === 'enabled' ? '禁用' : '启用'}</button>
        </div></td>`,
      empty: '暂无服务',
      after: (el, tbody) => {
        tbody.querySelectorAll('[data-a]').forEach(b => {
          b.onclick = () => this.action(b.dataset.n, b.dataset.a);
        });
      },
    });
  },

  action(name, action) {
    const dangerous = ['stop', 'disable', 'restart'];
    const run = async () => {
      try {
        const d = await API.post(`/services/${encodeURIComponent(name)}/action`, { action });
        toast(`${action} ${name} 完成`);
        this.load();
      } catch (e) {
        const msg = e.data && e.data.error ? e.data.error : e.message;
        toast(msg, false);
        this.load();
      }
    };
    if (dangerous.includes(action)) {
      confirmDialog('操作确认', `确定对 ${name} 执行 ${action}？`, run, action === 'stop');
    } else {
      run();
    }
  },
};
