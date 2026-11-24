<script lang="ts">
  import { connectSession } from '../api'

  export let onConnected: (() => Promise<void>) | undefined = undefined

  let baseURL = '/api/v1'
  let mode: 'disabled' | 'enabled' = 'disabled'
  let publicKeyPEM = ''
  let sessionID = ''
  let connecting = false
  let errorMessage = ''
  let successMessage = ''

  async function submitConnection(event: SubmitEvent) {
    event.preventDefault()
    errorMessage = ''
    successMessage = ''
    connecting = true

    try {
      const result = await connectSession(baseURL, mode, publicKeyPEM, sessionID)
      successMessage = mode === 'enabled'
        ? `Session authenticated successfully${result.nodeID !== undefined ? ` on node ${result.nodeID}` : ''}.`
        : 'Session created. API requests can now use this connection.'
      await onConnected?.()
    } catch (error) {
      errorMessage = error instanceof Error ? error.message : 'Gagal membuat koneksi API.'
    } finally {
      connecting = false
    }
  }

  function generateSessionID() {
    sessionID = crypto.randomUUID()
  }
</script>

<section class="connection-page">
  <div class="page-intro">
    <p class="eyebrow">API setup</p>
    <h2>Connection</h2>
    <p>Configure the Purwabaya API endpoint and establish a session.</p>
  </div>

  <section class="connection-panel">
    <form onsubmit={submitConnection}>
      <label>
        API base URL
        <input bind:value={baseURL} placeholder="/api/v1" autocomplete="url" />
        <small>Development uses /api/v1 through the Vite proxy to localhost:8080.</small>
      </label>

      <label>
        Session authentication
        <select bind:value={mode}>
          <option value="disabled">Disabled on server</option>
          <option value="enabled">Enabled on server</option>
        </select>
      </label>

      {#if mode === 'enabled'}
        <label>
          Server public key (PEM)
          <textarea bind:value={publicKeyPEM} rows="6" placeholder="-----BEGIN PUBLIC KEY-----"></textarea>
          <small>Obtain this out-of-band with the purwabaya session-pubkey command.</small>
        </label>

        <label>
          Session ID
          <span class="session-input">
            <input bind:value={sessionID} placeholder="A unique session ID" autocomplete="off" />
            <button type="button" class="generate-button" onclick={generateSessionID}>Generate</button>
          </span>
          <small>The ID is encrypted in the browser and kept only in memory for API requests.</small>
        </label>
      {/if}

      <button class="connect-button" type="submit" disabled={connecting}>
        {connecting ? 'Connecting...' : 'Connect to API'}
      </button>
    </form>

    {#if errorMessage}<p class="feedback error" role="alert">{errorMessage}</p>{/if}
    {#if successMessage}<p class="feedback success" role="status">{successMessage}</p>{/if}
  </section>

  <p class="security-note">
    For local development, the API can run with session authentication disabled. In deployments, keep the API on a private network and use HTTPS through an appropriate reverse proxy.
  </p>
</section>

<style>
  .connection-page { margin-top: 40px; max-width: 820px; }
  .page-intro .eyebrow { margin: 0; color: var(--teal); font-family: var(--mono); font-size: 10px; text-transform: uppercase; }
  h2 { margin: 7px 0 5px; font-size: 21px; }
  .page-intro p:last-child { margin: 0; color: var(--muted); font-size: 12px; }
  .connection-panel { margin-top: 22px; padding: 24px; border: 1px solid var(--line); border-radius: 8px; background: var(--surface); }
  form { display: grid; gap: 18px; }
  form > label { display: grid; gap: 7px; color: var(--ink); font-size: 12px; font-weight: 700; }
  input, select, textarea { width: 100%; min-height: 42px; padding: 10px 12px; border: 1px solid var(--line); border-radius: 5px; background: #fff; color: var(--ink); font: inherit; }
  textarea { min-height: 130px; resize: vertical; font-family: var(--mono); font-size: 11px; }
  small { color: var(--muted); font-size: 10px; font-weight: 400; }
  .session-input { display: flex; gap: 9px; }
  .generate-button { flex: 0 0 auto; padding: 0 12px; border: 1px solid var(--line); border-radius: 5px; background: #fff; color: var(--ink); font-size: 11px; font-weight: 700; }
  .connect-button { min-height: 42px; border: 0; border-radius: 5px; background: var(--teal); color: #fff; font-size: 12px; font-weight: 700; }
  button:disabled { opacity: .6; cursor: wait; }
  .feedback { margin: 16px 0 0; padding: 11px 13px; border-radius: 5px; font-size: 12px; overflow-wrap: anywhere; }
  .feedback.error { background: #fff0ef; color: #943a39; }
  .feedback.success { background: #e8f5ed; color: #276344; }
  .security-note { margin-top: 17px; color: var(--muted); font-size: 11px; line-height: 1.6; }
</style>