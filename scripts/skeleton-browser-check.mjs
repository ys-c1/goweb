// 零依赖 CDP 浏览器核验：用缓存的 chrome-headless-shell 真实加载 skelweb，
// 验证骨架延迟门、优先级顺序、片段渐进替换与控制台无错误。
//
// 用法：
//   chrome-headless-shell --headless --no-sandbox --disable-gpu \
//     --remote-debugging-port=19222 about:blank   # 缺系统库时加 LD_LIBRARY_PATH
//   node scripts/skeleton-browser-check.mjs \
//     http://127.0.0.1:19222 artifacts/skeleton-delay/browser-check.json \
//     artifacts/skeleton-delay/page-ssr-skeleton.png \
//     artifacts/skeleton-delay/page-ssr-final.png \
//     artifacts/skeleton-delay/page-csr-skeleton.png
//
// 环境变量 ORIGIN 可改服务器地址（默认 http://127.0.0.1:18090）。
import fs from 'node:fs';

const cdpBase = process.argv[2] || 'http://127.0.0.1:19222';
const reportPath = process.argv[3] || '/tmp/skeleton-browser-check.json';
const ssrEarlyPng = process.argv[4] || '';
const ssrFinalPng = process.argv[5] || '';
const csrEarlyPng = process.argv[6] || '';
const origin = process.env.ORIGIN || 'http://127.0.0.1:18090';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function getPageWs() {
  for (let i = 0; i < 80; i++) {
    try {
      const list = await (await fetch(cdpBase + '/json')).json();
      const page = list.find((t) => t.type === 'page' && t.webSocketDebuggerUrl);
      if (page) return page.webSocketDebuggerUrl;
    } catch { /* devtools 未就绪 */ }
    await sleep(250);
  }
  throw new Error('CDP endpoint not ready: ' + cdpBase);
}

const ws = new WebSocket(await getPageWs());
await new Promise((resolve, reject) => {
  ws.addEventListener('open', resolve, { once: true });
  ws.addEventListener('error', reject, { once: true });
});

let nextId = 0;
const pending = new Map();
const consoleErrors = [];
const pageExceptions = [];
const blockRequests = [];

ws.addEventListener('message', (ev) => {
  const msg = JSON.parse(ev.data);
  if (msg.id && pending.has(msg.id)) {
    const p = pending.get(msg.id);
    pending.delete(msg.id);
    if (msg.error) p.reject(new Error(JSON.stringify(msg.error)));
    else p.resolve(msg.result);
    return;
  }
  if (msg.method === 'Runtime.consoleAPICalled' && msg.params.type === 'error') {
    consoleErrors.push(msg.params.args?.map((a) => a.value || a.description || '').join(' '));
  }
  if (msg.method === 'Runtime.exceptionThrown') {
    pageExceptions.push(msg.params.exceptionDetails?.text || 'exception');
  }
  if (msg.method === 'Network.requestWillBeSent') {
    const url = msg.params.request?.url || '';
    if (url.includes('/blocks/')) blockRequests.push(url.replace(origin, ''));
  }
});

function cdp(method, params = {}) {
  const id = ++nextId;
  ws.send(JSON.stringify({ id, method, params }));
  return new Promise((resolve, reject) => pending.set(id, { resolve, reject }));
}

async function evaluate(expr) {
  const r = await cdp('Runtime.evaluate', { expression: expr, returnByValue: true });
  if (r.exceptionDetails) throw new Error('evaluate failed: ' + JSON.stringify(r.exceptionDetails));
  return r.result.value;
}

async function shot(path) {
  if (!path) return null;
  const r = await cdp('Page.captureScreenshot', { format: 'png', captureBeyondViewport: true });
  fs.writeFileSync(path, Buffer.from(r.data, 'base64'));
  return path;
}

function pageState() {
  return evaluate(`(() => ({
    order: [...document.querySelectorAll('.gw-block')].map(s => s.dataset.block),
    states: [...document.querySelectorAll('.gw-block')].map(s => s.dataset.state),
    skeletonCount: document.querySelectorAll('.gw-skel').length,
    emptyCount: document.querySelectorAll('.gw-empty').length,
    errorCount: document.querySelectorAll('.gw-error').length,
    hasRuntime: !!(window.GowebSkel && window.GowebSkel.shouldShowSkeleton),
    cfg: window.__SKEL_CFG__ || null,
    feedRows: document.querySelectorAll('.gw-feed__row').length,
    recCards: document.querySelectorAll('.gw-rec-card').length
  }))()`);
}

const checks = [];
function check(label, ok, detail) {
  checks.push({ label, ok: !!ok, detail: String(detail ?? '') });
  if (!ok) console.error('FAIL:', label, detail);
}

