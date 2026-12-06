/*!
 * goweb boot runtime v1 —— 首屏水合状态复用与降级。
 *
 * 契约（与 internal/boot/hydrate.go 的 PlanHydration 同构）：
 *   1. 读取页面内联的 <script id="__BOOT_STATE__" type="application/json"> 信封；
 *   2. 校验最外层版本号 v 与 data 结构：只接受本运行时支持的版本；
 *   3. 合法则把 data 应用到 [data-bind] 节点——关键首屏绑定一律以内联快照为准，
 *      不读取客户端自有状态源，从根上消除灰→蓝闪烁；
 *   4. 读不懂（缺失/JSON 损坏/版本未知/data 非法）时，向 /api/boot-state 重取一次；
 *   5. 重取仍不可读或网络失败，则保留服务端渲染的首屏 DOM，不循环重试。
 *
 * 绑定约定：
 *   <button id="cta" data-bind="ui.cta.variant" data-bind-mode="class"
 *           data-bind-map='{"gray":"btn--gray","blue":"btn--blue"}'>
 *   <span data-bind="session.user"></span>                       // mode 默认 text
 *   <input data-bind="session.authenticated" data-bind-mode="attr"
 *           data-bind-attr="disabled">                            // 假值移除属性
 */
(function (root, factory) {
  'use strict';
  var api = factory();
  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
  if (root) {
    root.GowebBoot = api;
  }
  // 浏览器环境自动启动（脚本以 defer 引入，或位于 body 末尾）；
  // Node/测试环境没有 document，不自动启动，由测试显式调用 start(deps)。
  if (root && root.document && typeof root.document.getElementById === 'function') {
    var bootStart = function () {
      try { api.start(); } catch (e) { /* 运行时异常不得破坏已渲染首屏 */ }
    };
    if (root.document.readyState === 'loading') {
      root.document.addEventListener('DOMContentLoaded', bootStart);
    } else {
      bootStart();
    }
  }
})(typeof globalThis !== 'undefined' ? globalThis : this, function () {
  'use strict';

  var TAG_ID = '__BOOT_STATE__';
  var ENDPOINT = '/api/boot-state';
  // 与 Go 侧 boot.Version 对应；结构升级时新旧运行时靠这里的版本集合协商降级。
  var SUPPORTED_VERSIONS = [1];

  function validateEnvelope(env) {
    if (!env || typeof env !== 'object' || Array.isArray(env)) {
      return { ok: false, reason: 'shape' };
    }
    if (typeof env.v !== 'number' || SUPPORTED_VERSIONS.indexOf(env.v) === -1) {
      return { ok: false, reason: 'version', found: env && env.v };
    }
    if (!env.data || typeof env.data !== 'object' || Array.isArray(env.data)) {
      return { ok: false, reason: 'shape' };
    }
    return { ok: true, data: env.data, env: env };
  }

  function readInline(doc) {
    var el = doc.getElementById ? doc.getElementById(TAG_ID) : null;
    if (!el) {
      return { ok: false, reason: 'missing-tag' };
    }
    var raw = typeof el.textContent === 'string' ? el.textContent : '';
    var env;
    try {
      env = JSON.parse(raw);
    } catch (e) {
      return { ok: false, reason: 'json-parse' };
    }
    return validateEnvelope(env);
  }

  function getPath(obj, path) {
    if (!obj || typeof path !== 'string') {
      return undefined;
    }
    var cur = obj;
    var parts = path.split('.');
    for (var i = 0; i < parts.length; i++) {
      if (cur == null || typeof cur !== 'object') {
        return undefined;
      }
      cur = cur[parts[i]];
    }
    return cur;
  }

  function attr(el, name) {
    if (typeof el.getAttribute === 'function') {
      return el.getAttribute(name);
    }
    return el.attributes && Object.prototype.hasOwnProperty.call(el.attributes, name)
      ? el.attributes[name] : null;
  }

  function applyClassBinding(el, map, value) {
    var cls = el.classList;
    if (!cls) {
      return null;
    }
    Object.keys(map).forEach(function (k) {
      var token = map[k];
      if (token && typeof cls.remove === 'function') {
        cls.remove(token);
      }
    });
    var chosen = map[value];
    if (chosen && typeof cls.add === 'function') {
      cls.add(chosen);
    }
    return chosen || null;
  }

  // applyBindings 把状态快照应用到所有声明了 data-bind 的首屏节点。
  // 因为服务端 HTML 本就由同一份状态投影生成，这里的写入是幂等收敛，
  // 正常情况下不会产生任何属性/样式变化，也就没有闪烁。
  function applyBindings(doc, data) {
    var nodes = doc.querySelectorAll ? doc.querySelectorAll('[data-bind]') : [];
    var applied = [];
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      var path = attr(el, 'data-bind');
      if (!path) {
        continue;
      }
      var value = getPath(data, path);
      var mode = attr(el, 'data-bind-mode') || 'text';

      if (mode === 'class') {
        var map = {};
        var mapRaw = attr(el, 'data-bind-map');
        if (mapRaw) {
          try {
            map = JSON.parse(mapRaw);
          } catch (e) {
            map = {};
          }
        }
        applyClassBinding(el, map, value);
      } else if (mode === 'attr') {
        var attrName = attr(el, 'data-bind-attr') || 'disabled';
        if (value === false || value === null || value === undefined) {
          if (typeof el.removeAttribute === 'function') {
            el.removeAttribute(attrName);
          } else if (el.attributes) {
            delete el.attributes[attrName];
          }
        } else if (typeof el.setAttribute === 'function') {
          el.setAttribute(attrName, value === true ? attrName : String(value));
        }
      } else {
        if ('textContent' in el) {
          el.textContent = value === null || value === undefined ? '' : String(value);
        }
      }
      applied.push(path);
    }
    return applied;
  }

  function emit(doc, name, detail, root) {
    try {
      if (root && typeof root.CustomEvent === 'function' && doc.dispatchEvent) {
        // bubbles:true 让监听者挂在 document 或 window 上都能收到。
        doc.dispatchEvent(new root.CustomEvent(name, { detail: detail, bubbles: true }));
      } else if (doc.dispatchEvent) {
        doc.dispatchEvent({ type: name, detail: detail, bubbles: true });
      }
    } catch (e) { /* 事件失败不影响水合 */ }
  }

  function expose(root, data) {
    if (root) {
      root.__BOOT_STATE__ = data;
    }
  }

  function refetchOnce(fetchFn, doc, root, reason) {
    if (typeof fetchFn !== 'function') {
      return Promise.resolve({ source: 'ssr-dom', reason: reason + '; no-fetch-client' });
    }
    // 整个水合流程只发一次重取请求；不做重试循环。
    return Promise.resolve()
      .then(function () {
        return fetchFn(ENDPOINT, {
          method: 'GET',
          headers: { Accept: 'application/json' },
          credentials: 'same-origin'
        });
      })
      .then(function (resp) {
        if (!resp || resp.ok === false) {
          throw new Error('refetch http status ' + (resp && resp.status));
        }
        if (typeof resp.json === 'function') {
          return resp.json();
        }
        return resp.body;
      })
      .then(function (env) {
        var checked = validateEnvelope(env);
        if (!checked.ok) {
          // 重取载荷仍然读不懂：保留服务端首屏 DOM。
          return { source: 'ssr-dom', reason: 'refetch-unreadable:' + checked.reason };
        }
        var applied = applyBindings(doc, checked.data);
        expose(root, checked.data);
        emit(doc, 'boot:hydrated', { source: 'refetch', data: checked.data, applied: applied }, root);
        return { source: 'refetch', reason: reason, applied: applied };
      })
      .catch(function (e) {
        return { source: 'ssr-dom', reason: 'refetch-failed:' + (e && e.message ? e.message : String(e)) };
      });
  }

  // start 执行一次水合决策。deps 仅用于测试注入：{document, fetch}。
  function start(deps) {
    deps = deps || {};
    var root = typeof globalThis !== 'undefined' ? globalThis : this;
    var doc = deps.document || (root && root.document);
    var fetchFn = deps.fetch || (root && root.fetch);
    if (!doc) {
      return Promise.resolve({ source: 'ssr-dom', reason: 'no-document' });
    }

    var inline = readInline(doc);
    if (inline.ok) {
      var applied = applyBindings(doc, inline.data);
      expose(root, inline.data);
      emit(doc, 'boot:hydrated', { source: 'inline', data: inline.data, applied: applied }, root);
      return Promise.resolve({ source: 'inline', applied: applied });
    }
    return refetchOnce(fetchFn, doc, root, inline.reason);
  }

  return {
    start: start,
    validateEnvelope: validateEnvelope,
    readInline: readInline,
    applyBindings: applyBindings,
    getPath: getPath,
    TAG_ID: TAG_ID,
    ENDPOINT: ENDPOINT,
    SUPPORTED_VERSIONS: SUPPORTED_VERSIONS
  };
});
