const storeKey = 'ts_api_key';

function showMsg(text, isErr = false) {
  const el = document.getElementById('msg');
  if (!el) return;
  el.textContent = text;
  el.className = 'alert' + (isErr ? ' err' : '');
  el.classList.remove('hidden');
  setTimeout(() => el.classList.add('hidden'), 6000);
}

async function api(path, opts = {}) {
  const key = localStorage.getItem(storeKey) || '';
  const headers = Object.assign({ 'Content-Type': 'application/json' }, opts.headers || {});
  if (key) headers['X-API-Key'] = key;
  const res = await fetch(path, Object.assign({}, opts, { headers }));
  const text = await res.text();
  let json = {};
  try { json = text ? JSON.parse(text) : {}; } catch {}
  if (!res.ok) throw new Error(json.error || ('HTTP ' + res.status));
  return json;
}

function renderNav(activePath) {
  const nav = document.getElementById('navbar');
  if (!nav) return;
  const links = [
    { href: '/chats', label: 'Grup & Topic' },
    { href: '/reports', label: 'Riwayat Rekap' },
    { href: '/bots', label: 'Bot Telegram' },
    { href: '/ai-providers', label: 'AI Provider' }
  ];
  nav.innerHTML = `
    <div class="nav-inner">
      <a class="brand" href="/chats">Telegram Summarizer SaaS</a>
      <div class="nav-links">
        ${links.map(l => `<a href="${l.href}" class="${activePath === l.href ? 'active' : ''}">${l.label}</a>`).join('')}
        <button class="secondary" style="padding:6px 10px;font-size:12px;" onclick="logout()">Keluar</button>
      </div>
    </div>`;
}

async function requireAuth(activePath) {
  renderNav(activePath);
  if (!localStorage.getItem(storeKey)) {
    window.location.href = '/';
    return null;
  }
  try {
    const me = await api('/api/v1/me');
    const info = document.getElementById('tenantBadge');
    if (info) info.textContent = `${me.data.name} (${me.data.email})`;
    return me.data;
  } catch {
    localStorage.removeItem(storeKey);
    window.location.href = '/';
    return null;
  }
}

function logout() {
  localStorage.removeItem(storeKey);
  window.location.href = '/';
}
