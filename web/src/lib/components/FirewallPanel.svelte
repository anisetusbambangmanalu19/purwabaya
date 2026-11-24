<script lang="ts">
  import { onMount } from 'svelte'
  import { addACLEntry, listFirewall, listManagedIPs, type ACLEntry, type ManagedIPSummary } from '../api'

  let action: 'whitelist' | 'blacklist' = 'whitelist'
  let publicIP = ''
  let managedIPs: ManagedIPSummary[] = []
  let sourceIP = ''
  let port = ''
  let dryRun = true
  let force = false
  let entries: ACLEntry[] = []
  let submitting = false
  let loadingList = false
  let loadingIPs = true
  let errorMessage = ''
  let successMessage = ''
  let listMessage = ''
  let ipLoadError = ''

  const ipv4Pattern = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/

  async function loadManagedIPs() {
    loadingIPs = true
    ipLoadError = ''
    try {
      managedIPs = await listManagedIPs()
    } catch (error) {
      ipLoadError = error instanceof Error ? error.message : 'Gagal memuat public IP terkelola.'
    } finally {
      loadingIPs = false
    }
  }

  async function loadEntries() {
    errorMessage = ''
    listMessage = ''

    if (!managedIPs.some((item) => item.public_ip === publicIP)) {
      errorMessage = 'Pilih public IP yang sudah dikelola Purwabaya.'
      return
    }

    loadingList = true
    try {
      entries = await listFirewall(publicIP.trim())
      listMessage = `${entries.length} aturan ditemukan untuk ${publicIP.trim()}.`
    } catch (error) {
      errorMessage = error instanceof Error ? error.message : 'Gagal memuat aturan firewall.'
    } finally {
      loadingList = false
    }
  }

  async function submitRule(event: SubmitEvent) {
    event.preventDefault()
    errorMessage = ''
    successMessage = ''

    const normalizedPublicIP = publicIP.trim()
    const normalizedSourceIP = sourceIP.trim()
    const portNumber = port.trim() === '' ? 0 : Number(port)

    if (!managedIPs.some((item) => item.public_ip === normalizedPublicIP)) {
      errorMessage = 'Pilih public IP yang sudah dikelola Purwabaya.'
      return
    }

    if (normalizedSourceIP && !ipv4Pattern.test(normalizedSourceIP)) {
      errorMessage = 'Source IP harus berupa IPv4 yang valid atau dikosongkan.'
      return
    }

    if (!Number.isInteger(portNumber) || portNumber < 0 || portNumber > 65535) {
      errorMessage = 'Port harus berupa angka antara 0-65535.'
      return
    }

    submitting = true
    try {
      const result = await addACLEntry(action, {
        public_ip: normalizedPublicIP,
        source_ip: normalizedSourceIP || undefined,
        port: portNumber,
        dry_run: dryRun,
        force,
      })

      successMessage = result.dry_run
        ? `Preview ${action} berhasil. File: ${result.dry_run_path}`
        : `Aturan ${action} berhasil dibuat dengan ID ${result.id}.`

      if (!result.dry_run) {
        await loadEntries()
        sourceIP = ''
        port = ''
      }
    } catch (error) {
      errorMessage = error instanceof Error ? error.message : `Gagal menambahkan ${action}.`
    } finally {
      submitting = false
    }
  }

  onMount(loadManagedIPs)
</script>

