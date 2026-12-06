// 零依赖 CDP 浏览器核验：用缓存的 chrome-headless-shell 真实加载 goweb 页面，
// 验证 boot.js 在真实浏览器里的内联复用与降级重取行为。
// 用法: node browser-check.mjs <cdpBase> <reportJsonPath> [screenshotPngPath]
import fs from 'node:fs';

const cdpBase = process.argv[2] || 'http://127.0.0.1:19222';
const reportPath = process.argv[3] || '/tmp/browser-check.json';
const shotPath = process.argv[4] || '';
const shotGrayPath = process.argv[5] || '';
const origin = process.env.ORIGIN || 'http://127.0.0.1:18080';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function getPageWs() {
  for (let i = 0; i < 60; i++) {
    try {
      const list = await (await fetch(cdpBase + '/json')).json();
      const page = list.find((t) => t.type === 'page' && t.webSocketDebuggerUrl);
      if (page) return page.webSocketDebuggerUrl;
    } catch { /* devtools 还没起来 */ }
    await sleep(250);
  }
  throw new Error('CDP endpoint not ready: ' + cdpBase);
}

const wsUrl = await getPageWs();
const ws = new WebSocket(wsUrl);
await new Promise((resolve, reject) => {
  ws.addEventListener('open', resolve, { once: true });
  ws.addEventListener('error', reject, { once: true });
});

let nextId = 0;
const pending = new Map();
const eventHooks = [];
const refetchHits = [];
const consoleErrors = [];
const pageExceptions = [];

ws.addEventListener('message', (ev) => {
  const msg = JSON.parse(ev.data);
  if (msg.id && pending.has(msg.id)) {
    const p = pending.get(msg.id);
    pending.delete(msg.id);
    if (msg.error) p.reject(new Error(JSON.stringify(msg.error)));
    else p.resolve(msg.result);
    return;
  }
  if (msg.method === 'Network.requestWillBeSent') {
    const url = msg.params.request?.url || '';
    if (url.includes('/api/boot-state')) refetchHits.push(url);
  }
  if (msg.method === 'Runtime.consoleAPICalled' && msg.params.type === 'error') {
    consoleErrors.push(msg.params.args?.map((a) => a.value || a.description || '').join(' '));
  }
  if (msg.method === 'Runtime.exceptionThrown') {
    pageExceptions.push(msg.params.exceptionDetails?.text || 'exception');
  }
  for (const h of eventHooks) h(msg);
});

function send(method, params = {}) {
  const id = ++nextId;
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });
}

function waitEvent(method, timeoutMs = 8000) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      ws.removeEventListener('message', handler);
      reject(new Error('等待事件超时: ' + method));
    }, timeoutMs);
    const handler = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.method === method) {
        clearTimeout(timer);
        ws.removeEventListener('message', handler);
        resolve(msg.params);
      }
    };
    ws.addEventListener('message', handler);
  });
}

async function evalJS(expression) {
  const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
  if (r.exceptionDetails) {
    throw new Error('JS 求值异常: ' + JSON.stringify(r.exceptionDetails));
  }
  return r.result.value;
}

await send('Page.enable');
await send('Runtime.enable');
await send('Network.enable');
await send('Page.addScriptToEvaluateOnNewDocument', {
  // 事件由 document 派发；只在 document 上记录一次（目标阶段必然触发）。
  source: `window.__hydEvents=[];
    document.addEventListener('boot:hydrated', function(e){
      window.__hydEvents.push(e.detail && e.detail.source);
    });`
});

async function scenario(name, path, expect) {
  refetchHits.length = 0;
  const loadP = waitEvent('Page.loadEventFired');
  await send('Page.navigate', { url: origin + path });
  await loadP;
  await sleep(900); // 等 defer boot.js 执行与可能的 fetch 回落
  const cls = await evalJS(`document.querySelector('#cta') && document.querySelector('#cta').className`);
  const bg = await evalJS(`(() => { const el = document.querySelector('#cta'); return el ? getComputedStyle(el).backgroundColor : null; })()`);
  const variant = await evalJS(`window.__BOOT_STATE__ ? window.__BOOT_STATE__.ui.cta.variant : null`);
  const user = await evalJS(`document.querySelector('.user') && document.querySelector('.user').textContent`);
  const hydEvents = await evalJS(`window.__hydEvents`);
  const result = {
    name, path,
    ctaClass: cls,
    ctaBgColor: bg,
    bootVariant: variant,
    userText: user,
    hydEvents,
    refetchRequests: refetchHits.length,
    refetchUrls: [...refetchHits],
    consoleErrors: [...consoleErrors],
    pageExceptions: [...pageExceptions],
    pass: true,
    checks: []
  };
  const check = (label, ok, detail) => {
    result.checks.push({ label, ok, detail: detail ?? null });
    if (!ok) result.pass = false;
  };
  check('按钮 class 符合预期投影', cls === expect.cls, cls);
  check('按钮计算背景色符合变体颜色', bg === expect.bg, bg);
  check('window.__BOOT_STATE__ 变体符合预期', variant === expect.variant, String(variant));
  check('水合事件来源', JSON.stringify(hydEvents) === JSON.stringify(expect.hydSource), JSON.stringify(hydEvents));
  check('重取次数', refetchHits.length === expect.refetch, String(refetchHits.length));
  check('无页面 JS 异常', pageExceptions.length === 0, JSON.stringify(pageExceptions));
  check('无 console error', consoleErrors.length === 0, JSON.stringify(consoleErrors));
  return result;
}

const BLUE_BG = 'rgb(26, 115, 232)';
const GRAY_BG = 'rgb(154, 160, 166)';

const results = [];
results.push(await scenario('inline-blue', '/', {
  cls: 'btn btn--blue', bg: BLUE_BG, variant: 'blue', hydSource: ['inline'], refetch: 0
}));

if (shotPath) {
  const shot = await send('Page.captureScreenshot', { format: 'png' });
  fs.writeFileSync(shotPath, Buffer.from(shot.data, 'base64'));
}

results.push(await scenario('inline-gray', '/?variant=gray', {
  cls: 'btn btn--gray', bg: GRAY_BG, variant: 'gray', hydSource: ['inline'], refetch: 0
}));

if (shotGrayPath) {
  const shotGray = await send('Page.captureScreenshot', { format: 'png' });
  fs.writeFileSync(shotGrayPath, Buffer.from(shotGray.data, 'base64'));
}

results.push(await scenario('fault-version-refetch', '/?bootfault=version', {
  cls: 'btn btn--blue', bg: BLUE_BG, variant: 'blue', hydSource: ['refetch'], refetch: 1
}));

results.push(await scenario('fault-parse-refetch', '/?bootfault=parse', {
  cls: 'btn btn--blue', bg: BLUE_BG, variant: 'blue', hydSource: ['refetch'], refetch: 1
}));

const report = {
  at: new Date().toISOString(),
  browser: 'chrome-headless-shell (CDP)',
  origin,
  scenarios: results
};
fs.writeFileSync(reportPath, JSON.stringify(report, null, 2) + '\n');

const allPass = results.every((r) => r.pass);
for (const r of results) {
  console.log(`[${r.pass ? 'PASS' : 'FAIL'}] ${r.name}: class=${r.ctaClass} variant=${r.bootVariant} hyd=${JSON.stringify(r.hydEvents)} refetch=${r.refetchRequests}`);
  for (const c of r.checks) if (!c.ok) console.log(`   ✗ ${c.label}: ${c.detail}`);
}
console.log('report ->', reportPath);
ws.close();
process.exit(allPass ? 0 : 1);