await cdp('Page.enable');
await cdp('Runtime.enable');
await cdp('Network.enable');
await cdp('Emulation.setDeviceMetricsOverride', { width: 1280, height: 1000, deviceScaleFactor: 1, mobile: false });

const report = { at: new Date().toISOString(), browser: 'chrome-headless-shell (CDP)', origin, scenarios: [] };

// ---- 场景 1：SSR 默认模式，早帧应见骨架，晚帧全部替换为真实内容 ----
await cdp('Page.navigate', { url: origin + '/' });
await sleep(550);
const ssrEarly = await pageState();
await shot(ssrEarlyPng);
await sleep(1900);
const ssrFinal = await pageState();
await shot(ssrFinalPng);

const expectedOrder = ['nav', 'hero', 'stats', 'feed', 'recommend', 'activity', 'footer'];
check('SSR 区块顺序按优先级', JSON.stringify(ssrFinal.order) === JSON.stringify(expectedOrder), ssrFinal.order.join(','));
check('SSR 运行时已加载且决策函数存在', ssrFinal.hasRuntime, ssrFinal.cfg);
check('SSR 早帧存在骨架（feed/recommend 未返回）', ssrEarly.skeletonCount >= 5, 'early gw-skel=' + ssrEarly.skeletonCount);
check('SSR 晚帧骨架全部被片段替换', ssrFinal.skeletonCount === 0, 'final gw-skel=' + ssrFinal.skeletonCount);
check('SSR feed 真实 5 行', ssrFinal.feedRows === 5, 'feedRows=' + ssrFinal.feedRows);
check('SSR recommend 真实 3 卡', ssrFinal.recCards === 3, 'recCards=' + ssrFinal.recCards);
check('SSR activity 空状态可见', ssrFinal.emptyCount >= 1, 'empty=' + ssrFinal.emptyCount);
check('SSR 无错误兜底', ssrFinal.errorCount === 0, 'error=' + ssrFinal.errorCount);
check('SSR 触发了 feed/recommend 片段请求',
  blockRequests.some((u) => u.includes('/blocks/feed')) && blockRequests.some((u) => u.includes('/blocks/recommend')),
  [...new Set(blockRequests)].join(' '));
check('SSR 无 console error', consoleErrors.length === 0, consoleErrors.join(' | '));
check('SSR 无页面异常', pageExceptions.length === 0, pageExceptions.join(' | '));
report.scenarios.push({ name: 'ssr-priority-stream', early: ssrEarly, final: ssrFinal, screenshots: [ssrEarlyPng, ssrFinalPng].filter(Boolean), pass: checks.slice(-11).every((c) => c.ok) });

// ---- 场景 2：CSR 延迟门控模式，骨架由 JS 到 d=150ms 注入，随后同样替换 ----
blockRequests.length = 0;
consoleErrors.length = 0;
pageExceptions.length = 0;
await cdp('Page.navigate', { url: origin + '/?mode=csr' });
await sleep(750);
const csrEarly = await pageState();
await shot(csrEarlyPng);
await sleep(1900);
const csrFinal = await pageState();
const csrChecksStart = checks.length;
check('CSR 配置为 csr/delay=150', csrFinal.cfg && csrFinal.cfg.mode === 'csr' && csrFinal.cfg.delayMS === 150, JSON.stringify(csrFinal.cfg));
check('CSR 门控后早帧注入了骨架', csrEarly.skeletonCount >= 5, 'early gw-skel=' + csrEarly.skeletonCount);
check('CSR 晚帧同样全部替换', csrFinal.skeletonCount === 0 && csrFinal.feedRows === 5, `skel=${csrFinal.skeletonCount} feed=${csrFinal.feedRows}`);
check('CSR 无 console error', consoleErrors.length === 0, consoleErrors.join(' | '));
check('CSR 无页面异常', pageExceptions.length === 0, pageExceptions.join(' | '));
report.scenarios.push({ name: 'csr-delay-gate', early: csrEarly, final: csrFinal, screenshot: csrEarlyPng, pass: checks.slice(csrChecksStart).every((c) => c.ok) });

report.checks = checks;
report.consoleErrors = consoleErrors;
report.pageExceptions = pageExceptions;
report.pass = checks.every((c) => c.ok);
fs.mkdirSync(reportPath.slice(0, reportPath.lastIndexOf('/')), { recursive: true });
fs.writeFileSync(reportPath, JSON.stringify(report, null, 2) + '\n');
console.log(JSON.stringify({ pass: report.pass, checks: checks.length, failed: checks.filter((c) => !c.ok).map((c) => c.label) }, null, 2));
ws.close();
process.exit(report.pass ? 0 : 1);
