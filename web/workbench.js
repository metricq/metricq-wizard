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

  // Interval fields take Go durations ("111h6m40s"); the hint below shows
  // them for people ("4.63 days"), like the server does on load.
  const goDurationSeconds = (text) => {
    const units = { ns: 1e-9, us: 1e-6, 'µs': 1e-6, 'μs': 1e-6, ms: 1e-3, s: 1, m: 60, h: 3600 };
    const s = text.trim();
    if (!/^(\d+(\.\d+)?(ns|us|µs|μs|ms|s|m|h))+$/.test(s)) return null;
    let total = 0;
    for (const [, num, , unit] of s.matchAll(/(\d+(\.\d+)?)(ns|us|µs|μs|ms|s|m|h)/g)) total += Number(num) * units[unit];
    return total > 0 ? total : null;
  };
  const periodText = (seconds) => {
    const trim = (v) => String(Number(v.toPrecision(3)));
    if (seconds < 1e-3) return trim(seconds * 1e6) + ' µs';
    if (seconds < 1) return trim(seconds * 1e3) + ' ms';
    if (seconds < 60) return trim(seconds) + ' s';
    if (seconds < 3600) return trim(seconds / 60) + ' min';
    if (seconds < 86400) return trim(seconds / 3600) + ' h';
    const days = trim(seconds / 86400);
    return days === '1' ? '1 day' : days + ' days';
  };
  document.addEventListener('input', event => {
    const input = event.target;
    if (!input.matches?.('[data-duration]')) return;
    const hint = input.nextElementSibling;
    if (!hint?.classList.contains('duration-hint')) return;
    const seconds = goDurationSeconds(input.value);
    hint.textContent = seconds === null ? 'invalid' : periodText(seconds);
    hint.classList.toggle('invalid', seconds === null);
  });

  // Counts active metrics of a metric table.
  const count = (table) => {
    const pane = table.closest('.metrics-pane');
    const label = pane?.querySelector('[data-active-count]');
    if (!label) return;
    const boxes = [...table.querySelectorAll('tbody input[name=metric]')];
    label.textContent = boxes.filter(b => b.checked).length + ' of ' + boxes.length + ' active';
  };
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
