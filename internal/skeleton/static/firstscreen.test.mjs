// Node 真实执行 firstscreen.js 的纯决策用例（由 Go 测试 TestRuntimeJS 调起，
// 也可直接 `node --test internal/skeleton/static/firstscreen.test.mjs`）。
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const sk = require("./firstscreen.js");

test("延迟门：未到 d 不显示骨架，到达 d 且未就绪才显示", () => {
  const d = 150;
  assert.equal(sk.shouldShowSkeleton({ delayMS: d, elapsedMS: 0, ready: false }), false);
  assert.equal(sk.shouldShowSkeleton({ delayMS: d, elapsedMS: 149, ready: false }), false);
  assert.equal(sk.shouldShowSkeleton({ delayMS: d, elapsedMS: 150, ready: false }), true);
  assert.equal(sk.shouldShowSkeleton({ delayMS: d, elapsedMS: 5000, ready: false }), true);
});

test("延迟门：数据在门内到达（ready）则骨架永不出现", () => {
  assert.equal(sk.shouldShowSkeleton({ delayMS: 150, elapsedMS: 10, ready: true }), false);
  assert.equal(sk.shouldShowSkeleton({ delayMS: 150, elapsedMS: 9999, ready: true }), false);
});

test("延迟门与 Go DelayModel.Gate 默认值口径一致（DefaultDelayMS=150）", () => {
  assert.equal(sk.DEFAULT_DELAY_MS, 150);
  const gate = (elapsed, ready) => sk.shouldShowSkeleton({ delayMS: 150, elapsedMS: elapsed, ready });
  assert.deepEqual([0, 99, 100, 149, 150, 250].map((t) => gate(t, false)),
    [false, false, false, false, true, true]);
});

test("mergeConfig 兜底非法配置并识别 csr 模式", () => {
  assert.deepEqual(sk.mergeConfig(null), { delayMS: 150, mode: "ssr" });
  assert.deepEqual(sk.mergeConfig({ delayMS: 200, mode: "csr" }), { delayMS: 200, mode: "csr" });
  assert.equal(sk.mergeConfig({ delayMS: 0 }).delayMS, 150);
  assert.equal(sk.mergeConfig({ mode: "weird" }).mode, "ssr");
});

test("orderHosts 按 data-priority 降序稳定排序", () => {
  const hosts = [
    { dataset: { priority: "10" }, name: "footer" },
    { dataset: { priority: "100" }, name: "nav" },
    { dataset: { priority: "70" }, name: "feed" },
    { dataset: { priority: "90" }, name: "hero" },
    { dataset: { priority: "70" }, name: "secondary" }
  ];
  assert.deepEqual(sk.orderHosts(hosts).map((h) => h.name),
    ["nav", "hero", "feed", "secondary", "footer"]); // 同优先级保持原序
});

test("errorFragment 带区块名、alert 角色与重试入口", () => {
  const html = sk.errorFragment("feed");
  assert.match(html, /data-block="feed"/);
  assert.match(html, /role="alert"/);
  assert.match(html, /data-retry-block="feed"/);
});
