// Windows 高 DPI 缩放补偿：系统缩放 125%/150% 等会使 devicePixelRatio>1，
// CSS 视口被压缩导致布局溢出。命中常见缩放档位时反向 zoom 还原视口尺寸，
// 使 Windows 下的布局与 Linux 100% 缩放一致。浏览器自身缩放不匹配档位时不干预。
// 必须是外部文件：页面 CSP 为 script-src 'self'，内联脚本会被拦截。
// 多显示器不同缩放时 DPR 会变化，通过 resize 事件重新计算。
(function () {
  var el = document.documentElement;
  function apply() {
    try {
      var dpr = window.devicePixelRatio || 1;
      var s = 0;
      if (/Windows/i.test(navigator.userAgent) && dpr >= 1.1) {
        var scales = [1.25, 1.5, 1.75, 2, 2.25, 2.5, 3];
        for (var i = 0; i < scales.length; i++) {
          if (Math.abs(dpr - scales[i]) < 0.04) { s = scales[i]; break; }
        }
      }
      var z = s > 1 ? (1 / s).toFixed(4) : '';
      if (el.style.zoom !== z) el.style.zoom = z;
    } catch (e) {}
  }
  apply();
  var t = null;
  window.addEventListener('resize', function () {
    clearTimeout(t);
    t = setTimeout(apply, 150);
  });
  // 启动页兜底：window.load 时若 splash 仍在（JS 部分失败）也移除，避免永久遮挡
  window.addEventListener('load', function () {
    var s = document.getElementById('boot-splash');
    if (s) { s.classList.add('hide'); setTimeout(function () { s.remove(); }, 350); }
  });
})();

// 安全入口前缀：<meta name="sec-path"> 由后端注入（未启用时为空）。
// 后端要求未登录请求必须带前缀才能访问 /api/*，因此所有 API 绝对路径
// 都从这里取值；必须在 i18n.js 之前定义（本文件在 <head> 中最先加载）。
window.API_BASE = (function () {
  var m = document.querySelector('meta[name="sec-path"]');
  var p = ((m && m.getAttribute('content')) || '').replace(/^\/+|\/+$/g, '');
  return (p ? '/' + p : '') + '/api';
})();
