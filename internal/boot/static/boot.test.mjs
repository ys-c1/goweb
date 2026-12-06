// boot.js 的运行时行为测试：用最小 DOM/fetch 桩真实加载并执行同一份
// 被 go:embed 分发的 static/boot.js，覆盖内联复用、三类不可读降级、
// 重取一次、重取仍坏则保留 SSR DOM。
// 运行：node --test internal/boot/static/boot.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const require = createRequire(import.meta.url);
const here = path.dirname(fileURLToPath(import.meta.url));
const Boot = require(path.join(here, 'boot.js'));

const GOOD_ENV = {
  v: 1,
  schema: 'goweb.boot/v1',
  data: {
    route: { path: '/signup', params: {} },
    session: { authenticated: true, user: 'ann' },
    ui: { theme: 'light', cta: { variant: 'blue' } },
    form: { signup: { values: { email: 'ann@example.com' }, errors: {} } }
  }
};

function makeEl(spec = {}) {
  const classes = new Set(spec.initialClasses || []);
  const attrs = { ...(spec.attrs || {}) };
  return {
    tagName: spec.tag || 'BUTTON',
    textContent: spec.textContent ?? '',
    _classes: classes,
    _attrs: attrs,
    getAttribute(name) {
      return Object.prototype.hasOwnProperty.call(attrs, name) ? attrs[name] : null;
    },
    setAttribute(name, value) { attrs[name] = String(value); },
    removeAttribute(name) { delete attrs[name]; },
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      contains(c) { return classes.has(c); },
      values() { return [...classes]; }
    }
  };
}

function makeDoc({ json = null, nodes = [] } = {}) {
  const dispatched = [];
  const stateEl = json === null ? null : { textContent: json };
  return {
    readyState: 'complete',
    dispatched,
    getElementById(id) { return id === Boot.TAG_ID ? stateEl : null; },
    querySelectorAll(sel) { return sel === '[data-bind]' ? nodes : []; },
    addEventListener() {},
    dispatchEvent(ev) { dispatched.push(ev); return true; }
  };
}

function ctaNode(initial = ['btn', 'btn--gray']) {
  return makeEl({
    initialClasses: initial,
    attrs: {
      'data-bind': 'ui.cta.variant',
      'data-bind-mode': 'class',
      'data-bind-map': JSON.stringify({ gray: 'btn--gray', blue: 'btn--blue' })
    }
  });
}

function userNode() {
  return makeEl({ tag: 'SPAN', textContent: '', attrs: { 'data-bind': 'session.user' } });
}

function authNode() {
  return makeEl({
    tag: 'INPUT',
    attrs: { 'data-bind': 'session.authenticated', 'data-bind-mode': 'attr', 'data-bind-attr': 'disabled' }
  });
}

test('合法内联信封：直接复用快照应用绑定，不发起重取', async () => {
  const cta = ctaNode();
  const user = userNode();
  const auth = authNode();
  const doc = makeDoc({ json: JSON.stringify(GOOD_ENV), nodes: [cta, user, auth] });
  let fetchCalls = 0;
  const res = await Boot.start({ document: doc, fetch: async () => { fetchCalls++; throw new Error('不应请求'); } });

  assert.equal(res.source, 'inline');
  assert.deepEqual(res.applied, ['ui.cta.variant', 'session.user', 'session.authenticated']);
  assert.ok(cta._classes.has('btn--blue'), 'CTA 应收敛到信封中的 blue class');
  assert.ok(!cta._classes.has('btn--gray'), '旧的 gray class 应被移除');
  assert.equal(user.textContent, 'ann');
  assert.equal(auth.getAttribute('disabled'), 'disabled');
  assert.equal(fetchCalls, 0, '内联合法时不得重取');
  assert.equal(doc.dispatched[0].type, 'boot:hydrated');
  assert.equal(doc.dispatched[0].detail.source, 'inline');
});

