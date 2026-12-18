(() => {
  // HTMX does not swap error responses; show them instead of failing silently.
  const toast = (message, error = true) => {
    const t = document.getElementById('toast');
    if (!t) return;
    t.querySelector('.toast-body').textContent = message;
    t.classList.toggle('text-bg-danger', error);
    t.classList.toggle('text-bg-dark', !error);
    bootstrap.Toast.getOrCreateInstance(t, { delay: 6000 }).show();
  };
  // A banner that stays, above any open dialog (top layer), with a reload
  // button; shown once per page.
  let bannerShown = false;
  const reloadBanner = (html, label) => {
    if (bannerShown) return;
    bannerShown = true;
    const bar = document.createElement('div');
    bar.className = 'alert alert-warning session-expired shadow';
    bar.setAttribute('role', 'alert');
    bar.setAttribute('popover', 'manual');
    bar.innerHTML = html + ' <button type="button" class="btn btn-sm btn-warning"></button>';
    bar.querySelector('button').textContent = label;
    bar.querySelector('button').addEventListener('click', () => location.reload());
    document.body.appendChild(bar);
    try { bar.showPopover(); } catch (_) { /* without popover support it is a fixed element */ }
  };
  // The login of an authenticating proxy (Shibboleth, OAuth2 proxy) expired.
  const sessionExpired = () => reloadBanner('<b>Your login has expired.</b> <span>Reload the page to log in again; input not yet saved on this page is lost.</span>', 'Reload and log in');
  // A tab opened before the wizard was updated keeps its old scripts while
  // HTMX swaps in HTML of the new version; the two need not fit (a button
  // that does nothing). Every answer names its build (X-Wizard-Build): on a
  // mismatch a page change becomes a full page load, anything else is not
  // swapped in and a banner asks to reload.
  const build = document.querySelector('meta[name="wizard-build"]')?.content;
  document.addEventListener('htmx:beforeSwap', (event) => {
    const xhr = event.detail.xhr;
    const served = xhr.getResponseHeader('X-Wizard-Build');
    if (!build || !served || served === build) return;
    event.detail.shouldSwap = false;
    const verb = (event.detail.requestConfig?.verb || 'get').toLowerCase();
    if (verb === 'get' && event.detail.target?.id === 'content' && xhr.responseURL) {
      location.assign(xhr.responseURL);
      return;
    }
    reloadBanner('<b>The wizard was updated.</b> <span>This page still runs the previous version; reload it to continue. Input not yet saved on this page is lost.</span>', 'Reload');
  });
  // A request without an answer: either the wizard is down, or the proxy's
  // login expired and it redirected to its identity provider, which the
  // browser blocks for background requests. /api/session tells them apart.
  const unanswered = async () => {
    try {
      const probe = await fetch('/api/session', { redirect: 'manual', cache: 'no-store' });
      if (probe.type === 'opaqueredirect' || probe.status === 401) sessionExpired();
      else toast('The request got no answer. Try again.');
    } catch (_) { toast('The wizard is not reachable.'); }
  };
  class Unanswered extends Error {}
  // request is fetch that reports a missing answer itself.
  const request = (url, init) => fetch(url, init).catch(() => { unanswered(); throw new Unanswered(); });
  const failed = (error) => { if (!(error instanceof Unanswered)) toast(error.message); };
  document.addEventListener('htmx:responseError', (event) => {
    const xhr = event.detail.xhr;
    if (xhr.status === 401) { sessionExpired(); return; }
    let message = xhr.status + ' ' + xhr.statusText;
    try { message = JSON.parse(xhr.responseText).error || message; } catch (_) { if (xhr.responseText) message = xhr.responseText.slice(0, 300); }
    toast(message);
  });
  document.addEventListener('htmx:sendError', unanswered);
  // The sidebar badges (open errors) follow every change and page change at
  // once, not only the periodic poll: a dismissed issue, a re-check, a scan
  // result shown on the problems page.
  const refreshCounts = () => document.body.dispatchEvent(new CustomEvent('wizard:counts'));
  document.addEventListener('htmx:afterRequest', (event) => {
    const detail = event.detail;
    if (!detail.successful || detail.pathInfo?.requestPath === '/nav/counts') return;
    const verb = (detail.requestConfig?.verb || 'get').toLowerCase();
    if (verb !== 'get' || detail.target?.id === 'content') refreshCounts();
  });
  window.addEventListener('popstate', refreshCounts);
  // A filter form that updates parts of the page itself (data-url-state)
  // keeps its filters in the address, so the filtered view can be reloaded
  // and linked like the other list pages.
  const keepFilterInURL = (event) => {
    const form = event.target.closest?.('form[data-url-state]');
    if (!form) return;
    const params = new URLSearchParams();
    for (const [key, value] of new FormData(form)) if (value) params.append(key, value);
    const query = params.toString();
    history.replaceState(history.state, '', form.getAttribute('action') + (query ? '?' + query : ''));
  };
  document.addEventListener('input', keepFilterInURL);
  document.addEventListener('change', keepFilterInURL);
  // Filter forms send only the filters that are set, so the pushed address
  // stays short (/problems?severity=info, not ?q=&severity=info).
  document.addEventListener('htmx:configRequest', (event) => {
    if (!event.detail.elt.matches?.('form.filter-form')) return;
    const params = event.detail.parameters;
    for (const key of [...params.keys()]) if (params.getAll(key).every((v) => v === '')) params.delete(key);
  });
  // Selections belong to this browser tab's task, not every future session.
  const KEY = 'metricq-wizard-task-selection';
  const load = () => {
    try { return new Set(JSON.parse(sessionStorage.getItem(KEY) || '[]')); } catch (_) { return new Set(); }
  };
  let selection = load();
  const save = () => {
    try { sessionStorage.setItem(KEY, JSON.stringify([...selection].sort())); } catch (_) { /* private mode: selection lasts for this page only */ }
    render();
  };
  const names = () => [...selection].sort();

  const render = (root = document) => {
    const bar = document.getElementById('selection-bar');
    if (bar) {
      bar.hidden = selection.size === 0;
      const visible = new Set([...document.querySelectorAll('#catalog-results [data-select-metric]')].map(x => x.dataset.selectMetric));
      const outside = [...selection].filter(n => !visible.has(n)).length;
      const hint = bar.querySelector('[data-selection-outside]');
      if (hint) hint.textContent = outside ? outside + ' outside this page · review the selection before applying' : '';
      bar.querySelectorAll('[data-selection-count]').forEach((x) => { x.textContent = selection.size === 1 ? '1 metric' : selection.size + ' metrics'; });
      const webview = bar.querySelector('[data-selection-webview]');
      if (webview) webview.href = bar.dataset.webview + '#.now-1h*now*' + names().join('*');
      const codex = bar.querySelector('[data-selection-codex]');
      if (codex) {
        // codex keeps its view as base64 JSON in the state parameter
        const state = btoa(unescape(encodeURIComponent(JSON.stringify({ v: 1, m: names().map((n) => ({ n })), r: { a: 1, u: 'h' } }))));
        codex.href = bar.dataset.codex + (bar.dataset.codex.includes('?') ? '&' : '?') + 'state=' + encodeURIComponent(state);
      }
    }
    root.querySelectorAll('[data-select-metric]').forEach((box) => { box.checked = selection.has(box.dataset.selectMetric); });
    root.querySelectorAll('[data-select-page]').forEach((box) => {
      const boxes = [...box.closest('table').querySelectorAll('[data-select-metric]')];
      box.checked = boxes.length > 0 && boxes.every((b) => b.checked);
      box.indeterminate = boxes.some(b => b.checked) && !box.checked;
    });
    root.querySelectorAll('[data-selection-size]').forEach((x) => { x.textContent = selection.size; });
  };

  // post sends the selection like a form; the answer is shown in target.
  const post = async (url, fields, target) => {
    const body = new URLSearchParams();
    Object.entries(fields).forEach(([k, v]) => (Array.isArray(v) ? v : [v]).forEach((x) => body.append(k, x)));
    const response = await request(url, { method: 'POST', body, headers: { 'HX-Request': 'true', 'HX-Current-URL': location.href } });
    const text = await response.text();
    if (!response.ok) {
      let message = response.status + ' ' + response.statusText;
      try { message = JSON.parse(text).error || message; } catch (_) { /* keep status */ }
      toast(message);
      return;
    }
    const element = document.querySelector(target);
    element.innerHTML = text;
    htmx.process(element);
    render(element);
  };

  document.addEventListener('change', (event) => {
    const box = event.target;
    if (box.matches('[data-select-metric]')) {
      if (box.checked) selection.add(box.dataset.selectMetric); else selection.delete(box.dataset.selectMetric);
      save();
    } else if (box.matches('[data-select-page]')) {
      box.closest('table').querySelectorAll('[data-select-metric]').forEach((b) => {
        if (box.checked) selection.add(b.dataset.selectMetric); else selection.delete(b.dataset.selectMetric);
      });
      save();
    }
  });

  // A click anywhere in a table row with a checkbox column toggles that
  // checkbox, except on the row's own controls and links or when the click
  // ends a text selection.
  document.addEventListener('click', (event) => {
    if (event.defaultPrevented || event.button !== 0) return;
    const row = event.target.closest?.('tbody tr');
    const box = row?.querySelector(':scope > td.select-column input[type="checkbox"]');
    if (!box || box.disabled) return;
    if (event.target.closest('a, button, input, select, textarea, label, summary, details, [contenteditable], [data-no-row-toggle]')) return;
    if (String(window.getSelection?.() || '').trim()) return;
    box.click(); // fires change like a direct click
  });

  document.addEventListener('click', async (event) => {
    const button = event.target.closest('[data-select-all], [data-selection-action], [data-selection-show], [data-selection-clear], [data-selection-remove], [data-load-selection], [data-selection-dialog]');
    if (!button) return;
    if (button.matches('[data-select-all]')) {
      button.disabled = true;
      try {
        const response = await request(button.dataset.selectAll, { headers: { 'HX-Request': 'true' } });
        const answer = await response.json();
        if (!response.ok) throw new Error(answer.error || response.statusText);
        answer.names.forEach((n) => selection.add(n));
        save();
        toast(answer.names.length + ' metrics added to the selection' + (answer.names.length >= answer.limit ? ' (limit reached)' : '') + '.', false);
      } catch (error) { failed(error); } finally { button.disabled = false; }
    } else if (button.matches('[data-selection-action]')) {
      post('/metrics/lifecycle', { action: button.dataset.selectionAction, metric: names() }, '#modal').catch(failed);
    } else if (button.matches('[data-selection-dialog]')) {
      try {
        const response = await request(button.dataset.selectionDialog, { headers: { 'HX-Request': 'true' } });
        if (!response.ok) throw new Error(response.status + ' ' + response.statusText);
        const modal = document.getElementById('modal');
        modal.innerHTML = await response.text(); htmx.process(modal); render(modal);
      } catch (error) { failed(error); }
    } else if (button.matches('[data-selection-show]')) {
      const modal = document.getElementById('modal');
      const items = names().map((n) => '<tr><td><a href="/metrics/' + encodeURIComponent(n) + '">' + escapeHTML(n) + '</a></td><td><button type="button" class="btn btn-sm btn-outline-secondary" data-selection-remove="' + escapeHTML(n) + '">Remove</button></td></tr>').join('');
      modal.innerHTML = '<dialog class="dlg panel" data-selection-list><div class="panel-title"><b>Selection</b><span><span data-selection-size>' + selection.size + '</span> metrics</span></div><div><table class="meta">' + items + '</table></div><div class="actions modal-actions"><button type="button" data-close-modal>Close</button></div></dialog>';
    } else if (button.matches('[data-selection-remove]')) {
      selection.delete(button.dataset.selectionRemove);
      button.closest('tr').remove();
      save();
    } else if (button.matches('[data-selection-clear]')) {
      selection = new Set();
      save();
    } else if (button.matches('[data-load-selection]')) {
      if (selection.size === 0) { toast('The selection is empty. Select metrics in the Metric Library first.'); return; }
      post(button.dataset.loadSelection, { metric: names() }, button.dataset.target).catch(failed);
    }
  });

  const escapeHTML = (s) => s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

  // Forms marked data-with-selection send the selected metrics as metric=…
  document.addEventListener('htmx:configRequest', (event) => {
    if (!event.detail.elt.closest('[data-with-selection]')) return;
    const list = names();
    if (event.detail.formData) list.forEach((n) => event.detail.formData.append('metric', n));
    else event.detail.parameters.metric = list;
  });

  document.addEventListener('wizard:selection-refresh', () => render());
  document.addEventListener('htmx:afterSwap', (event) => {
    render(event.detail.target);
    const auto = event.detail.target.querySelector('[data-load-selection][data-auto]');
    if (auto && selection.size > 0) auto.click();
  });
  const start = () => {
    render();
    const auto = document.querySelector('[data-load-selection][data-auto]');
    if (auto && selection.size > 0) auto.click();
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', start); else start();
})();

// Search dialog (sidebar "Search", "/" or Ctrl+K), modelled on chat clients:
// empty, it shows recently visited pages, recent searches and the kinds to
// search for; typing shows findings grouped by kind. A kind narrows the
// search (Backspace in the empty field widens it again). Arrow keys move,
// Enter opens the highlighted finding, Escape closes. History stays in this
// browser (localStorage).
(() => {
  const VISITED = 'wizard.search.visited', SEARCHES = 'wizard.search.recent';
  const dialog = () => document.getElementById('search-dialog');
  const input = () => document.getElementById('search-input');
  const scopeField = () => document.getElementById('search-scope');
  const load = key => { try { return JSON.parse(localStorage.getItem(key)) || []; } catch (_) { return []; } };
  const save = (key, list) => { try { localStorage.setItem(key, JSON.stringify(list)); } catch (_) { /* storage is optional */ } };
  const remember = (key, entry, same, max) => save(key, [entry, ...load(key).filter(x => !same(x))].slice(0, max));
  const el = (tag, props = {}, ...children) => { const e = Object.assign(document.createElement(tag), props); e.append(...children); return e; };

  // Pages worth returning to: a metric or a client.
  const letterOf = token => token.startsWith('source-') ? 'S' : token.startsWith('db-') ? 'D' : (token.startsWith('transformer-') && token.includes('combinator')) ? 'C' : 'K';
  const visited = () => {
    const path = location.pathname;
    let m = path.match(/^\/metrics\/([^/]+)$/);
    if (m && !['names', 'results', 'filters', 'lifecycle'].includes(m[1])) {
      const name = decodeURIComponent(m[1]);
      remember(VISITED, { href: path, name, letter: 'M' }, x => x.href === path, 12);
      return;
    }
    m = path.match(/^\/clients\/([^/]+)$/);
    if (m && !['dependencies', 'discover'].includes(m[1])) {
      const name = decodeURIComponent(m[1]);
      remember(VISITED, { href: path, name, letter: letterOf(name) }, x => x.href === path, 12);
    }
  };

  const options = () => [...dialog().querySelectorAll('.search-body .search-hit, .search-body .recent-tile')].filter(e => e.offsetParent !== null);
  const highlight = index => {
    options().forEach((a, n) => {
      const on = n === index;
      a.classList.toggle('active', on);
      if (on) { a.id = 'search-active'; a.scrollIntoView({ block: 'nearest' }); } else if (a.id === 'search-active') a.removeAttribute('id');
    });
    if (index >= 0) input().setAttribute('aria-activedescendant', 'search-active'); else input().removeAttribute('aria-activedescendant');
  };
  const link = (cls, href, ...children) => el('a', { className: cls, href }, ...children);
  const navLink = a => { a.setAttribute('hx-get', a.getAttribute('href')); a.setAttribute('hx-target', '#content'); a.setAttribute('hx-push-url', 'true'); return a; };
  const renderRecent = () => {
    const box = document.getElementById('search-recent');
    const empty = !input().value.trim() && !scopeField().value;
    box.hidden = !empty;
    if (!empty) return;
    box.replaceChildren();
    const pages = load(VISITED), searches = load(SEARCHES);
    if (pages.length) {
      box.append(el('section', { className: 'search-section' },
        el('div', { className: 'search-section-head' }, el('span', { textContent: 'Recently visited' })),
        el('div', { className: 'recent-tiles' }, ...pages.map(p => navLink(link('recent-tile', p.href,
          el('span', { className: 'search-tile', textContent: p.letter, ariaHidden: 'true' }),
          el('span', { className: 'recent-tile-name', textContent: p.name, title: p.name })))))));
    }
    if (searches.length) {
      const clear = el('button', { type: 'button', className: 'search-more', textContent: 'Clear' });
      clear.dataset.clearSearches = '';
      box.append(el('section', { className: 'search-section' },
        el('div', { className: 'search-section-head' }, el('span', { textContent: 'Recent searches' }), clear),
        ...searches.map(s => {
          const b = el('button', { type: 'button', className: 'search-hit recent-search' },
            el('span', { className: 'search-tile', textContent: '↺', ariaHidden: 'true' }),
            el('span', { className: 'search-hit-text' }, el('b', { textContent: s.q }), s.scope ? el('small', { textContent: s.label }) : ''));
          b.dataset.recentQuery = s.q; b.dataset.recentScope = s.scope || ''; b.dataset.recentLabel = s.label || '';
          return b;
        })));
    }
    htmx.process(box);
  };
  const refresh = () => { renderRecent(); htmx.trigger(input(), 'search-refresh'); };
  const setScope = (key, label) => {
    scopeField().value = key || '';
    const chip = dialog().querySelector('[data-search-scope-chip]');
    chip.hidden = !key;
    chip.firstElementChild.textContent = label || '';
    input().placeholder = key ? 'Search ' + label.toLowerCase() : 'Search metrics, sources, databases, clients';
  };
  const scopeLabel = key => dialog().querySelector(`.search-for[data-search-scope="${key}"] b`)?.textContent || { metric: 'Metrics', source: 'Sources', db: 'Databases', combined: 'Combined', client: 'Other clients' }[key] || key;
  const open = () => {
    const d = dialog();
    if (!d || d.open) return;
    input().value = '';
    setScope('');
    d.showModal();
    input().focus();
    refresh();
  };
  const noteSearch = () => {
    const q = input().value.trim();
    if (!q) return;
    const scope = scopeField().value;
    remember(SEARCHES, { q, scope, label: scope ? scopeLabel(scope) : '' }, x => x.q === q && (x.scope || '') === scope, 8);
  };

  document.addEventListener('click', event => {
    if (event.target.closest('[data-open-search]')) { open(); return; }
    const d = dialog();
    if (!d?.open) return;
    if (event.target === d) { d.close(); return; } // backdrop
    const scope = event.target.closest('[data-search-scope]');
    if (scope) { setScope(scope.dataset.searchScope, scopeLabel(scope.dataset.searchScope)); input().focus(); refresh(); return; }
    if (event.target.closest('[data-clear-search-scope]')) { setScope(''); input().focus(); refresh(); return; }
    if (event.target.closest('[data-clear-searches]')) { save(SEARCHES, []); renderRecent(); input().focus(); return; }
    const recent = event.target.closest('[data-recent-query]');
    if (recent) { input().value = recent.dataset.recentQuery; setScope(recent.dataset.recentScope, recent.dataset.recentLabel); input().focus(); refresh(); return; }
    if (event.target.closest('a.search-hit, a.recent-tile')) { noteSearch(); d.close(); }
  });
  document.addEventListener('keydown', event => {
    const typing = event.target.closest?.('input,textarea,select,[contenteditable]');
    if (((event.key === 'k' || event.key === 'K') && (event.ctrlKey || event.metaKey)) || (event.key === '/' && !typing && !event.ctrlKey && !event.metaKey && !event.altKey)) {
      if (dialog() && !dialog().open) { event.preventDefault(); open(); }
      return;
    }
    if (event.target.id !== 'search-input') return;
    const all = options(), current = all.findIndex(a => a.classList.contains('active'));
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (!all.length) return;
      const step = event.key === 'ArrowDown' ? 1 : -1;
      highlight(current < 0 ? (step > 0 ? 0 : all.length - 1) : (current + step + all.length) % all.length);
    } else if (event.key === 'Enter') {
      event.preventDefault();
      const target = all[current] || dialog().querySelector('#search-results .search-hit');
      if (target && input().value.trim() || current >= 0) target?.click();
    } else if (event.key === 'Backspace' && !input().value && scopeField().value) {
      event.preventDefault(); setScope(''); refresh();
    }
  });
  document.addEventListener('input', event => { if (event.target.id === 'search-input') renderRecent(); });
  document.addEventListener('submit', event => { if (event.target.closest('.search-head')) event.preventDefault(); });
  document.addEventListener('htmx:afterSwap', event => {
    if (event.detail.target?.id !== 'search-results') return;
    // with text, the first finding is the default for Enter
    highlight(input().value.trim() ? options().findIndex(o => o.closest('#search-results')) : -1);
  });
  document.addEventListener('htmx:pushedIntoHistory', visited);
  window.addEventListener('popstate', visited);
  visited();
})();
