<script lang="ts">
  import { deassign } from '../api'

  let sequence = ''
  let dryRun = false
  let loading = false
  let errorMessage = ''
  let successMessage = ''

  async function submitForm(event: SubmitEvent) {
    event.preventDefault()
    errorMessage = ''
    successMessage = ''

    const sequenceNumber = Number(sequence)
    if (!Number.isInteger(sequenceNumber) || sequenceNumber <= 0) {
      errorMessage = 'Sequence harus berupa angka positif.'
      return
    }

    loading = true

    try {
      const result = await deassign(sequenceNumber, dryRun)
      successMessage = result.dry_run
        ? `Preview berhasil. File: ${result.dry_run_path}`
        : `Assignment ${sequenceNumber} berhasil dihapus.${result.cascaded ? ' Konfigurasi IP ikut dibersihkan.' : ''}`
      if (!dryRun) sequence = ''
    } catch (error) {
      errorMessage = error instanceof Error ? error.message : 'Gagal menghapus assignment.'
    } finally {
      loading = false
    }
  }
</script>

<section class="mutation-panel">
  <div class="panel-heading">
    <div>
      <span class="eyebrow">Assignment lifecycle</span>
      <h2>Deassign</h2>
      <p>Remove an existing assignment using its sequence number.</p>
    </div>
  </div>

  <form onsubmit={submitForm}>
    <label>
      Sequence
      <input bind:value={sequence} type="number" min="1" placeholder="1" />
    </label>

    <label class="checkbox-field">
      <input bind:checked={dryRun} type="checkbox" />
      Preview only
    </label>

    <button type="submit" disabled={loading}>
      {loading ? 'Removing...' : 'Deassign'}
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
    grid-template-columns: minmax(180px, 280px) 1fr;
    gap: 16px;
    align-items: end;
  }

  label {
    display: grid;
    gap: 8px;
    color: #31444b;
    font-size: 13px;
    font-weight: 700;
  }

  input {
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
    background: #a63d40;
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