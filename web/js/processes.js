// Process management page.
const ProcessesPage = {
  timer: null,
  sortKey: 'cpu_percent',
  sortAsc: false,
  page: 1,
  pageSize: 15,

  mount(el) {
    el.innerHTML = `
      <div class="toolbar">
        <input type="text" id="p-filter" placeholder="过滤（PID / 名称 / 命令行）">
        <span class="muted" id="p-count"></span>
        <span class="spacer"></span>
        <button class="btn btn-sm" id="p-refresh">刷新</button>
      </div>
      <div id="p-table"></div>
      <div id="p-pager" style="display:flex;align-items:center;gap:10px;margin-top:10px;font-size:12.5px"></div>`;

    el.querySelector('#p-filter').addEventListener('input', () => { this.page = 1; this.render(); });
    el.querySelector('#p-refresh').onclick = () => this.load();

    this.load();
  },

  unmount() {
    if (this.timer) { clearInterval(this.timer); this.timer = null; }
  },

  async load() {
    try {
      this.procs = await API.get('/processes');
      this.render();
    } catch (e) { /* keep old data */ }
  },

  render() {
    const filter = (document.getElementById('p-filter') || {}).value || '';
    const f = filter.toLowerCase();
    let list = (this.procs || []).filter(p =>
      !f || String(p.pid).includes(f) || (p.name || '').toLowerCase().includes(f) ||
      (p.cmdline || '').toLowerCase().includes(f) || (p.user || '').toLowerCase().includes(f));

    const key = this.sortKey, asc = this.sortAsc;
    list = [...list].sort((a, b) => {
      const va = a[key], vb = b[key];
      const cmp = typeof va === 'string' ? va.localeCompare(vb) : (va || 0) - (vb || 0);
      return asc ? cmp : -cmp;
    });

    // 分页
    const pages = Math.max(1, Math.ceil(list.length / this.pageSize));
    if (this.page > pages) this.page = pages;
    if (this.page < 1) this.page = 1;
    const paged = list.slice((this.page - 1) * this.pageSize, this.page * this.pageSize);
    const pager = document.getElementById('p-pager');
    if (pager) {
      if (pages > 1) {
        renderPager(pager, { page: this.page, pages, total: list.length, onPage: (p) => { this.page = p; this.render(); } });
      } else {
        pager.innerHTML = `<span class="muted">共 ${list.length} 个进程</span>`;
      }
    }

    document.getElementById('p-count').textContent = `共 ${list.length} 个进程`;
    const tbl = document.getElementById('p-table');
    dataTable(tbl, {
      head: ['PID', '用户', '名称', 'CPU%', '内存%', 'RSS', '状态', '运行时长', '命令行', '操作'],
      rows: paged,
      rowFn: (p) => `
        <td class="mono">${p.pid}</td>
        <td>${esc(p.user)}</td>
        <td>${esc(p.name)}</td>
        <td>${p.cpu_percent.toFixed(1)}</td>
        <td>${p.mem_percent.toFixed(1)}</td>
        <td>${fmtBytes(p.mem_rss)}</td>
        <td>${this.statusPill(p.status)}</td>
        <td>${fmtDuration(p.uptime_sec)}</td>
        <td class="cmdline mono" title="${esc(p.cmdline)}">${esc(p.cmdline)}</td>
        <td><div class="file-actions">
          <button class="btn btn-sm btn-warn" data-sig="${p.pid}" data-s="TERM">${I18N.t('sig.term')}</button>
          <button class="btn btn-sm btn-danger" data-sig="${p.pid}" data-s="KILL">${I18N.t('sig.kill')}</button>
          <button class="btn btn-sm ${this.isStopped(p.status) ? 'btn-primary' : ''}" data-sig="${p.pid}" data-s="${this.isStopped(p.status) ? 'CONT' : 'STOP'}">${this.isStopped(p.status) ? I18N.t('sig.cont') : I18N.t('sig.stop')}</button>
        </div></td>`,
      empty: '暂无进程',
      after: (el, tbody) => {
        // dataTable 会把 head 项再包一层 <th>，排序键在此按列索引绑定
        const keys = ['pid', 'user', 'name', 'cpu_percent', 'mem_percent', 'mem_rss', 'status', 'uptime_sec'];
        el.querySelectorAll('.tbl thead th').forEach((th, i) => {
          if (i >= keys.length) return;
          th.style.cursor = 'pointer';
          th.onclick = () => {
            const k = keys[i];
            if (this.sortKey === k) this.sortAsc = !this.sortAsc;
            else { this.sortKey = k; this.sortAsc = k === 'name' || k === 'user' || k === 'status'; }
            this.render();
          };
        });
        tbody.querySelectorAll('[data-sig]').forEach(b => {
          b.onclick = () => this.signal(b.dataset.sig, b.dataset.s);
        });
      },
    });
  },

  // 后端 status 为 gopsutil 字符串（running/sleeping/stopped/zombie…），
  // 可能是逗号拼接的多状态，按包含 "stop" 判断暂停态
  isStopped(st) {
    return /stop/i.test(st || '');
  },

  statusPill(st) {
    const s = (st || '').toLowerCase();
    const map = [
      [/zombie/, '僵尸', 'bad'],
      [/dead|exit/, '已退出', 'muted'],
      [/stop/, '已停止', 'warn'],
      [/run/, '运行', 'ok'],
      [/sleep|idle/, '睡眠', 'info'],
      [/unknow/, '未知', 'muted'],
      [/^d|disk/, '不可中断', 'warn'],
    ];
    for (const [re, label, cls] of map) {
      if (re.test(s)) return `<span class="pill ${cls}">${label}</span>`;
    }
    return `<span class="pill muted">${esc(st || '?')}</span>`;
  },

  signal(pid, sig) {
    const danger = sig === 'KILL' || sig === 'STOP';
    confirmDialog('发送信号', `向进程 ${pid} 发送信号 ${sig}？`, async () => {
      try {
        await API.post(`/processes/${pid}/kill`, { signal: sig });
        toast(`已发送 ${sig} 到 ${pid}`);
        this.load();
      } catch (e) { toast(e.message, false); }
    }, danger);
  },
};
