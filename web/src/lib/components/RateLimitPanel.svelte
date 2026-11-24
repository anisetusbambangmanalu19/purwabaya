<script lang="ts">
  import { onMount } from 'svelte'
  import { listManagedIPs, setLogging, setRateLimit, type ManagedIPSummary } from '../api'

  export let onChanged: (() => Promise<void>) | undefined = undefined

  let managedIPs: ManagedIPSummary[] = []
  let publicIP = ''
  let rate = ''
  let burst = ''
  let loggingEnabled = false
  let dryRun = true
  let loadingIPs = true
  let savingRate = false
  let savingLogging = false
  let errorMessage = ''
  let successMessage = ''

  $: selectedIP = managedIPs.find((item) => item.public_ip === publicIP)

  async function loadManagedIPs() {
    loadingIPs = true
    errorMessage = ''
    try {
      managedIPs = await listManagedIPs()
      syncSelectedSettings()
    } catch (error) {
      errorMessage = error instanceof Error ? error.message : 'Gagal memuat public IP terkelola.'
    } finally {
      loadingIPs = false
    }
  }

  function syncSelectedSettings() {
    const item = managedIPs.find((entry) => entry.public_ip === publicIP)
    rate = item?.settings.rate_limit_pps ? String(item.settings.rate_limit_pps) : ''
    burst = item?.settings.rate_burst ? String(item.settings.rate_burst) : ''
    loggingEnabled = item?.settings.logging_on ?? false
    errorMessage = ''
    successMessage = ''
  }

  async function submitRateLimit(event: SubmitEvent) {
    event.preventDefault()
    errorMessage = ''
    successMessage = ''

    const rateNumber = Number(rate)
    const burstNumber = burst.trim() === '' ? 0 : Number(burst)
    if (!selectedIP) {
      errorMessage = 'Pilih public IP yang sudah dikelola Purwabaya.'
      return
    }
    if (!Number.isInteger(rateNumber) || rateNumber < 1) {
      errorMessage = 'Rate harus berupa bilangan bulat minimal 1 paket per detik.'
      return
    }
    if (!Number.isInteger(burstNumber) || burstNumber < 0) {
      errorMessage = 'Burst harus berupa bilangan bulat minimal 0.'
      return
    }

    savingRate = true
    try {
      const result = await setRateLimit(publicIP, rateNumber, burstNumber, dryRun)
      successMessage = result.dry_run
        ? `Preview rate limit berhasil. File: ${result.dry_run_path}`
        : `Rate limit ${rateNumber} pps berhasil diterapkan pada ${publicIP}.`
      if (!result.dry_run) {
        await loadManagedIPs()
        await onChanged?.()
      }
    } catch (error) {
      errorMessage = error instanceof Error ? error.message : 'Gagal mengatur rate limit.'
    } finally {
      savingRate = false
    }
  }

  async function submitLogging(event: SubmitEvent) {
    event.preventDefault()
    errorMessage = ''
    successMessage = ''

    if (!selectedIP) {
      errorMessage = 'Pilih public IP yang sudah dikelola Purwabaya.'
      return
    }

    savingLogging = true
    try {
      const result = await setLogging(publicIP, loggingEnabled, dryRun)
      successMessage = result.dry_run
        ? `Preview logging ${loggingEnabled ? 'aktif' : 'nonaktif'} berhasil. File: ${result.dry_run_path}`
        : `Drop logging berhasil ${loggingEnabled ? 'diaktifkan' : 'dinonaktifkan'} pada ${publicIP}.`
      if (!result.dry_run) {
        await loadManagedIPs()
        await onChanged?.()
      }
    } catch (error) {
      errorMessage = error instanceof Error ? error.message : 'Gagal mengatur logging.'
    } finally {
      savingLogging = false
    }
  }

  onMount(loadManagedIPs)
</script>

