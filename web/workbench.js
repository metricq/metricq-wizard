(() => {
  // Filters a list of links or table rows by the text typed into an input
  // with data-filter-list / data-filter-rows (a selector of the container).
  const filter = (input) => {
    const container = document.querySelector(input.dataset.filterList || input.dataset.filterRows);
    if (!container) return;
    const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
    const rows = input.dataset.filterRows ? container.querySelectorAll('tr') : container.querySelectorAll('a, [data-filter-item]');
    const hideStored = document.querySelector('[data-hide-stored]')?.checked;
    rows.forEach(row => {
      const text = row.textContent.toLowerCase() + ' ' + [...row.querySelectorAll('input')].map(i => i.value.toLowerCase()).join(' ');
      row.hidden = !words.every(w => text.includes(w)) || (hideStored && row.classList.contains('row-stored'));
    });
  };
  document.addEventListener('input', event => {
    const input = event.target;
    if (input.matches?.('[data-filter-list], [data-filter-rows]')) filter(input);
  });
  // "hide stored metrics" in the workshop table re-applies the row filter.
  document.addEventListener('change', event => {
    if (!event.target.matches?.('[data-hide-stored]')) return;
    const input = document.querySelector('[data-filter-rows="#workshop-table tbody"]');
    if (input) filter(input);
  });

  // Interval fields take "400ms", "6m40s" or "4d15h6m40s" (days, then a Go
  // duration); anything else is marked while typing. The server checks again.
  const intervalPattern = /^(\d+d)?((\d+(\.\d+)?(ns|us|µs|μs|ms|s|m|h))+)?$/;
  document.addEventListener('input', event => {
    const input = event.target;
    if (!input.matches?.('.interval-input')) return;
    const value = input.value.trim();
    input.classList.toggle('is-invalid', value === '' || !intervalPattern.test(value));
  });

  // Counts active metrics of a metric table.
  const count = (table) => {
    const pane = table.closest('.metrics-pane');
    const label = pane?.querySelector('[data-active-count]');
    if (!label) return;
    const boxes = [...table.querySelectorAll('tbody input[name=metric]')];
    label.textContent = boxes.filter(b => b.checked).length + ' of ' + boxes.length + ' ' + (label.dataset.verb || 'active');
  };
  // "Add object…" in a metrics table: the adding happens in the item
  // settings below, so open them there and put the cursor in the field.
  document.addEventListener('click', event => {
    const button = event.target.closest?.('[data-open-settings]');
    if (!button) return;
    const field = document.querySelector(button.dataset.openSettings);
    const details = field?.closest('details');
    if (!field || !details) return;
    details.open = true;
    field.scrollIntoView({block: 'center', behavior: 'smooth'});
    field.focus({preventScroll: true});
  });

  document.addEventListener('change', event => {
    const box = event.target;
    if (box.matches?.('[data-check-all]')) {
      const table = box.closest('table');
      table.querySelectorAll('tbody tr').forEach(row => {
        const input = row.querySelector('input[name=metric]');
        if (input && !row.hidden && !input.disabled) input.checked = box.checked;
      });
      count(table);
    } else if (box.matches?.('input[name=metric]') && box.closest('.metrics-pane')) {
      count(box.closest('table'));
    }
  });

  // Text areas grow with their content (one scrollbar only). Browsers without
  // CSS field-sizing get the height set here, also when a tab reveals them.
  if (!(window.CSS && CSS.supports('field-sizing', 'content'))) {
    const grow = (t) => { if (t.offsetParent) { t.style.height = 'auto'; t.style.height = t.scrollHeight + 2 + 'px'; } };
    const growAll = () => document.querySelectorAll('textarea.form-control').forEach(grow);
    document.addEventListener('input', event => { if (event.target.matches?.('textarea.form-control')) grow(event.target); });
    document.addEventListener('htmx:afterSettle', growAll);
    document.addEventListener('click', event => { if (event.target.closest?.('[data-tab], summary')) setTimeout(growAll); });
    document.addEventListener('DOMContentLoaded', growAll);
  }

  // Marks the selected item of the workbench list.
  document.addEventListener('click', event => {
    const link = event.target.closest?.('[data-item-link]');
    if (!link) return;
    link.parentElement.querySelectorAll('[data-item-link]').forEach(a => a.classList.toggle('active', a === link));
  });
})();
