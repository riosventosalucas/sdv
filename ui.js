"use strict";
const one = s => document.querySelector(s);
const all = s => [...document.querySelectorAll(s)];
const main = one('.workspace');
if (main) {
  const account = one('.user');
  const search = one('#search');
  const mobile = matchMedia('(max-width:900px)');
  one('#menu').onclick = () => document.body.classList.toggle(mobile.matches ? 'expanded' : 'compact');
  const hideNav = () => document.body.classList.remove('expanded');
  one('.shade').onclick = hideNav;
  one('#collapse').onclick = () => {
    const branches = all('.tree details');
    const open = !branches.some(el => el.open);
    branches.forEach(el => el.open = open);
  };
  document.addEventListener('click', e => {
    if (!account.contains(e.target)) account.open = false;
    if (e.target.matches('dialog')) {
      const box = e.target.getBoundingClientRect();
      if (e.clientX < box.left || e.clientX > box.right || e.clientY < box.top || e.clientY > box.bottom) e.target.close();
    }
  });
  document.addEventListener('keydown', e => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k' && !one('dialog[open]')) {
      e.preventDefault();
      search.showModal();
    }
    if (e.key === 'Escape') { account.open = false; hideNav(); }
  });
  all('[data-parent]').forEach(el => el.value = main.dataset.path);
  all('[data-open]').forEach(el => el.onclick = () => {
    hideNav();
    account.open = false;
    const dialog = document.getElementById(el.dataset.open);
    if (dialog.id === 'global-role') {
      const { account, action } = el.dataset;
      dialog.querySelector('[name=name]').value = account;
      dialog.querySelector('[name=action]').value = action;
      dialog.querySelector('[data-target-user]').textContent = account;
      dialog.querySelector('[data-promote]').hidden = action !== 'promote';
      dialog.querySelector('[data-demote]').hidden = action !== 'demote';
      dialog.querySelector('[type=submit]').textContent = el.textContent;
    }
    dialog.showModal();
  });
  all('[data-close]').forEach(el => el.onclick = () => el.closest('dialog').close());
  let timer;
  function toast(message) {
    clearTimeout(timer);
    const out = one('output');
    out.textContent = message;
    out.hidden = false;
    timer = setTimeout(() => out.hidden = true, 2400);
  }
  if (one('#source')) renderSource(one('#source'));
  all('[data-copy]').forEach(el => el.onclick = async () => {
    try { await navigator.clipboard.writeText(el.dataset.copy); toast('Copiado al portapapeles'); }
    catch { window.prompt('Copiá el texto', el.dataset.copy); }
  });
  function filter(input, selector, placeholder) {
    const entries = all(selector);
    input.oninput = () => {
      const term = input.value.trim().toLowerCase();
      entries.forEach(el => el.hidden = !el.textContent.toLowerCase().includes(term));
      placeholder.hidden = entries.some(el => !el.hidden);
      if (input.id === 'filter') {
        all('.section').forEach(el => el.hidden = !!term && !el.querySelector('.entry:not([hidden])'));
        placeholder.textContent = term ? 'Sin resultados.' : 'Todavía no hay elementos en esta vista.';
        if (!term && one('.section')) placeholder.hidden = true;
      }
    };
    input.oninput();
  }
  filter(one('#search input'), '.results .entry', one('#search p'));
  one('#search input').onkeydown = e => {
    if (e.key === 'Enter') one('.results .entry:not([hidden])')?.click();
  };
  if (one('#filter')) {
    filter(one('#filter'), 'main .entry', one('#noresults'));
    let dir = 1;
    one('#order').onclick = () => {
      dir *= -1;
      one('#order span').textContent = dir === 1 ? 'A–Z' : 'Z–A';
      all('main .box').forEach(el => {
        const items = [...el.querySelectorAll('.entry')];
        items.sort((a,b) => dir*a.dataset.name.localeCompare(b.dataset.name,'es'));
        items.forEach(row => el.append(row));
      });
    };
  }
  all('time').forEach(el => {
    const date = new Date(el.dateTime);
    el.title = date.toLocaleString('es-AR');
    const minutes = Math.floor((Date.now() - date.getTime())/60000);
    el.textContent = minutes < 0 || minutes >= 1440 ? date.toLocaleDateString('es-AR') :
      minutes < 1 ? 'Ahora' : minutes < 60 ? 'Hace '+minutes+' min' : 'Hace '+Math.floor(minutes/60)+' h';
  });
  if (location.hash.startsWith('#job-')) {
    const job = document.getElementById(location.hash.slice(1));
    if (job) job.open = true;
  }
}

// Keep the original source for copying, independently of formatting and line numbers.
function renderSource(source) {
  const raw = source.textContent;
  const viewer = one('#viewer');
  const ext = source.dataset.path.toLowerCase().split('/').pop().split('.').pop();
  const aliases = {html:'xml',htm:'xml',svg:'xml',sh:'bash',jsx:'javascript',tsx:'typescript',yml:'yaml',md:'markdown',py:'python'};
  const language = window.hljs?.getLanguage(aliases[ext] || ext);
  const label = {html:'HTML',htm:'HTML',svg:'SVG'}[ext] || language?.name || 'Texto';
  const lines = raw ? raw.replace(/\n$/, '').split('\n').length : 0;
  one('#source-meta').textContent = label+' · '+lines+(lines===1?' línea':' líneas');
  if (language && !language.disableAutodetect && lines <= 10000) {
    source.className = 'language-'+(aliases[ext] || ext);
    hljs.highlightElement(source);
  }
  // Split text nodes, retaining nested token styles across multiline strings.
  const result = document.createDocumentFragment();
  let current, number = 0;
  function startLine() {
    const row = document.createElement('span');
    const anchor = document.createElement('a');
    current = document.createElement('span');
    row.className = 'loc';
    row.id = 'L'+(++number);
    anchor.href = '#'+row.id;
    anchor.dataset.line = number;
    anchor.setAttribute('aria-label','Línea '+number);
    row.append(anchor,current);
    result.append(row);
  }
  function tokens(node, classes) {
    if (node.nodeType !== Node.TEXT_NODE) {
      const style = node === source ? classes : classes+' '+node.className;
      node.childNodes.forEach(child => tokens(child,style));
      return;
    }
    node.data.split('\n').forEach((text,i) => {
      if (i && number < lines) startLine();
      if (!text) return;
      if (!classes) { current.append(text); return; }
      const token = document.createElement('span');
      token.className = classes;
      token.textContent = text;
      current.append(token);
    });
  }
  if (lines <= 10000) {
    if (lines) startLine();
    tokens(source,'');
    source.replaceChildren(result);
  }
  const target = document.getElementById(location.hash.slice(1));
  if (target?.classList.contains('loc')) target.scrollIntoView({block:'center'});
  one('#copy-source').dataset.copy = raw;
  for (const [id, mode] of [['wrap','wrap'],['expand','big']]) {
    const button = document.getElementById(id);
    button.onclick = () => {
      const active = viewer.classList.toggle(mode);
      button.setAttribute('aria-pressed',active);
      if (id === 'expand') button.title = active ? 'Restaurar tamaño (Esc)' : 'Ampliar código';
    };
  }
  document.addEventListener('keydown',e => {
    if (e.key === 'Escape' && viewer.classList.contains('big')) one('#expand').click();
  });
}
one('.branch-picker select')?.addEventListener('change', e => e.target.form.requestSubmit());
