package api

import (
	"net/http"
	"strconv"
)

// 统一的状态页（错误/成功）：内联 SVG 图标 + 渐变背景卡片，
// 无外部资源依赖。配色规则：2xx 绿、4xx 蓝、5xx 红。

const pageStyle = `*{margin:0;padding:0;box-sizing:border-box}
body{font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;background:linear-gradient(135deg,#dbeafe 0%,#f1f5f9 50%,#d1fae5 100%)}
.box{text-align:center;background:rgba(255,255,255,.92);backdrop-filter:blur(8px);border:1px solid rgba(255,255,255,.6);border-radius:20px;padding:56px 64px;box-shadow:0 20px 60px rgba(15,23,42,.10);max-width:520px;width:100%}
.icon{width:88px;height:88px;margin:0 auto 20px;border-radius:50%;display:flex;align-items:center;justify-content:center}
.icon svg{width:44px;height:44px}
.e4xx .icon{background:#eff6ff;color:#3b82f6}
.e5xx .icon{background:#fef2f2;color:#ef4444}
.ok .icon{background:#ecfdf5;color:#10b981}
.code{font-size:76px;font-weight:800;line-height:1;letter-spacing:-2px}
.e4xx .code{color:#3b82f6}
.e5xx .code{color:#ef4444}
.ok .code{color:#10b981}
h2{font-size:20px;margin:14px 0 10px;color:#1e293b;font-weight:700}
p{color:#64748b;font-size:14.5px;line-height:1.8}
a.btn{display:inline-block;margin-top:26px;padding:11px 32px;background:#3b82f6;color:#fff;border-radius:10px;text-decoration:none;font-size:14px;font-weight:500;transition:background .15s,transform .15s}
a.btn:hover{background:#2563eb;transform:translateY(-1px)}`

// 内联 SVG 图标（24x24 viewBox，stroke=currentColor）
var (
	svgSearch = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/><path d="M8.5 11h5"/></svg>`
	svgLock   = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="4.5" y="10.5" width="15" height="10" rx="2.5"/><path d="M8 10.5V7.5a4 4 0 0 1 8 0v3"/><circle cx="12" cy="15.5" r="1.4" fill="currentColor" stroke="none"/></svg>`
	svgBan    = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="m5.6 5.6 12.8 12.8"/></svg>`
	svgAlert  = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3.5 2.8 19.5h18.4L12 3.5Z"/><path d="M12 10v4.5"/><circle cx="12" cy="17" r=".6" fill="currentColor" stroke="none"/></svg>`
	svgClock  = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 7v5.2l3.4 2"/></svg>`
	svgGauge  = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 14a8 8 0 1 1 16 0"/><path d="m12 14 4-4.5"/><circle cx="12" cy="14" r="1.4" fill="currentColor" stroke="none"/></svg>`
	svgServer = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="4" width="17" height="7" rx="2"/><rect x="3.5" y="13" width="17" height="7" rx="2"/><path d="M7 7.5h.01M7 16.5h.01"/></svg>`
	svgCheck  = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="m8 12.5 2.8 2.8L16.5 9"/></svg>`
)

// statusPage 渲染统一状态页：cls 决定配色（e4xx/e5xx/ok），lang 决定 <html lang>。
func statusPage(cls string, code int, icon, title, msg, lang string) string {
	return `<!DOCTYPE html><html lang="` + lang + `"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>` + title + `</title><style>` + pageStyle + `</style></head><body><div class="box ` + cls + `"><div class="icon">` + icon + `</div><div class="code">` + strconv.Itoa(code) + `</div><h2>` + title + `</h2><p>` + msg + `</p></div></body></html>`
}

// errMeta 按状态码给出图标/标题/提示，lang 为 "zh" 或 "en"。
func errMeta(code int, lang string) (icon, title, msg string) {
	en := lang != "zh"
	switch code {
	case 400:
		if en {
			return svgAlert, "Bad Request", "The request could not be understood by the server"
		}
		return svgAlert, "错误请求", "请求无法被服务器理解"
	case 401:
		if en {
			return svgLock, "Unauthorized", "Please log in to continue"
		}
		return svgLock, "未登录", "请先登录后再访问"
	case 403:
		if en {
			return svgBan, "Forbidden", "You don't have permission to access this address"
		}
		return svgBan, "禁止访问", "您没有权限访问该地址"
	case 404:
		if en {
			return svgSearch, "Not Found", "The address does not exist or the security entrance path is incorrect"
		}
		return svgSearch, "页面不存在", "您访问的地址不存在或安全入口路径不正确"
	case 405:
		if en {
			return svgBan, "Method Not Allowed", "This address does not support the request method"
		}
		return svgBan, "方法不允许", "该地址不支持当前请求方式"
	case 408:
		if en {
			return svgClock, "Request Timeout", "The server timed out waiting for the request, please retry"
		}
		return svgClock, "请求超时", "服务器等待请求超时，请重试"
	case 429:
		if en {
			return svgGauge, "Too Many Requests", "Too many requests, please try again later"
		}
		return svgGauge, "请求过于频繁", "请求过于频繁，请稍后再试"
	}
	if code >= 500 {
		if en {
			return svgServer, "Internal Server Error", "The server encountered an error while processing your request, please retry later or check the logs"
		}
		return svgServer, "服务器内部错误", "服务器处理请求时发生错误，请稍后重试或查看日志"
	}
	if en {
		return svgAlert, "Access Denied", "The address does not exist or the security entrance path is incorrect"
	}
	return svgAlert, "访问被拒绝", "您访问的地址不存在或安全入口路径不正确"
}

// errPageHTML 按真实状态码渲染错误页：4xx 蓝色、5xx 红色。
func errPageHTML(code int, lang string) string {
	cls := "e4xx"
	if code >= 500 {
		cls = "e5xx"
	}
	icon, title, msg := errMeta(code, lang)
	return statusPage(cls, code, icon, title, msg, lang)
}

func (s *Server) serveErrorPage(w http.ResponseWriter, code int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if code == 444 { // nginx 风格：仅状态行，不返回正文
		return
	}
	_, _ = w.Write([]byte(errPageHTML(code, s.effectiveLang())))
}

func (s *Server) handleSuccessPage(w http.ResponseWriter, r *http.Request) {
	lang := s.effectiveLang()
	msg := r.URL.Query().Get("msg")
	if msg == "" {
		if lang == "zh" {
			msg = "操作成功"
		} else {
			msg = "Operation successful"
		}
	}
	title := "操作成功"
	if lang != "zh" {
		title = "Success"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(statusPage("ok", 200, svgCheck, title, msg, lang)))
}
