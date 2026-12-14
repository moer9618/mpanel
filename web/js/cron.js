// Cron task management page.
const CronPage = {
  timer: null,

  mount(el) {
    el.innerHTML = `
      <div style="display:flex;justify-content:flex-end;gap:8px;margin-bottom:12px">
        <button class="btn btn-sm" id="cr-refresh"><img class="ibtn" src="icons/refresh.svg" width="14" height="14" alt="">刷新</button>
        <button class="btn btn-sm" id="cr-dbbackup">数据库备份</button>
        <button class="btn btn-sm btn-primary" id="cr-new">＋ 新建任务</button>
      </div>
      <div id="cr-table"></div>`;

    document.getElementById('cr-refresh').onclick = () => this.load();
    document.getElementById('cr-new').onclick = () => this.editDialog(null);
    document.getElementById('cr-dbbackup').onclick = () => this.dbBackupDialog();
    this.load();
    this.timer = setInterval(() => this.load(), 10000);
  },

  unmount() {
    if (this.timer) { clearInterval(this.timer); this.timer = null; }
  },

  async load() {
    try {
      const tasks = await API.get('/cron');
      this.render(tasks || []);
    } catch (e) {
      const box = document.getElementById('cr-table');
      if (box) box.innerHTML = `<div class="muted" style="text-align:center;padding:30px">${esc(e.message)}</div>`;
    }
  },

  fmtTime(t) {
    if (!t) return '-';
    const d = new Date(t);
    if (isNaN(d)) return t;
    const p = (n) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
  },

  render(tasks) {
    const body = document.getElementById('cr-table');
    if (!body) return;
    dataTable(body, {
      head: ['<th style="width:140px">名称</th>', '计划', '命令',
        '<th style="width:70px">状态</th>', '<th style="width:150px">上次执行时间</th>', '<th style="width:80px">执行结果</th>',
        '<th style="width:150px">下次执行</th>', '<th style="width:210px">操作</th>'],
      rows: tasks || [],
      rowFn: (t) => `
        <td><b>${esc(t.name || '(未命名)')}</b></td>
        <td class="mono fs12" title="${esc(t.schedule)}">${esc(t.schedule)}${t.desc ? `<div class="muted fs11">${esc(t.desc)}</div>` : ''}</td>
        <td class="mono" style="font-size:12px;max-width:280px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(t.command)}">${esc(t.command)}</td>
        <td>${t.enabled
          ? '<span class="pill ok">启用</span>'
          : '<span class="pill muted">停用</span>'}</td>
        <td class="fs12">${t.last_run ? this.fmtTime(t.last_run) : '<span class="muted">未执行</span>'}</td>
        <td>${t.last_run
          ? `<span class="pill ${t.last_status === 'ok' ? 'ok' : 'err'} fs11">${t.last_status === 'ok' ? '成功' : '失败'}</span>`
          : '<span class="muted">-</span>'}</td>
        <td class="fs12">${t.enabled ? this.fmtTime(t.next_run) : '<span class="muted">-</span>'}</td>
        <td>
          <button class="btn btn-sm" data-log="${t.id}" ${t.last_output ? '' : 'disabled'}>日志</button>
          <button class="btn btn-sm" data-run="${t.id}">执行</button>
          <button class="btn btn-sm" data-edit="${t.id}">编辑</button>
          <button class="btn btn-sm" data-toggle="${t.id}" data-en="${t.enabled ? 0 : 1}">${t.enabled ? '停用' : '启用'}</button>
          <button class="btn btn-sm btn-danger" data-del="${t.id}">删除</button>
        </td>`,
      empty: '暂无定时任务，点击右上角「＋ 新建任务」创建（如每小时清理日志、每天备份文件）',
      after: (el, tbody) => {
        tbody.querySelectorAll('[data-log]').forEach(b => b.onclick = () => {
          const t = tasks.find(x => x.id == b.dataset.log);
          if (t) this.logDialog(t);
        });
        tbody.querySelectorAll('[data-run]').forEach(b => b.onclick = async () => {
          try {
            await API.post(`/cron/${b.dataset.run}/run`);
            toast('已触发执行');
            setTimeout(() => this.load(), 1500);
          } catch (e) { toast(e.message, false); }
        });
        tbody.querySelectorAll('[data-edit]').forEach(b => b.onclick = () => {
          const t = tasks.find(x => x.id == b.dataset.edit);
          if (t) this.editDialog(t);
        });
        tbody.querySelectorAll('[data-toggle]').forEach(b => b.onclick = async () => {
          try {
            await API.put(`/cron/${b.dataset.toggle}`, { enabled: b.dataset.en === '1' });
            this.load();
          } catch (e) { toast(e.message, false); }
        });
        tbody.querySelectorAll('[data-del]').forEach(b => b.onclick = () => {
          const t = tasks.find(x => x.id == b.dataset.del);
          confirmDialog('删除任务', `确定删除定时任务 "${t ? t.name : b.dataset.del}"？`, async () => {
            try {
              await API.del(`/cron/${b.dataset.del}`);
              toast('已删除');
              this.load();
            } catch (e) { toast(e.message, false); }
          }, true);
        });
      },
    });
  },

  dbBackupDialog() {
    const presets = [['每天 03:00', '0 3 * * *'], ['每 6 小时', '0 */6 * * *'], ['每小时', '0 * * * *'], ['自定义', '']];
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="setting-item"><div class="setting-text"><div class="setting-name">数据库名</div><div class="setting-desc">MySQL 库名（使用“数据库管理-凭据”中的账号）</div></div>
        <div class="setting-segment"><input id="cdb-name" class="set-input" placeholder="如 mydb"></div></div>
      <div class="setting-item"><div class="setting-text"><div class="setting-name">备份计划</div></div>
        <div class="setting-segment" style="flex-direction:column;align-items:stretch;gap:8px">
          <div style="display:flex;gap:8px"><select id="cdb-preset" class="set-input" style="width:160px">${presets.map(([n, v]) => `<option value="${v}">${n}</option>`).join('')}</select>
          <input id="cdb-sched" class="set-input mono flex1" value="0 3 * * *"></div>
          <div class="muted fs12" id="cdb-desc"></div></div></div>
      <div class="error-text mt8" id="cdb-err"></div>
      <div class="setting-actions"><button class="btn" id="cdb-cancel">取消</button><button class="btn btn-primary" id="cdb-ok">创建</button></div>`;
    openModal('数据库自动备份', wrap, true);
    const preset = wrap.querySelector('#cdb-preset'), sched = wrap.querySelector('#cdb-sched'), desc = wrap.querySelector('#cdb-desc');
    customSelect(preset, { search: false });
    const sync = () => { if (preset.value && sched.value !== preset.value) sched.value = preset.value; desc.textContent = this.describeCron(sched.value); };
    preset.onchange = sync; sched.oninput = sync; sync();
    wrap.querySelector('#cdb-cancel').onclick = closeModal;
    wrap.querySelector('#cdb-ok').onclick = async () => {
      const err = wrap.querySelector('#cdb-err'); err.textContent = '';
      const db = wrap.querySelector('#cdb-name').value.trim();
      if (!db) { err.textContent = '请输入数据库名'; return; }
      try {
        await API.post('/cron/dbbackup', { db, schedule: sched.value.trim() });
        closeModal(); toast('已创建备份任务'); this.load();
      } catch (e) { err.textContent = e.message || String(e); }
    };
  },

  editDialog(t) {
    const isEdit = !!t;
    const presets = [
      ['自定义', ''],
      ['每分钟', '* * * * *'],
      ['每 5 分钟', '*/5 * * * *'],
      ['每小时', '0 * * * *'],
      ['每天 03:00', '0 3 * * *'],
      ['每周一 03:00', '0 3 * * 1'],
      ['每月 1 号 00:00', '0 0 1 * *'],
    ];
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="setting-item"><div class="setting-text"><div class="setting-name">任务名称</div></div>
        <div class="setting-segment"><input id="ct-name" class="set-input" value="${esc(t ? t.name : '')}" placeholder="如 每日日志清理"></div></div>
      <div class="setting-item"><div class="setting-text"><div class="setting-name">执行计划</div><div class="setting-desc">5 段 cron：分 时 日 月 周；支持 *、*/n、a-b、列表</div></div>
        <div class="setting-segment" style="flex-direction:column;align-items:stretch;gap:8px">
          <div style="display:flex;gap:8px">
            <select id="ct-preset" class="set-input" style="width:160px">
              ${presets.map(([n, v], i) => `<option value="${v}" ${t && t.schedule === v ? 'selected' : ''}>${n}</option>`).join('')}
            </select>
            <input id="ct-sched" class="set-input mono flex1" value="${esc(t ? t.schedule : '* * * * *')}" placeholder="* * * * *">
          </div>
          <div class="muted fs12" id="ct-desc"></div>
        </div></div>
      <div class="setting-item"><div class="setting-text"><div class="setting-name">执行命令</div><div class="setting-desc">通过 sh -c 执行，工作目录为面板运行目录</div></div>
        <div class="setting-segment"><input id="ct-cmd" class="set-input mono" value="${esc(t ? t.command : '')}" placeholder="如 find /var/log -name '*.log' -mtime +7 -delete"></div></div>
      <div class="setting-item"><div class="setting-text"><div class="setting-name">启用</div></div>
        <div class="setting-segment"><div class="switch ${!t || t.enabled ? 'on' : ''}" id="ct-enabled"><div class="switch-knob"></div></div></div></div>
      <div class="error-text" id="ct-err"></div>
      <div class="setting-actions">
        <button class="btn" id="ct-cancel">取消</button>
        <button class="btn btn-primary" id="ct-ok">${isEdit ? '保存' : '创建'}</button>
      </div>`;
    openModal(isEdit ? '编辑定时任务' : '新建定时任务', wrap, true);

    const preset = wrap.querySelector('#ct-preset');
    const sched = wrap.querySelector('#ct-sched');
    const descEl = wrap.querySelector('#ct-desc');
    customSelect(preset, { search: false });
    const syncPreset = () => {
      const v = preset.value;
      if (v && sched.value !== v) sched.value = v;
      // mark custom if schedule doesn't match any preset
      if (v === '' || !presets.some(p => p[1] === sched.value)) {
        preset.value = '';
        if (preset._csSync) preset._csSync();
      }
      descEl.textContent = this.describeCron(sched.value);
    };
    preset.onchange = () => { if (preset.value) sched.value = preset.value; syncPreset(); };
    sched.addEventListener('input', syncPreset);
    syncPreset();

    wrap.querySelector('#ct-enabled').onclick = (e) => e.currentTarget.classList.toggle('on');
    wrap.querySelector('#ct-cancel').onclick = closeModal;
    wrap.querySelector('#ct-ok').onclick = async () => {
      const err = wrap.querySelector('#ct-err');
      err.textContent = '';
      const body = {
        name: wrap.querySelector('#ct-name').value.trim(),
        command: wrap.querySelector('#ct-cmd').value.trim(),
        schedule: sched.value.trim(),
        enabled: wrap.querySelector('#ct-enabled').classList.contains('on'),
      };
      if (!body.command) { err.textContent = '请输入执行命令'; return; }
      try {
        if (isEdit) {
          await API.put(`/cron/${t.id}`, body);
        } else {
          await API.post('/cron', body);
        }
        closeModal();
        toast(isEdit ? '已保存' : '已创建');
        this.load();
      } catch (e) {
        err.textContent = e.message;
      }
    };
    setTimeout(() => wrap.querySelector('#ct-cmd').focus(), 50);
  },

  describeCron(expr) {
    const f = expr.trim().split(/\s+/);
    if (f.length !== 5) return '格式：分 时 日 月 周（5 段）';
    const [m, h, dom, mon, dow] = f;
    if (m === '*' && h === '*' && dom === '*' && mon === '*' && dow === '*') return '每分钟执行';
    if (/^\*\/\d+$/.test(m) && h === '*' && dom === '*' && mon === '*' && dow === '*') return `每 ${m.slice(2)} 分钟`;
    if (h === '*' && dom === '*' && mon === '*' && dow === '*') return `每小时第 ${m} 分`;
    if (dom === '*' && mon === '*' && dow === '*') return `每天 ${h}:${m.padStart(2, '0')}`;
    return '';
  },

  // 日志弹窗：展示该任务全部执行历史（含每次输出），超出高度滚动查看
  async logDialog(t) {
    const wrap = document.createElement('div');
    wrap.innerHTML = '<div class="ldg" style="padding:20px">加载中…</div>';
    openModal(`执行日志 - ${t.name || ''}`, wrap, true);
    try {
      const runs = await API.get(`/cron/${t.id}/runs`);
      if (!runs.length) {
        wrap.innerHTML = `<div class="muted mb8">${esc(t.schedule)}</div><div class="empty-tip">暂无执行记录</div>`;
        return;
      }
      wrap.innerHTML = `<div class="muted mb8">${esc(t.schedule)} · 共 ${runs.length} 条记录（仅保留最近 20 条）</div>` +
        `<div style="max-height:60vh;overflow:auto">` + runs.map(r => `
        <div class="card" style="padding:10px 14px;margin-bottom:8px">
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px">
            <span class="fs12">${esc(this.fmtTime(r.time))}</span>
            <span class="pill ${r.status === 'ok' ? 'ok' : 'err'} fs11">${r.status === 'ok' ? '成功' : '失败'}</span>
          </div>
          <pre class="exec-out" style="max-height:200px;overflow:auto;white-space:pre-wrap;font-size:12px;margin:0">${esc((r.output || '').slice(-4000) || '(无输出)')}</pre>
        </div>`).join('') + `</div>`;
    } catch (e) {
      wrap.innerHTML = `<div class="empty-tip">${esc(e.message)}</div>`;
    }
  },
};
