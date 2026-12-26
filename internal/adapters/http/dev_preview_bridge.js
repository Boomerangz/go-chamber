(function () {
  var NONCE = __NONCE__, PREFIX = __PREFIX__, pick = false, overlay = null;

  function send(type, payload) {
    try {
      // Target is "*" because the parent sandboxes this iframe without allow-same-origin (opaque origin "null").
      window.parent.postMessage({ type: type, nonce: NONCE, payload: payload }, '*');
    } catch (_) {
      // Parent window may be detached or cross-origin; telemetry is best-effort.
    }
  }

  var origErr = console.error;
  console.error = function () {
    try {
      var parts = [];
      for (var i = 0; i < arguments.length; i++) {
        var a = arguments[i];
        parts.push(typeof a === 'string' ? a : (a && a.stack ? a.stack : JSON.stringify(a)));
      }
      send('chamber-preview:error', { kind: 'console.error', message: parts.join(' ') });
    } catch (_) {
      // Never let bridge error formatting break the app's own console.error call.
    }
    return origErr.apply(console, arguments);
  };

  window.addEventListener('error', function (e) {
    send('chamber-preview:error', {
      kind: 'error',
      message: String(e.message || 'Uncaught error'),
      source: String(e.filename || '') + (e.lineno ? ':' + e.lineno : ''),
    });
  });

  window.addEventListener('unhandledrejection', function (e) {
    send('chamber-preview:error', {
      kind: 'unhandledrejection',
      message: String((e.reason && e.reason.message) || e.reason || 'Unhandled rejection'),
    });
  });

  if (window.fetch) {
    var origFetch = window.fetch;
    window.fetch = function (input) {
      var u = typeof input === 'string' ? input : (input && input.url) || '';
      return origFetch.apply(this, arguments).then(function (r) {
        if (!r.ok) {
          send('chamber-preview:error', {
            kind: 'fetch',
            status: r.status,
            message: r.status + ' ' + r.statusText + ' ' + u,
            source: u,
          });
        }
        return r;
      }, function (err) {
        send('chamber-preview:error', {
          kind: 'fetch',
          message: String((err && err.message) || err) + ' ' + u,
          source: u,
        });
        throw err;
      });
    };
  }

  function cssSelector(el) {
    if (!el || el.nodeType !== 1) return '';
    if (el.id) return '#' + el.id;
    var segs = [];
    var cur = el;
    while (cur && cur.nodeType === 1 && segs.length < 5) {
      var s = cur.tagName.toLowerCase();
      if (cur.id) {
        segs.unshift('#' + cur.id);
        break;
      }
      if (cur.classList && cur.classList.length) {
        s += '.' + Array.prototype.slice.call(cur.classList, 0, 2).join('.');
      }
      segs.unshift(s);
      cur = cur.parentElement;
    }
    return segs.join(' > ');
  }

  function ensureOverlay() {
    if (overlay) return overlay;
    overlay = document.createElement('div');
    overlay.style.cssText = 'position:fixed;pointer-events:none;z-index:2147483647;border:2px solid #2563eb;background:rgba(37,99,235,0.12);display:none;';
    document.documentElement.appendChild(overlay);
    return overlay;
  }

  document.addEventListener('mousemove', function (e) {
    if (!pick) return;
    var el = document.elementFromPoint(e.clientX, e.clientY);
    if (!el || el === overlay) return;
    var r = el.getBoundingClientRect();
    var ov = ensureOverlay();
    ov.style.display = 'block';
    ov.style.left = r.left + 'px';
    ov.style.top = r.top + 'px';
    ov.style.width = r.width + 'px';
    ov.style.height = r.height + 'px';
  }, true);

  document.addEventListener('click', function (e) {
    if (!pick) return;
    e.preventDefault();
    e.stopPropagation();
    pick = false;
    if (overlay) overlay.style.display = 'none';
    var el = e.target;
    if (!el || el.nodeType !== 1) return;
    var r = el.getBoundingClientRect();
    var cs = window.getComputedStyle ? window.getComputedStyle(el) : null;
    send('chamber-preview:picked', {
      selector: cssSelector(el),
      tag: el.tagName.toLowerCase(),
      text: String(el.innerText || el.textContent || '').trim().slice(0, 200),
      rect: { x: Math.round(r.x), y: Math.round(r.y), width: Math.round(r.width), height: Math.round(r.height) },
      styles: cs ? {
        color: cs.color,
        backgroundColor: cs.backgroundColor,
        fontSize: cs.fontSize,
        display: cs.display,
      } : {},
    });
  }, true);

  window.addEventListener('message', function (e) {
    if (e.source !== window.parent) return;
    if (!e.data || e.data.nonce !== NONCE) return;
    if (e.data.type === 'chamber-preview:pick-mode') {
      pick = Boolean(e.data.enabled);
      if (!pick && overlay) overlay.style.display = 'none';
    }
    if (e.data.type === 'chamber-preview:capture') {
      send('chamber-preview:captured', {
        requestId: e.data.requestId || '',
        width: window.innerWidth || 800,
        height: window.innerHeight || 600,
        title: document.title || '',
        path: window.location.pathname.replace(PREFIX, '') || '/',
        text: String((document.body && (document.body.innerText || document.body.textContent)) || '').trim().slice(0, 600),
      });
    }
  });
})();
