(() => {
  const content = document.getElementById('content');
  const modal = document.getElementById('modal');
  const feedback = document.getElementById('change-feedback');
  let dialogFocus = null, dialogBusy = false, dirty = false;
  const stored = (key, value) => {
    try { if (value !== undefined) sessionStorage.setItem(key, JSON.stringify(value)); else return JSON.parse(sessionStorage.getItem(key)); } catch (_) { /* storage is optional */ }
  };
  const area = (path) => /^\/(clients|sources|workshop)(\/|$)/.test(path) ? 'clients' : /^\/(cluster|inbox|rules)(\/|$)/.test(path) ? 'operations' : path.startsWith('/changes') ? 'changes' : 'metrics';
  const navigation = () => {
    const section = area(location.pathname);
    document.querySelectorAll('[data-nav]').forEach(a => a.dataset.nav === section ? a.setAttribute('aria-current', 'page') : a.removeAttribute('aria-current'));
    document.querySelectorAll('[data-section-nav]').forEach(n => {
      n.hidden = n.dataset.sectionNav !== section;
      n.querySelectorAll('a').forEach(a => {
        const u = new URL(a.href, location.href);
        const active = u.pathname === location.pathname && (u.search === location.search || (!u.search && !location.search));
        active ? a.setAttribute('aria-current', 'page') : a.removeAttribute('aria-current');
      });
    });
  };
  const selectTab = (container, name) => {
    if (!container.querySelector('[data-tab="' + name + '"]')) return;
    container.querySelectorAll('[data-tab]').forEach(b => { b.setAttribute('aria-selected', String(b.dataset.tab === name)); b.tabIndex = b.dataset.tab === name ? 0 : -1; });
    container.querySelectorAll('[data-tab-panel]').forEach(p => { p.hidden = p.dataset.tabPanel !== name; });
    stored('wizard-tab:' + location.pathname, name);
  };
  const rememberCatalog = () => {
    const catalog = document.getElementById('catalog-results');
    if (catalog) stored('wizard-catalog', { url: '/metrics?' + catalog.dataset.catalogQuery, scroll: window.scrollY });
  };
  const closeModal = () => { if (!dialogBusy) modal.replaceChildren(); };
  const modalChanged = () => {
    const result = modal.querySelector('[data-change-result]');
    if (result) {
      const shouldRefresh = result.dataset.refresh === 'true';
      const back = result.dataset.return;
      feedback.replaceChildren(result);
      if (shouldRefresh) result.querySelector('.feedback-fallback')?.remove();
      dialogBusy = false;
      if (shouldRefresh) dirty = false;
      modal.replaceChildren();
      modalChanged();
      if (shouldRefresh && back) {
        const url = new URL(back, location.href);
        if (url.origin === location.origin) {
          htmx.ajax('GET', url.pathname + url.search, { target: '#content', swap: 'innerHTML' }).then(() => {
            history.replaceState(null, '', url.pathname + url.search);
            initialize(content);
          });
        }
      }
      return;
    }
    const dialog = modal.querySelector('.modal-dialog');
    const active = Boolean(dialog);
    document.querySelectorAll('body > header, body > main, body > .section-nav, #selection-bar, #change-feedback').forEach(el => { el.inert = active; });
    if (dialog) {
      if (!dialogFocus) dialogFocus = document.activeElement;
      dialog.setAttribute('role', 'dialog'); dialog.setAttribute('aria-modal', 'true');
      const title = dialog.querySelector('.panel-title b, h2, h3');
      if (title) { title.id = 'wizard-dialog-title'; dialog.setAttribute('aria-labelledby', title.id); }
      if (!dialog.contains(document.activeElement)) {
        const first = dialog.querySelector('input:not([type=hidden]),select,textarea,button,a[href],summary');
        first?.focus({ preventScroll: true });
      }
    } else if (dialogFocus) {
      if (dialogFocus.isConnected) dialogFocus.focus({ preventScroll: true });
      dialogFocus = null;
    }
  };
  new MutationObserver(modalChanged).observe(modal, { childList: true });
  document.addEventListener('keydown', event => {
    const tab = event.target.closest?.('[data-tab]');
    if (tab && ['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) {
      const container = tab.closest('[data-tabs]');
      const tabs = [...container.querySelectorAll('[data-tab]')];
      const index = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 : (tabs.indexOf(tab) + (event.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length;
      event.preventDefault(); selectTab(container, tabs[index].dataset.tab); tabs[index].focus();
    }
    const dialog = modal.querySelector('.modal-dialog');
    if (event.key === 'Escape') { if (dialog) { event.preventDefault(); closeModal(); } return; }
    if (event.key === 'Tab' && dialog) {
      const nodes = [...dialog.querySelectorAll('a[href],button,input:not([type=hidden]),select,textarea,summary')].filter(el => !el.disabled && el.getClientRects().length);
      const first = nodes[0], last = nodes[nodes.length - 1];
      if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus(); }
      else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus(); }
    }
  });
  document.addEventListener('input', event => { if (event.target.closest('[data-dirty-form]')) dirty = true; });
  document.addEventListener('change', event => { if (event.target.closest('[data-dirty-form]')) dirty = true; });
  window.addEventListener('beforeunload', event => { if (dirty) { event.preventDefault(); event.returnValue = ''; } });
  document.addEventListener('click', event => {
    if (event.target.closest('[data-close-modal]') || event.target.matches('[data-modal-backdrop]')) closeModal();
    if (event.target.closest('[data-dismiss-feedback]')) feedback.replaceChildren();
    if (event.target.closest('[data-close-inspector]')) { const panel = document.getElementById('metric-inspector'); panel.hidden = true; panel.replaceChildren(); }
    const tab = event.target.closest('[data-tab]');
    if (tab) selectTab(tab.closest('[data-tabs]'), tab.dataset.tab);
    const link = event.target.closest('a[href]');
    if (link) {
      if (link.dataset.inspectMetric) rememberCatalog();
      if (link.getAttribute('hx-target') === '#content') {
        if (dirty && !window.confirm('Discard the unsaved edits and leave this page?')) { event.preventDefault(); event.stopImmediatePropagation(); return; }
        dirty = false; rememberCatalog();
      }
    }
  }, true);
  document.addEventListener('htmx:beforeRequest', event => {
    if (event.detail.elt.closest('form[hx-post^="/changes/pending/"]')) dialogBusy = true;
    if (event.detail.target?.id === 'catalog-results') {
      const panel = document.getElementById('metric-inspector');
      if (panel) { htmx.trigger(panel, 'htmx:abort'); panel.hidden = true; panel.replaceChildren(); }
    }
    if (event.detail.target?.id === 'metric-inspector') event.detail.target.hidden = false;
  });
  document.addEventListener('htmx:afterRequest', event => {
    if (event.detail.elt.closest('form[hx-post^="/changes/pending/"]')) dialogBusy = false;
  });
  // Fetch facet suggestions only when the user opens the filter area.
  document.addEventListener('toggle', event => {
    const details = event.target;
    if (!details.matches('[data-catalog-filters]') || !details.open || details.dataset.loaded) return;
    details.dataset.loaded = 'true';
    const form = details.closest('form');
    const query = new URLSearchParams(new FormData(form));
    htmx.ajax('GET', '/metrics/filters?' + query.toString(), { target: '#catalog-suggestions', swap: 'innerHTML' }).catch(() => { delete details.dataset.loaded; });
  }, true);
  const initialize = (root) => {
    navigation();
    root.querySelectorAll('[data-tabs]').forEach(tabs => selectTab(tabs, location.hash.slice(1) || stored('wizard-tab:' + location.pathname) || 'overview'));
    root.querySelectorAll('[data-dirty-form]').forEach(form => { form.dataset.dirtyForm = 'true'; });
    const back = root.querySelector('[data-catalog-back]');
    if (back) back.addEventListener('click', () => { const saved = stored('wizard-catalog'); if (saved) stored('wizard-restore-scroll', saved); });
    const restore = stored('wizard-restore-scroll');
    if (root.querySelector('#catalog') && restore) { requestAnimationFrame(() => window.scrollTo(0, restore.scroll || 0)); stored('wizard-restore-scroll', null); }
    document.dispatchEvent(new Event('wizard:selection-refresh'));
  };
  document.addEventListener('htmx:afterSwap', event => {
    if (event.detail.target.id === 'content') { dirty = false; initialize(content); content.focus({ preventScroll: true }); }
    if (event.detail.target.id === 'catalog-results') {
      const filters = document.querySelector('[data-catalog-filters]');
      if (filters) { delete filters.dataset.loaded; if (filters.open) filters.dispatchEvent(new Event('toggle')); }
      const panel = document.getElementById('metric-inspector');
      if (panel) { panel.hidden = true; panel.replaceChildren(); }
    }
    if (event.detail.target.id === 'metric-inspector') event.detail.target.hidden = false;
    navigation();
    document.dispatchEvent(new Event('wizard:selection-refresh'));
  });
  document.addEventListener('htmx:pushedIntoHistory', navigation);
  document.addEventListener('htmx:historyRestore', () => initialize(content));
  window.addEventListener('popstate', navigation);
  initialize(document);
})();
