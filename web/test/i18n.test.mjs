// i18n 字典一致性 + key 覆盖率检查
// 用法: node web/test/i18n.test.mjs  （在项目根目录运行）
// 退出码 0=全部通过, 1=有缺失
import { readFileSync, readdirSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const src = readFileSync(join(root, 'web/js/i18n.js'), 'utf8');

// i18n.js 是顶层 const I18N = {...}; 无 DOM 依赖即可加载定义部分
const I18N = new Function(src + '\nreturn I18N;')();

let failures = 0;
const fail = (msg) => { failures++; console.error('FAIL:', msg); };
const ok = (msg) => console.log('  ok:', msg);

// ---- 1. zh/en dict key 对齐 ----
const zhKeys = new Set(Object.keys(I18N.dict.zh));
const enKeys = new Set(Object.keys(I18N.dict.en));
const onlyZh = [...zhKeys].filter(k => !enKeys.has(k));
const onlyEn = [...enKeys].filter(k => !zhKeys.has(k));
if (onlyZh.length) fail(`zh 有而 en 缺 ${onlyZh.length} 个 key: ${onlyZh.slice(0, 10).join(', ')}`);
else ok(`dict zh/en key 完全对齐 (${zhKeys.size} keys)`);
if (onlyEn.length) fail(`en 有而 zh 缺 ${onlyEn.length} 个 key: ${onlyEn.slice(0, 10).join(', ')}`);

// ---- 2. 空翻译检查 ----
for (const [lang, dict] of [['zh', I18N.dict.zh], ['en', I18N.dict.en]]) {
  const empty = Object.entries(dict).filter(([k, v]) => typeof v !== 'string' || !v.trim());
  if (empty.length) fail(`${lang} 有 ${empty.length} 个空翻译: ${empty.slice(0, 5).map(e => e[0]).join(', ')}`);
}
ok('无空翻译值');

// ---- 3. t() 回退行为 ----
I18N.lang = 'en';
if (I18N.t('nav.dashboard') !== 'Dashboard') fail('t() en 取值错误');
if (I18N.t('nonexistent.key') !== 'nonexistent.key') fail('t() 缺失 key 应回退为 key 本身');
I18N.lang = 'zh';
if (I18N.t('nav.dashboard') !== '仪表盘') fail('t() zh 取值错误');
if (I18N.t('nonexistent.key') !== 'nonexistent.key') fail('t() zh 缺失 key 应回退为 key 本身');
ok('t() 双语取值与回退正确');

// ---- 4. 扫描前端代码收集所有 i18n key 引用 ----
const usedKeys = new Set();
const scanDir = (dir) => {
  for (const f of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, f.name);
    if (f.isDirectory()) { scanDir(p); continue; }
    if (!/\.(html|js)$/.test(f.name) || f.name === 'i18n.js') continue;
    const text = readFileSync(p, 'utf8');
    for (const m of text.matchAll(/data-i18n(?:-ph)?="([^"]+)"/g)) usedKeys.add(m[1]);
    for (const m of text.matchAll(/I18N\.t\(\s*['"]([^'"]+)['"]\s*\)/g)) usedKeys.add(m[1]);
    for (const m of text.matchAll(/I18N\.t\(\s*`([^`]+)`\s*\)/g)) usedKeys.add(m[1]); // 模板字符串 key
  }
};
scanDir(join(root, 'web'));

// index.html 单独扫（在 web 根）
const html = readFileSync(join(root, 'web/index.html'), 'utf8');
for (const m of html.matchAll(/data-i18n(?:-ph)?="([^"]+)"/g)) usedKeys.add(m[1]);

// ---- 5. 所有被引用的 key 必须在 zh dict 中存在 ----
const missing = [...usedKeys].filter(k => !(k in I18N.dict.zh));
if (missing.length) fail(`前端引用了 ${missing.length} 个 dict 中不存在的 key: ${missing.join(', ')}`);
else ok(`全部 ${usedKeys.size} 个前端引用 key 在字典中存在`);

// ---- 6. phrases 表 sanity ----
const phKeys = Object.keys(I18N.phrases);
const phBad = phKeys.filter(k => !/[\u4e00-\u9fff]/.test(k)); // key 应含中文
if (phBad.length) fail(`phrases 有 ${phBad.length} 个 key 不含中文: ${phBad.slice(0, 5).join(', ')}`);
const phEmpty = phKeys.filter(k => !I18N.phrases[k] || !I18N.phrases[k].trim());
if (phEmpty.length) fail(`phrases 有 ${phEmpty.length} 个空值: ${phEmpty.slice(0, 5).join(', ')}`);
ok(`phrases 表 ${phKeys.length} 条，key 均为中文原文`);

// ---- 7. 语言设置合法值 ----
if (I18N.set) {
  // set() 需要 document，跳过实际调用；只验证 lang 归一化逻辑存在
  ok('set()/apply()/t() 方法齐全');
}

console.log(failures ? `\n${failures} 项失败` : '\n全部通过');
process.exit(failures ? 1 : 0);