<section class="settings-page">
  <div class="page-intro">
    <div>
      <p class="eyebrow">Traffic policy</p>
      <h2>Rate limits &amp; logging</h2>
      <p>Configure packet rate and drop logging for a managed public IP.</p>
    </div>
    <label class="ip-picker">
      Managed public IP
      <input bind:value={publicIP} list="policy-managed-ips" onchange={syncSelectedSettings} placeholder={loadingIPs ? 'Loading IPs...' : 'Type or select public IP'} autocomplete="off" disabled={loadingIPs || managedIPs.length === 0} />
      <datalist id="policy-managed-ips">
        {#each managedIPs as item (item.public_ip)}
          <option value={item.public_ip}>{item.public_ip} · {item.mode}</option>
        {/each}
      </datalist>
    </label>
  </div>

  {#if loadingIPs}
    <p class="notice" role="status">Loading managed public IPs...</p>
  {:else if managedIPs.length === 0}
    <p class="notice" role="status">Belum ada public IP terkelola. Buat assignment terlebih dahulu di menu Assignments.</p>
  {/if}

  {#if errorMessage}<p class="feedback error" role="alert">{errorMessage}</p>{/if}
  {#if successMessage}<p class="feedback success" role="status">{successMessage}</p>{/if}

  <section class="settings-grid">
    <article class="settings-card">
      <div class="card-heading">
        <div><span class="eyebrow">Packets per second</span><h3>Rate limit</h3></div>
        <strong class="current-value">{selectedIP?.settings.rate_limit_pps ? `${selectedIP.settings.rate_limit_pps} pps` : 'Not set'}</strong>
      </div>
      <p class="card-description">Limit packet throughput for the selected public IP.</p>
      <form onsubmit={submitRateLimit}>
        <label>Rate (pps)<input bind:value={rate} type="number" min="1" step="1" placeholder="500" /></label>
        <label>Burst<input bind:value={burst} type="number" min="0" step="1" placeholder="100" /></label>
        <button type="submit" disabled={savingRate || loadingIPs || !selectedIP}>
          {savingRate ? 'Saving...' : 'Set rate limit'}
        </button>
      </form>
    </article>

    <article class="settings-card">
      <div class="card-heading">
        <div><span class="eyebrow">Drop events</span><h3>Logging</h3></div>
        <span class:enabled={selectedIP?.settings.logging_on} class="state-badge">{selectedIP?.settings.logging_on ? 'Enabled' : 'Disabled'}</span>
      </div>
      <p class="card-description">Enable or disable logging for dropped traffic on this IP.</p>
      <form onsubmit={submitLogging}>
        <label class="toggle-row">
          <input bind:checked={loggingEnabled} type="checkbox" />
          <span>{loggingEnabled ? 'Enable drop logging' : 'Disable drop logging'}</span>
        </label>
        <button type="submit" disabled={savingLogging || loadingIPs || !selectedIP}>
          {savingLogging ? 'Saving...' : 'Update logging'}
        </button>
      </form>
    </article>
  </section>

  <label class="dry-run-row">
    <input bind:checked={dryRun} type="checkbox" />
    Preview only <span>Enabled by default; preview does not apply changes.</span>
  </label>
</section>

<style>
  .settings-page { margin-top: 40px; }
  .page-intro { display: flex; justify-content: space-between; align-items: end; gap: 24px; }
  .eyebrow { margin: 0; color: var(--teal); font-family: var(--mono); font-size: 10px; text-transform: uppercase; }
  h2 { margin: 7px 0 5px; font-size: 21px; }
  .page-intro p:not(.eyebrow), .card-description { margin: 0; color: var(--muted); font-size: 12px; }
  .ip-picker { display: grid; gap: 7px; min-width: 260px; color: var(--ink); font-size: 11px; font-weight: 700; }
  input:not([type='checkbox']) { min-height: 40px; padding: 0 11px; border: 1px solid var(--line); border-radius: 5px; background: #fff; color: var(--ink); font: inherit; }
  .notice, .feedback { margin: 20px 0 0; padding: 12px 14px; border-left: 3px solid var(--amber); background: #fff8eb; color: #77521d; font-size: 12px; }
  .feedback { border: 0; border-radius: 5px; }
  .feedback.error { background: #fff0ef; color: #943a39; }
  .feedback.success { background: #e8f5ed; color: #276344; }
  .settings-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; margin-top: 24px; }
  .settings-card { padding: 22px; border: 1px solid var(--line); border-radius: 8px; background: var(--surface); }
  .card-heading { display: flex; justify-content: space-between; align-items: center; gap: 10px; }
  h3 { margin: 6px 0 0; color: var(--ink); font-size: 17px; }
  .current-value { color: var(--teal-dark); font-family: var(--mono); font-size: 11px; }
  .state-badge { padding: 5px 8px; border-radius: 4px; background: #edf1ef; color: var(--muted); font-size: 10px; }
  .state-badge.enabled { background: #e3f2eb; color: #276344; }
  .card-description { min-height: 36px; margin-top: 10px; line-height: 1.5; }
  form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 13px; margin-top: 18px; }
  form label:not(.toggle-row) { display: grid; gap: 7px; color: var(--ink); font-size: 11px; font-weight: 700; }
  form button { min-height: 40px; grid-column: 1 / -1; border: 0; border-radius: 5px; background: var(--teal); color: #fff; font-size: 12px; font-weight: 700; }
  form button:disabled { opacity: .6; cursor: wait; }
  .toggle-row { display: flex; align-items: center; gap: 9px; grid-column: 1 / -1; color: var(--ink); font-size: 12px; }
  .dry-run-row { display: flex; align-items: center; gap: 9px; margin-top: 18px; color: var(--ink); font-size: 11px; font-weight: 700; }
  .dry-run-row span { color: var(--muted); font-weight: 400; }
  @media (max-width: 760px) {
    .page-intro { align-items: stretch; flex-direction: column; }
    .ip-picker { min-width: 0; }
    .settings-grid { grid-template-columns: 1fr; }
  }
</style>