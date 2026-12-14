// Dashboard: overview stat cards (hover for anchored detail popup) + ECharts + disk/host info.
const DashboardPage = {
  timer: null,
  charts: {},
  histCPU: [],
  histMem: [],
  histNet: [],
  labels: [],
  MAX_POINTS: 90,
  _lastStats: null,
  _procCache: null, // {ts, data}
  tipCard: null,
  tipEl: null,
  tipType: null,

  mount(el) {
    el.innerHTML = `
      <div class="grid cols-4" id="dash-overview"></div>
      <div class="grid cols-3eq" id="dash-charts" style="margin-top:16px">
        <div class="card" data-k="chart-cpu"><h3>CPU 使用率</h3><div id="ch-cpu" style="height:220px"></div></div>
        <div class="card" data-k="chart-mem"><h3>内存使用率</h3><div id="ch-mem" style="height:220px"></div></div>
        <div class="card" data-k="chart-net"><h3>网络流量</h3><div id="ch-net" style="height:220px"></div></div>
      </div>
      <div class="grid" id="dash-bottom" style="grid-template-columns:2fr 1fr;margin-top:16px">
        <div class="card" data-k="soft">
          <div style="display:flex;align-items:center;justify-content:space-between">
            <h3 style="margin:0">已安装软件</h3>
            <button class="btn btn-sm" id="dash-soft-cfg">管理</button>
          </div>
          <div id="dash-soft" class="mt8"></div>
        </div>
        <div class="card" data-k="host"><h3>主机信息</h3><div id="dash-host" class="info-list"></div></div>
      </div>`;

    API.get('/system/info').then(info => this.renderHost(info)).catch(() => {});

    if (typeof echarts === 'undefined') {
      ['ch-cpu', 'ch-mem', 'ch-net'].forEach(id => {
        const d = document.getElementById(id);
        if (d) d.innerHTML = '<div class="muted" style="padding:40px;text-align:center">缺少 /vendor/echarts.min.js</div>';
      });
    } else {
      this.initCharts();
      this._boundResize = () => this._onResize();
      window.addEventListener('resize', this._boundResize);
    }

    // build overview card skeleton once
    this.renderOverview(null);
    this.initCardOrder();
    const softCfg = document.getElementById('dash-soft-cfg');
    if (softCfg) softCfg.onclick = () => this.manageSoftwares();

    // tooltip delegation (cards are NOT re-rendered, so listeners persist)
    const ov = document.getElementById('dash-overview');
    ov.addEventListener('mouseover', (e) => {
      if (this._dragCard) return; // 拖拽排序时不显示详情
      const c = e.target.closest('[data-tip]');
      if (c) this.showTip(c);
    });
    ov.addEventListener('mouseout', (e) => {
      const c = e.target.closest('[data-tip]');
      if (!c) return;
      const rel = e.relatedTarget;
      if (rel instanceof Node && (c.contains(rel) || (this.tipEl && this.tipEl.contains(rel)))) return;
      this.hideTip();
    });

    this.tick();
    this.timer = setInterval(() => this.tick(), 2000);
  },

  unmount() {
    if (this.timer) { clearInterval(this.timer); this.timer = null; }
    if (this._boundResize) window.removeEventListener('resize', this._boundResize);
    Object.values(this.charts).forEach(c => c.dispose());
    this.charts = {};
    this.tipEl = null;
    this.tipCard = null;
    this.tipType = null;
  },

  // ---- 卡片拖拽排序（总览/图表/底部三栏各自独立保存） ----
  initCardOrder() {
    ['dash-overview', 'dash-charts', 'dash-bottom'].forEach(id => {
      const grid = document.getElementById(id);
      if (!grid) return;
      this.applyCardOrder(grid, id);
      const keyOf = (c) => c.dataset.k || c.dataset.tip;
      const save = () => {
        const order = [...grid.children].filter(c => c.classList.contains('card')).map(keyOf);
        localStorage.setItem('dash.order.' + id, JSON.stringify(order));
      };
      [...grid.children].filter(c => c.classList.contains('card')).forEach(card => {
        card.draggable = true;
        card.addEventListener('dragstart', (e) => {
          this._dragCard = card;
          this._dragCardGrid = grid;
          if (this.hideTip) this.hideTip();
          card.classList.add('dragging');
          e.dataTransfer.effectAllowed = 'move';
          e.dataTransfer.setData('text/plain', keyOf(card));
        });
        card.addEventListener('dragend', () => {
          card.classList.remove('dragging');
          grid.querySelectorAll('.drag-over,.drag-over-b').forEach(x => x.classList.remove('drag-over','drag-over-b'));
          this._dragCard = null;
          this._dragCardGrid = null;
        });
        card.addEventListener('dragover', (e) => {
          if (this._dragCardGrid !== grid) return; // 只允许同一区域内水平排序
          e.preventDefault();
          e.dataTransfer.dropEffect = 'move';
          const r = card.getBoundingClientRect();
          const before = e.clientX < r.left + r.width / 2;
          card.classList.toggle('drag-over', before);
          card.classList.toggle('drag-over-b', !before);
        });
        card.addEventListener('dragleave', () => card.classList.remove('drag-over','drag-over-b'));
        card.addEventListener('drop', (e) => {
          e.preventDefault();
          if (!this._dragCard || this._dragCard === card || this._dragCardGrid !== grid) return;
          const r = card.getBoundingClientRect();
          const before = e.clientX < r.left + r.width / 2;
          grid.insertBefore(this._dragCard, before ? card : card.nextSibling);
          save();
        });
      });
    });
  },

  applyCardOrder(grid, id) {
    let order = [];
    try { order = JSON.parse(localStorage.getItem('dash.order.' + id) || '[]'); } catch (e) { /* ignore */ }
    const cards = [...grid.children].filter(c => c.classList.contains('card'));
    const byKey = new Map(cards.map(c => [c.dataset.k || c.dataset.tip, c]));
    const seq = [];
    order.forEach(k => { const c = byKey.get(k); if (c) { seq.push(c); byKey.delete(k); } });
    byKey.forEach(c => seq.push(c));
    seq.forEach(c => grid.appendChild(c));
  },

  _onResize() {
    Object.values(this.charts).forEach(c => c.resize());
  },

  // ---------- overview cards (built once, fields updated per tick) ----------

  renderOverview(s) {
    const ov = document.getElementById('dash-overview');
    if (!ov) return;
    if (!ov._built) {
      ov._built = true;
      ov.innerHTML = `
        <div class="card stat-card" data-tip="cpu" style="--accent:#3b82f6;--accent-soft:#eff6ff">
          <span class="kpi-icon"><img src="icons/cpu.svg" width="26" height="26" alt=""></span>
          <div class="kpi-body">
          <div class="kpi-label">CPU 使用率</div>
          <div class="big"><span data-f="cpu-pct">-</span>%</div>
          <div class="progress" data-f="cpu-bar"><div style="width:0%"></div></div>
          <div class="sub" data-f="cpu-sub"></div>
          </div>
        </div>
        <div class="card stat-card" data-tip="mem" style="--accent:#10b981;--accent-soft:#ecfdf5">
          <span class="kpi-icon"><img src="icons/mem.svg" width="26" height="26" alt=""></span>
          <div class="kpi-body">
          <div class="kpi-label">内存使用率</div>
          <div class="big"><span data-f="mem-pct">-</span>%</div>
          <div class="progress" data-f="mem-bar"><div style="width:0%"></div></div>
          <div class="sub" data-f="mem-sub"></div>
          </div>
        </div>
        <div class="card stat-card" data-tip="net" style="--accent:#06b6d4;--accent-soft:#ecfeff">
          <span class="kpi-icon"><img src="icons/net.svg" width="26" height="26" alt=""></span>
          <div class="kpi-body">
          <div class="kpi-label">网络流量</div>
          <div class="big" style="font-size:20px"><span data-f="net-rx">-</span></div>
          <div class="sub"><span data-f="net-tx"></span></div>
          </div>
        </div>
        <div class="card stat-card" data-tip="disk" style="--accent:#f59e0b;--accent-soft:#fffbeb">
          <span class="kpi-icon"><img src="icons/disk.svg" width="26" height="26" alt=""></span>
          <div class="kpi-body">
          <div class="kpi-label">磁盘使用</div>
          <div class="big"><span data-f="disk-pct">-</span></div>
          <div class="progress" data-f="disk-bar"><div style="width:0%"></div></div>
          <div class="sub" data-f="disk-sub"></div>
          </div>
        </div>`;
      return; // first call only builds skeleton; values arrive on next tick
    }
    if (!s) return;

    const memPct = s.mem_total ? s.mem_used / s.mem_total * 100 : 0;
    const setText = (f, v) => { const el = ov.querySelector(`[data-f="${f}"]`); if (el) el.textContent = v; };
    const setHTML = (f, v) => { const el = ov.querySelector(`[data-f="${f}"]`); if (el) el.innerHTML = v; };
    const stateColor = (pct, accent) =>
      pct > 85 ? 'var(--danger)' : pct > 60 ? 'var(--warn)' : accent;
    const setBar = (f, pct, accent) => {
      const bar = ov.querySelector(`[data-f="${f}"]`);
      if (!bar) return;
      const color = stateColor(pct, accent);
      bar.className = 'progress ' + (pct > 85 ? 'danger' : pct > 60 ? 'warn' : '');
      const fill = bar.firstElementChild;
      fill.style.width = Math.min(100, pct) + '%';
      fill.style.background = color;
      const card = bar.closest('.stat-card');
      if (card) card.style.setProperty('--accent', color);
    };
    const net = this.histNet[this.histNet.length - 1] || { rx: 0, tx: 0 };
    const disks = s.disk || [];
    // 按容量加权汇总，避免几 MB 的小分区 100% 把整体拉成 100%
    const diskTot = disks.reduce((a, d) => a + (d.total || 0), 0);
    const diskUsed = disks.reduce((a, d) => a + (d.used || 0), 0);
    const diskPctAll = diskTot ? diskUsed / diskTot * 100 : 0;
    const mainDisk = disks.reduce((a, b) => ((b.total || 0) > (a ? a.total || 0 : -1) ? b : a), null);

    setText('cpu-pct', s.cpu_percent.toFixed(1));
    setBar('cpu-bar', s.cpu_percent, '#3b82f6');
    setText('cpu-sub', `负载 ${s.load1.toFixed(2)} · 进程 ${s.processes}`);

    setText('mem-pct', memPct.toFixed(1));
    setBar('mem-bar', memPct, '#10b981');
    setText('mem-sub', `${fmtBytes(s.mem_used)} / ${fmtBytes(s.mem_total)}`);

    setHTML('net-rx', `<img class="ibtn" src="icons/download.svg" width="15" height="15" alt=""> ${fmtBps(net.rx)}`);
    setHTML('net-tx', `<img class="ibtn" src="icons/upload.svg" width="15" height="15" alt=""> ${fmtBps(net.tx)}`);

    setText('disk-pct', diskTot ? diskPctAll.toFixed(1) + '%' : '-');
    setBar('disk-bar', diskPctAll, '#f59e0b');
    setText('disk-sub', `${mainDisk ? mainDisk.mountpoint : ''} · 已用 ${fmtBytes(diskUsed)} / ${fmtBytes(diskTot)}`);
  },

  // ---------- tooltip (anchored below card, interactive) ----------

  async procs() {
    if (this._procCache && Date.now() - this._procCache.ts < 5000) {
      return this._procCache.data;
    }
    try {
      const data = await API.get('/processes');
      this._procCache = { ts: Date.now(), data };
      return data;
    } catch (e) {
      return this._procCache ? this._procCache.data : [];
    }
  },

  procTable(list, valueOf) {
    if (!list.length) return '<div class="muted">无数据</div>';
    return '<table><thead><tr>' +
      '<th style="width:36px">序号</th><th>进程名</th><th style="width:60px">PID</th>' +
      '<th style="width:150px">使用率</th>' +
      '</tr></thead><tbody>' + list.map((p, i) => {
      const v = valueOf(p);
      const pct = Math.min(100, v);
      const color = pct > 50 ? 'var(--danger)' : pct > 25 ? 'var(--warn)' : 'var(--primary)';
      return `<tr>
        <td class="muted">${i + 1}</td>
        <td title="${esc(p.name || p.pid)}"><span style="display:inline-block;max-width:130px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;vertical-align:bottom">${esc(p.name || ('PID ' + p.pid))}</span></td>
        <td class="mono muted">${p.pid}</td>
        <td>${v.toFixed(1)}%<span class="mini-bar"><span style="display:block;width:${pct}%;height:100%;background:${color};border-radius:3px"></span></span></td>
      </tr>`;
    }).join('') + '</tbody></table>';
  },

  async buildTipHtml(type) {
    if (type === 'cpu') {
      const list = (await this.procs())
        .slice().sort((a, b) => b.cpu_percent - a.cpu_percent).slice(0, 8);
      return '<div class="tip-title">CPU 占用 Top 8</div>' + this.procTable(list, p => p.cpu_percent);
    }
    if (type === 'mem') {
      const list = (await this.procs())
        .slice().sort((a, b) => b.mem_rss - a.mem_rss).slice(0, 8);
      return '<div class="tip-title">内存占用 Top 8</div>' + this.procTable(list, p => p.mem_percent);
    }
    if (type === 'net' && this._lastStats) {
      const list = this._lastStats.net_ifaces || [];
      if (!list.length) return '<div class="tip-title">网络接口流量</div><div class="muted">无数据</div>';
      return '<div class="tip-title">网络接口流量</div><table>' +
        '<thead><tr><th>接口</th><th>下行</th><th>上行</th></tr></thead><tbody>' +
        list.map(d => `<tr>
          <td class="mono">${esc(d.name)}</td>
          <td>${fmtBps(d.rx_sec)}</td>
          <td>${fmtBps(d.tx_sec)}</td>
        </tr>`).join('') + '</tbody></table>';
    }
    if (type === 'disk' && this._lastStats) {
      return '<div class="tip-title">磁盘分区</div><table>' +
        (this._lastStats.disk || []).map(d => `<tr>
          <td class="mono">${esc(d.mountpoint)}</td>
          <td>${d.used_pct.toFixed(1)}%</td>
          <td class="muted">已用 ${fmtBytes(d.used)} · 共 ${fmtBytes(d.total)}</td>
        </tr>`).join('') + '</table>';
    }
    return '';
  },

  async showTip(card) {
    const type = card.dataset.tip;
    const ov = document.getElementById('dash-overview');
    if (this.tipCard === card && this.tipEl) {
      this.tipEl.style.display = 'block';
      return;
    }
    this.hideTip();
    this.tipCard = card;
    this.tipType = type;

    // tooltip lives on the grid container (cards have overflow:hidden)
    let tip = this.tipEl;
    if (!tip || !tip.isConnected) {
      tip = document.createElement('div');
      tip.className = 'tip-pop';
      tip.addEventListener('mouseleave', () => this.hideTip());
      ov.appendChild(tip);
      this.tipEl = tip;
    }

    // position below the card, clamped horizontally inside the grid
    const maxLeft = Math.max(0, ov.clientWidth - 436);
    const left = Math.min(card.offsetLeft, maxLeft);
    tip.style.left = left + 'px';
    tip.style.top = (card.offsetTop + card.offsetHeight + 6) + 'px';
    tip.style.display = 'block';
    tip.innerHTML = '<div class="ldg" style="padding:6px">加载中…</div>';

    const html = await this.buildTipHtml(type);
    // still hovering same card?
    if (this.tipCard === card && this.tipEl === tip && html) {
      tip.innerHTML = html;
    }
  },

  hideTip() {
    if (this.tipEl) this.tipEl.style.display = 'none';
    this.tipCard = null;
    this.tipType = null;
  },

  async refreshTip() {
    if (!this.tipEl || !this.tipType) return;
    const html = await this.buildTipHtml(this.tipType);
    if (html && this.tipEl.style.display !== 'none') {
      this.tipEl.innerHTML = html;
    }
  },

  // ---------- charts ----------

  axisBase() {
    return {
      axisLabel: { color: '#94a3b8', fontSize: 11 },
      axisLine: { lineStyle: { color: '#e2e8f0' } },
      splitLine: { lineStyle: { color: '#f1f5f9' } },
    };
  },

  initCharts() {
    const mk = (id) => {
      const dom = document.getElementById(id);
      return dom ? echarts.init(dom, null, { renderer: 'canvas' }) : null;
    };
    this.charts.cpu = mk('ch-cpu');
    this.charts.mem = mk('ch-mem');
    this.charts.net = mk('ch-net');

    const line = (name, color, data) => ({
      name, type: 'line', data, showSymbol: false, smooth: true,
      lineStyle: { width: 1.8, color }, itemStyle: { color },
      areaStyle: { color: { type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
        colorStops: [{ offset: 0, color: color + '33' }, { offset: 1, color: color + '00' }] } },
    });

    const base = (yMax) => ({
      grid: { left: 45, right: 15, top: 25, bottom: 25 },
      tooltip: { trigger: 'axis', backgroundColor: '#fff', borderColor: '#e2e8f0',
        textStyle: { color: '#1a202c', fontSize: 12 },
        axisPointer: { lineStyle: { color: '#cbd5e1' } } },
      legend: { top: 0, right: 0, textStyle: { color: '#64748b', fontSize: 11 } },
      xAxis: { type: 'category', boundaryGap: false, data: [], ...this.axisBase() },
      yAxis: { type: 'value', ...(yMax != null ? { max: yMax } : {}), ...this.axisBase() },
    });

    this.optCPU = { ...base(100), series: [line('CPU %', '#3b82f6', [])] };
    this.optMEM = { ...base(100), series: [line('内存 %', '#10b981', [])] };
    this.optCPU.legend.show = false;
    this.optMEM.legend.show = false;
    this.optNET = { ...base(null), series: [
      line('下行', '#06b6d4', []), line('上行', '#f59e0b', []),
    ] };
    this.optNET.yAxis.axisLabel = {
      color: '#94a3b8', fontSize: 11,
      formatter: (v) => v >= 1048576 ? (v / 1048576).toFixed(1) + 'M' : v >= 1024 ? (v / 1024).toFixed(0) + 'K' : v,
    };
    this.optNET.tooltip.valueFormatter = (v) => fmtBps(v);

    if (this.charts.cpu) this.charts.cpu.setOption(this.optCPU);
    if (this.charts.mem) this.charts.mem.setOption(this.optMEM);
    if (this.charts.net) this.charts.net.setOption(this.optNET);
  },

  renderHost(info) {
    const el = document.getElementById('dash-host');
    if (!el || !info) return;
    const secs = [
      ['系统', [
        ['主机名', info.hostname],
        ['操作系统', `${info.platform || info.os} ${info.os_version || ''}`.trim()],
        ['内核', info.kernel],
        ['架构', info.arch],
      ]],
      ['硬件', [
        ['CPU', `${info.cpu_model || '-'} (${info.cpu_cores} 核)`],
        ['物理内存', fmtBytes(info.mem_total)],
        ['运行时间', fmtUptime(info.uptime_sec)],
        ['启动时间', new Date(info.boot_time * 1000).toLocaleString()],
      ]],
    ];
    el.innerHTML = secs.map(([t, rows], si) =>
      `<div class="info-sec" ${si === 0 ? 'style="margin-top:0"' : ''}>${t}</div>` +
      rows.map(([k, v]) =>
        `<div class="row"><span class="k">${k}</span><span class="v">${esc(v)}</span></div>`
      ).join('')
    ).join('');
  },

  // ---------- 已安装软件卡片 ----------
  // 软件 id → 监听端口（用于推断运行状态）；无端口的服务类软件只显示"已安装"
  SOFT_PORTS: {
    nginx: [80, 443], apache: [80, 443], caddy: [80, 443], haproxy: [80, 443, 8404],
    mysql: [3306], mariadb: [3306], postgresql: [5432], mongodb: [27017],
    redis: [6379], memcached: [11211], rabbitmq: [5672, 15672], influxdb: [8086],
    etcd: [2379, 2380], pgbouncer: [6432], zookeeper: [2181], mosquitto: [1883, 8883],
    tomcat: [8080], 'openssh-server': [22], openssh: [22],
  },
  // 软件 id → 管理页面
  SOFT_PAGE: { mysql: 'dbs', mariadb: 'dbs', redis: 'dbs' },
  // 软件 id → systemd 单元候选（用于管理弹窗的服务控制与运行状态判断）
  SOFT_UNITS: {
    nginx: ['nginx'], apache: ['apache2', 'httpd'], caddy: ['caddy'], haproxy: ['haproxy'],
    mysql: ['mysql', 'mariadb', 'mysqld', 'mariadbd'], mariadb: ['mariadb', 'mysql', 'mariadbd', 'mysqld'],
    postgresql: ['postgresql'], mongodb: ['mongod', 'mongodb'], redis: ['redis-server', 'redis', 'valkey'],
    memcached: ['memcached'], rabbitmq: ['rabbitmq-server', 'rabbitmq'], influxdb: ['influxdb'],
    etcd: ['etcd'], pgbouncer: ['pgbouncer'], zookeeper: ['zookeeper'], mosquitto: ['mosquitto'],
    tomcat: ['tomcat'], docker: ['docker', 'docker.socket', 'containerd'],
    'openssh-server': ['ssh', 'sshd'], openssh: ['ssh', 'sshd'], supervisor: ['supervisor'],
    php: ['php-fpm', 'php8.4-fpm', 'php8.3-fpm', 'php8.2-fpm', 'php8.1-fpm', 'php8.0-fpm', 'php7.4-fpm'],
  },
  // 软件 id → 守护进程名候选（进程名探测，覆盖无端口/端口共用的服务）
  SOFT_PROCS: {
    docker: ['dockerd'], supervisor: ['supervisord'], php: ['php-fpm'],
    postgresql: ['postgres'], mongodb: ['mongod'],
  },

  async loadSoftwares() {
    if (this._softTs && Date.now() - this._softTs < 15000) return; // 15s 节流
    this._softTs = Date.now();
    try {
      const [sw, ports, procs, svcs] = await Promise.all([
        API.get('/softwares'),
        API.get('/sec/ports').catch(() => null),
        API.get('/processes?names=1').catch(() => null),
        API.get('/services').catch(() => []),
      ]);
      this._softList = sw.softwares || [];
      const raw = (ports && (ports.ports || ports)) || [];
      this._listenPorts = new Set(raw.map(p => (typeof p === 'number' ? p : p.port)));
      // 进程名集合：MySQL/MariaDB 共用 3306 端口，需按进程名区分
      this._procNames = new Set((procs && procs.names) || []);
      this._services = svcs || [];
      this.renderSoftwares();
    } catch (e) { /* keep polling */ }
  },

  selectedSofts() {
    const raw = localStorage.getItem('dash.softwares');
    if (raw === null) {
      // 未配置过：默认取前 6 个已安装（含 SDK 运行时）
      return (this._softList || []).filter(s => s.installed || s.sdk_version).slice(0, 6).map(s => s.id);
    }
    try { return JSON.parse(raw); } catch (e) { return []; }
  },

  // 按 SOFT_UNITS 候选在 systemd 服务列表中找对应 unit
  findSoftUnit(sw, list) {
    const cands = this.SOFT_UNITS[sw.id];
    if (!cands || !cands.length) return null;
    const svcs = list || this._services || [];
    return svcs.find(s => cands.includes(s.name) || cands.some(c => s.name === c || s.name.startsWith(c + '.'))) || null;
  },

  // 该软件是否有"运行中/未运行"语义（服务类）；CLI 工具与 SDK 工具链没有守护进程概念
  softIsService(sw) {
    return (this.SOFT_PORTS[sw.id] || []).length > 0 ||
      !!(this.SOFT_UNITS[sw.id] || []).length ||
      !!(this.SOFT_PROCS[sw.id] || []).length;
  },

  // 综合判断软件是否在运行：端口监听 > 进程名 > systemd 单元激活
  softRunning(sw) {
    if (sw.id === 'mysql') return !!(this._procNames && this._procNames.has('mysqld'));
    if (sw.id === 'mariadb') return !!(this._procNames && this._procNames.has('mariadbd'));
    const ports = this.SOFT_PORTS[sw.id] || [];
    if (ports.length && ports.some(p => this._listenPorts && this._listenPorts.has(p))) return true;
    const pc = this.SOFT_PROCS[sw.id] || [];
    if (pc.length && this._procNames) {
      for (const n of pc) {
        for (const p of this._procNames) {
          if (p === n || p.startsWith(n)) return true;
        }
      }
    }
    const unit = this.findSoftUnit(sw);
    return !!(unit && unit.active === 'active');
  },

  // 卡片/弹窗共用的状态 pill
  softStatusPill(sw, running) {
    if (!this.softIsService(sw)) {
      return sw.sdk_version && !sw.installed
        ? '<span class="pill info" title="由项目 SDK 提供，仅服务项目进程">已安装（SDK）</span>'
        : '<span class="pill muted">已安装</span>';
    }
    return running
      ? '<span class="pill ok">运行中</span>'
      : '<span class="pill warn">未运行</span>';
  },

  renderSoftwares() {
    const el = document.getElementById('dash-soft');
    if (!el) return;
    const items = this.selectedSofts()
      .map(id => (this._softList || []).find(s => s.id === id))
      .filter(s => s && (s.installed || s.sdk_version));
    // 应用用户拖拽出来的自定义顺序（未排序的排在后面）
    let order = [];
    try { order = JSON.parse(localStorage.getItem('dash.soft.order') || '[]'); } catch (e) { /* ignore */ }
    if (order.length) {
      items.sort((a, b) => {
        const ia = order.indexOf(a.id), ib = order.indexOf(b.id);
        return (ia < 0 ? 9999 : ia) - (ib < 0 ? 9999 : ib);
      });
    }
    if (!items.length) {
      el.innerHTML = '<div class="empty-tip" style="padding:12px 0">暂无已安装软件，点击右上角「管理」添加</div>';
      return;
    }
    el.innerHTML = `<div style="display:grid;grid-template-columns:repeat(auto-fill,minmax(180px,1fr));gap:8px">` + items.map(sw => {
      const running = this.softIsService(sw) && this.softRunning(sw);
      const status = this.softStatusPill(sw, running);
      return `<div class="dash-soft-card" data-sw="${esc(sw.id)}">
        <img src="icons/${esc(sw.icon)}.svg" width="48" height="48" alt="">
        <div class="dash-soft-name">${esc(sw.name)}</div>
        ${status}
      </div>`;
    }).join('') + '</div>';
    el.querySelectorAll('[data-sw]').forEach(r => {
      const img = r.querySelector('img');
      if (img) img.addEventListener('error', () => { img.style.visibility = 'hidden'; });
      r.onclick = () => {
        if (Date.now() - (this._swDropTs || 0) < 250) return; // 刚拖拽完不触发点击
        const sw = (this._softList || []).find(s => s.id === r.dataset.sw);
        if (sw) this.manageSoftware(sw);
      };
      // 拖拽排序
      r.draggable = true;
      r.addEventListener('dragstart', (e) => {
        this._dragSw = r;
        r.classList.add('dragging');
        e.dataTransfer.effectAllowed = 'move';
      });
      r.addEventListener('dragend', () => {
        r.classList.remove('dragging');
        el.querySelectorAll('.drag-over,.drag-over-b').forEach(x => x.classList.remove('drag-over','drag-over-b'));
        this._dragSw = null;
      });
      r.addEventListener('dragover', (e) => {
        if (!this._dragSw || this._dragSw === r) return;
        e.preventDefault();
        e.dataTransfer.dropEffect = 'move';
        const rc = r.getBoundingClientRect();
        const before = e.clientX < rc.left + rc.width / 2;
        r.classList.toggle('drag-over', before);
        r.classList.toggle('drag-over-b', !before);
      });
      r.addEventListener('dragleave', () => r.classList.remove('drag-over','drag-over-b'));
      r.addEventListener('drop', (e) => {
        e.preventDefault();
        r.classList.remove('drag-over','drag-over-b');
        if (!this._dragSw || this._dragSw === r) return;
        const rc = r.getBoundingClientRect();
        const before = e.clientX < rc.left + rc.width / 2;
        r.parentElement.insertBefore(this._dragSw, before ? r : r.nextSibling);
        this._swDropTs = Date.now();
        const ids = [...el.querySelectorAll('.dash-soft-card')].map(c => c.dataset.sw);
        localStorage.setItem('dash.soft.order', JSON.stringify(ids));
      });
    });
  },

  // 单个软件的管理弹窗：状态 + systemd 服务控制 + 跳转软件商店
  async manageSoftware(sw) {
    const wrap = document.createElement('div');
    wrap.innerHTML = '<div class="ldg" style="padding:16px;text-align:center">加载中…</div>';
    openModal(`${sw.name} 管理`, wrap, true);

    let unit = null, running = false, sdkCtx = null;
    try {
      const [svcs, ports, procs] = await Promise.all([
        API.get('/services').catch(() => []),
        API.get('/sec/ports').catch(() => null),
        API.get('/processes?names=1').catch(() => null),
      ]);
      const list = svcs || [];
      this._services = list;
      const raw = (ports && (ports.ports || ports)) || [];
      this._listenPorts = new Set(raw.map(p => (typeof p === 'number' ? p : p.port)));
      this._procNames = new Set((procs && procs.names) || []);
      unit = this.findSoftUnit(sw, list);
      running = this.softRunning(sw);
      // SDK 运行时（可与系统安装并存）：拉取 SDK 版本、nginx 全局服务状态
      if (sw.sdk_version && sw.sdk_type) {
        const [info, ngx] = await Promise.all([
          API.get('/sdk?type=' + sw.sdk_type).catch(() => null),
          sw.id === 'nginx' ? API.get('/softwares/nginx/service').catch(() => null) : Promise.resolve(null),
        ]);
        sdkCtx = { info, nginx: ngx };
      }
    } catch (e) { /* ignore */ }
    this.renderSoftModal(wrap, sw, unit, running, sdkCtx);
  },

  renderSoftModal(wrap, sw, unit, running, sdkCtx) {
    const hasSDK = !!sw.sdk_version;
    // SDK nginx 的全局守护进程状态也计入运行判断
    const effRunning = running || !!(sdkCtx && sdkCtx.nginx && sdkCtx.nginx.running);
    const status = this.softStatusPill(sw, effRunning);
    // 系统服务段：找到 unit 显示控制；没找到且无 SDK 时才提示缺失
    let svcHtml = '';
    if (unit) {
      svcHtml = `
      <div class="setting-item"><div class="setting-text"><div class="setting-name">系统服务</div>
        <div class="setting-desc mono">${esc(unit.name)} · ${esc(unit.active)}${unit.sub ? '/' + esc(unit.sub) : ''}</div></div>
        <div class="setting-segment">
          ${unit.active === 'active'
            ? '<button class="btn btn-sm" data-sact="stop">停止</button>'
            : '<button class="btn btn-sm btn-primary" data-sact="start">启动</button>'}
          <button class="btn btn-sm" data-sact="restart">重启</button>
          <button class="btn btn-sm" data-sact="reload">重载</button>
        </div></div>`;
    } else if (!hasSDK && this.softIsService(sw)) {
      svcHtml = '<div class="muted" style="padding:10px 0">未找到对应的 systemd 服务（可能未作为服务安装）</div>';
    }
    // SDK 段：凡是存在 SDK 安装就展示（与系统安装并存时两者都显示）
    let sdkHtml = '';
    if (hasSDK) {
      const info = sdkCtx && sdkCtx.info;
      const vers = (info && info.installed) || (sw.sdk_version ? [sw.sdk_version] : []);
      const verPills = vers.length
        ? vers.map(v => `<span class="pill ok" style="margin:0 4px 4px 0">${esc(v)}</span>`).join('')
        : '';
      // SDK nginx 有真实守护进程：面板托管的全局 nginx（80/443 反代入口）
      let nginxHtml = '';
      const ngx = sdkCtx && sdkCtx.nginx;
      if (sw.id === 'nginx' && ngx) {
        nginxHtml = `
        <div class="setting-item"><div class="setting-text"><div class="setting-name">全局 nginx 服务</div>
          <div class="setting-desc mono">${esc(ngx.bin || '')}</div></div>
          <div class="setting-segment">
            ${ngx.running
              ? '<button class="btn btn-sm" data-nact="stop">停止</button>'
              : '<button class="btn btn-sm btn-primary" data-nact="start">启动</button>'}
            <button class="btn btn-sm" data-nact="restart">重启</button>
            <button class="btn btn-sm" data-nact="reload">重载</button>
          </div></div>`;
      }
      sdkHtml = `
        <div class="setting-item"><div class="setting-text"><div class="setting-name">SDK 运行时</div>
          <div class="setting-desc"><span>项目级运行时</span> · <span class="mono">sdks/${esc(sw.sdk_type) || ''}/</span></div></div>
          <div>${verPills}</div></div>
        ${nginxHtml}
        <div class="muted" style="padding:2px 0 10px;font-size:12.5px">该软件通过项目 SDK 安装，仅注入对应项目进程的 PATH，不是系统级服务——运行/重启请在「项目管理」中操作使用它的项目。</div>`;
    }
    const unitHtml = svcHtml + sdkHtml;
    wrap.innerHTML = `
      <div style="display:flex;align-items:center;gap:12px;margin-bottom:12px">
        <img src="icons/${esc(sw.icon)}.svg" width="36" height="36" alt="">
        <div style="min-width:0"><div style="font-size:15px;font-weight:600">${esc(sw.name)}</div>
          <div class="muted fs12">${esc(sw.desc || '')}${sw.version ? ' · ' + esc(sw.version) : (sw.sdk_version ? ' · SDK ' + esc(sw.sdk_version) : '')}</div></div>
        <span class="flex1"></span>${status}
      </div>
      ${unitHtml}
      <div class="setting-actions">
        ${sw.id === 'nginx' && (sw.installed || sw.sdk_version) ? '<button class="btn" id="swm-nginxconf">配置</button>' : ''}
        ${hasSDK ? '<button class="btn" id="swm-proj">项目管理</button>' : ''}
        <button class="btn" id="swm-store">软件商店</button>
        <button class="btn btn-primary" id="swm-close">关闭</button>
      </div>`;
    wrap.querySelectorAll('[data-sact]').forEach(b => {
      b.onclick = async () => {
        b.disabled = true;
        try {
          await API.post(`/services/${encodeURIComponent(unit.name)}/action`, { action: b.dataset.sact });
          toast(`${b.dataset.sact} ${unit.name} 完成`);
        } catch (e) { toast(e.message, false); }
        b.disabled = false;
        const svcs = await API.get('/services').catch(() => []);
        this._services = svcs || [];
        running = this.softRunning(sw);
        const u2 = (svcs || []).find(s => s.name === unit.name);
        if (u2) unit = u2;
        this.renderSoftModal(wrap, sw, unit, running, sdkCtx);
        // 失效 15s 节流，让仪表盘卡片立即反映新状态
        this._softTs = 0;
        this.loadSoftwares();
      };
    });
    // 全局 nginx 服务控制（SDK nginx 的 80/443 守护进程）
    wrap.querySelectorAll('[data-nact]').forEach(b => {
      b.onclick = async () => {
        b.disabled = true;
        try {
          const d = await API.post('/softwares/nginx/service', { action: b.dataset.nact });
          if (sdkCtx) sdkCtx.nginx = d;
          toast('操作完成');
        } catch (e) { toast(e.message, false); }
        b.disabled = false;
        this.renderSoftModal(wrap, sw, unit, running, sdkCtx);
        this._softTs = 0;
        this.loadSoftwares();
      };
    });
    const nc = wrap.querySelector('#swm-nginxconf');
    if (nc) nc.onclick = async () => {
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
    };
    const pj = wrap.querySelector('#swm-proj');
    if (pj) pj.onclick = () => { closeModal(); navTo('projects'); };
    wrap.querySelector('#swm-store').onclick = () => { closeModal(); navTo('softwares'); };
    wrap.querySelector('#swm-close').onclick = closeModal;
  },

  manageSoftwares() {
    const installed = (this._softList || []).filter(s => s.installed || s.sdk_version);
    if (!installed.length) { toast('没有已安装的软件', false); return; }
    const cur = new Set(this.selectedSofts());
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="muted mb10">勾选要显示在仪表盘的已安装软件</div>
      <div style="max-height:340px;overflow:auto">
        ${installed.map(sw => `<label style="display:flex;align-items:center;gap:10px;padding:7px 4px;cursor:pointer">
          <input type="checkbox" data-sw="${esc(sw.id)}" ${cur.has(sw.id) ? 'checked' : ''}>
          <img src="icons/${esc(sw.icon)}.svg" width="20" height="20" alt="">
          <span class="flex1">${esc(sw.name)}</span>
          <span class="muted fs12">${esc(sw.version || '')}</span>
        </label>`).join('')}
      </div>
      <div class="setting-actions">
        <button class="btn" id="swm-cancel">取消</button>
        <button class="btn btn-primary" id="swm-ok">保存</button>
      </div>`;
    openModal('管理已安装软件', wrap, true);
    wrap.querySelector('#swm-cancel').onclick = closeModal;
    wrap.querySelector('#swm-ok').onclick = () => {
      const ids = [...wrap.querySelectorAll('input[data-sw]:checked')].map(i => i.dataset.sw);
      localStorage.setItem('dash.softwares', JSON.stringify(ids));
      closeModal();
      this.renderSoftwares();
      toast('已保存');
    };
  },

  async tick() {
    try {
      const s = await API.get('/system/stats');
      if (!document.getElementById('dash-overview')) return; // navigated away
      this._lastStats = s;

      const memPct = s.mem_total ? s.mem_used / s.mem_total * 100 : 0;
      // 阈值告警：CPU/内存/磁盘 >90% 提醒一次，回落复位
      const _dt = (s.disk || []).reduce((a, d) => a + (d.total || 0), 0);
      const _du = (s.disk || []).reduce((a, d) => a + (d.used || 0), 0);
      const diskPct = _dt ? _du / _dt * 100 : 0;
      const alerts = { cpu: s.cpu_percent > 90, mem: memPct > 90, disk: diskPct > 90 };
      this._alerts = this._alerts || {};
      Object.entries(alerts).forEach(([k, over]) => {
        const name = { cpu: 'CPU', mem: '内存', disk: '磁盘' }[k];
        if (over && !this._alerts[k]) { this._alerts[k] = true; toast(`${name}占用过高（${k === 'cpu' ? s.cpu_percent.toFixed(0) : k === 'mem' ? memPct.toFixed(0) : diskPct.toFixed(0)}%）`, false); }
        if (!over) this._alerts[k] = false;
      });
      const now = new Date();
      const label = `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}:${String(now.getSeconds()).padStart(2, '0')}`;

      this.histCPU.push(+s.cpu_percent.toFixed(2));
      this.histMem.push(+memPct.toFixed(2));
      this.histNet.push({ rx: Math.round(s.net_rx_sec), tx: Math.round(s.net_tx_sec) });
      this.labels.push(label);
      if (this.histCPU.length > this.MAX_POINTS) {
        this.histCPU.shift(); this.histMem.shift(); this.histNet.shift(); this.labels.shift();
      }

      if (this.charts.cpu) {
        this.optCPU.xAxis.data = this.labels;
        this.optCPU.series[0].data = this.histCPU;
        this.charts.cpu.setOption(this.optCPU);
      }
      if (this.charts.mem) {
        this.optMEM.xAxis.data = this.labels;
        this.optMEM.series[0].data = this.histMem;
        this.charts.mem.setOption(this.optMEM);
      }
      if (this.charts.net) {
        this.optNET.xAxis.data = this.labels;
        this.optNET.series[0].data = this.histNet.map(d => d.rx);
        this.optNET.series[1].data = this.histNet.map(d => d.tx);
        this.charts.net.setOption(this.optNET);
      }

      this.renderOverview(s);
      this.loadSoftwares();

      // refresh tooltip content while hovering
      if (this.tipType) this.refreshTip();
    } catch (e) { /* keep polling */ }
  },
};
