(function() {
  const JEAN_THEME = __JEAN_THEME_JSON__;
  window.__JEAN_REACT_GRAB_THEME__ = JEAN_THEME === 'light' ? 'light' : 'dark';
  // Jean's page is untrusted and cannot call Go. Go long-polls next() with
  // Page.Eval instead; a newer poll ends an older one with null.
  if (!window.__JEAN_GRAB_CHANNEL__) {
    const queue = [];
    let waiter = null;
    window.__JEAN_GRAB_CHANNEL__ = {
      send(context) {
        if (waiter) {
          const resolve = waiter;
          waiter = null;
          resolve(context);
          return;
        }
        queue.push(context);
        if (queue.length > 20) queue.shift();
      },
      next() {
        if (waiter) waiter(null);
        waiter = null;
        if (queue.length > 0) return Promise.resolve(queue.shift());
        return new Promise(resolve => { waiter = resolve; });
      },
    };
  }
  if (window.__JEAN_REACT_GRAB_READY__) {
    const reactGrab = window.__REACT_GRAB_MODULE__;
    try { reactGrab?.unregisterPlugin?.('comment'); } catch (_) {}
    try { reactGrab?.unregisterPlugin?.('edit'); } catch (_) {}
    try { reactGrab?.unregisterPlugin?.('open'); } catch (_) {}
    try {
      const applyTheme = () => document.querySelectorAll('[data-rg-theme]').forEach(el => {
        if (el.getAttribute('data-rg-theme') !== window.__JEAN_REACT_GRAB_THEME__) {
          el.setAttribute('data-rg-theme', window.__JEAN_REACT_GRAB_THEME__);
        }
      });
      applyTheme();
      setTimeout(applyTheme, 0);
    } catch (_) {}
    try { window.__REACT_GRAB__?.activate?.(); } catch (_) {}
    return;
  }
  window.__REACT_GRAB_DISABLED__ = true;
  if (!window.__REACT_GRAB_MODULE__) {
/*__REACT_GRAB_GLOBAL_JS__*/
  }
  const reactGrab = window.__REACT_GRAB_MODULE__;
  function clip(value, max) {
    if (typeof value !== 'string') return null;
    const trimmed = value.trim();
    if (!trimmed) return null;
    return trimmed.length > max ? `${trimmed.slice(0, max)}\n… truncated …` : trimmed;
  }
  function cssEscape(value) {
    if (window.CSS && typeof window.CSS.escape === 'function') return window.CSS.escape(value);
    return String(value).replace(/[^a-zA-Z0-9_-]/g, '\\\\$&');
  }
  function selectorFor(element) {
    if (!element || element.nodeType !== Node.ELEMENT_NODE) return null;
    if (element.id) return `#${cssEscape(element.id)}`;
    const parts = [];
    let current = element;
    while (current && current.nodeType === Node.ELEMENT_NODE && current !== document.body) {
      let part = current.localName || current.tagName.toLowerCase();
      if (current.classList && current.classList.length > 0) {
        part += `.${Array.from(current.classList).slice(0, 3).map(cssEscape).join('.')}`;
      }
      const parent = current.parentElement;
      if (parent) {
        const siblings = Array.from(parent.children).filter(child => child.localName === current.localName);
        if (siblings.length > 1) part += `:nth-of-type(${siblings.indexOf(current) + 1})`;
      }
      parts.unshift(part);
      if (parts.length >= 5) break;
      current = parent;
    }
    return parts.join(' > ');
  }
  async function contextFor(element, actionContext) {
    const api = window.__REACT_GRAB__;
    let source = null;
    let stackContext = null;
    try { source = await api?.getSource?.(element); } catch (_) {}
    try { stackContext = await api?.getStackContext?.(element); } catch (_) {}
    return {
      url: String(location.href || ''),
      title: String(document.title || ''),
      tagName: actionContext?.tagName || element?.tagName?.toLowerCase?.() || 'element',
      componentName: actionContext?.componentName || source?.componentName || null,
      filePath: actionContext?.filePath || source?.filePath || null,
      lineNumber: actionContext?.lineNumber || source?.lineNumber || null,
      selector: selectorFor(element),
      text: clip(element?.innerText || element?.textContent || '', 10000),
      html: clip(element?.outerHTML || '', 80000),
      stackContext: clip(stackContext || '', 30000),
    };
  }
  async function sendToJean(actionContext) {
    const element = actionContext?.element || actionContext?.elements?.[0] || window.__REACT_GRAB__?.getState?.().targetElement;
    if (!element) return false;
    const context = await contextFor(element, actionContext);
    window.__JEAN_GRAB_CHANNEL__.send(context);
    return true;
  }
  const api = reactGrab?.getGlobalApi?.() || reactGrab?.init?.({
    telemetry: false,
    activationMode: 'toggle',
    freezeReactUpdates: false,
  });
  if (api && reactGrab?.setGlobalApi) reactGrab.setGlobalApi(api);
  function applyJeanTheme() {
    try {
      const theme = window.__JEAN_REACT_GRAB_THEME__ === 'light' ? 'light' : 'dark';
      document.querySelectorAll('[data-rg-theme]').forEach(el => {
        if (el.getAttribute('data-rg-theme') !== theme) el.setAttribute('data-rg-theme', theme);
      });
    } catch (_) {}
  }
  try { reactGrab?.unregisterPlugin?.('comment'); } catch (_) {}
  try { reactGrab?.unregisterPlugin?.('edit'); } catch (_) {}
  try { reactGrab?.unregisterPlugin?.('open'); } catch (_) {}
  try { reactGrab?.unregisterPlugin?.('jean-chat'); } catch (_) {}
  reactGrab?.registerPlugin?.({
    name: 'jean-chat',
    actions: [{
      id: 'send-to-jean-chat',
      label: 'Send to Jean Chat',
      shortcut: 'J',
      showInToolbarMenu: true,
      onAction: async (context) => {
        if (context?.performWithFeedback) {
          await context.performWithFeedback(() => sendToJean(context));
        } else {
          await sendToJean(context);
        }
        context?.hideContextMenu?.();
      },
    }],
    hooks: {
      onCopySuccess: async (elements) => {
        if (elements && elements[0]) await sendToJean({ element: elements[0], elements });
      },
    },
  });
  window.__JEAN_REACT_GRAB_READY__ = true;
  applyJeanTheme();
  try {
    window.__JEAN_REACT_GRAB_THEME_OBSERVER__?.disconnect?.();
    const themeObserver = new MutationObserver(applyJeanTheme);
    themeObserver.observe(document.documentElement, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['data-rg-theme'],
    });
    window.__JEAN_REACT_GRAB_THEME_OBSERVER__ = themeObserver;
  } catch (_) {}
  try { api?.setToolbarState?.({ enabled: true, collapsed: false, defaultAction: 'send-to-jean-chat' }); } catch (_) {}
  try { api?.activate?.(); } catch (_) {}
})();
