<script lang="ts">
  import { assignPort } from '../api'

  let publicIP = ''
  let publicPort = ''
  let localIP = ''
  let localPort = ''
  let proto: 'tcp' | 'udp' = 'tcp'
  let dryRun = false

  let loading = false
  let errorMessage = ''
  let successMessage = ''

  async function submitForm(event: SubmitEvent) {
    event.preventDefault()

    errorMessage = ''
    successMessage = ''

    const publicPortNumber = Number(publicPort)
    const localPortNumber = Number(localPort)

    if (!publicIP || !localIP) {
      errorMessage = 'Public IP dan Local IP wajib diisi.'
      return
    }

    if (
      !Number.isInteger(publicPortNumber) ||
      publicPortNumber < 1 ||
      publicPortNumber > 65535
    ) {
      errorMessage = 'Public port harus berada di antara 1-65535.'
      return
    }

    if (
      !Number.isInteger(localPortNumber) ||
      localPortNumber < 1 ||
      localPortNumber > 65535
    ) {
      errorMessage = 'Local port harus berada di antara 1-65535.'
      return
    }

    loading = true

    try {
      const result = await assignPort({
        public_ip: publicIP,
        public_port: publicPortNumber,
        local_ip: localIP,
        local_port: localPortNumber,
        proto,
        dry_run: dryRun,
      })

      if (result.dry_run) {
        successMessage = `Preview berhasil. File: ${result.dry_run_path}`
      } else {
        successMessage = `Assignment berhasil dibuat. Sequence: ${result.sequence}`
      }

      publicIP = ''
      publicPort = ''
      localIP = ''
      localPort = ''
    } catch (error) {
      errorMessage =
        error instanceof Error ? error.message : 'Gagal membuat assignment.'
    } finally {
      loading = false
    }
  }
</script>

<section class="mutation-panel">
  <div class="panel-heading">
    <div>
      <span class="eyebrow">NAT configuration</span>
      <h2>Assign port</h2>
      <p>Forward a public port to a local service.</p>
    </div>
  </div>

  <form onsubmit={submitForm}>
    <label>
      Public IP
      <input bind:value={publicIP} placeholder="203.0.113.11" />
    </label>

    <label>
      Public port
      <input bind:value={publicPort} type="number" placeholder="8080" />
    </label>

    <label>
      Local IP
      <input bind:value={localIP} placeholder="10.0.0.10" />
    </label>

    <label>
      Local port
      <input bind:value={localPort} type="number" placeholder="80" />
    </label>

    <label>
      Protocol
      <select bind:value={proto}>
        <option value="tcp">TCP</option>
        <option value="udp">UDP</option>
      </select>
    </label>

    <label class="checkbox-field">
      <input bind:checked={dryRun} type="checkbox" />
      Preview only
    </label>

    <button type="submit" disabled={loading}>
      {loading ? 'Saving...' : 'Create assignment'}
    </button>
  </form>

  {#if errorMessage}
    <p class="form-error">{errorMessage}</p>
  {/if}

  {#if successMessage}
    <p class="form-success">{successMessage}</p>
  {/if}
</section>

<style>
  .mutation-panel {
    margin-bottom: 24px;
    padding: 24px;
    border: 1px solid #dce5e8;
    border-radius: 16px;
    background: #ffffff;
  }

  .panel-heading {
    margin-bottom: 20px;
  }

  h2,
  p {
    margin: 0;
  }

  form {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 16px;
  }

  label {
    display: grid;
    gap: 8px;
    color: #31444b;
    font-size: 13px;
    font-weight: 700;
  }

  input,
  select {
    min-height: 42px;
    padding: 0 12px;
    border: 1px solid #cbd9de;
    border-radius: 8px;
    font: inherit;
  }

  button {
    min-height: 42px;
    border: 0;
    border-radius: 8px;
    background: #187496;
    color: white;
    font: inherit;
    font-weight: 700;
    cursor: pointer;
  }

  button:disabled {
    opacity: 0.6;
    cursor: wait;
  }

  .checkbox-field {
    display: flex;
    align-items: center;
    grid-column: 1 / -1;
  }

  .form-error {
    margin-top: 16px;
    color: #a63d40;
  }

  .form-success {
    margin-top: 16px;
    color: #24744d;
  }

  @media (max-width: 700px) {
    form {
      grid-template-columns: 1fr;
    }
  }
</style>