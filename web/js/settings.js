// Settings page: password change + panel config.
const SettingsPage = {
  mount(el) {
    el.innerHTML = `
      <div class="grid" style="grid-template-columns:1fr">
        <div class="pj-subtabs" id="set-tabs" style="padding:0;margin-bottom:14px">
          <button class="pj-subtab active" data-sp="security" data-i18n="set.security">安全</button>
          <button class="pj-subtab" data-sp="cfg" data-i18n="set.cfg">面板配置</button>
          <button class="pj-subtab" data-sp="system" data-i18n="set.system">系统</button>
          <button class="pj-subtab" data-sp="about" data-i18n="set.about">关于</button>
        </div>
        <div class="card" data-sp="security">
          <h3 data-i18n="set.security">安全</h3>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name" data-i18n="set.un">登录名称</div>
              <div class="setting-desc">修改当前登录账号名，修改后需重新登录</div>
            </div>
            <div class="setting-segment"><button class="btn" id="un-open">修改</button></div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name" data-i18n="set.pw">登录密码</div>
              <div class="setting-desc">修改当前账号的登录密码</div>
            </div>
            <div class="setting-segment"><button class="btn" id="pw-open">修改密码</button></div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name" data-i18n="set.secpath">安全入口</div>
              <div class="setting-desc">自定义访问路径前缀（4-64 位字母/数字/_-），启用后须通过 /路径/ 访问面板；留空关闭</div>
            </div>
            <div class="setting-segment" style="flex-direction:column;align-items:flex-end;gap:6px">
              <div style="display:flex;gap:6px">
                <input type="text" id="sec-path" class="set-input mono" placeholder="如 mysecret" style="width:150px">
                <button class="btn btn-sm" id="sec-gen">随机</button>
                <button class="btn btn-sm btn-primary" id="sec-save">保存</button>
              </div>
              <span class="muted fs11" id="sec-msg"></span>
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name" data-i18n="set.secerr">安全入口响应码</div>
              <div class="setting-desc" data-i18n="set.secerr_desc">未通过安全入口访问时返回的 HTTP 状态码</div>
            </div>
            <div class="setting-segment">
              <select id="sec-err-code" class="set-input" style="width:150px">
                <option value="400">400 错误请求</option>
                <option value="403">403 禁止访问</option>
                <option value="404">404 页面不存在</option>
                <option value="503">503 服务不可用</option>
              </select>
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name">验证码登录</div>
              <div class="setting-desc">登录时需输入图片验证码（中英混合 4 位），防止暴力破解</div>
            </div>
            <div class="setting-segment">
              <div class="switch" id="cfg-captcha"><div class="switch-knob"></div></div>
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name" data-i18n="set.listen">监听地址</div>
              <div class="setting-desc">面板 HTTP 服务绑定的 IP 地址</div>
            </div>
            <div class="setting-segment"><input type="text" id="cfg-listen-addr" class="set-input mono" placeholder="0.0.0.0"></div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name" data-i18n="set.listen_port">监听端口</div>
              <div class="setting-desc">面板 HTTP 服务监听端口，修改后需重启面板生效</div>
            </div>
            <div class="setting-segment" style="gap:6px">
              <input type="text" id="cfg-listen-port" class="set-input mono" placeholder="8080" style="width:110px">
              <button class="btn btn-sm btn-primary" id="listen-save">保存</button>
            </div>
          </div>
        </div>
        <div class="card hidden" data-sp="cfg">
          <h3 data-i18n="set.cfg">面板配置</h3>
          <div id="cfg-loading" class="ldg">加载中…</div>
          <form id="cfg-form" class="hidden">
            <div class="setting-item">
              <div class="setting-text">
                <div class="setting-name" data-i18n="set.root">文件管理根目录</div>
                <div class="setting-desc">文件管理器允许访问的根路径，默认 /（整个文件系统）</div>
              </div>
              <div class="setting-segment"><input type="text" id="cfg-root" class="set-input mono"></div>
            </div>
            <div class="setting-item">
              <div class="setting-text">
                <div class="setting-name" data-i18n="set.sdk">SDK 安装根目录</div>
                <div class="setting-desc">项目 SDK/运行时的下载安装目录，结构为 根目录/类型/版本；留空默认运行目录下的 sdks</div>
              </div>
              <div class="setting-segment"><input type="text" id="cfg-sdk" class="set-input mono" placeholder="默认: 运行目录/sdks"></div>
            </div>
            <div class="setting-item">
              <div class="setting-text">
                <div class="setting-name" data-i18n="set.site_dir">默认建站目录</div>
                <div class="setting-desc">新建项目/站点的默认工作目录，留空使用项目页各自配置</div>
              </div>
              <div class="setting-segment"><input type="text" id="cfg-site" class="set-input mono" placeholder="如 /www/wwwroot"></div>
            </div>
            <div class="setting-item">
              <div class="setting-text">
                <div class="setting-name" data-i18n="set.backup_dir">默认备份目录</div>
                <div class="setting-desc">数据库/文件备份的默认存放目录</div>
              </div>
              <div class="setting-segment"><input type="text" id="cfg-backup" class="set-input mono" placeholder="如 /www/backup"></div>
            </div>
            <div class="setting-actions">
              <button type="submit" class="btn btn-primary">保存配置</button>
            </div>
            <div id="cfg-msg" class="setting-msg"></div>
          </form>
        </div>
        <div class="card hidden" data-sp="system">
          <h3 data-i18n="set.system">系统</h3>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name" data-i18n="set.lang">界面语言</div>
              <div class="setting-desc">跟随系统语言，或手动选择</div>
            </div>
            <div class="setting-segment">
              <select id="cfg-lang" class="set-input" style="width:130px">
                <option value="">自动（系统）</option>
                <option value="zh">简体中文</option>
                <option value="en">English</option>
              </select>
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name" data-i18n="set.mirror">软件镜像源</div>
              <div class="setting-desc">将 apt / yum / apk 软件源切换到国内镜像，加速软件安装</div>
            </div>
            <div class="setting-segment">
              <span id="mir-current" class="muted" style="font-size:12px;max-width:180px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap"></span>
              <button class="btn" id="mir-open">更换镜像</button>
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name" data-i18n="set.tz">系统时区</div>
              <div class="setting-desc">修改服务器系统时区，立即生效</div>
            </div>
            <div class="setting-segment">
              <span id="tz-current" class="muted fs12"></span>
              <select id="cfg-tz" class="set-input" style="width:240px"></select>
              <button class="btn btn-sm btn-primary" id="tz-apply" data-i18n="set.tz_apply">应用</button>
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name">重启面板</div>
              <div class="setting-desc">重启 panel 服务使配置/监听地址等修改生效，约 1 秒后自动恢复</div>
            </div>
            <div class="setting-segment">
              <button class="btn btn-sm btn-danger" id="panel-restart">重启面板</button>
            </div>
          </div>
        </div>
        <div class="card hidden" data-sp="about">
          <div style="display:flex;align-items:center;gap:16px;padding:8px 0 20px">
            <img src="icons/logo.svg" width="52" height="52" alt="" style="flex-shrink:0">
            <div>
              <div style="font-size:16px;font-weight:700">Panel <span class="muted fs12" id="about-ver"></span></div>
              <div class="muted fs12">轻量级 Linux 服务器管理面板</div>
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-text">
              <div class="setting-name">检查更新</div>
              <div class="setting-desc">从自建更新服务器获取新版本并自动替换重启</div>
            </div>
            <div class="setting-segment" style="flex-direction:column;align-items:flex-end;gap:6px">
              <div style="display:flex;gap:6px;width:100%">
                <input type="text" id="upd-url" class="set-input mono" placeholder="https://example.com/panel/version.json" style="flex:1;min-width:200px">
                <button class="btn btn-sm" id="upd-save">保存</button>
                <button class="btn btn-sm" id="upd-check">检查更新</button>
              </div>
              <span class="muted fs11" id="upd-msg" style="text-align:right"></span>
            </div>
          </div>
          <div class="info-list">
            <div class="row"><span class="k">技术栈</span><span class="v">Go 后端 · 原生 HTML/JS 前端</span></div>
            <div class="row"><span class="k">运行环境</span><span class="v">Linux（Debian/Ubuntu 等）</span></div>
            <div class="row"><span class="k">核心功能</span><span class="v">监控 · 文件 · 进程服务 · 终端 · 数据库 · WAF · 软件商店 · 网站管理</span></div>
            <div class="row"><span class="k">许可</span><span class="v">开源 · 仅供学习研究</span></div>
          </div>
        </div>        </div>
      </div>`;

    el.querySelectorAll('#set-tabs .pj-subtab').forEach(t => {
      t.onclick = () => {
        el.querySelectorAll('#set-tabs .pj-subtab').forEach(x => x.classList.toggle('active', x === t));
        el.querySelectorAll('.card[data-sp]').forEach(p => p.classList.toggle('hidden', p.dataset.sp !== t.dataset.sp));
      };
    });
    el.querySelector('#pw-open').onclick = () => this.openPwDialog();
    el.querySelector('#un-open').onclick = () => this.openUsernameDialog();
    el.querySelector('#sec-gen').onclick = () => {
      el.querySelector('#sec-path').value = Math.random().toString(36).slice(2, 10) + Math.random().toString(36).slice(2, 6);
    };
    el.querySelector('#sec-save').onclick = () => this.saveSecPath(el);
    const ecSel = el.querySelector('#sec-err-code');
    customSelect(ecSel, { search: false });
    ecSel.onchange = async (e) => {
      try {
        await API.put('/config', { sec_err_code: parseInt(e.target.value, 10) });
        toast('已保存');
      } catch (err) { toast(err.message, false); }
    };
    el.querySelector('#mir-open').onclick = () => this.showMirror();
    this.bindUpdate(el);
    el.querySelector('#cfg-captcha').onclick = async () => {
      const sw = el.querySelector('#cfg-captcha');
      const on = !sw.classList.contains('on');
      sw.classList.toggle('on');
      try {
        await API.put('/config', { captcha: on });
        if (typeof I18N !== 'undefined') I18N.captcha = on;
        toast(on ? '验证码登录已开启' : '验证码登录已关闭');
      } catch (err) { sw.classList.toggle('on'); toast(err.message, false); }
    };
    // 系统时区
    const tzSel = el.querySelector('#cfg-tz');
    customSelect(tzSel);
    try {
      (Intl.supportedValuesOf ? Intl.supportedValuesOf('timeZone') : ['UTC','Asia/Shanghai','Asia/Tokyo','Europe/London','America/New_York']).forEach(z => {
        const o = document.createElement('option'); o.value = z; o.textContent = z; tzSel.appendChild(o);
      });
    } catch (e) {}
    API.get('/timezone').then(d => {
      el.querySelector('#tz-current').textContent = d.timezone || '';
      if (d.timezone) { tzSel.value = d.timezone; tzSel.dispatchEvent(new Event('change')); }
    }).catch(() => {});
    el.querySelector('#panel-restart').onclick = async () => {
      const ok = await confirmDialog('重启面板', '确定重启面板服务？约 1 秒后自动恢复，当前页面会短暂断开。');
      if (!ok) return;
      try {
        await API.post('/system/restart', {});
        toast('面板重启中…');
        setTimeout(() => location.reload(), 4000);
      } catch (e) { toast(e.message, false); }
    };
    el.querySelector('#listen-save').onclick = async () => {
      const a = el.querySelector('#cfg-listen-addr').value.trim();
      const p = el.querySelector('#cfg-listen-port').value.trim();
      const listen = a && p ? a + ':' + p : (p ? '0.0.0.0:' + p : a);
      try {
        await API.put('/config', { listen });
        toast('已保存，重启面板后生效');
      } catch (e) { toast(e.message, false); }
    };
    el.querySelector('#tz-apply').onclick = async () => {
      const tz = el.querySelector('#cfg-tz').value;
      try {
        await API.post('/timezone', { timezone: tz });
        el.querySelector('#tz-current').textContent = tz;
        toast('时区已修改为 ' + tz);
      } catch (e) { toast(e.message, false); }
    };
    const langSel = el.querySelector('#cfg-lang');
    customSelect(langSel, { search: false });
    langSel.onchange = async (e) => {
      try {
        await API.put('/config', { lang: e.target.value });
        toast('语言已切换，正在刷新…');
        // 短语翻译是单向的，刷新页面让所有内容按新语言重新渲染
        setTimeout(() => location.reload(), 600);
      } catch (err) { toast(err.message, false); }
    };
    I18N.apply(el);
    this.loadMirrorInfo(el);
    attachDirPicker(el.querySelector('#cfg-root'));
    attachDirPicker(el.querySelector('#cfg-sdk'));

    this.loadConfig(el);
    el.querySelector('#cfg-form').onsubmit = async (e) => {
      e.preventDefault();
      const msg = el.querySelector('#cfg-msg');
      msg.className = 'setting-msg';
      try {
        const d = await API.put('/config', {
          site_dir: el.querySelector('#cfg-site').value.trim(),
          backup_dir: el.querySelector('#cfg-backup').value.trim(),
          listen: (() => {
            const a = el.querySelector('#cfg-listen-addr').value.trim();
            const p = el.querySelector('#cfg-listen-port').value.trim();
            if (a && p) return a + ':' + p;
            if (p) return '0.0.0.0:' + p;
            return a;
          })(),
          file_root: el.querySelector('#cfg-root').value.trim(),
          sdk_root: el.querySelector('#cfg-sdk').value.trim(),
        });
        msg.textContent = '已保存。' + (d.note || '');
        msg.classList.add('ok');
      } catch (err) {
        msg.textContent = err.message;
        msg.classList.add('err');
      }
    };
  },

  unmount() {
    if (this._mirTimer) { clearInterval(this._mirTimer); this._mirTimer = null; }
  },

  async loadMirrorInfo(el) {
    try {
      const d = await API.get('/mirror');
      const el2 = document.getElementById('mir-current');
      if (!el2) return;
      const opt = (d.options || []).find(o => o.id === d.current);
      const curText = d.current === 'custom'
        ? I18N.t('mir.custom').replace('{h}', d.current_host || I18N.t('common.unknown'))
        : (opt ? opt.name : (d.current || '未知'));
      el2.textContent = d.supported
        ? `${d.pm} · ${d.distro} · ${curText}`
        : `不支持（${d.pm || '无包管理器'}）`;
      el2.title = el2.textContent;
    } catch (e) { /* ignore */ }
  },

  async showMirror() {
    let d;
    try {
      d = await API.get('/mirror');
    } catch (e) {
      toast(e.message, false);
      return;
    }
    if (!d.supported) {
      toast(`当前系统不支持一键换源（${d.pm || '无包管理器'} / ${d.distro || '?'}）`, false);
      return;
    }
    const opt = (d.options || []).find(o => o.id === d.current);
    const curText = d.current === 'custom'
      ? I18N.t('mir.custom').replace('{h}', d.current_host || I18N.t('common.unknown'))
      : (opt ? opt.name : (d.current || '未知'));
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="muted" style="margin-bottom:14px">
        包管理器: <b>${esc(d.pm)}</b> · 系统: <b>${esc(d.distro)}</b> · 当前镜像: <b>${esc(curText)}</b>
      </div>
      <div class="mirror-opts">
        ${d.options.map(o => `<button class="btn mirror-opt" data-m="${o.id}">${esc(o.name)}</button>`).join('')}
      </div>
      <div class="muted" id="mir-status" style="margin-top:12px"></div>
      <pre class="exec-out hidden" id="mir-out" style="max-height:40vh;overflow:auto;margin-top:10px"></pre>`;
    openModal('一键换源', wrap, true);
    wrap.querySelectorAll('.mirror-opt').forEach(b => {
      b.onclick = () => this.doMirror(b.dataset.m);
    });
    if (d.task && d.task.status === 'running') this.pollMirror();
  },

  doMirror(id) {
    confirmDialog('切换镜像源', '确定切换镜像源？原配置会自动备份，切换后将刷新软件源。', async () => {
      try {
        await API.post('/mirror', { mirror: id });
        toast('换源已开始');
        this.pollMirror();
      } catch (e) {
        toast(e.message, false);
      }
    }, false);
  },

  pollMirror() {
    if (this._mirTimer) clearInterval(this._mirTimer);
    this._mirTimer = setInterval(async () => {
      const modal = document.getElementById('modal');
      if (!modal || modal.classList.contains('hidden')) {
        clearInterval(this._mirTimer); this._mirTimer = null; return;
      }
      try {
        const d = await API.get('/mirror');
        const st = document.getElementById('mir-status');
        const out = document.getElementById('mir-out');
        if (!st || !out) { clearInterval(this._mirTimer); this._mirTimer = null; return; }
        const t = d.task;
        if (t && (t.status === 'running' || t.output)) {
          st.textContent = t.status === 'running' ? `换源中… (${t.action})` : `换源${t.status === 'done' ? '完成' : '失败'}`;
          out.classList.remove('hidden');
          out.textContent = t.output || '';
          out.scrollTop = out.scrollHeight;
        }
        if (!t || t.status !== 'running') {
          clearInterval(this._mirTimer); this._mirTimer = null;
        }
      } catch (e) { /* ignore poll errors */ }
    }, 2000);
  },

  openPwDialog() {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="setting-item">
        <div class="setting-text"><div class="setting-name">当前密码</div></div>
        <div class="setting-segment"><input type="password" id="mp-old" class="set-input" autocomplete="current-password"></div>
      </div>
      <div class="setting-item">
        <div class="setting-text">
          <div class="setting-name">新密码</div>
          <div class="setting-desc">至少 5 位</div>
        </div>
        <div class="setting-segment"><input type="password" id="mp-new" class="set-input" minlength="5" autocomplete="new-password"></div>
      </div>
      <div class="setting-item">
        <div class="setting-text"><div class="setting-name">确认新密码</div></div>
        <div class="setting-segment"><input type="password" id="mp-new2" class="set-input" minlength="5" autocomplete="new-password"></div>
      </div>
      <div class="error-text" id="mp-err"></div>
      <div class="setting-actions">
        <button class="btn" id="mp-cancel">取消</button>
        <button class="btn btn-primary" id="mp-ok">确定</button>
      </div>`;
    openModal('修改密码', wrap, true);
    const err = wrap.querySelector('#mp-err');
    const submit = async () => {
      const old = wrap.querySelector('#mp-old').value;
      const nw = wrap.querySelector('#mp-new').value;
      const nw2 = wrap.querySelector('#mp-new2').value;
      err.textContent = '';
      if (!old) { err.textContent = '请输入当前密码'; return; }
      if (nw.length < 5) { err.textContent = '新密码至少 5 位'; return; }
      if (nw !== nw2) { err.textContent = '两次输入的新密码不一致'; return; }
      wrap.querySelector('#mp-ok').disabled = true;
      try {
        await API.post('/auth/password', { old_password: old, new_password: nw });
        closeModal();
        toast('密码已修改');
      } catch (e) {
        err.textContent = e.message;
        wrap.querySelector('#mp-ok').disabled = false;
      }
    };
    wrap.querySelector('#mp-cancel').onclick = closeModal;
    wrap.querySelector('#mp-ok').onclick = submit;
    wrap.querySelector('#mp-new2').addEventListener('keydown', (e) => { if (e.key === 'Enter') submit(); });
    setTimeout(() => wrap.querySelector('#mp-old').focus(), 50);
  },

  openUsernameDialog() {
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="setting-item"><div class="setting-text"><div class="setting-name">新的登录名称</div>
        <div class="setting-desc">5-32 位字母/数字/._- ，修改后需重新登录</div></div>
        <div class="setting-segment"><input id="un-name" class="set-input w100" placeholder="输入新用户名"></div></div>
      <div class="setting-actions">
        <button class="btn" id="un-cancel">取消</button>
        <button class="btn btn-primary" id="un-ok">修改</button>
      </div>`;
    openModal('修改登录名称', wrap, true);
    wrap.querySelector('#un-cancel').onclick = closeModal;
    wrap.querySelector('#un-ok').onclick = async () => {
      const name = wrap.querySelector('#un-name').value.trim();
      if (!name) { toast('用户名不能为空', false); return; }
      try {
        await API.post('/auth/username', { new_username: name });
        closeModal();
        toast('登录名称已修改，请重新登录');
        localStorage.removeItem('panel_token');
        setTimeout(() => location.reload(), 800);
      } catch (e) { toast(e.message, false); }
    };
  },

  async saveSecPath(el) {
    const v = el.querySelector('#sec-path').value.trim();
    const msg = el.querySelector('#sec-msg');
    try {
      await API.put('/config', { sec_path: v });
      if (v) {
        msg.textContent = '已启用，正在跳转…';
        // 跳到 /<sec>/<当前页>，保留路径路由
        const seg = (location.pathname || '/').replace(/^\/+|\/+$/g, '').split('/')[0] || 'dashboard';
        setTimeout(() => { location.href = '/' + v.replace(/^\/+|\/+$/g, '') + '/' + seg; }, 600);
      } else {
        msg.textContent = '已关闭安全入口';
        toast('安全入口已关闭');
      }
    } catch (e) {
      msg.textContent = e.message;
    }
  },

  bindUpdate(el) {
    const urlInp = el.querySelector('#upd-url');
    const msg = el.querySelector('#upd-msg');
    API.get('/config').then(c => {
      if (urlInp) urlInp.value = c.update_url || '';
      const ver = el.querySelector('#about-ver');
      if (ver && c.version) ver.textContent = 'v' + c.version;
    }).catch(() => {});
    el.querySelector('#upd-save').onclick = async () => {
      try {
        await API.put('/config', { update_url: urlInp.value.trim() });
        toast('更新源已保存');
      } catch (e) { toast(e.message, false); }
    };
    el.querySelector('#upd-check').onclick = async () => {
      msg.textContent = '检查中…';
      try {
        const d = await API.get('/system/update/check');
        if (d.error) { msg.textContent = d.error; return; }
        if (d.has_update) {
          msg.textContent = `发现新版本 ${d.latest}（当前 ${d.current}）`;
          if (await confirmDialog('立即更新', `将从 ${d.url} 下载 v${d.latest} 并自动重启，继续？`, async () => {
            msg.textContent = '正在下载并替换，面板即将重启…';
            try {
              await API.post('/system/update/apply');
            } catch (e) { msg.textContent = e.message; return; }
            // 面板重启期间请求会失败，恢复后自动刷新页面加载新版本
            msg.textContent = '面板重启中，恢复后自动刷新…';
            const t0 = Date.now();
            const poll = setInterval(async () => {
              try {
                await fetch(API_BASE + '/lang', { cache: 'no-store' });
                clearInterval(poll);
                location.reload();
              } catch (e) {
                if (Date.now() - t0 > 90000) {
                  clearInterval(poll);
                  msg.textContent = '重启超时，请手动刷新页面';
                }
              }
            }, 2000);
          })) return;
        } else {
          // 已是最新：设计感弹窗
          const wrap = document.createElement('div');
          wrap.innerHTML = `
            <div style="text-align:center;padding:10px 0 4px">
              <div style="width:76px;height:76px;margin:0 auto 16px;border-radius:50%;background:linear-gradient(135deg,#ecfdf5,#d1fae5);display:flex;align-items:center;justify-content:center">
                <svg viewBox="0 0 24 24" width="38" height="38" fill="none" stroke="#10b981" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6 9 17l-5-5"/></svg>
              </div>
              <div style="font-size:17px;font-weight:700;color:#1e293b">已是最新版本</div>
              <div class="muted" style="margin-top:8px;font-size:13px">当前版本 <b style="color:#3b82f6">v${esc(d.current)}</b>，已是最新，无需更新</div>
            </div>
            <div style="display:flex;gap:10px;justify-content:center;margin-top:22px">
              <button class="btn" id="upd-close">关闭</button>
            </div>`;
          openModal('检查更新', wrap);
          wrap.querySelector('#upd-close').onclick = closeModal;
        }
      } catch (e) { msg.textContent = e.message; }
    };
  },

  async loadConfig(el) {
    try {
      const c = await API.get('/config');
      el.querySelector('#cfg-loading').classList.add('hidden');
      el.querySelector('#cfg-form').classList.remove('hidden');
      const lm = /^(.*):(\d+)$/.exec(c.listen || '');
      el.querySelector('#cfg-listen-addr').value = lm ? lm[1] : (c.listen || '');
      el.querySelector('#cfg-listen-port').value = lm ? lm[2] : '';
      el.querySelector('#cfg-root').value = c.file_root;
      el.querySelector('#cfg-sdk').value = c.sdk_root || '';
      el.querySelector('#cfg-site').value = c.site_dir || '';
      el.querySelector('#cfg-backup').value = c.backup_dir || '';
      const sp = el.querySelector('#sec-path');
      if (sp) sp.value = c.sec_path || '';
      const ec = el.querySelector('#sec-err-code');
      if (ec) { ec.value = String(c.sec_err_code || 404); if (ec._csSync) ec._csSync(); }
      const lg = el.querySelector('#cfg-lang');
      if (lg) { lg.value = c.lang || ''; if (lg._csSync) lg._csSync(); }
      const cp = el.querySelector('#cfg-captcha');
      if (cp) cp.classList.toggle('on', !!c.captcha);
    } catch (e) {
      el.querySelector('#cfg-loading').textContent = '加载失败: ' + e.message;
    }
  },
};
