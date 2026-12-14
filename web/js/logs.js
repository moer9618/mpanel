// 日志中心：操作/数据库/HTTP/SSH 四类日志，支持搜索与分页。
function logLevelBadge(it) {
  const m = { info: ['普通', '#2563eb'], warn: ['警告', '#d97706'], danger: ['危险', '#dc2626'] }[it.level || 'info'] || ['普通', '#2563eb'];
  return `<span style="display:inline-block;padding:1px 8px;border-radius:10px;font-size:12px;background:${m[1]}1f;color:${m[1]};border:1px solid ${m[1]}55">${m[0]}</span>`;
}

const LogsPage = {
  tab: 'op',
  page: 1,
  size: 16,
  q: '',

  mount(el) {
    this.tab = 'op'; this.page = 1; this.q = '';
    el.innerHTML = `
      <div class="toolbar mb10">
        <div id="lg-tabs" style="display:flex;gap:6px;flex-wrap:wrap">
          <button class="btn btn-sm btn-primary" data-t="op">操作日志</button>
          <button class="btn btn-sm" data-t="db">数据库日志</button>

          <button class="btn btn-sm" data-t="ssh">SSH 日志</button>
        </div>
        <span class="spacer"></span>
        <input type="text" id="lg-q" placeholder="搜索…" spellcheck="false" style="width:220px">
        <button class="btn btn-sm btn-primary" id="lg-search">搜索</button>
        <button class="btn btn-sm" id="lg-refresh">刷新</button>
      </div>
      <div id="lg-stats" style="display:none;gap:10px;margin-bottom:10px;flex-wrap:wrap"></div>
      <div id="lg-table"></div>
      <div class="pager" id="lg-pager"></div>`;
    el.querySelectorAll('#lg-tabs button').forEach(b => b.onclick = () => {
      this.tab = b.dataset.t; this.page = 1;
      el.querySelectorAll('#lg-tabs button').forEach(x => x.classList.toggle('btn-primary', x === b));
      this.load();
    });
    el.querySelector('#lg-search').onclick = () => { this.q = el.querySelector('#lg-q').value.trim(); this.page = 1; this.load(); };
    el.querySelector('#lg-q').addEventListener('keydown', e => { if (e.key === 'Enter') { this.q = e.target.value.trim(); this.page = 1; this.load(); } });
    el.querySelector('#lg-refresh').onclick = () => this.load();
    this.load();
  },

  async load() {
    const box = document.getElementById('lg-table');
    const pager = document.getElementById('lg-pager');
    if (!box) return;
    box.innerHTML = '<div class="ldg" style="padding:20px">加载中…</div>';
    if (pager) pager.innerHTML = '';
    try {
      const d = await API.get(`/logs?type=${this.tab}&q=${encodeURIComponent(this.q)}&page=${this.page}&size=${this.size}`);
      const items = d.items || [];
      const total = d.total || 0;
      const stEl = document.getElementById('lg-stats');
      if (stEl) { stEl.style.display = 'none'; stEl.innerHTML = ''; }
      const pages = Math.max(1, Math.ceil(total / this.size));
      if (!items.length) {
        dataTable(box, { head: ['时间', '操作员', 'IP', '级别', '操作', '详情'], rows: [], empty: '暂无日志' });
      } else {
        dataTable(box, {
          head: ['时间', '操作员', 'IP', '级别', '操作', '详情'],
          rows: items.map(it => [
            `<span class="muted" style="white-space:nowrap">${esc(it.time || '-')}</span>`,
            esc(it.operator || '-'),
            `<span class="mono fs12">${esc(it.ip || '-')}</span>`,
            logLevelBadge(it),
            `<span class="mono" style="font-size:12px">${esc(it.kind || '-')}</span>`,
            `<span class="muted" style="font-size:12px">${esc(it.detail || it.message || it.sub || '-')}</span>`,
          ]),
          after: (el, tbody) => {
            // 仅被省略截断的单元格才显示 hover 全文；完整显示的不加 title
            tbody.querySelectorAll('td').forEach(td => {
              td.title = td.scrollWidth > td.clientWidth + 1 ? td.textContent.trim() : '';
            });
          },
        });
      }
      if (pager) renderPager(pager, { page: this.page, pages, total, onPage: (p) => { this.page = p; this.load(); } });
    } catch (e) {
      box.innerHTML = `<div class="muted" style="text-align:center;padding:20px">${esc(e.message)}</div>`;
    }
  },

  unmount() {},
};
