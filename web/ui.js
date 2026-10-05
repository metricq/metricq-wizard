(() => {
  // HTMX does not swap error responses; show them instead of failing silently.
  const toast = (message, error = true) => {
    const t = document.getElementById('toast');
    if (!t) return;
    t.textContent = message;
    t.className = 'show' + (error ? ' error' : '');
    clearTimeout(t._timer);
    t._timer = setTimeout(() => { t.className = ''; }, 6000);
  };
  document.addEventListener('htmx:responseError', (event) => {
    const xhr = event.detail.xhr;
    let message = xhr.status + ' ' + xhr.statusText;
    try { message = JSON.parse(xhr.responseText).error || message; } catch (_) { if (xhr.responseText) message = xhr.responseText.slice(0, 300); }
    toast(message);
  });
  document.addEventListener('htmx:sendError', () => toast('The wizard is not reachable.'));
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
    const response = await fetch(url, { method: 'POST', body, headers: { 'HX-Request': 'true', 'HX-Current-URL': location.href } });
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

  document.addEventListener('click', async (event) => {
    const button = event.target.closest('[data-select-all], [data-selection-action], [data-selection-show], [data-selection-clear], [data-selection-remove], [data-load-selection], [data-selection-dialog]');
    if (!button) return;
    if (button.matches('[data-select-all]')) {
      button.disabled = true;
      try {
        const response = await fetch(button.dataset.selectAll, { headers: { 'HX-Request': 'true' } });
        const answer = await response.json();
        if (!response.ok) throw new Error(answer.error || response.statusText);
        answer.names.forEach((n) => selection.add(n));
        save();
        toast(answer.names.length + ' metrics added to the selection' + (answer.names.length >= answer.limit ? ' (limit reached)' : '') + '.', false);
      } catch (error) { toast(error.message); } finally { button.disabled = false; }
    } else if (button.matches('[data-selection-action]')) {
      post('/metrics/lifecycle', { action: button.dataset.selectionAction, metric: names() }, '#modal').catch(error => toast(error.message));
    } else if (button.matches('[data-selection-dialog]')) {
      try {
        const response = await fetch(button.dataset.selectionDialog, { headers: { 'HX-Request': 'true' } });
        if (!response.ok) throw new Error(response.status + ' ' + response.statusText);
        const modal = document.getElementById('modal');
        modal.innerHTML = await response.text(); htmx.process(modal); render(modal);
      } catch (error) { toast(error.message); }
    } else if (button.matches('[data-selection-show]')) {
      const modal = document.getElementById('modal');
      const items = names().map((n) => '<tr><td><a href="/metrics/' + encodeURIComponent(n) + '">' + escapeHTML(n) + '</a></td><td><button type="button" class="secondary" data-selection-remove="' + escapeHTML(n) + '">Remove</button></td></tr>').join('');
      modal.innerHTML = '<div class="modal-backdrop" onclick="if(event.target===this)this.parentNode.innerHTML=\'\'"><section class="panel modal-dialog" data-selection-list><div class="panel-title"><b>Selection</b><span><span data-selection-size>' + selection.size + '</span> metrics</span></div><div style="overflow:auto;max-height:60vh"><table class="meta">' + items + '</table></div><div class="actions modal-actions"><button type="button" onclick="document.getElementById(\'modal\').innerHTML=\'\'">Close</button></div></section></div>';
    } else if (button.matches('[data-selection-remove]')) {
      selection.delete(button.dataset.selectionRemove);
      button.closest('tr').remove();
      save();
    } else if (button.matches('[data-selection-clear]')) {
      selection = new Set();
      save();
    } else if (button.matches('[data-load-selection]')) {
      if (selection.size === 0) { toast('The selection is empty. Select metrics in the Metric Library first.'); return; }
      post(button.dataset.loadSelection, { metric: names() }, button.dataset.target).catch(error => toast(error.message));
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
