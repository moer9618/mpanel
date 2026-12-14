// Docker 管理：总览/容器/线上镜像/本地镜像/编排/网络/存储卷/仓库/设置
const DockerPage = {
  tab: 'overview', timer: null, _containers: [], _images: [], _networks: [], _volumes: [], _ov: null,
  _composeDir: '', _composePs: [], _composeRaw: '', _composeTask: null, _composeTaskTimer: null, _composeBusy: false, _composeDefault: undefined,

  TABS: [['overview','总览'],['containers','容器'],['online','线上镜像'],['images','本地镜像'],['compose','容器编排'],['networks','网络'],['volumes','存储卷'],['settings','设置']],

  mount(el) {
    el.innerHTML = `
      <div class="pj-subtabs" id="dk-tabs" style="padding:0;margin-bottom:14px"></div>
      <div id="dk-body"><div class="ldg" style="padding:30px">加载中…</div></div>`;
    this.renderTabs();
    this.loadAll();
    this.timer = setInterval(() => { if (this.tab === 'containers' || this.tab === 'overview') this.loadAll(true); }, 10000);
  },
  unmount() { if (this.timer) { clearInterval(this.timer); this.timer = null; } if (this._composeTaskTimer) { clearInterval(this._composeTaskTimer); this._composeTaskTimer = null; } },

  renderTabs() {
    const bar = document.getElementById('dk-tabs');
    if (!bar) return;
    bar.innerHTML = this.TABS.map(([k, l]) => `<button class="pj-subtab ${this.tab === k ? 'active' : ''}" data-dkt="${k}">${l}</button>`).join('');
    bar.querySelectorAll('[data-dkt]').forEach(b => { b.onclick = () => { this.tab = b.dataset.dkt; this.renderTabs(); this.render(); }; });
  },

  async loadAll(silent) {
    try {
      const [ov, cs, im, nt, vl] = await Promise.all([
        API.get('/docker/overview'), API.get('/docker/containers').catch(() => ({ containers: [] })),
        API.get('/docker/images').catch(() => ({ images: [] })), API.get('/docker/networks').catch(() => ({ networks: [] })),
        API.get('/docker/volumes').catch(() => ({ volumes: [] })),
      ]);
      this._ov = ov; this._containers = cs.containers || []; this._images = im.images || [];
      this._networks = nt.networks || []; this._volumes = vl.volumes || [];
      this._installed = ov.installed;
    } catch (e) { this._installed = false; }
    this.render();
  },

  render() {
    const body = document.getElementById('dk-body');
    if (!body) return;
    if (this._installed === false) {
      body.innerHTML = `<div class="card" style="padding:30px;text-align:center">
        <div class="muted" style="margin-bottom:16px">Docker 未安装或未运行</div>
        <button class="btn btn-primary" id="dk-install">一键安装 Docker + Compose</button>
        <div id="dk-install-stage" class="ldg" style="margin-top:16px;display:none"></div>
        <pre id="dk-install-log" class="exec-out" style="max-height:300px;overflow:auto;text-align:left;font-size:12px;margin-top:14px;display:none"></pre>
      </div>`;
      const btn = body.querySelector('#dk-install');
      const log = body.querySelector('#dk-install-log');
      const stageEl = body.querySelector('#dk-install-stage');
      btn.onclick = async () => {
        btn.disabled = true; btn.textContent = '安装中…';
        log.classList.remove('hidden'); log.style.display = 'block';
        stageEl.style.display = 'flex';
        const t0 = Date.now();
        const timer = setInterval(() => {
          const s = Math.floor((Date.now() - t0) / 1000);
          stageEl.textContent = `安装中 · ${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
        }, 1000);
        try {
          await API.post('/docker/install', {});
        } catch (e) { clearInterval(timer); stageEl.style.display = 'none'; toast(e.message, false); btn.disabled = false; btn.textContent = '一键安装 Docker + Compose'; return; }
        const poll = setInterval(async () => {
          try {
            const d = await API.get('/docker/install/status');
            log.textContent = d.output || '';
            log.scrollTop = log.scrollHeight;
            if (d.stage) stageEl.textContent = `当前步骤：${d.stage}`;
            if (d.installed) {
              clearInterval(poll); clearInterval(timer);
              toast('Docker 安装完成');
              this._installed = true; this.loadAll();
            } else if (d.done) {
              clearInterval(poll); clearInterval(timer);
              toast('安装失败: ' + (d.error || '详见日志'), false);
              btn.disabled = false; btn.textContent = '重试安装';
            }
          } catch (e) {}
        }, 2000);
      };
      return;
    }
    const views = {
      overview: () => this.vOverview(), containers: () => this.vContainers(),
      online: () => this.vOnline(), images: () => this.vImages(),
      compose: () => this.vCompose(), networks: () => this.vNetworks(),
      volumes: () => this.vVolumes(), settings: () => this.vSettings(),
    };
    body.innerHTML = (views[this.tab] || views.overview)();
    this.bind();
  },

  vOverview() {
    const o = this._ov || {};
    const info = o.info || {};
    const list = this._containers || [];
    const running = list.filter(c => c.State === 'running');
    const stopped = list.length - running.length;
    const svcOn = o.service === 'active';
    const fmtMem = (b) => {
      b = Number(b) || 0;
      if (b >= 1073741824) return (b / 1073741824).toFixed(1) + ' GB';
      if (b >= 1048576) return (b / 1048576).toFixed(0) + ' MB';
      return b + ' B';
    };
    const kpis = [
      ['Docker 版本', o.version || '-', '', 'icons/sw-docker.svg', '#2476ed', '#eff6ff'],
      ['服务状态', svcOn ? '运行中' : (o.service || '未知'), '', 'icons/refresh.svg', svcOn ? '#10b981' : '#ef4444', svcOn ? '#ecfdf5' : '#fef2f2'],
      ['容器', `${running.length} / ${list.length}`, '', 'icons/grid.svg', '#3b82f6', '#eff6ff'],
      ['镜像', o.images ?? '-', '', 'icons/db.svg', '#8b5cf6', '#f5f3ff'],
      ['网络', o.networks ?? '-', '', 'icons/net.svg', '#06b6d4', '#ecfeff'],
      ['存储卷', o.volumes ?? '-', '', 'icons/disk.svg', '#f59e0b', '#fffbeb'],
    ];
    const resRows = [
      ['CPU', (info.NCPU || '-') + ' 核'],
      ['内存', fmtMem(info.MemTotal)],
      ['存储驱动', info.Driver || '-'],
      ['Docker 根目录', info.DockerRootDir || '-'],
      ['操作系统', info.OperatingSystem || '-'],
      ['容器运行时', info.DefaultRuntime || '-'],
    ];
    const runRows = running.slice(0, 8).map(c => {
      const id = c.ID || '';
      return `<tr><td><span class="pill ok">运行中</span></td>
        <td><b>${esc((c.Names || '').replace(/^\//, ''))}</b></td>
        <td class="mono" style="font-size:12px;max-width:180px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(c.Image || '')}">${esc(c.Image || '-')}</td>
        <td class="mono muted" style="font-size:11px;max-width:140px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(c.Ports || '')}">${esc(c.Ports || '-')}</td>
        <td class="muted fs12">${esc(c.Status || '')}</td>
        <td><button class="btn btn-sm" data-dklog="${esc(id)}">日志</button></td></tr>`;
    }).join('');
    const kpiCols = window.innerWidth < 900 ? 2 : 6;
    return `<div style="margin-bottom:14px">${kpiCards(kpis, 180, kpiCols)}</div>
    <div style="display:grid;grid-template-columns:1fr 1.4fr;gap:14px">
      <div class="card card-flush">
        <div class="card-h"><span class="card-t">系统资源</span></div>
        <table class="tbl"><tbody>${resRows.map(([k, v]) => `<tr><td class="muted" style="width:110px">${k}</td><td class="mono" style="font-size:12.5px;word-break:break-all">${esc(String(v))}</td></tr>`).join('')}</tbody></table>
      </div>
      <div class="card card-flush">
        <div class="card-h"><span class="card-t">运行中的容器</span><span class="card-sub">${running.length} 个运行 · ${stopped} 个已停止</span><span class="flex1"></span><button class="btn btn-sm" data-godk="containers">查看全部</button></div>
        ${runRows ? `<table class="tbl"><thead><tr><th style="width:70px">状态</th><th>名称</th><th>镜像</th><th>端口</th><th>运行时长</th><th style="width:70px">操作</th></tr></thead><tbody>${runRows}</tbody></table>`
          : '<div class="muted" style="padding:30px;text-align:center;font-size:12px">暂无运行中的容器</div>'}
      </div>
    </div>`;
  },

  vContainers() {
    return '<div id="dk-tbl-containers"></div>';
  },

  // 各列表页签统一走 dataTable 渲染（bind() 中调用）
  mountListTables(body) {
    const specs = {
      containers: {
        id: 'dk-tbl-containers',
        head: ['状态', '名称', '镜像', '端口', '运行时长', '操作'],
        rows: this._containers || [],
        rowFn: (c) => {
          const id = c.ID || '', running = c.State === 'running';
          return `<td><span class="pill ${running ? 'ok' : 'muted'}">${running ? '运行中' : esc(c.State || '已停止')}</span></td>
          <td><b>${esc((c.Names || '').replace(/^\//, ''))}</b><div class="muted mono fs11">${esc(id.slice(0, 12))}</div></td>
          <td class="mono" style="font-size:12px;max-width:200px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(c.Image || '')}">${esc(c.Image || '-')}</td>
          <td class="mono" style="font-size:11px;max-width:160px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(c.Ports || '')}">${esc(c.Ports || '-')}</td>
          <td class="muted fs12">${esc(c.Status || '')}</td>
          <td><button class="btn btn-sm" data-dklog="${esc(id)}">日志</button>
            ${running ? `<button class="btn btn-sm" data-dkact="${esc(id)}|stop">停止</button><button class="btn btn-sm" data-dkact="${esc(id)}|restart">重启</button>` : `<button class="btn btn-sm btn-primary" data-dkact="${esc(id)}|start">启动</button>`}
            <button class="btn btn-sm btn-danger" data-dkact="${esc(id)}|rm">删除</button></td>`;
        },
        empty: '暂无容器',
      },
      images: {
        id: 'dk-tbl-images',
        head: ['仓库:标签', 'ID', '大小', '创建时间', '操作'],
        rows: this._images || [],
        rowFn: (i) => `<td class="mono fs12">${esc(i.Repository || '')}:${esc(i.Tag || '')}</td>
          <td class="mono muted fs11">${esc((i.ID || '').slice(0, 16))}</td>
          <td>${esc(i.Size || '-')}</td><td class="muted fs12">${esc(i.CreatedSince || i.CreatedAt || '-')}</td>
          <td><button class="btn btn-sm btn-danger" data-imgdel="${esc(i.Repository + ':' + i.Tag)}">删除</button></td>`,
        empty: '暂无本地镜像',
      },
      networks: {
        id: 'dk-tbl-networks',
        head: ['名称', 'ID', '驱动', '作用域', '操作'],
        rows: this._networks || [],
        rowFn: (n) => `<td><b>${esc(n.Name || '')}</b></td><td class="mono muted fs11">${esc((n.ID || '').slice(0, 12))}</td>
          <td>${esc(n.Driver || '-')}</td><td class="muted">${esc(n.Scope || '-')}</td>
          <td>${['bridge','host','none'].includes(n.Name) ? '<span class="muted">系统</span>' : `<button class="btn btn-sm btn-danger" data-netdel="${esc(n.Name)}">删除</button>`}</td>`,
        empty: '暂无网络',
      },
      volumes: {
        id: 'dk-tbl-volumes',
        head: ['名称', '驱动', '挂载点', '操作'],
        rows: this._volumes || [],
        rowFn: (v) => `<td class="mono">${esc(v.Name || '')}</td><td>${esc(v.Driver || '-')}</td>
          <td class="muted mono fs11">${esc(v.Mountpoint || '-')}</td>
          <td><button class="btn btn-sm btn-danger" data-voldel="${esc(v.Name)}">删除</button></td>`,
        empty: '暂无存储卷',
      },
    };
    const s = specs[this.tab];
    if (!s) return;
    const el = body.querySelector('#' + s.id);
    if (el) dataTable(el, s);
  },

  vOnline() {
    return `<div class="card card-flush">
      <div class="card-h"><span class="card-t">线上镜像</span>
        <input id="dk-search" class="set-input" style="width:220px;height:30px;font-size:12.5px" placeholder="搜索镜像…">
        <button class="btn btn-sm btn-primary" id="dk-pull">拉取</button></div>
      <div id="dk-search-res"></div>
      <div id="dk-pull-progress" style="padding:0 16px 12px"></div>
      <div class="card-b muted fs12">输入镜像名拉取（如 whyour/qinglong）；搜索需 Docker Hub 可达</div></div>`;
  },

  vImages() {
    return '<div id="dk-tbl-images"></div>';
  },

  vCompose() {
    return `<div class="card card-flush">
      <div class="card-h"><span class="card-t">容器编排（docker compose）</span><span class="card-sub">compose.yaml / docker-compose.yml</span></div>
      <div class="card-b">
        <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center">
          <input id="dk-compose-dir" class="set-input mono" style="flex:1;min-width:240px" placeholder="compose 项目目录（绝对路径）" value="${esc(this._composeDir || '')}">
          <button class="btn btn-sm" id="dk-compose-browse">选择目录</button>
          <button class="btn btn-sm" id="dk-compose-ps">刷新服务</button>
          <button class="btn btn-sm" id="dk-compose-new">新建服务</button>
          <button class="btn btn-sm" id="dk-compose-edit">原始配置</button>
        </div>
        <div style="display:flex;gap:14px;flex-wrap:wrap;margin-top:10px">
          <div>
            <div class="muted" style="font-size:11px;margin-bottom:5px">项目操作</div>
            <div style="display:flex;gap:8px;flex-wrap:wrap">
              <button class="btn btn-sm btn-primary dk-compose-act" id="dk-compose-up" title="docker compose up -d --remove-orphans">启动/应用配置</button>
              <button class="btn btn-sm dk-compose-act" id="dk-compose-update" title="拉取最新镜像并重建容器">更新镜像并重建</button>
              <button class="btn btn-sm dk-compose-act" id="dk-compose-upbuild" title="构建镜像并启动">构建并启动</button>
              <button class="btn btn-sm dk-compose-act" id="dk-compose-pull" title="docker compose pull">拉取镜像</button>
            </div>
          </div>
          <div>
            <div class="muted" style="font-size:11px;margin-bottom:5px">维护</div>
            <div style="display:flex;gap:8px;flex-wrap:wrap">
              <button class="btn btn-sm dk-compose-act" id="dk-compose-restart" title="重启该目录下所有容器">重启全部</button>
              <button class="btn btn-sm btn-danger dk-compose-act" id="dk-compose-stop" title="docker compose down：停止并删除容器与网络">销毁项目</button>
            </div>
          </div>
        </div>
        <div id="dk-compose-msg" class="muted" style="font-size:12px;margin-top:10px"></div>
        <pre id="dk-compose-out" class="exec-out" style="max-height:240px;overflow:auto;white-space:pre-wrap;font-size:12px;margin-top:10px;display:none"></pre>
      </div>
      <div id="dk-compose-services"></div>
    </div>`;
  },

  vNetworks() {
    return '<div id="dk-tbl-networks"></div>';
  },

  vVolumes() {
    return '<div id="dk-tbl-volumes"></div>';
  },

  vSettings() {
    return `<div class="card"><div class="card-h"><span class="card-t">Docker 设置</span></div>
      <div class="card-b">
        <div class="setting-item"><div class="setting-text"><div class="setting-name">Docker 服务</div><div class="setting-desc">docker.service systemd 状态</div></div>
          <div class="setting-segment"><span id="dk-svc" class="muted fs12">检测中…</span></div></div>
        <div class="setting-item"><div class="setting-text"><div class="setting-name">默认 compose 目录</div><div class="setting-desc">容器编排页未手动选择目录时预填；留空则不预填</div></div>
          <div class="setting-segment" style="flex-direction:column;align-items:stretch;gap:8px">
            <div style="display:flex;gap:8px">
              <input id="dk-compose-default" class="set-input mono flex1" placeholder="如 /www/docker">
              <button class="btn btn-sm btn-primary" id="dk-compose-default-save">保存</button>
            </div>
          </div></div>
        <div class="setting-item"><div class="setting-text"><div class="setting-name">镜像加速</div><div class="setting-desc">registry-mirrors，拉取镜像走国内加速源</div></div>
          <div class="setting-segment" style="flex-direction:column;align-items:stretch;gap:8px">
            <div style="display:flex;gap:8px">
              <select id="dk-mirror-preset" class="set-input" style="width:200px">
                <option value="">选择预设源…</option>
                <option value="https://mirror.ccs.tencentyun.com">腾讯云</option>
                <option value="https://docker.nju.edu.cn">南京大学</option>
                <option value="https://docker.1ms.run">1ms.run</option>
                <option value="aliyun">阿里云（专属地址）</option>
                <option value="custom">自定义…</option>
              </select>
              <input id="dk-mirrors" class="set-input mono flex1" placeholder="https://your-mirror">
              <button class="btn btn-sm btn-primary" id="dk-mirror-save">保存并重启</button>
            </div>
            <div class="muted fs11">阿里云需个人专属加速地址（控制台→容器镜像服务获取）；多个源用逗号分隔</div>
          </div></div>
        <div class="muted" style="font-size:12px;margin-top:10px">容器创建请使用命令行；编排页已支持 compose 基础操作（up/down/restart/pull/ps/logs）。</div>
      </div></div>`;
  },

  bind() {
    const body = document.getElementById('dk-body');
    if (!body) return;
    this.mountListTables(body);
    body.querySelectorAll('[data-godk]').forEach(b => {
      b.onclick = () => { this.tab = b.dataset.godk; this.renderTabs(); this.render(); };
    });
    body.querySelectorAll('[data-dkact]').forEach(b => {
      b.onclick = async () => {
        const [id, act] = b.dataset.dkact.split('|');
        const labels = { start: '启动', stop: '停止', restart: '重启', rm: '删除' };
        if (act === 'rm' && !await confirmDialog('删除容器', `确定删除容器 ${id.slice(0, 12)}？`)) return;
        try { await API.post(`/docker/${id}/action`, { action: act }); toast(`${labels[act] || act}成功`); this.loadAll(true); }
        catch (e) { toast(e.message, false); }
      };
    });
    body.querySelectorAll('[data-dklog]').forEach(b => {
      b.onclick = async () => {
        try {
          const d = await API.get(`/docker/${b.dataset.dklog}/logs?tail=300`);
          const pre = document.createElement('pre');
          pre.className = 'exec-out';
          pre.style.cssText = 'max-height:480px;overflow:auto;white-space:pre-wrap;font-size:12px;margin:0';
          pre.textContent = d.output || '(无日志)';
          openModal('容器日志', pre, true);
        } catch (e) { toast(e.message, false); }
      };
    });
    body.querySelectorAll('[data-imgdel]').forEach(b => {
      b.onclick = async () => {
        if (!await confirmDialog('删除镜像', `确定删除 ${b.dataset.imgdel}？`)) return;
        try { await API.del(`/docker/image/${b.dataset.imgdel}`); toast('已删除'); this.loadAll(true); }
        catch (e) { toast(e.message, false); }
      };
    });
    body.querySelectorAll('[data-netdel]').forEach(b => {
      b.onclick = async () => {
        if (!await confirmDialog('删除网络', `确定删除 ${b.dataset.netdel}？`)) return;
        try { await API.del(`/docker/network/${b.dataset.netdel}`); toast('已删除'); this.loadAll(true); }
        catch (e) { toast(e.message, false); }
      };
    });
    body.querySelectorAll('[data-voldel]').forEach(b => {
      b.onclick = async () => {
        if (!await confirmDialog('删除存储卷', `确定删除 ${b.dataset.voldel}？数据将丢失`)) return;
        try { await API.del(`/docker/volume/${b.dataset.voldel}`); toast('已删除'); this.loadAll(true); }
        catch (e) { toast(e.message, false); }
      };
    });
    const sq = body.querySelector('#dk-search');
    if (sq) {
      let tm;
      sq.oninput = (e) => {
        clearTimeout(tm);
        const q = e.target.value.trim();
        const res = body.querySelector('#dk-search-res');
        if (!q) { res.innerHTML = ''; return; }
        tm = setTimeout(async () => {
          try {
            const d = await API.get(`/docker/search?q=${encodeURIComponent(q)}`);
            const list = d.results || [];
            res.innerHTML = list.length ? `<div class="table-wrap" style="max-height:280px;overflow:auto"><table class="tbl">
              <thead><tr><th>镜像</th><th>描述</th><th>星标</th><th></th></tr></thead><tbody>` +
              list.map(r => `<tr><td class="mono fs12">${esc(r.Name || r.name || '')}</td>
                <td class="muted" style="font-size:12px;max-width:280px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(r.Description || '')}</td>
                <td>${esc(String(r.StarCount ?? r.star_count ?? ''))}</td>
                <td><button class="btn btn-sm btn-primary" data-pull="${esc(r.Name || r.name || '')}">拉取</button></td></tr>`).join('') + '</tbody></table></div>'
              : '<div class="muted" style="padding:12px">无结果</div>';
          } catch (e) {}
        }, 400);
      };
    }
    const pullBtn = body.querySelector('#dk-pull');
    if (pullBtn) pullBtn.onclick = async () => {
      const img = (body.querySelector('#dk-search') || {}).value || '';
      if (!img.trim()) { toast('请输入镜像名', false); return; }
      if (pullBtn.disabled) return;
      const image = img.trim();
      this._pullBtnSet(image, pullBtn, true);
      try {
        await API.post('/docker/images/pull', { image });
        toast('开始拉取 ' + image);
        this.pollPulls();
      } catch (e) { toast(e.message, false); this._pullBtnDone(image); }
    };
    // 搜索结果里的拉取按钮也接入轮询
    body.querySelectorAll('[data-pull]').forEach(pb => {
      pb.onclick = async () => {
        if (pb.disabled) return;
        const img2 = pb.dataset.pull;
        this._pullBtnSet(img2, pb, true);
        try { await API.post('/docker/images/pull', { image: img2 }); toast('开始拉取 ' + img2); this.pollPulls(); }
        catch (e) { toast(e.message, false); this._pullBtnDone(img2); }
      };
    });
    const cDir = body.querySelector('#dk-compose-dir');
    if (cDir) {
      this.ensureComposeDefault().then(() => {
        if (!this._composeDir && !cDir.value.trim() && this._composeDefault) {
          this._composeDir = this._composeDefault;
          cDir.value = this._composeDefault;
          this.loadCompose();
        }
      });
      this._composeDir = this._composeDir || localStorage.getItem('dk.compose.dir') || this._composeDefault || '';
      cDir.value = this._composeDir;
      const saveDir = () => { this._composeDir = cDir.value.trim(); localStorage.setItem('dk.compose.dir', this._composeDir); this.loadCompose(); };
      cDir.onchange = saveDir;
      const bindAct = (id, act) => { const b = body.querySelector(id); if (b) b.onclick = () => this.composeAction(act); };
      bindAct('#dk-compose-up', 'up'); bindAct('#dk-compose-update', 'update'); bindAct('#dk-compose-upbuild', 'upbuild'); bindAct('#dk-compose-restart', 'restart'); bindAct('#dk-compose-stop', 'down'); bindAct('#dk-compose-pull', 'pull');
      const psBtn = body.querySelector('#dk-compose-ps'); if (psBtn) psBtn.onclick = () => this.loadCompose();
      const editBtn = body.querySelector('#dk-compose-edit'); if (editBtn) editBtn.onclick = () => this.editCompose();
      const newBtn = body.querySelector('#dk-compose-new'); if (newBtn) newBtn.onclick = () => this.newComposeService();
      const browseBtn = body.querySelector('#dk-compose-browse'); if (browseBtn) browseBtn.onclick = () => this.browseComposeDir();
      if (this._composeTask) this.pollComposeTask(this._composeTask);
      if (cDir.value.trim()) this.loadCompose();
    }
    const dkMir = body.querySelector('#dk-mirror-save');
    if (dkMir) {
      API.get('/docker/mirror').then(dd => {
        const inp = body.querySelector('#dk-mirrors');
        if (inp && dd.mirrors) inp.value = dd.mirrors.join(',');
      }).catch(() => {});
      const preset = body.querySelector('#dk-mirror-preset');
      if (preset) { customSelect(preset); preset.onchange = () => {
        const v = preset.value;
        if (v === 'custom') { body.querySelector('#dk-mirrors').focus(); preset.value = ''; return; }
        if (v === 'aliyun') {
          preset.value = '';
          const cur = body.querySelector('#dk-mirrors').value.trim();
          const def = cur.startsWith('https://') && cur.includes('aliyuncs') ? cur : '';
          const wrap = document.createElement('div');
          wrap.innerHTML = `
            <div class="setting-item"><div class="setting-text"><div class="setting-name">阿里云专属加速地址</div>
              <div class="setting-desc">形如 https://xxxx.mirror.aliyuncs.com（容器镜像服务控制台获取）</div></div>
              <div class="setting-segment"><input id="aliyun-url" class="set-input mono" style="width:340px" value="${esc(def)}" placeholder="https://xxxx.mirror.aliyuncs.com"></div></div>
            <div class="setting-actions">
              <button class="btn" id="aliyun-cancel">取消</button>
              <button class="btn btn-primary" id="aliyun-ok">确定</button>
            </div>`;
          openModal('阿里云镜像加速', wrap, true);
          wrap.querySelector('#aliyun-cancel').onclick = closeModal;
          wrap.querySelector('#aliyun-ok').onclick = () => {
            const u = wrap.querySelector('#aliyun-url').value.trim();
            if (u) body.querySelector('#dk-mirrors').value = u;
            closeModal();
          };
          return;
        }
        if (v) body.querySelector('#dk-mirrors').value = v;
      }; }
      dkMir.onclick = async () => {
        const mirrors = (body.querySelector('#dk-mirrors').value || '').split(',').map(x => x.trim()).filter(Boolean);
        try { await API.post('/docker/mirror', { mirrors }); toast('镜像加速已配置并重启 docker'); }
        catch (e) { toast(e.message, false); }
      };
    }
    const cdDef = body.querySelector('#dk-compose-default');
    if (cdDef) {
      API.get('/config').then(d => { cdDef.value = d.compose_dir || ''; }).catch(() => {});
      const cdSave = body.querySelector('#dk-compose-default-save');
      if (cdSave) cdSave.onclick = async () => {
        try { await API.put('/config', { compose_dir: cdDef.value.trim() }); this._composeDefault = cdDef.value.trim(); toast('默认 compose 目录已保存'); }
        catch (e) { toast(e.message, false); }
      };
    }
    const svcEl = body.querySelector('#dk-svc');
    if (svcEl && !svcEl.dataset.loaded) {
      svcEl.dataset.loaded = '1';
      API.get('/docker/overview').then(d => {
        const st = d.service === 'active' ? '<span style="color:var(--ok)">运行中</span>' : d.service === 'inactive' ? '<span style="color:var(--warn)">已停止</span>' : d.service === 'failed' ? '<span style="color:var(--danger)">失败</span>' : esc(d.service || '未知');
        svcEl.innerHTML = st;
      }).catch(() => { svcEl.textContent = '获取失败'; });
    }
  },

  composeDir() {
    const el = document.getElementById('dk-compose-dir');
    return ((el && el.value) || this._composeDir || '').trim();
  },

  async ensureComposeDefault() {
    if (this._composeDefault !== undefined) return;
    try { const d = await API.get('/config'); this._composeDefault = d.compose_dir || ''; }
    catch (e) { this._composeDefault = ''; }
  },

  async loadCompose() {
    const dir = this.composeDir();
    this._composeDir = dir;
    if (dir) localStorage.setItem('dk.compose.dir', dir);
    const box = document.getElementById('dk-compose-services');
    const msg = document.getElementById('dk-compose-msg');
    const out = document.getElementById('dk-compose-out');
    if (!dir) {
      this._composePs = []; this._composeRaw = '';
      if (box) this.renderComposeServices();
      if (msg) msg.textContent = '输入 compose 项目目录后点击刷新服务';
      return;
    }
    if (msg) msg.textContent = '加载服务…';
    try {
      const d = await API.get(`/docker/compose/ps?dir=${encodeURIComponent(dir)}`);
      this._composePs = d.services || [];
      this._composeRaw = d.raw || '';
      if (msg) msg.textContent = d.file ? `compose 文件：${d.file}` : (d.note || '');
      this.renderComposeServices();
      if (out && this._composeRaw && !this._composePs.length) { out.style.display = 'block'; out.textContent = this._composeRaw; }
    } catch (e) {
      this._composePs = []; this._composeRaw = '';
      if (msg) msg.textContent = e.message;
      if (box) box.innerHTML = '';
    }
  },

  renderComposeServices() {
    const box = document.getElementById('dk-compose-services');
    if (!box) return;
    const list = this._composePs || [];
    if (!list.length) {
      box.innerHTML = '<div class="muted" style="padding:16px">暂无服务（请先启动 compose 或检查目录）</div>';
      return;
    }
    box.innerHTML = `<div class="table-wrap"><table class="tbl">
      <thead><tr><th>服务</th><th>状态</th><th>镜像</th><th>端口</th><th style="width:170px">操作</th></tr></thead>
      <tbody>${list.map(s => {
        const svc = s.service || s.name || '';
        const state = s.state || s.status || '-';
        const running = /running|up/i.test(state);
        const st = `<span class="pill ${running ? 'ok' : 'muted'}">${esc(state)}</span>${s.health ? ` <span class="muted fs11">${esc(s.health)}</span>` : ''}`;
        return `<tr><td><b>${esc(svc || s.name || '-')}</b><div class="muted mono fs11">${esc(s.name || '')}</div></td>
          <td>${st}</td>
          <td class="mono" style="font-size:11px;max-width:180px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(s.image || '')}">${esc(s.image || '-')}</td>
          <td class="mono" style="font-size:11px;max-width:180px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(s.ports || '')}">${esc(s.ports || '-')}</td>
          <td><button class="btn btn-sm" data-cpsedit="${esc(svc)}">编辑</button><button class="btn btn-sm" data-cpslog="${esc(svc)}">日志</button>
            <button class="btn btn-sm" data-cpsact="restart|${esc(svc)}">重启</button>
            ${running ? `<button class="btn btn-sm" data-cpsact="stop|${esc(svc)}">停止</button>` : `<button class="btn btn-sm btn-primary" data-cpsact="start|${esc(svc)}">启动</button>`}</td></tr>`;
      }).join('')}</tbody></table></div>`;
    box.querySelectorAll('[data-cpsedit]').forEach(b => { b.onclick = () => this.editComposeService(b.dataset.cpsedit); });
    box.querySelectorAll('[data-cpslog]').forEach(b => { b.onclick = () => this.composeLogs(b.dataset.cpslog); });
    box.querySelectorAll('[data-cpsact]').forEach(b => { b.onclick = () => { const parts = b.dataset.cpsact.split('|'); this.composeAction(parts[0], parts[1]); }; });
  },

  // _composeSetBusy 统一管理编排操作的忙碌态：禁用全部操作按钮并更新提示区
  _composeSetBusy(on, text) {
    this._composeBusy = on;
    document.querySelectorAll('.dk-compose-act, #dk-compose-ps').forEach(b => { b.disabled = on; });
    const msg = document.getElementById('dk-compose-msg');
    if (msg && text !== undefined) msg.textContent = text;
  },

  async composeAction(action, service) {
    const dir = this.composeDir();
    if (!dir) { toast('请输入 compose 项目目录', false); return; }
    if (this._composeBusy) { toast('已有 compose 任务执行中', false); return; }
    const labels = { up: '启动', upbuild: '重建', down: '销毁', restart: '重启', pull: '拉取镜像', stop: '停止服务', start: '启动服务' };
    if (action === 'down' && !await confirmDialog('销毁 compose 项目', 'docker compose down 会停止并删除该项目的容器与网络，确定继续？')) return;
    if (action === 'update' && !await confirmDialog('更新镜像并重建', '将拉取最新镜像并重建该 compose 项目的容器，确定继续？')) return;
    const msg = document.getElementById('dk-compose-msg'); const out = document.getElementById('dk-compose-out');
    if (out) { out.style.display = 'block'; out.textContent = ''; }
    this._composeSetBusy(true, `执行 ${labels[action] || action}${service ? ' · ' + service : ''} …`);
    try {
      const d = await API.post('/docker/compose/action', { dir, action, service: service || '' });
      this._composeTask = d.id || null;
      toast(`${labels[action] || action}已提交`);
      this.pollComposeTask(this._composeTask);
    } catch (e) {
      this._composeSetBusy(false);
      if (msg) msg.textContent = e.message;
      toast(e.message, false);
    }
  },

  pollComposeTask(id) {
    if (!id) return;
    if (this._composeTaskTimer) clearInterval(this._composeTaskTimer);
    this._composeTaskTimer = setInterval(async () => {
      try {
        const d = await API.get('/docker/compose/tasks');
        const t = (d.tasks || {})[id];
        if (!t) { clearInterval(this._composeTaskTimer); this._composeTaskTimer = null; this._composeSetBusy(false); return; }
        const out = document.getElementById('dk-compose-out');
        if (out) { out.style.display = 'block'; out.textContent = t.output || ''; }
        const msg = document.getElementById('dk-compose-msg');
        if (t.status === 'running') { if (msg) msg.textContent = '执行中…'; return; }
        clearInterval(this._composeTaskTimer); this._composeTaskTimer = null;
        this._composeTask = null;
        if (t.status === 'done') { this._composeSetBusy(false, '执行完成'); toast('compose 操作完成'); }
        else { this._composeSetBusy(false); if (msg) msg.textContent = '执行失败：' + (t.error || ''); toast('compose 操作失败', false); }
        this.loadCompose(); this.loadAll(true);
      } catch (e) { clearInterval(this._composeTaskTimer); this._composeTaskTimer = null; this._composeSetBusy(false); }
    }, 2000);
  },

  async composeLogs(service) {
    const dir = this.composeDir();
    if (!dir) { toast('请输入 compose 项目目录', false); return; }
    try {
      const d = await API.get(`/docker/compose/logs?dir=${encodeURIComponent(dir)}&tail=300${service ? `&service=${encodeURIComponent(service)}` : ''}`);
      const pre = document.createElement('pre');
      pre.className = 'exec-out';
      pre.style.cssText = 'max-height:480px;overflow:auto;white-space:pre-wrap;font-size:12px;margin:0';
      pre.textContent = d.output || '(无日志)';
      openModal(service ? `compose 日志 · ${service}` : 'compose 日志', pre, true);
    } catch (e) { toast(e.message, false); }
  },

  _composeEmptySvc() {
    return { name: '', image: '', container_name: '', restart: 'unless-stopped', pull_policy: '', command: '', ports: [], volumes: [], environment: [] };
  },

  _parseComposeModel(text) {
    const services = [];
    let inServices = false, cur = null, listKey = null;
    const unq = (s) => {
      s = String(s || '').trim();
      if (s.length >= 2 && ((s[0] === '"' && s[s.length - 1] === '"') || (s[0] === "'" && s[s.length - 1] === "'"))) {
        return s.slice(1, -1).replace(/\\"/g, '"').replace(/\\\\/g, '\\');
      }
      return s;
    };
    for (const raw0 of String(text || '').split('\n')) {
      const raw = raw0.replace(/\r$/, '');
      const t = raw.trim();
      if (!t || t.startsWith('#')) continue;
      const indent = raw.match(/^ */)[0].length;
      if (indent === 0) {
        if (t === 'services:' || t === 'services') { inServices = true; cur = null; listKey = null; continue; }
        if (/^version\s*:/.test(t)) continue;
        return null;
      }
      if (!inServices) continue;
      if (indent === 2 && t.endsWith(':')) {
        cur = { name: unq(t.slice(0, -1)), image: '', container_name: '', restart: '', pull_policy: '', command: '', ports: [], volumes: [], environment: [] };
        services.push(cur); listKey = null; continue;
      }
      if (!cur) return null;
      if (indent === 4 && t.endsWith(':')) {
        const key = t.slice(0, -1).trim();
        if (key === 'ports' || key === 'volumes' || key === 'environment') { listKey = key; continue; }
        return null;
      }
      if (indent === 4) {
        const m = t.match(/^([A-Za-z_][\w-]*)\s*:\s*(.*)$/);
        if (!m) return null;
        const key = m[1], val = unq(m[2]);
        if (val.startsWith('[') || val.startsWith('{')) return null;
        if (['image', 'container_name', 'restart', 'pull_policy', 'command'].includes(key)) { cur[key] = val; listKey = null; continue; }
        return null;
      }
      if (indent === 6 && listKey && t.startsWith('- ')) {
        const v = unq(t.slice(2));
        if ((listKey === 'ports' || listKey === 'volumes') && /^(target|published|host_ip|protocol|mode|type|source|read_only|bind|volume|consistency)\s*:/.test(v)) return null;
        cur[listKey].push(v); continue;
      }
      if (indent === 6 && listKey === 'environment') {
        const m = t.match(/^([A-Za-z_][\w]*)\s*:\s*(.*)$/);
        if (m) { const v = m[2].trim(); cur.environment.push(m[1] + (v ? '=' + unq(v) : '=')); continue; }
      }
      return null;
    }
    return inServices && services.length ? { services } : null;
  },

  _composeYaml(model) {
    const q = (s) => JSON.stringify(String(s ?? ''));
    const key = (s) => (/^[A-Za-z0-9_.-]+$/.test(s) ? s : q(s));
    let out = 'services:\n';
    for (const s of (model.services || [])) {
      out += `  ${key(s.name)}:\n`;
      if (s.image) out += `    image: ${q(s.image)}\n`;
      if (s.container_name) out += `    container_name: ${q(s.container_name)}\n`;
      if (s.restart) out += `    restart: ${q(s.restart)}\n`;
      if (s.pull_policy) out += `    pull_policy: ${q(s.pull_policy)}\n`;
      if (s.command) out += `    command: ${q(s.command)}\n`;
      for (const k of ['ports', 'volumes', 'environment']) {
        const arr = s[k] || [];
        if (!arr.length) continue;
        out += `    ${k}:\n`;
        arr.forEach(v => { out += `      - ${q(v)}\n`; });
      }
    }
    return out;
  },

  _composeSvcRow(s) {
    const opt = (val, cur, label) => `<option value="${esc(val)}" ${val === cur ? 'selected' : ''}>${esc(label)}</option>`;
    const restarts = [['', '默认'], ['no', 'no'], ['always', 'always'], ['on-failure', 'on-failure'], ['unless-stopped', 'unless-stopped']];
    const pulls = [['', '默认'], ['missing', 'missing'], ['never', 'never'], ['always', 'always'], ['build', 'build']];
    const ta = (f, ph, val) => `<textarea class="set-input mono" data-f="${f}" style="width:100%;height:74px;font-size:12px" placeholder="${esc(ph)}">${esc(val)}</textarea>`;
    return `<div class="card" style="padding:12px;margin-bottom:10px" data-cmp-svc>
      <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:8px"><b>服务</b><button class="btn btn-sm btn-danger" data-cmp-del>删除</button></div>
      <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:8px">
        <input class="set-input" data-f="name" placeholder="服务名（必填）" value="${esc(s.name || '')}">
        <input class="set-input mono" data-f="image" list="cmp-images" autocomplete="off" placeholder="镜像（必填，可选本地镜像）" value="${esc(s.image || '')}">
        <input class="set-input" data-f="container_name" placeholder="容器名（可选）" value="${esc(s.container_name || '')}">
        <input class="set-input mono" data-f="command" placeholder="启动命令（可选）" value="${esc(s.command || '')}">
        <select class="set-input w100" data-f="restart">${restarts.map(o => opt(o[0], s.restart || '', o[1])).join('')}</select>
        <select class="set-input w100" data-f="pull_policy">${pulls.map(o => opt(o[0], s.pull_policy || '', o[1])).join('')}</select>
      </div>
      <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:8px;margin-top:8px">
        <div><div class="muted" style="font-size:11px;margin-bottom:4px">端口映射（每行一条）</div>${ta('ports', '5700:5700 或 127.0.0.1:8080:80', (s.ports || []).join('\n'))}</div>
        <div><div class="muted" style="font-size:11px;margin-bottom:4px">数据卷（每行一条）</div>${ta('volumes', './data:/ql/data 或 /host:/container:ro', (s.volumes || []).join('\n'))}</div>
        <div><div class="muted" style="font-size:11px;margin-bottom:4px">环境变量（每行 KEY=VALUE）</div>${ta('environment', 'TZ=Asia/Shanghai', (s.environment || []).join('\n'))}</div>
      </div>
    </div>`;
  },

  _readComposeForm(root) {
    const services = [];
    root.querySelectorAll('[data-cmp-svc]').forEach(row => {
      const get = (f) => { const el = row.querySelector(`[data-f="${f}"]`); return el ? el.value.trim() : ''; };
      const lines = (f) => { const el = row.querySelector(`[data-f="${f}"]`); return el ? el.value.split(/\r?\n/).map(x => x.trim()).filter(Boolean) : []; };
      services.push({ name: get('name'), image: get('image'), container_name: get('container_name'), restart: get('restart'), pull_policy: get('pull_policy'), command: get('command'), ports: lines('ports'), volumes: lines('volumes'), environment: lines('environment') });
    });
    return { services };
  },

  _openComposeRawEditor(dir, file, content) {
    const el = document.createElement('div');
    el.innerHTML = `<div class="muted mb8">原始 YAML 编辑；保存会覆盖 <span class="mono">${esc(file)}</span>（已自动备份）。</div>
      <textarea id="cmp-raw" class="set-input mono" style="width:100%;height:340px;font-size:12.5px">${esc(content)}</textarea>
      <div style="display:flex;gap:8px;margin-top:10px"><button class="btn btn-sm btn-primary" id="cmp-save">保存</button><button class="btn btn-sm" id="cmp-back">关闭</button></div>
      <div id="cmp-msg" class="muted" style="font-size:12px;margin-top:8px"></div>`;
    openModal('编辑 compose 配置', el, true);
    el.querySelector('#cmp-back').onclick = closeModal;
    el.querySelector('#cmp-save').onclick = async () => {
      const content = el.querySelector('#cmp-raw').value;
      const msg = el.querySelector('#cmp-msg');
      if (!content.trim()) { msg.textContent = '内容为空'; return; }
      try {
        const d = await API.put('/docker/compose/file', { dir, content });
        toast('已保存 ' + d.file);
        closeModal();
        this.loadCompose();
      } catch (e) { msg.textContent = e.message; toast(e.message, false); }
    };
  },

  async _composeFileModel(dir) {
    const d = await API.get(`/docker/compose/file?dir=${encodeURIComponent(dir)}`);
    const content = d.content || '';
    const model = content.trim() ? this._parseComposeModel(content) : { services: [] };
    return { file: d.file, content, model };
  },

  async _ensureComposeImages() {
    if (!this._images.length) { try { const im = await API.get('/docker/images'); this._images = im.images || []; } catch (e) {} }
  },

  _openComposeServiceEditor(dir, file, model, index) {
    const isNew = index < 0;
    model.services = model.services || [];
    const svc = isNew ? this._composeEmptySvc() : model.services[index];
    const el = document.createElement('div');
    el.innerHTML = `<div class="muted mb8">${isNew ? '新建服务' : '编辑服务'}；保存会更新 <span class="mono">${esc(file)}</span>（已自动备份）。</div>
      <datalist id="cmp-images">${this._composeImageOptions()}</datalist>
      <div id="cmp-one"></div>
      <div style="display:flex;gap:8px;margin-top:10px"><button class="btn btn-sm btn-primary" id="cmp-save">保存</button><button class="btn btn-sm" id="cmp-back">关闭</button></div>
      <div id="cmp-msg" class="muted" style="font-size:12px;margin-top:8px"></div>`;
    const box = el.querySelector('#cmp-one');
    box.innerHTML = this._composeSvcRow(svc);
    const del = box.querySelector('[data-cmp-del]'); if (del) del.remove();
    openModal(isNew ? '新建 compose 服务' : `编辑 compose 服务 · ${svc.name || ''}`, el, true);
    el.querySelector('#cmp-back').onclick = closeModal;
    el.querySelector('#cmp-save').onclick = async () => {
      const cur = this._readComposeForm(el);
      const s = cur.services[0] || this._composeEmptySvc();
      const msg = el.querySelector('#cmp-msg');
      if (!s.name.trim()) { msg.textContent = '服务名不能为空'; return; }
      if (!s.image.trim()) { msg.textContent = '缺少镜像'; return; }
      if (model.services.some((x, i) => i !== index && x.name === s.name)) { msg.textContent = '服务名已存在'; return; }
      if (isNew) model.services.push(s); else model.services[index] = s;
      try {
        const d = await API.put('/docker/compose/file', { dir, content: this._composeYaml(model) });
        toast('已保存 ' + d.file);
        closeModal();
        this.loadCompose();
      } catch (e) { msg.textContent = e.message; toast(e.message, false); }
    };
  },

  async editComposeService(svcName) {
    const dir = this.composeDir();
    if (!dir) { toast('请输入 compose 项目目录', false); return; }
    try {
      const fm = await this._composeFileModel(dir);
      if (!fm.model) { this._openComposeRawEditor(dir, fm.file, fm.content); return; }
      const idx = (fm.model.services || []).findIndex(s => s.name === svcName);
      if (idx < 0) { toast('compose 文件中未找到该服务', false); return; }
      await this._ensureComposeImages();
      this._openComposeServiceEditor(dir, fm.file, fm.model, idx);
    } catch (e) { toast(e.message, false); }
  },

  async newComposeService() {
    const dir = this.composeDir();
    if (!dir) { toast('请输入 compose 项目目录', false); return; }
    try {
      const fm = await this._composeFileModel(dir);
      if (!fm.model) { this._openComposeRawEditor(dir, fm.file, fm.content); return; }
      await this._ensureComposeImages();
      this._openComposeServiceEditor(dir, fm.file, fm.model, -1);
    } catch (e) { toast(e.message, false); }
  },

  async editCompose() {
    const dir = this.composeDir();
    if (!dir) { toast('请输入 compose 项目目录', false); return; }
    try {
      const fm = await this._composeFileModel(dir);
      this._openComposeRawEditor(dir, fm.file, fm.content);
    } catch (e) { toast(e.message, false); }
  },

  _composeImageOptions() {
    return (this._images || []).map(i => {
      const repo = i.Repository || '', tag = i.Tag || '';
      if (!repo || repo === '<none>' || !tag || tag === '<none>') return '';
      return `<option value="${esc(repo + ':' + tag)}"></option>`;
    }).filter(Boolean).join('');
  },

  async browseComposeDir() {
    let cur = this.composeDir() || '/';
    let parent = '';
    const el = document.createElement('div');
    el.innerHTML = `<div style="display:flex;gap:8px;align-items:center;margin-bottom:10px">
        <button class="btn btn-sm" id="cmp-up">上级</button>
        <span class="mono" id="cmp-path" style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(cur)}</span>
      </div>
      <div id="cmp-dirs" class="muted" style="max-height:320px;overflow:auto"></div>
      <div style="display:flex;gap:8px;margin-top:10px"><button class="btn btn-sm btn-primary" id="cmp-select">选择此目录</button><button class="btn btn-sm" id="cmp-cancel">取消</button></div>`;
    openModal('选择 compose 目录', el, true);
    el.querySelector('#cmp-cancel').onclick = closeModal;
    const load = async (p) => {
      const box = el.querySelector('#cmp-dirs'); const pathEl = el.querySelector('#cmp-path');
      box.innerHTML = '<div class="ldg" style="padding:12px">加载中…</div>';
      try {
        const d = await API.get(`/docker/compose/browse?path=${encodeURIComponent(p)}`);
        cur = d.path || p; parent = d.parent || ''; pathEl.textContent = cur;
        const dirs = d.dirs || [];
        box.innerHTML = dirs.length ? dirs.map(x => `<div class="setting-item" style="cursor:pointer" data-cmpdir="${esc(x.path)}"><div class="setting-text"><div class="setting-name mono" style="font-size:12.5px">${esc(x.name)}</div><div class="setting-desc mono fs11">${esc(x.path)}</div></div></div>`).join('') : '<div class="muted" style="padding:12px">（无子目录）</div>';
        box.querySelectorAll('[data-cmpdir]').forEach(row => { row.onclick = () => load(row.dataset.cmpdir); });
      } catch (e) { box.innerHTML = `<div class="muted" style="padding:12px">${esc(e.message)}</div>`; }
    };
    el.querySelector('#cmp-up').onclick = () => { if (parent) load(parent); };
    el.querySelector('#cmp-select').onclick = () => {
      this._composeDir = cur; localStorage.setItem('dk.compose.dir', cur);
      const input = document.getElementById('dk-compose-dir'); if (input) input.value = cur;
      closeModal(); this.loadCompose();
    };
    await load(cur);
  },

  // 拉取按钮 loading 态（防重复点击），按镜像跟踪直到完成
  _pullBtns: {},
  _pullBtnSet(img, btn, on) {
    this._pullBtns[img] = this._pullBtns[img] || [];
    if (on) {
      btn.disabled = true; btn.style.opacity = '.6'; btn.textContent = '拉取中…';
      if (!this._pullBtns[img].includes(btn)) this._pullBtns[img].push(btn);
    }
  },
  _pullBtnDone(img) {
    (this._pullBtns[img] || []).forEach(b => { b.disabled = false; b.style.opacity = ''; b.textContent = '拉取'; });
    delete this._pullBtns[img];
  },

  // 轮询拉取任务，完成时提示并刷新
  pollPulls() {
    if (this._pullTimer) return;
    const seen = {};
    this._pullTimer = setInterval(async () => {
      try {
        const d = await API.get('/docker/images/pulls');
        const pulls = d.pulls || {};
        let active = false;
        const progEl = document.getElementById('dk-pull-progress');
        const pulling = Object.entries(pulls).filter(([, t]) => t.status === 'pulling');
        if (progEl) {
          progEl.innerHTML = pulling.length ? pulling.map(([img, t]) => `
            <div style="margin-top:10px;padding:10px 12px;background:var(--bg3);border-radius:8px">
              <div style="display:flex;align-items:center;gap:8px;font-size:12.5px">
                <span class="muted" style="display:inline-block;width:12px;height:12px;border:2px solid var(--border);border-top-color:var(--primary);border-radius:50%;animation:dkspin 1s linear infinite"></span>
                <b class="mono">${esc(img)}</b><span class="muted">拉取中…</span>
              </div>
              <div class="mono muted" style="font-size:11px;margin-top:6px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis" title="${esc(t.progress || '')}">${esc(t.progress || '连接中…')}</div>
            </div>`).join('') : '';
        }
        Object.entries(pulls).forEach(([img, t]) => {
          if (t.status === 'pulling') { active = true; if (!seen[img]) { seen[img] = true; toast('拉取中: ' + img); } }
          else if (t.status === 'done') {
            if (seen[img] !== 'done') { seen[img] = 'done'; toast('拉取完成: ' + img); this.loadAll(true); this._pullBtnDone(img); }
          } else if (t.status === 'error') {
            if (seen[img] !== 'err') { seen[img] = 'err'; toast('拉取失败: ' + img + '（详见输出）', false); this._pullBtnDone(img); }
          }
        });
        if (!active) { clearInterval(this._pullTimer); this._pullTimer = null; }
      } catch (e) { clearInterval(this._pullTimer); this._pullTimer = null; }
    }, 3000);
  },
};
