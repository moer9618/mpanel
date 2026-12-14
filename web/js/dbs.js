// Database management page: engine cards + MySQL/Redis panels.
const DBsPage = {
  timer: null,
  engines: [],
  openId: null, // which engine detail is open
  _creds: null,
  async loadCreds() {
    if (this._creds) return this._creds;
    try {
      const d = await API.get('/dbs/creds');
      this._creds = (d && d.creds) || {};
    } catch { this._creds = {}; }
    return this._creds;
  },
  async saveCreds(k, v) {
    if (!this._creds) this._creds = await this.loadCreds();
    this._creds[k] = v;
    try { await API.put('/dbs/creds', { creds: this._creds }); } catch {}
  },

  mount(el) {
    el.innerHTML = `
      <div class="soft-grid" id="db-engines" style="margin-bottom:16px"></div>
      <div id="db-detail"></div>`;
    this._engSig = null; // DOM 重建后强制重新渲染
    this.openId = null; this._detailId = null; this._myDb = ''; // 进入页面时还原到列表，关闭已打开的详情
    this.load();
    this._tick = 0;
    this.timer = setInterval(() => { this._tick++; this.load(this._tick % 3 !== 0); }, 5000);
  },

  unmount() {
    if (this.timer) { clearInterval(this.timer); this.timer = null; }
  },

  async load(light) {
    try {
      // light=true 时跳过 /softwares 全量拉取（安装任务轮询降频用）
      const [d, sw] = await Promise.all([
        API.get('/dbs'),
        light ? Promise.resolve(null) : API.get('/softwares').catch(() => null),
      ]);
      this.engines = d.engines || [];
      const prevTasks = this._tasks || {};
      if (sw) {
        this._tasks = {};
        ((sw && sw.softwares) || []).forEach(s => { if (s.task) this._tasks[s.id] = s.task.status; });
      }
      // 安装完成后自动进入该数据库的管理界面
      for (const e of this.engines) {
        if (e.installed && prevTasks[e.soft_id] === 'running' && this._tasks[e.soft_id] !== 'running') {
          this.openId = e.id;
        }
      }
      this.renderEngines();
      if (this.openId) this.renderDetail();
    } catch (e) {
      const g = document.getElementById('db-engines');
      if (g) g.innerHTML = `<div class="muted" style="padding:20px">${esc(e.message)}</div>`;
    }
  },

  renderEngines() {
    const g = document.getElementById('db-engines');
    if (!g) return;
    // 数据未变化时跳过 DOM 重建，避免轮询抖动
    const sig = JSON.stringify([this.engines, this._tasks]);
    if (sig === this._engSig) return;
    this._engSig = sig;
    g.innerHTML = this.engines.map(e => {
      const tstatus = this._tasks && this._tasks[e.soft_id];
      const installing = !e.installed && tstatus === 'running';
      const failed = !e.installed && tstatus === 'error';
      const status = !e.installed
        ? installing
          ? `<span class="pill warn">安装中</span>`
          : failed
            ? `<span class="pill bad">安装失败</span>`
            : `<span class="pill muted">未安装</span>`
        : e.running
          ? `<span class="pill ok">运行中</span>`
          : `<span class="pill warn">已停止</span>`;
      let btns = '';
      if (!e.installed) {
        btns = installing
          ? `<button class="btn btn-sm btn-primary" disabled>安装中…</button>`
          : `<button class="btn btn-sm btn-primary" data-install="${e.soft_id}">安装</button>`;
      } else {
        btns = e.running
          ? `<button class="btn btn-sm" data-svc="${e.id}:stop">停止</button>
             <button class="btn btn-sm" data-svc="${e.id}:restart">重启</button>
             <button class="btn btn-sm btn-primary" data-open="${e.id}">管理</button>`
          : `<button class="btn btn-sm btn-primary" data-svc="${e.id}:start">启动</button>
             <button class="btn btn-sm" data-open="${e.id}">管理</button>`;
      }
      return `<div class="card soft-card" style="flex-direction:column;align-items:stretch;text-align:left">
        <div style="display:flex;align-items:center;gap:12px">
          <div class="soft-icon" style="margin:0"><img src="icons/${e.icon}.svg" width="30" height="30" alt=""></div>
          <div style="flex:1;min-width:0">
            <div class="soft-name" style="font-size:15px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis">${esc(e.name)}</div>
            <div class="muted" style="font-size:11.5px">${I18N.t('db.port')} ${e.port}</div>
          </div>
          ${status}
        </div>
        <div class="soft-desc muted" style="margin:10px 0">${esc(e.desc)}</div>
        <div class="soft-actions" style="justify-content:flex-start">${btns}</div>
      </div>`;
    }).join('');

    g.querySelectorAll('[data-install]').forEach(b => {
      b.onclick = () => this.install(b.dataset.install);
    });
    g.querySelectorAll('[data-svc]').forEach(b => {
      b.onclick = () => {
        const [id, act] = b.dataset.svc.split(':');
        this.service(id, act);
      };
    });
    g.querySelectorAll('[data-open]').forEach(b => {
      b.onclick = () => {
        this.openId = this.openId === b.dataset.open ? null : b.dataset.open;
        this.renderDetail();
      };
    });
  },

  async install(softId) {
    let version = '';
    try {
      const d = await API.get(`/softwares/${softId}/versions`);
      const vers = d.versions || [];
      if (vers.length > 1) {
        const picked = await pickVersion(vers); // '' = 最新，null = 取消
        if (picked === null) return;
        version = picked;
      }
    } catch (e) { /* 版本查询失败则不锁定 */ }
    confirmDialog('安装数据库', `确定安装该数据库${version ? `（版本 ${esc(version)}）` : ''}？安装过程可能需要几分钟，日志实时显示在下方窗口。`, async () => {
      try {
        await API.post(`/softwares/${softId}/action`, { action: 'install', version });
        toast('安装已开始');
        this.showInstallLog(softId);
        this.load();
      } catch (e) {
        toast(e.message, false);
      }
    }, false);
  },

  // 安装实时日志弹窗：轮询 /softwares/{id}/log 直到任务结束
  showInstallLog(softId) {
    const wrap = document.createElement('div');
    wrap.innerHTML = `<pre class="exec-out" style="max-height:420px;overflow:auto;white-space:pre-wrap;font-size:12px;margin:0">等待输出…</pre>`;
    openModal('安装日志', wrap, true);
    const pre = wrap.querySelector('pre');
    const timer = setInterval(async () => {
      if (!document.body.contains(wrap)) { clearInterval(timer); return; }
      try {
        const d = await API.get(`/softwares/${softId}/log`);
        const out = (d && d.output) || '';
        const status = d && d.status;
        const tail = status === 'done' ? '\n\n' + I18N.t('log.done') + '\n'
          : status === 'error' ? '\n\n' + I18N.t('log.err') + '\n' : '';
        pre.textContent = (out || I18N.t('log.waiting')) + tail;
        pre.scrollTop = pre.scrollHeight;
        if (status && status !== 'running' && status !== 'idle') {
          clearInterval(timer);
          this.load();
        }
      } catch (e) { /* 轮询失败忽略 */ }
    }, 1500);
  },

  async service(id, action) {
    try {
      const d = await API.post(`/dbs/${id}/service`, { action });
      toast(`操作完成: ${d.unit || ''}`);
      this.load();
    } catch (e) {
      toast(e.message, false);
    }
  },

  // ---------- detail panels ----------

  renderDetail() {
    const el = document.getElementById('db-detail');
    if (!el) return;
    if (!this.openId) { el.innerHTML = ''; this._detailId = null; return; }
    const e = this.engines.find(x => x.id === this.openId);
    if (!e) { el.innerHTML = ''; this._detailId = null; return; }
    // 同一 engine 已挂载则跳过重建，保留表单状态（Redis 库选择等）
    if (this._detailId === e.id && el.querySelector('#db-panel')) return;
    this._detailId = e.id;
    el.innerHTML = `<div class="card card-flush">
      <div style="display:flex;align-items:center;justify-content:space-between;padding:14px 20px;border-bottom:1px solid var(--border)">
        <b>${esc(e.name)} 管理</b>
        <button class="modal-close" id="db-close"><img src="icons/x.svg" width="16" height="16" alt=""></button>
      </div>
      <div id="db-panel" style="padding:16px 20px"></div>
    </div>`;
    el.querySelector('#db-close').onclick = () => { this.openId = null; this.renderDetail(); };
    if (e.id === 'mysql' || e.id === 'mariadb') this.mountMySQL(el.querySelector('#db-panel'));
    if (e.id === 'redis') this.mountRedis(el.querySelector('#db-panel'));
  },

  // ---------- MySQL ----------

  async mountMySQL(el) {
    const saved = ((await this.loadCreds()).mysql) || {};
    el.innerHTML = `
      <div class="db-conn">
        <input type="text" id="my-user" class="set-input" style="width:140px" placeholder="用户" value="${esc(saved.user || 'root')}">
        <input type="password" id="my-pass" class="set-input" style="width:180px" placeholder="密码（可空，root 走 socket）" value="${esc(saved.pass || '')}">
        <button class="btn btn-sm btn-primary" id="my-connect">连接</button>
      </div>
      <div id="my-toolbar" style="display:flex;gap:8px;margin-top:12px;flex-wrap:wrap;align-items:center">
        <button class="btn btn-sm" id="mt-home">数据库列表</button>
        <button class="btn btn-sm btn-primary" id="mt-newdb">新建数据库</button>
        <button class="btn btn-sm" id="mt-sql">SQL 查询</button>
        <button class="btn btn-sm" id="mt-users">用户管理</button>
        <button class="btn btn-sm" id="mt-import">导入</button>
        <span class="flex1"></span>
        <input id="mt-search" class="set-input" style="width:180px;height:30px;font-size:12.5px" placeholder="搜索数据库名…">
        <button class="btn btn-sm" id="mt-refresh"><img class="ibtn" src="icons/refresh.svg" width="13" height="13" alt=""></button>
      </div>
      <div id="my-main" style="margin-top:14px"></div>`;
    const creds = () => ({
      user: el.querySelector('#my-user').value.trim() || 'root',
      pass: el.querySelector('#my-pass').value,
    });
    const main = () => el.querySelector('#my-main');
    el.querySelector('#my-connect').onclick = async () => {
      const c = creds();
      this.saveCreds('mysql', { user: c.user, pass: c.pass });
      this.myDbTable(el, c);
    };
    // 工具栏（绑定一次，main 内容区动态切换）
    el.querySelector('#mt-home').onclick = () => this.myDbTable(el, creds());
    el.querySelector('#mt-newdb').onclick = () => this.myNewDB(main(), creds());
    el.querySelector('#mt-sql').onclick = () => this.mySQL(main(), creds(), 'SHOW DATABASES');
    el.querySelector('#mt-users').onclick = () => this.myUsers(creds());
    el.querySelector('#mt-import').onclick = () => this.myImport(main(), creds());
    el.querySelector('#mt-refresh').onclick = () => this.myDbTable(el, creds());
    el.querySelector('#mt-search').oninput = (e) => {
      this._myDbFilter = e.target.value.trim().toLowerCase();
      this.myRenderDbTable(el, creds());
    };
    // auto-connect on open
    this.myDbTable(el, creds());
  },

  // 宝塔风格：数据库列表（名称/字符集/容量/表数/操作）
  async myDbTable(el, creds) {
    const main = el.querySelector('#my-main');
    if (!main) return;
    main.innerHTML = `<div class="card" style="padding:30px;text-align:center" class="muted">加载数据库…</div>`;
    try {
      const sys = ['information_schema', 'performance_schema', 'mysql', 'sys'];
      const [d, sz] = await Promise.all([
        API.post('/dbs/mysql/query', { ...creds, sql: 'SHOW DATABASES' }),
        API.post('/dbs/mysql/query', { ...creds, sql: 'SELECT table_schema s, COUNT(*) tc, COALESCE(ROUND(SUM(data_length+index_length)/1048576,2),0) mb, MAX(table_collation) coll FROM information_schema.TABLES GROUP BY table_schema' }).catch(() => ({ rows: [] })),
      ]);
      this._myDbRows = (d.rows || []).map(r => String(r[0])).filter(x => x && !sys.includes(x));
      this._myDbInfo = {};
      (sz.rows || []).forEach(r => {
        this._myDbInfo[String(r[0])] = { tc: +r[1] || 0, mb: +r[2] || 0, coll: String(r[3] || '') };
      });
      this.myRenderDbTable(el, creds);
    } catch (e) {
      main.innerHTML = `<div class="error-text" style="padding:10px">${esc(e.message)}</div>`;
    }
  },

  myRenderDbTable(el, creds) {
    const main = el.querySelector('#my-main');
    if (!main || !this._myDbRows) return;
    const kw = this._myDbFilter || '';
    const rows = this._myDbRows.filter(db => !kw || db.toLowerCase().includes(kw));
    const fmtSize = mb => mb >= 1024 ? (mb / 1024).toFixed(1) + ' GB' : mb + ' MB';
    dataTable(main, {
      head: ['数据库名', '字符集', '容量', '表数', '操作'],
      rows,
      rowFn: (db) => {
        const info = this._myDbInfo[db] || {};
        const cs = (info.coll || '').split('_')[0] || '-';
        return `
          <td><a href="#" class="link-btn mono" data-mgmt="${esc(db)}" style="font-size:12.5px">${esc(db)}</a></td>
          <td class="muted fs12">${esc(cs)}</td>
          <td class="mono fs12">${info.mb !== undefined ? fmtSize(info.mb) : '-'}</td>
          <td class="muted fs12">${info.tc ?? '-'}</td>
          <td style="white-space:nowrap">
            <button class="btn btn-sm" data-mgmt="${esc(db)}">管理</button>
            <button class="btn btn-sm" data-bak="${esc(db)}">备份</button>
            <button class="btn btn-sm btn-danger" data-deldb="${esc(db)}">删除</button>
          </td>`;
      },
      empty: kw ? '没有匹配的数据库' : '暂无数据库',
      after: (tblEl, tbody) => {
        tblEl.querySelectorAll('[data-mgmt]').forEach(b => {
          b.onclick = (ev) => { ev.preventDefault(); this.myShowTables(el, creds, b.dataset.mgmt); };
        });
        tblEl.querySelectorAll('[data-bak]').forEach(b => {
          b.onclick = () => this.myExportDb(creds, b.dataset.bak);
        });
        tblEl.querySelectorAll('[data-deldb]').forEach(b => {
          b.onclick = async () => {
            const db = b.dataset.deldb;
            if (!await confirmDialog('删除数据库', `确定删除数据库 ${db}？该操作不可恢复！`, true)) return;
            try {
              await API.post('/dbs/mysql/query', { ...creds, sql: `DROP DATABASE \`${db}\`` });
              toast('已删除 ' + db);
              this.myDbTable(el, creds);
            } catch (e) { toast(e.message, false); }
          };
        });
      },
    });
  },

  // 右侧：当前库的表卡片网格；点击表进入数据浏览
  async myShowTables(el, creds, db) {
    const main = el.querySelector('#my-main');
    if (!main) return;
    main.innerHTML = `<div class="card card-flush"><div class="card-b muted" style="padding:20px">加载表…</div></div>`;
    try {
      const d = await API.post('/dbs/mysql/query', { ...creds, sql: `SHOW TABLES FROM \`${db}\`` });
      const tbs = (d.rows || []).map(r => String(r[0])).filter(Boolean);
      main.innerHTML = `<div class="card card-flush">
        <div class="card-h">
          <span class="card-t">${esc(db)}</span><span class="card-sub">${tbs.length} 张表</span><span class="flex1"></span>
          <button class="btn btn-sm" id="my-tb-back">← 返回</button>
          <button class="btn btn-sm" id="my-sql-open">SQL 查询</button>
          <button class="btn btn-sm" id="my-tb-refresh">刷新</button>
        </div>
        <div id="my-view" style="padding:16px">
          <div style="display:grid;grid-template-columns:repeat(auto-fill,minmax(170px,1fr));gap:10px">
            ${tbs.map(t => `<div class="my-tb-card" data-mtb="${esc(t)}" style="border:1px solid var(--border);border-radius:10px;padding:12px 14px;cursor:pointer;background:var(--bg2)"><div class="mono" style="font-size:12.5px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(t)}">${esc(t)}</div></div>`).join('') || '<div class="muted" style="grid-column:1/-1;text-align:center;padding:20px">暂无表</div>'}
          </div>
        </div>
      </div>`;
      const view = main.querySelector('#my-view');
      main.querySelector('#my-tb-back').onclick = () => this.myDbTable(el, creds);
      main.querySelector('#my-tb-refresh').onclick = () => this.myShowTables(el, creds, db);
      main.querySelector('#my-sql-open').onclick = () => this.mySQL(view, creds, `SHOW TABLES FROM \`${db}\``);
      view.querySelectorAll('[data-mtb]').forEach(b => {
        b.onclick = () => this.myBrowseTable(view, creds, db, b.dataset.mtb, 0);
      });
    } catch (e) {
      main.innerHTML = `<div class="error-text" style="padding:10px">${esc(e.message)}</div>`;
    }
  },

  async mySQL(container, creds, sql, pager) {
    container.innerHTML = `<div class="muted" style="padding:16px">执行中…</div>`;
    try {
      const d = await API.post('/dbs/mysql/query', { ...creds, sql });
      this.renderMySQLResult(container, creds, sql, d, pager);
    } catch (e) {
      container.innerHTML = `<div class="error-text" style="padding:10px">${esc(e.message)}</div>`;
    }
  },

  renderMySQLResult(container, creds, sql, d, pager) {
    const cols = d.columns || [];
    const rows = d.rows || [];
    let html = `
      <div class="db-sqlbar">
        <textarea id="my-sql" class="set-input" style="width:100%;height:70px;font-family:Consolas,monospace;font-size:12.5px" placeholder="输入 SQL，回车 Ctrl+Enter 执行">${esc(sql)}</textarea>
        <button class="btn btn-sm btn-primary mt8" id="my-run">执行 SQL</button>
      </div>
      <div class="muted" style="margin:10px 0;font-size:12px">${rows.length} 行${rows.length >= 5000 ? '（已截断）' : ''}</div>
      <div class="table-wrap" id="my-result" style="max-height:420px;overflow:auto"></div>`;
    container.innerHTML = html;
    const resEl = container.querySelector('#my-result');
    const renderSqlRows = (slice) => `<table>
        <thead><tr>${cols.map(c => `<th>${esc(c)}</th>`).join('')}</tr></thead>
        <tbody>${slice.map(r => {
          const cells = r.slice(0, cols.length);
          while (cells.length < cols.length) cells.push('');
          return `<tr>${cells.map(cell => `<td title="${esc(cell)}">${esc(cell)}</td>`).join('')}</tr>`;
        }).join('')}</tbody></table>`;
    if (rows.length > 50) {
      dataPager(resEl, rows, renderSqlRows, 50);
    } else {
      resEl.innerHTML = renderSqlRows(rows);
    }
    container.querySelector('#my-run').onclick = () => {
      const s = container.querySelector('#my-sql').value.trim();
      if (s) this.mySQL(container, creds, s);
    };
    container.querySelector('#my-sql').addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        container.querySelector('#my-run').click();
      }
    });
    if (cols[0] && /database|schema/i.test(cols[0])) this._myDb = '';
    // make first column clickable for navigation (databases/tables)
    container.querySelectorAll('tbody tr').forEach((tr, i) => {
      const first = tr.cells[0];
      if (!first) return;
      const name = rows[i] && rows[i][0];
      if (!name) return;
      const lname = String(name).toLowerCase();
      if (cols[0] && /database|schema/i.test(cols[0])) {
        first.innerHTML = `<a href="#" class="link-btn" data-db="${esc(name)}">${esc(name)}</a>`;
        first.querySelector('a').onclick = (ev) => {
          ev.preventDefault();
          this._myDb = String(name);
          this.mySQL(container, creds, `SHOW TABLES FROM \`${name}\``);
        };
      } else if (/tables/i.test(cols[0] || '')) {
        first.innerHTML = `<a href="#" class="link-btn" data-tb="${esc(name)}">${esc(name)}</a>`;
        first.querySelector('a').onclick = (ev) => {
          ev.preventDefault();
          const db = this._myDb || '';
          this.myBrowseTable(container, creds, db, String(name), 0);
        };
      }
    });
    if (!(cols[0] && /database|schema/i.test(cols[0]))) {
      // browsing tables or query results: keep _myDb from the database click
    }
    if (pager) {
      const bar = document.createElement('div');
      bar.style.cssText = 'display:flex;align-items:center;gap:10px;margin-top:10px;justify-content:flex-end';
      container.appendChild(bar);
      const total = pager.total || 0;
      const pages = Math.max(1, Math.ceil(total / pager.size));
      renderPager(bar, {
        page: pager.page + 1, pages, total,
        onPage: (p) => this.myBrowseTable(container, creds, pager.db, pager.table, p - 1, pager.size),
      });
    }
  },

  // 分页浏览表数据（先 COUNT 拿总数，支持页码跳转）
  async myBrowseTable(container, creds, db, table, page, size = 50) {
    let total = 0;
    try {
      const c = await API.post('/dbs/mysql/query', {
        ...creds, sql: `SELECT COUNT(*) FROM \`${db}\`.\`${table}\``,
      });
      total = parseInt((c.rows && c.rows[0] && c.rows[0][0]) || 0, 10) || 0;
    } catch (e) { /* 总数获取失败时仍可翻页 */ }
    this.mySQL(container, creds,
      `SELECT * FROM \`${db}\`.\`${table}\` LIMIT ${size} OFFSET ${page * size}`,
      { db, table, page, size, total });
  },

  // ---------- MySQL 用户 / 库 / 导入导出 ----------

  async myUsers(creds) {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div id="mu-list" class="ldg" style="padding:10px 0">加载中…</div>
      <div style="border-top:1px solid var(--border);margin-top:12px;padding-top:12px">
        <div class="muted" style="font-size:12.5px;margin-bottom:8px">添加用户</div>
        <div style="display:grid;grid-template-columns:1fr 1fr;gap:8px">
          <input id="mu-name" class="set-input" placeholder="用户名">
          <input id="mu-pass" class="set-input" type="password" placeholder="密码">
          <select id="mu-host" class="set-input"><option value="%">任意主机 %</option><option value="localhost">仅本机 localhost</option><option value="127.0.0.1">127.0.0.1</option></select>
          <select id="mu-db" class="set-input"><option value="*">授权所有数据库</option></select>
        </div>
        <div class="setting-actions mt10">
          <button class="btn btn-primary btn-sm" id="mu-add">创建用户</button>
        </div>
      </div>`;
    openModal('数据库用户', wrap, true);
    // 填充数据库下拉
    try {
      const d = await API.post('/dbs/mysql/query', { ...creds, sql: "SHOW DATABASES" });
      const sel = wrap.querySelector('#mu-db');
      (d.rows || []).forEach(r => {
        const name = r[0];
        if (!['information_schema','performance_schema','mysql','sys'].includes(name)) {
          sel.insertAdjacentHTML('beforeend', `<option value="${esc(name)}">授权 ${esc(name)}</option>`);
        }
      });
    } catch (e) { /* ignore */ }

    const refresh = async () => {
      const list = wrap.querySelector('#mu-list');
      try {
        const d = await API.post('/dbs/mysql/query', { ...creds, sql: 'SELECT user,host,plugin FROM mysql.user ORDER BY user,host' });
        const rows = d.rows || [];
        const renderUsers = (slice) => `<div class="table-wrap" style="max-height:300px;overflow:auto"><table><thead><tr><th>用户</th><th>主机</th><th>认证</th><th></th></tr></thead><tbody>` +
          slice.map(r => `<tr><td class="mono">${esc(r[0])}</td><td class="mono">${esc(r[1])}</td><td class="muted">${esc(r[2]||'')}</td>
            <td><button class="btn btn-sm btn-danger" data-del="${esc(r[0])}|${esc(r[1])}">删除</button></td></tr>`).join('') + '</tbody></table></div>';
        list.innerHTML = '';
        if (rows.length > 20) {
          dataPager(list, rows, renderUsers, 20);
        } else {
          list.innerHTML = rows.length ? renderUsers(rows) : '<div class="muted">无用户</div>';
        }
        list.querySelectorAll('[data-del]').forEach(b => {
          b.onclick = async () => {
            const [u, h] = b.dataset.del.split('|');
            if (!confirm(`确定删除用户 ${u}@${h}？`)) return;
            try {
              await API.post('/dbs/mysql/query', { ...creds, sql: `DROP USER '${u}'@'${h}'` });
              toast('已删除'); refresh();
            } catch (e) { toast(e.message, false); }
          };
        });
      } catch (e) { list.innerHTML = `<div class="error-text">${esc(e.message)}</div>`; }
    };
    refresh();

    wrap.querySelector('#mu-add').onclick = async () => {
      const u = wrap.querySelector('#mu-name').value.trim();
      const p = wrap.querySelector('#mu-pass').value;
      const h = wrap.querySelector('#mu-host').value;
      const db = wrap.querySelector('#mu-db').value;
      if (!u || !p) { toast('用户名和密码必填', false); return; }
      const escId = s => s.replace(/'/g, "''");
      const grantDb = db === '*' ? '*.*' : '`' + db + '`.*';
      const sql = `CREATE USER IF NOT EXISTS '${escId(u)}'@'${escId(h)}' IDENTIFIED BY '${escId(p)}';\nGRANT ALL PRIVILEGES ON ${grantDb} TO '${escId(u)}'@'${escId(h)}';\nFLUSH PRIVILEGES;`;
      try {
        await API.post('/dbs/mysql/query', { ...creds, sql });
        toast('用户已创建'); refresh();
      } catch (e) { toast(e.message, false); }
    };
  },

  myNewDB(container, creds) {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="setting-item"><div class="setting-text"><div class="setting-name">数据库名</div></div>
        <div class="setting-segment"><input id="ndb-name" class="set-input w100" placeholder="例如 myapp"></div></div>
      <div class="setting-actions">
        <button class="btn" id="ndb-cancel">取消</button>
        <button class="btn btn-primary" id="ndb-ok">创建</button>
      </div>`;
    openModal('新建数据库', wrap, true);
    wrap.querySelector('#ndb-cancel').onclick = closeModal;
    wrap.querySelector('#ndb-ok').onclick = async () => {
      const name = wrap.querySelector('#ndb-name').value.trim();
      if (!/^[A-Za-z0-9_$]+$/.test(name)) { toast('数据库名只能包含字母数字 _ $', false); return; }
      closeModal();
      this.mySQL(container, creds, `CREATE DATABASE \`${name}\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci`);
    };
  },

  myImport(container, creds) {
    const inp = document.createElement('input');
    inp.type = 'file';
    inp.accept = '.sql,.txt';
    inp.onchange = async () => {
      const f = inp.files[0];
      if (!f) return;
      if (f.size > 30 * 1024 * 1024) { toast('文件超过 30MB，请用命令行导入', false); return; }
      try {
        const sql = await f.text();
        toast('正在导入…');
        await API.post('/dbs/mysql/import', { ...creds, sql });
        toast('导入完成');
        this.mySQL(container, creds, 'SHOW TABLES');
      } catch (e) { toast(e.message, false); }
    };
    inp.click();
  },

  async myExport(creds) {
    let db = this._myDb;
    if (!db) {
      // 未进入具体库时让用户输入库名
      const wrap = document.createElement('div');
      wrap.innerHTML = `
        <div class="setting-item"><div class="setting-text"><div class="setting-name">导出数据库</div></div>
          <div class="setting-segment"><input id="exp-db" class="set-input w100" placeholder="数据库名"></div></div>
        <div class="setting-actions"><button class="btn" id="exp-cancel">取消</button><button class="btn btn-primary" id="exp-ok">导出</button></div>`;
      openModal('导出数据库', wrap, true);
      const name = await new Promise(res => {
        wrap.querySelector('#exp-cancel').onclick = () => { closeModal(); res(null); };
        wrap.querySelector('#exp-ok').onclick = () => {
          const v = wrap.querySelector('#exp-db').value.trim();
          closeModal(); res(v || null);
        };
      });
      if (!name) return;
      db = name;
    }
    this.myExportDb(creds, db);
  },

  // 导出指定数据库为 .sql 文件下载
  async myExportDb(creds, db) {
    try {
      toast('正在导出…');
      const d = await API.post('/dbs/mysql/export', { ...creds, db });
      const blob = new Blob([d.sql], { type: 'application/sql' });
      const a = document.createElement('a');
      a.href = URL.createObjectURL(blob);
      a.download = db + '.sql';
      a.click();
      URL.revokeObjectURL(a.href);
      toast('导出完成');
    } catch (e) { toast(e.message, false); }
  },

  // ---------- Redis ----------

  async mountRedis(el) {
    el.innerHTML = `
      <div class="db-conn">
        <select id="rd-db" class="set-input" style="width:90px">${Array.from({length:16},(_,i)=>`<option value="${i}">${i}号库</option>`).join('')}</select>
        <span class="toolbar-sep"></span>
        <input type="text" id="rd-pattern" class="set-input" style="width:200px" placeholder="搜索键名，* 匹配全部">
        <button class="btn btn-sm" id="rd-scan">扫描键</button>
        <button class="btn btn-sm" id="rd-newkey">新建键</button>
        <button class="btn btn-sm btn-danger" id="rd-flush">清空当前库</button>
        <button class="btn btn-sm" id="rd-refresh"><img class="ibtn" src="icons/refresh.svg" width="14" height="14" alt=""></button>
        <button class="btn btn-sm" id="rd-config">配置</button>
      </div>
      <div id="rd-info" class="muted" style="margin-top:8px;font-size:12px"></div>
      <div id="rd-body" class="mt10"></div>`;

    // 连接配置（服务端持久化）
    const saved = Object.assign({ addr: '127.0.0.1', port: '6379', db: 0 }, ((await this.loadCreds()).redis) || {});
    if (saved.db !== undefined) el.querySelector('#rd-db').value = saved.db;
    const conn = () => ({
      addr: (saved.addr || '127.0.0.1') + ':' + (saved.port || 6379),
      pass: (saved.pass || '').trim(),
      db: parseInt(el.querySelector('#rd-db').value, 10) || 0,
    });
    const op = async (name, args) => {
      const d = await API.post('/dbs/redis', { op: name, ...conn(), args: args || {} });
      return d.result;
    };
    this._rdOp = op;

    el.querySelector('#rd-db').onchange = () => this.rdScan(el);
    el.querySelector('#rd-scan').onclick = () => this.rdScan(el);
    el.querySelector('#rd-refresh').onclick = () => this.rdScan(el);
    el.querySelector('#rd-config').onclick = () => {
      const [defHost, defPort] = (saved.addr || '127.0.0.1:6379').split(':');
      formModal('Redis 连接配置', [
        { key: 'host', label: '地址', value: defHost === '127.0.0.1' ? '' : defHost, placeholder: '127.0.0.1', width: 200 },
        { key: 'port', label: '端口', value: defPort || '6379', type: 'number', width: 120 },
        { key: 'pass', label: '密码', desc: '留空表示无密码', type: 'password', value: saved.pass || '', width: 200 },
        { key: 'db', label: '默认库', desc: '0-15', type: 'number', value: saved.db || 0, width: 120 },
      ], (v) => {
        Object.assign(saved, {
          addr: (v.host || '127.0.0.1'),
          port: parseInt(v.port, 10) || 6379,
          pass: v.pass, db: parseInt(v.db, 10) || 0,
        });
        this.saveCreds('redis', { user: '', pass: saved.pass, addr: saved.addr, port: saved.port, db: saved.db });
        el.querySelector('#rd-db').value = saved.db;
        toast('配置已保存');
        this.rdScan(el);
      });
    };
    el.querySelector('#rd-newkey').onclick = () => this.rdNewKey(el);
    el.querySelector('#rd-flush').onclick = async () => {
      confirmDialog('清空数据库', `确定清空 ${conn().db} 号库的所有键？此操作不可恢复。`, async () => {
        try {
          await op('flushdb');
          toast('已清空');
          this.rdScan(el);
        } catch (e) { toast(e.message, false); }
      }, true);
    };
    this.rdScan(el);
  },

  async rdScan(el) {
    const body = el.querySelector('#rd-body');
    const pattern = el.querySelector('#rd-pattern').value || '*';
    this._rdPage = 0;
    body.innerHTML = `<div class="muted" style="padding:12px">扫描中…</div>`;
    try {
      const d = await this._rdOp('scan', { pattern });
      let raw = (d && d.keys) || [];
      if (typeof raw === 'string') { try { raw = JSON.parse(raw); } catch (e) { raw = []; } }
      this._rdKeys = (Array.isArray(raw) ? raw : [])
        .map(k => typeof k === 'string' ? { key: k, type: 'string', ttl: -1 } : k)
        .filter(k => k && k.key !== undefined);
      this._rdEl = el;
      if (!this._rdKeys.length) {
        body.innerHTML = `<div class="empty-tip">没有匹配的键</div>`;
        return;
      }
      this.rdRenderPage();
    } catch (e) {
      body.innerHTML = `<div class="error-text" style="padding:12px">${esc(e.message)}</div>`;
    }
  },

  // 三列表格：键 | 值 | 操作，每页 20 条
  rdRenderPage() {
    const el = this._rdEl;
    const body = el.querySelector('#rd-body');
    const keys = this._rdKeys || [];
    const PS = 10;
    const pages = Math.ceil(keys.length / PS);
    if (this._rdPage >= pages) this._rdPage = Math.max(0, pages - 1);
    const slice = keys.slice(this._rdPage * PS, (this._rdPage + 1) * PS);
    this._rdSlice = slice;
    body.innerHTML = `<div class="table-wrap" style="max-height:480px;overflow:auto"><table style="table-layout:fixed;width:100%">
      <thead><tr><th style="width:10%">序号</th><th style="width:16%">键</th><th style="width:16%">值</th><th style="width:16%">数据类型</th><th style="width:16%">数据长度</th><th style="width:16%">有效期</th><th style="width:10%">操作</th></tr></thead>
      <tbody>${slice.map((k, i) => `<tr>
        <td class="muted">${this._rdPage * PS + i + 1}</td>
        <td class="mono" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(k.key)}">${esc(this.rdKeyClean(k.key))}</td>
        <td class="rd-val" data-i="${i}" style="font-size:12.5px;color:var(--muted);cursor:pointer" title="点击编辑">…</td>
        <td>${esc(k.type || '-')}</td>
        <td class="muted rd-size" data-i="${i}">…</td>
        <td class="muted">${k.ttl >= 0 ? k.ttl + 's' : '永久'}</td>
        <td style="white-space:nowrap">
          <button class="link-btn" data-rd-edit="${i}">编辑</button>
          <button class="link-btn" style="color:var(--danger)" data-rd-del="${i}">删除</button>
        </td></tr>`).join('')}</tbody></table></div>
      <div id="rd-pager"></div>`;
    slice.forEach((k, i) => this.rdFillValue(el, i, k));
    body.querySelectorAll('.rd-val').forEach(c => {
      c.onclick = () => this.rdEditValue(el, +c.dataset.i);
    });
    body.querySelectorAll('[data-rd-edit]').forEach(b => {
      b.onclick = () => this.rdEditValue(el, +b.dataset.rdEdit);
    });
    body.querySelectorAll('[data-rd-del]').forEach(b => {
      b.onclick = async () => {
        const k = (this._rdSlice || [])[+b.dataset.rdDel];
        if (!k) return;
        confirmDialog('删除键', `确定删除键 "${k.key}"？`, async () => {
          try {
            await this._rdOp('del', { key: k.key });
            this.rdScan(el);
          } catch (e) { toast(e.message, false); }
        }, true);
      };
    });
    renderPager(body.querySelector('#rd-pager'), {
      page: this._rdPage + 1, pages, total: keys.length,
      onPage: (p) => { this._rdPage = p - 1; this.rdRenderPage(); },
    });
  },

  // 键名显示清洗：去掉 [] 和引号
  rdKeyClean(key) {
    return String(key).replace(/[\[\]""]/g, '');
  },

  // 值 → HTML：string 试 JSON 解析，数组/对象渲染子表格
  rdFmtVal(v) {
    const escH = (x) => esc(String(x));
    if (v === null || v === undefined) return '<span class="muted">(空)</span>';
    if (typeof v === 'string') {
      const t = v.trim();
      if ((t[0] === '[' || t[0] === '{') && (t[t.length - 1] === ']' || t[t.length - 1] === '}')) {
        try {
          const p = JSON.parse(t);
          if (p !== null && typeof p === 'object') return this.rdFmtVal(p);
        } catch (e) {
          // 宽松解析：单引号/尾逗号等非严格 JSON 也尝试转成可读列表
          try {
            const fixed = t.replace(/'/g, '"').replace(/,(\s*[\]}])/g, '$1');
            const p = JSON.parse(fixed);
            if (p !== null && typeof p === 'object') return this.rdFmtVal(p);
          } catch (e2) {
            // 非 JSON 的 [a,b,c] 自定义序列化：去括号按逗号拆分逐行显示
            if (t[0] === '[' && t[t.length - 1] === ']') {
              const items = t.slice(1, -1).split(',').map(x => x.trim()).filter(x => x !== '');
              if (items.length > 1) {
                return `<table class="rd-sub">${items.map((it, i) => `<tr><td class="rd-st-c1">${i + 1}</td><td class="rd-st-c2">${escH(it)}</td></tr>`).join('')}</table>`;
              }
            }
          }
        }
      }
      return escH(v);
    }
    const sub = (rows) => `<table class="rd-sub">${rows}</table>`;
    if (Array.isArray(v)) {
      if (!v.length) return '<span class="muted">(空)</span>';
      if (Array.isArray(v[0])) { // zset [member,score]
        return sub(v.map(p => `<tr><td class="rd-st-c1">${escH(p[0])}</td><td class="rd-st-c2">${escH(p[1])}</td></tr>`).join(''));
      }
      return sub(v.map((it, i) => `<tr><td class="rd-st-c1">${i + 1}</td><td class="rd-st-c2">${escH(it)}</td></tr>`).join(''));
    }
    if (typeof v === 'object') {
      const es = Object.entries(v);
      if (!es.length) return '<span class="muted">(空)</span>';
      return sub(`<tr><th class="rd-st-c1">字段</th><th class="rd-st-c2">值</th></tr>` +
        es.map(([f, val]) => `<tr><td class="rd-st-c1">${escH(f)}</td><td class="rd-st-c2">${escH(val)}</td></tr>`).join(''));
    }
    return escH(v);
  },

  async rdFillValue(el, i, k) {
    const cell = el.querySelector(`.rd-val[data-i="${i}"]`);
    if (!cell) return;
    try {
      const d = await this._rdOp('get', { key: k.key });
      if (d && d.value !== undefined && d.value !== null) {
        const html = this.rdFmtVal(d.value);
        cell.innerHTML = html;
        cell.classList.toggle('rd-val-txt', html.indexOf('<table') < 0);
        const sizeEl = el.querySelector(`.rd-size[data-i="${i}"]`);
        if (sizeEl) sizeEl.textContent = String(d.value).length + ' B';
      } else {
        cell.innerHTML = '<span class="muted">(空)</span>';
        cell.classList.add('rd-val-txt');
        const sizeEl = el.querySelector(`.rd-size[data-i="${i}"]`);
        if (sizeEl) sizeEl.textContent = '0 B';
      }
    } catch (e) {
      cell.textContent = '读取失败';
    }
  },

  // 编辑：string 弹窗改值；复杂类型打开查看弹窗
  async rdEditValue(el, i) {
    const k = (this._rdSlice || [])[i];
    if (!k) return;
    if (k.type && k.type !== 'string' && k.type !== 'none') {
      this.rdView(el, k.key);
      return;
    }
    const body = document.createElement('div');
    body.innerHTML = `<div class="muted" style="font-size:12px;margin-bottom:8px">键: <span class="mono">${esc(k.key)}</span></div>
      <textarea id="rd-edit-val" class="set-input mono" style="width:100%;height:200px;font-size:12.5px;resize:vertical"></textarea>`;
    openModal('编辑键值', body, true);
    try {
      const d = await this._rdOp('get', { key: k.key });
      const v = d && d.value !== undefined && d.value !== null ? d.value : '';
      body.querySelector('#rd-edit-val').value = typeof v === 'string' ? v : JSON.stringify(v);
    } catch (e) { /* 空值 */ }
    const mb = document.querySelector('.modal-body');
    const save = document.createElement('button');
    save.className = 'btn btn-primary'; save.style.marginTop = '10px';
    save.textContent = '保存';
    save.onclick = async () => {
      try {
        await this._rdOp('set', { key: k.key, value: body.querySelector('#rd-edit-val').value });
        toast('已保存');
        closeModal();
        this.rdRenderPage();
      } catch (e) { toast(e.message, false); }
    };
    mb.appendChild(save);
  },

  async rdView(el, key) {
    const wrap = document.createElement('div');
    wrap.innerHTML = `<div class="muted" style="padding:10px">读取中…</div>`;
    openModal('键值: ' + key, wrap, true);
    try {
      const d = await this._rdOp('get', { key });
      const typ = (d && d.type) || 'string';
      const isStr = typ === 'string' || typ === 'none';
      const raw = (d && d.value !== undefined && d.value !== null) ? d.value : '';
      const val = isStr ? String(raw) : JSON.stringify(raw, null, 2);
      wrap.innerHTML = `
        <div class="muted mb8">键: <span class="mono">${esc(key)}</span> · 类型: ${esc(typ)}${isStr ? '' : '（只读）'}</div>
        <textarea id="rd-val" class="set-input" style="width:100%;height:200px;font-family:Consolas,monospace;font-size:12.5px" ${isStr ? '' : 'readonly'}>${esc(val)}</textarea>
        <div class="setting-actions">
          ${isStr ? `<input type="number" id="rd-ttl" class="set-input" style="width:110px" placeholder="TTL(秒,空=永久)" min="0">` : ''}
          <button class="btn" id="rd-cancel">取消</button>
          ${isStr ? '<button class="btn btn-primary" id="rd-save">保存</button>' : ''}
        </div>`;
      wrap.querySelector('#rd-cancel').onclick = closeModal;
      const svBtn = wrap.querySelector('#rd-save');
      if (svBtn) svBtn.onclick = async () => {
        try {
          const args = { key, value: wrap.querySelector('#rd-val').value };
          const ttl = parseInt(wrap.querySelector('#rd-ttl').value, 10);
          if (ttl > 0) args.ttl = ttl;
          await this._rdOp('set', args);
          closeModal();
          toast('已保存');
          this.rdScan(el);
        } catch (e) { toast(e.message, false); }
      };
    } catch (e) {
      wrap.innerHTML = `<div class="error-text">${esc(e.message)}</div>`;
    }
  },

  rdNewKey(el) {
    formModal('新建键', [
      { key: 'key', label: '键名', required: true, width: 280 },
      { key: 'value', label: '值', width: 280 },
      { key: 'ttl', label: '过期时间', desc: '秒，留空表示永久', type: 'number', width: 120 },
    ], async (v) => {
      const args = { key: v.key, value: v.value };
      const ttl = parseInt(v.ttl, 10);
      if (ttl > 0) args.ttl = ttl;
      await this._rdOp('set', args);
      toast('已保存: ' + v.key);
      this.rdScan(el);
    });
  },
};
