// MCP keys in Settings. Classic script: uses the globals of app.js when its
// functions run.

const mcpAddress = () => `${location.origin}/mcp`;

function renderMcpCard() {
  return `
    <div class="card" style="padding:18px;" data-mcp-card>
      <div class="card-top" style="border-bottom:1px solid var(--line); padding-bottom:10px; margin-bottom:14px;">
        <div>
          <span class="kicker">Agents</span>
          <h3 style="font-size:15px; margin:2px 0 0; color:var(--text-bright);">MCP access</h3>
        </div>
        <button type="button" class="secondary-button" data-mcp-copy-address>Copy address</button>
      </div>
      <p class="card-subtitle" style="margin-bottom:14px;">
        Lets an agent such as Hermes read and manage this router at <code>${escapeHtml(mcpAddress())}</code>.
        Each key has full administrator rights, including deleting accounts and reading keys. Changes appear in Security Logs.
      </p>
      <div data-mcp-keys aria-live="polite">Loading keys…</div>
      <form class="ui-row" data-mcp-create style="margin-top:14px; align-items:end;">
        <label class="setting-field" style="flex:1 1 200px; min-width:0;">Agent name
          <input name="name" maxlength="60" required placeholder="hermes" />
        </label>
        <button type="submit" class="solid-button">Create key</button>
      </form>
      <div data-mcp-secret hidden style="margin-top:14px;">
        <label class="setting-field">New key, shown only once
          <input readonly data-mcp-secret-value />
        </label>
        <button type="button" class="secondary-button" data-mcp-copy-secret style="margin-top:8px;">Copy key</button>
      </div>
    </div>`;
}

function renderMcpKeys(keys) {
  if (!keys.length) return '<p class="card-subtitle">No keys yet. MCP is off until you create one.</p>';
  const date = (iso) => new Date(iso).toLocaleString();
  return keys.map((key) => `
    <div class="ui-row" style="justify-content:space-between; padding:10px 0; border-bottom:1px solid var(--line);">
      <div style="min-width:0;">
        <strong style="overflow-wrap:anywhere;">${escapeHtml(key.name)}</strong> <code>${escapeHtml(key.hint)}</code>
        <div class="ui-mono-muted">${key.lastUsedAt ? `Last used ${escapeHtml(date(key.lastUsedAt))}` : 'Never used'}</div>
      </div>
      <button type="button" class="secondary-button" data-mcp-revoke="${escapeHtml(key.id)}" data-mcp-name="${escapeHtml(key.name)}">Revoke</button>
    </div>`).join('');
}

function bindMcpCard() {
  const card = document.querySelector('[data-mcp-card]');
  if (!card) return;
  const list = card.querySelector('[data-mcp-keys]');
  const secretBox = card.querySelector('[data-mcp-secret]');
  const secretInput = card.querySelector('[data-mcp-secret-value]');
  const copy = async (value, done) => {
    try {
      await copyText(value);
      showToast(done, 'success');
    } catch {
      showToast('Copy failed. Select the text and copy it.', 'error');
    }
  };
  const load = async () => {
    try {
      list.innerHTML = renderMcpKeys((await request('/api/admin/mcp-keys')).keys || []);
    } catch (error) {
      list.textContent = `Could not load the keys: ${error.message}`;
    }
  };
  card.querySelector('[data-mcp-copy-address]').onclick = () => copy(mcpAddress(), 'Address copied.');
  card.querySelector('[data-mcp-copy-secret]').onclick = () => copy(secretInput.value, 'Key copied.');
  list.onclick = async (event) => {
    const button = event.target.closest('[data-mcp-revoke]');
    if (!button) return;
    const sure = await showConfirmModal({ title: 'Revoke MCP key', kicker: 'MCP access', message: `${button.dataset.mcpName} loses access at once.`, confirmText: 'Revoke key', danger: true });
    if (!sure) return;
    button.disabled = true;
    try {
      await request(`/api/admin/mcp-keys/${encodeURIComponent(button.dataset.mcpRevoke)}`, { method: 'DELETE' });
      showToast('Key revoked.', 'success');
    } catch (error) {
      showToast(error.message, 'error');
    }
    load();
  };
  card.querySelector('[data-mcp-create]').onsubmit = async (event) => {
    event.preventDefault();
    const form = event.target;
    const button = form.querySelector('button');
    button.disabled = true;
    try {
      const made = await request('/api/admin/mcp-keys', { method: 'POST', body: JSON.stringify({ name: form.elements.name.value }) });
      secretInput.value = made.secret;
      secretBox.hidden = false;
      secretInput.select();
      form.reset();
      load();
    } catch (error) {
      showToast(error.message, 'error');
    } finally {
      button.disabled = false;
    }
  };
  load();
}
