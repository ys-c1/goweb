/*!
 * goweb firstscreen runtime —— 骨架延迟门 + 区块片段渐进替换。
 * 无依赖、无构建：浏览器以经典脚本加载（挂 window.GowebSkel），
 * Node 下 module.exports 供 node --test 直接测纯决策函数。
 *
 * 与 internal/skeleton/delay.go 的 Gate.Show 同口径：
 *   只有 !ready 且 elapsed >= delayMS 时才显示骨架；
 *   数据在延迟门之前到达（T <= d）则骨架永不出现，避免闪骨架。
 */
(function (root, factory) {
  var api = factory();
  if (typeof module !== "undefined" && module.exports) {
    module.exports = api;
  }
  if (root) {
    root.GowebSkel = api;
  }
  if (typeof document !== "undefined") {
    if (document.readyState === "loading") {
      document.addEventListener("DOMContentLoaded", function () { api.boot(); });
    } else {
      api.boot();
    }
  }
})(typeof window !== "undefined" ? window : (typeof globalThis !== "undefined" ? globalThis : this), function () {
  "use strict";

  var DEFAULT_DELAY_MS = 150;

  // shouldShowSkeleton 是延迟门纯决策（对应 skeleton.Gate.Show）。
  // opts: { delayMS:number, elapsedMS:number, ready:boolean }
  function shouldShowSkeleton(opts) {
    opts = opts || {};
    var delay = Number(opts.delayMS);
    if (!isFinite(delay) || delay < 0) { delay = DEFAULT_DELAY_MS; }
    var elapsed = Number(opts.elapsedMS) || 0;
    return opts.ready !== true && elapsed >= delay;
  }

  // mergeConfig 合并页面注入的 window.__SKEL_CFG__ 与默认值。
  function mergeConfig(cfg) {
    cfg = cfg || {};
    return {
      delayMS: (Number(cfg.delayMS) > 0 ? Number(cfg.delayMS) : DEFAULT_DELAY_MS),
      mode: cfg.mode === "csr" ? "csr" : "ssr"
    };
  }

  // orderHosts 按 data-priority 降序稳定排序区块宿主（与 skeleton.Spec.Ordered 同序）。
  // 入参可以是类数组（Node 测试传普通对象数组）。
  function orderHosts(hosts) {
    var arr = Array.prototype.slice.call(hosts || []);
    return arr.sort(function (a, b) {
      var pa = Number(a && a.dataset && a.dataset.priority) || 0;
      var pb = Number(b && b.dataset && b.dataset.priority) || 0;
      return pb - pa;
    });
  }

  // setHostState 更新宿主的状态属性与无障碍 busy 标记。
  function setHostState(host, state) {
    if (!host) { return; }
    host.setAttribute("data-state", state);
    if (state === "loading") {
      host.setAttribute("aria-busy", "true");
    } else {
      host.setAttribute("aria-busy", "false");
    }
  }

  // injectSkeleton 把 CSR 模式 <template data-skel-template> 里的骨架注入宿主。
  function injectSkeleton(host) {
    var tpl = host.querySelector ? host.querySelector("template[data-skel-template]") : null;
    if (!tpl) { return false; }
    var holder = document.createElement("div");
    holder.innerHTML = tpl.innerHTML.trim();
    while (holder.firstChild) {
      host.appendChild(holder.firstChild);
    }
    return true;
  }

  // replaceHost 用片段 HTML 替换宿主内容（片段自带同盒尺寸，布局不跳）。
  function replaceHost(host, html) {
    if (!host) { return; }
    host.innerHTML = html;
    setHostState(host, "ready");
  }

  // errorFragment 是拉取失败时的本地兜底（与 skeleton.ErrorStateHTML 同结构）。
  function errorFragment(name) {
    return '<section class="gw-error" data-block="' + name + '" data-state="error" ' +
      'data-error-kind="downstream" role="alert"><p class="gw-error__msg"><strong>该区块</strong> ' +
      "服务暂时不可用，请稍后重试</p>" +
      '<button type="button" class="gw-btn gw-btn--ghost gw-error__retry" ' +
      'data-retry-block="' + name + '">重试</button></section>';
  }

  // loadBlock 拉取一个区块片段并替换；失败时落入错误兜底，重试按钮可再次触发。
  function loadBlock(host) {
    var url = host.getAttribute("data-url");
    var name = host.getAttribute("data-block") || "";
    if (!url || typeof fetch !== "function") { return Promise.resolve(); }
    setHostState(host, "loading");
    return fetch(url, { headers: { "Accept": "text/html" }, credentials: "same-origin" })
      .then(function (res) {
        if (!res.ok) { throw new Error("block " + name + " status " + res.status); }
        return res.text();
      })
      .then(function (html) { replaceHost(host, html); bindRetry(host); })
      .catch(function () {
        host.innerHTML = errorFragment(name);
        setHostState(host, "error");
        bindRetry(host);
      });
  }

  function bindRetry(scope) {
    var btn = scope.querySelector ? scope.querySelector("[data-retry-block]") : null;
    if (!btn || btn.__gwBound) { return; }
    btn.__gwBound = true;
    btn.addEventListener("click", function () {
      var name = btn.getAttribute("data-retry-block");
      var host = document.querySelector('[data-skel-host][data-block="' + name + '"]') ||
        document.querySelector('section[data-block="' + name + '"]');
      if (host) { loadBlock(host); }
    });
  }

  // armGate 为单个 CSR 宿主安排延迟门：d 之前就绪则不显示骨架。
  function armGate(host, cfg, startedAt) {
    var elapsed0 = startedAt || (typeof performance !== "undefined" && performance.now ? performance.now() : Date.now());
    var timer = setTimeout(function () {
      if (host.getAttribute("data-state") === "ready") { return; }
      if (shouldShowSkeleton({ delayMS: cfg.delayMS, elapsedMS: cfg.delayMS, ready: false })) {
        injectSkeleton(host);
        host.setAttribute("data-skel-shown", "1");
      }
    }, cfg.delayMS);
    host.__gwGateTimer = timer;
    // 数据可能在门内就回来：loadBlock 完成后会把状态置 ready，定时器回调据此跳过。
  }

  // boot 扫描页面上的区块宿主并启动渐进替换。
  function boot(cfgArg) {
    if (typeof document === "undefined" || !document.querySelectorAll) { return; }
    var cfg = mergeConfig(cfgArg || (typeof window !== "undefined" ? window.__SKEL_CFG__ : null));
    var hosts = orderHosts(document.querySelectorAll("[data-skel-host]"));
    var now = (typeof performance !== "undefined" && performance.now ? performance.now() : Date.now());
    hosts.forEach(function (host) {
      bindRetry(host);
      var mode = cfg.mode;
      var ssrSkeleton = host.hasAttribute("data-skel-ssr") ||
        !!host.querySelector(".gw-skel");
      if (mode === "csr" && !ssrSkeleton) {
        armGate(host, cfg, now);
      }
      // 无论 SSR/CSR，都异步拉取最新片段替换（SSR 已直出高优先级内容时，
      // 服务端只对超时区块挂了宿主；已内联 Ready 的区块没有 data-skel-host）。
      loadBlock(host);
    });
    // 事件委托：动态注入的重试按钮也能工作。
    if (!document.__gwRetryDelegated) {
      document.__gwRetryDelegated = true;
      document.addEventListener("click", function (ev) {
        var btn = ev.target && ev.target.closest ? ev.target.closest("[data-retry-block]") : null;
        if (!btn) { return; }
        var name = btn.getAttribute("data-retry-block");
        var host = document.querySelector('[data-skel-host][data-block="' + name + '"]') ||
          document.querySelector('section[data-block="' + name + '"]');
        if (host) { loadBlock(host); }
      });
    }
    return { hosts: hosts.length, cfg: cfg };
  }

  return {
    DEFAULT_DELAY_MS: DEFAULT_DELAY_MS,
    shouldShowSkeleton: shouldShowSkeleton,
    mergeConfig: mergeConfig,
    orderHosts: orderHosts,
    injectSkeleton: injectSkeleton,
    replaceHost: replaceHost,
    errorFragment: errorFragment,
    loadBlock: loadBlock,
    boot: boot
  };
});