test('JSON 损坏：重取恰好一次并应用服务端快照', async () => {
  const cta = ctaNode();
  const doc = makeDoc({ json: '{损坏的JSON', nodes: [cta] });
  let calls = 0;
  const fetchMock = async (url, opts) => {
    calls++;
    assert.equal(url, Boot.ENDPOINT);
    assert.equal(opts.headers.Accept, 'application/json');
    return { ok: true, status: 200, async json() { return GOOD_ENV; } };
  };
  const res = await Boot.start({ document: doc, fetch: fetchMock });
  assert.equal(res.source, 'refetch');
  assert.equal(calls, 1, '降级重取只能一次');
  assert.ok(cta._classes.has('btn--blue'));
  assert.ok(!cta._classes.has('btn--gray'));
});

test('未知版本 v=99：版本门控触发重取', async () => {
  const cta = ctaNode();
  const future = { v: 99, schema: 'goweb.boot/v2', data: GOOD_ENV.data };
  const doc = makeDoc({ json: JSON.stringify(future), nodes: [cta] });
  let calls = 0;
  const res = await Boot.start({
    document: doc,
    fetch: async () => { calls++; return { ok: true, async json() { return GOOD_ENV; } }; }
  });
  assert.equal(res.source, 'refetch');
  assert.equal(calls, 1);
  assert.ok(cta._classes.has('btn--blue'));
});

test('缺少 data：判为结构非法并重取', async () => {
  const doc = makeDoc({ json: JSON.stringify({ v: 1, schema: 'goweb.boot/v1' }), nodes: [ctaNode()] });
  let calls = 0;
  const res = await Boot.start({
    document: doc,
    fetch: async () => { calls++; return { ok: true, async json() { return GOOD_ENV; } }; }
  });
  assert.equal(res.source, 'refetch');
  assert.equal(calls, 1);
});

test('缺少内联标签：直接走重取', async () => {
  const doc = makeDoc({ json: null, nodes: [ctaNode()] });
  let calls = 0;
  const res = await Boot.start({
    document: doc,
    fetch: async () => { calls++; return { ok: true, async json() { return GOOD_ENV; } }; }
  });
  assert.equal(res.source, 'refetch');
  assert.equal(calls, 1);
});

test('重取仍返回未知版本：保留 SSR DOM，不再重试', async () => {
  const cta = ctaNode(); // 初始 gray，模拟服务端首屏
  const doc = makeDoc({ json: '{bad', nodes: [cta] });
  let calls = 0;
  const res = await Boot.start({
    document: doc,
    fetch: async () => { calls++; return { ok: true, status: 200, async json() { return { v: 42, data: {} }; } }; }
  });
  assert.equal(res.source, 'ssr-dom');
  assert.equal(calls, 1, '重取不可读也不得循环');
  assert.ok(cta._classes.has('btn--gray'), '应保留服务端首屏 gray 样式');
  assert.ok(!cta._classes.has('btn--blue'));
});

test('重取网络失败：兜底保留 SSR DOM 且不抛异常', async () => {
  const cta = ctaNode();
  const doc = makeDoc({ json: '{}', nodes: [cta] });
  const res = await Boot.start({
    document: doc,
    fetch: async () => { throw new Error('network down'); }
  });
  assert.equal(res.source, 'ssr-dom');
  assert.match(res.reason, /refetch-failed/);
  assert.ok(cta._classes.has('btn--gray'));
});

test('validateEnvelope 版本集合与 Go 侧 Version 一致', () => {
  assert.equal(Boot.SUPPORTED_VERSIONS.includes(1), true);
  assert.equal(Boot.validateEnvelope({ v: 1, data: {} }).ok, true);
  assert.equal(Boot.validateEnvelope({ v: 2, data: {} }).reason, 'version');
  assert.equal(Boot.validateEnvelope({ v: 1 }).reason, 'shape');
  assert.equal(Boot.validateEnvelope(null).reason, 'shape');
});