<section class="firewall-page">
  <div class="page-intro">
    <div>
      <p class="eyebrow">Access control</p>
      <h2>Firewall rules</h2>
      <p>Manage source and port exceptions for a public IP.</p>
    </div>
    <span class="scope-note">Preview aktif: perubahan belum diterapkan</span>
  </div>

  {#if loadingIPs}
    <p class="managed-notice" role="status">Memuat public IP terkelola...</p>
  {:else if ipLoadError}
    <p class="managed-notice error" role="alert">Gagal memuat daftar IP: {ipLoadError}</p>
  {:else if managedIPs.length === 0}
    <p class="managed-notice" role="status">Belum ada public IP yang dikelola. Buat assignment terlebih dahulu di menu Assignments. Assignment dengan Preview only tidak menambahkan IP ke daftar.</p>
  {/if}

  <section class="rule-panel">
    <form onsubmit={submitRule}>
      <label>
        Action
        <select bind:value={action}>
          <option value="whitelist">Whitelist</option>
          <option value="blacklist">Blacklist</option>
        </select>
      </label>

      <label>
        Public IP <span class="required">Pilih IP terkelola</span>
        <input bind:value={publicIP} list="firewall-managed-ips" placeholder={loadingIPs ? 'Memuat IP...' : 'Ketik atau pilih public IP'} autocomplete="off" disabled={loadingIPs || managedIPs.length === 0} />
        <datalist id="firewall-managed-ips">
          {#each managedIPs as item (item.public_ip)}
            <option value={item.public_ip}>{item.public_ip} · {item.mode}</option>
          {/each}
        </datalist>
      </label>

      <label>
        Source IP <span class="optional">Optional, blank = any source</span>
        <input bind:value={sourceIP} placeholder="198.51.100.25" autocomplete="off" />
      </label>

      <label>
        Port <span class="optional">Optional, 0 = all ports</span>
        <input bind:value={port} type="number" min="0" max="65535" placeholder="0" />
      </label>

      <div class="options-row">
        <label class="check-option">
          <input bind:checked={dryRun} type="checkbox" />
          Preview only
        </label>
        <label class="check-option">
          <input bind:checked={force} type="checkbox" />
          Force rule
        </label>
      </div>

      <button class:danger={action === 'blacklist'} class="submit-button" type="submit" disabled={submitting || loadingIPs || managedIPs.length === 0}>
        {submitting ? 'Submitting...' : `Add ${action}`}
      </button>
    </form>

    {#if errorMessage}
      <p class="feedback error" role="alert">{errorMessage}</p>
    {/if}
    {#if successMessage}
      <p class="feedback success" role="status">{successMessage}</p>
    {/if}
  </section>

  <section class="rules-section">
    <div class="rules-heading">
      <div>
        <h3>Current rules</h3>
        <p>Enter a public IP above and load its firewall entries.</p>
      </div>
      <button class="load-button" type="button" onclick={loadEntries} disabled={loadingList || loadingIPs || managedIPs.length === 0}>
        {loadingList ? 'Loading...' : 'Load rules'}
      </button>
    </div>

    {#if listMessage}<p class="list-message">{listMessage}</p>{/if}

    <div class="table-wrap">
      <table>
        <thead>
          <tr><th>ID</th><th>Source</th><th>Port</th><th>Action</th><th>Origin</th><th>Created</th></tr>
        </thead>
        <tbody>
          {#each entries as entry (entry.id)}
            <tr>
              <td class="mono">{entry.id}</td>
              <td class="mono">{entry.source_ip || 'Any source'}</td>
              <td class="mono">{entry.port === 0 ? 'All ports' : entry.port}</td>
              <td><span class:blocked={entry.action === 'blacklist'} class="action-badge">{entry.action}</span></td>
              <td>{entry.auto_created ? 'Automatic' : 'Manual'}</td>
              <td>{entry.created_at ? new Date(entry.created_at).toLocaleString() : '-'}</td>
            </tr>
          {:else}
            <tr><td class="empty-state" colspan="6">No firewall rules loaded.</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
  </section>
</section>

<style>
  .firewall-page { margin-top: 40px; }
  .page-intro, .rules-heading { display: flex; justify-content: space-between; align-items: end; gap: 20px; }
  .page-intro h2 { margin: 7px 0 5px; font-size: 21px; }
  .page-intro p:not(.eyebrow), .rules-heading p { margin: 0; color: var(--muted); font-size: 12px; }
  .eyebrow { margin: 0; color: var(--teal); }
  .scope-note { color: #80602d; font-size: 11px; }
  .managed-notice { margin: 20px 0 0; padding: 12px 14px; border-left: 3px solid var(--amber); background: #fff8eb; color: #77521d; font-size: 12px; line-height: 1.5; }
  .managed-notice.error { border-color: #a63d40; background: #fff0ef; color: #943a39; }
  .rule-panel { margin-top: 22px; padding: 22px; border: 1px solid var(--line); border-radius: 8px; background: var(--surface); }
  form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
  form > label { display: grid; gap: 7px; color: var(--ink); font-size: 12px; font-weight: 700; }
  .required, .optional { color: var(--muted); font-size: 10px; font-weight: 400; }
  input:not([type='checkbox']), select { width: 100%; min-height: 41px; padding: 0 11px; border: 1px solid var(--line); border-radius: 5px; background: #fff; color: var(--ink); font: inherit; }
  input:focus, select:focus { outline: 2px solid #b9dfd8; border-color: var(--teal); }
  .options-row { display: flex; align-items: center; gap: 20px; }
  .check-option { display: flex; align-items: center; gap: 8px; color: var(--ink); font-size: 11px; }
  .submit-button, .load-button { min-height: 40px; padding: 0 15px; border: 0; border-radius: 5px; background: var(--teal); color: #fff; font-size: 12px; font-weight: 700; }
  .submit-button { justify-self: end; min-width: 135px; }
  .submit-button.danger { background: #a63d40; }
  button:disabled { opacity: .6; cursor: wait; }
  .load-button { border: 1px solid var(--line); background: #fff; color: var(--ink); }
  .feedback { margin: 16px 0 0; padding: 11px 13px; border-radius: 5px; font-size: 12px; overflow-wrap: anywhere; }
  .feedback.error { background: #fff0ef; color: #943a39; }
  .feedback.success { background: #e8f5ed; color: #276344; }
  .rules-section { margin-top: 35px; }
  .rules-heading { margin-bottom: 14px; }
  .rules-heading h3 { margin: 0 0 5px; font-size: 16px; }
  .list-message { color: var(--muted); font-size: 11px; }
  .table-wrap { overflow-x: auto; border: 1px solid var(--line); border-radius: 7px; background: var(--surface); }
  table { width: 100%; min-width: 700px; border-collapse: collapse; text-align: left; }
  th { padding: 11px 13px; background: var(--soft); color: var(--muted); font-family: var(--mono); font-size: 10px; font-weight: 500; text-transform: uppercase; }
  td { padding: 13px; border-top: 1px solid #edf2f0; font-size: 11px; }
  .mono { font-family: var(--mono); }
  .action-badge { padding: 4px 7px; border-radius: 4px; background: #e3f2eb; color: #276344; font-family: var(--mono); font-size: 10px; }
  .action-badge.blocked { background: #fff0ef; color: #943a39; }
  .empty-state { padding: 28px; color: var(--muted); text-align: center; }
  @media (max-width: 650px) {
    .page-intro, .rules-heading { align-items: flex-start; flex-direction: column; }
    form { grid-template-columns: 1fr; }
    .options-row { flex-wrap: wrap; }
    .submit-button { justify-self: stretch; }
  }
</style>