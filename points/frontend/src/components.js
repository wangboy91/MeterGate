const $ = s => document.querySelector(s)
const esc = x => String(x ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))
const num = x => Number(x || 0).toLocaleString('en-US')
const paths = {
  home:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
  accounts:'M15 21v-2a5 5 0 0 0-5-5H7a5 5 0 0 0-5 5v2 M8.5 3a4 4 0 1 0 .01 0 M16 4a4 4 0 0 1 0 7 M18 15q4 1 4 6',
  lots:'M3 8h18v4H3z M5 12v9h14v-9 M12 8v13 M12 8C3 8 5 1 9 3q2 1 3 5C21 8 19 1 15 3q-2 1-3 5',
  orders:'M5 3h14v18l-3-2-4 2-4-2-3 2z M9 8h6 M9 12h5',
  movements:'M4 7h16l-4-4 M20 17H4l4 4',
  currencies:'M3 8a9 4 0 1 0 18 0a9 4 0 1 0-18 0 M3 8v8a9 4 0 0 0 18 0V8 M3 12a9 4 0 0 0 18 0',
  plans:'M4 6h6m4 0h6M4 12h12m4 0h1M4 18h2m5 0h9M10 6a2 2 0 1 0 4 0a2 2 0 1 0-4 0 M16 12a2 2 0 1 0 4 0a2 2 0 1 0-4 0 M6 18a2 2 0 1 0 4 0a2 2 0 1 0-4 0',
  keys:'M7 7l-5 5 5 5 M17 7l5 5-5 5 M14 4l-4 16',
  refresh:'M20 11a8 8 0 1 0-2 6 M20 5v6h-6',add:'M12 5v14 M5 12h14',
  out:'M10 4H4v16h6 M10 12h11l-4-4 M21 12l-4 4',
  in:'M12 3v13l5-5 M12 16l-5-5 M4 17v4h16v-4',
  clock:'M12 3a9 9 0 1 0 .01 0 M12 7v5l3 2', close:'M6 6l12 12M18 6 6 18',
}
const icon = k => `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="`+paths[k]+`"/></svg>`
const brand = `<div class="brand"><svg class="logo" viewBox="0 0 40 40" aria-hidden="true"><rect width="40" height="40" rx="12" fill="#007662"/><path d="M8 22l12 7 12-7v5l-12 7-12-7z" fill="#82e3c7"/><path d="M8 15l12-7 12 7v4l-12 7-12-7z" fill="white"/><circle cx="20" cy="16" r="3.5" fill="#007662"/></svg>PointDesk</div>`

export { $, esc, num, icon, brand }
