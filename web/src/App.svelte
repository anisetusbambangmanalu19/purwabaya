<script lang="ts">
  import { onMount } from 'svelte'
  import AssignPortForm from './lib/components/AssignPortForm.svelte'
  import DeassignForm from './lib/components/DeassignForm.svelte'
  import FirewallPanel from './lib/components/FirewallPanel.svelte'
  import RateLimitPanel from './lib/components/RateLimitPanel.svelte'
  import ConnectionPanel from './lib/components/ConnectionPanel.svelte'
  import { listManagedIPs, type ManagedIPSummary } from './lib/api'

  const demoData: ManagedIPSummary[] = [
    {
      public_ip: '203.0.113.10',
      mode: 'port',
      assignments: [{ id: 21, type: 'port', public_ip: '203.0.113.10', public_port: 8080, local_ip: '10.0.0.10', local_port: 80, proto: 'tcp', user_id: 1042, created_at: '2026-11-03T10:42:00Z' }],
      settings: { rate_limit_pps: 500, rate_burst: 100, logging_on: true },
    },
    {
      public_ip: '203.0.113.11',
      mode: 'port',
      assignments: [{ id: 22, type: 'port', public_ip: '203.0.113.11', public_port: 443, local_ip: '10.0.0.11', local_port: 8443, proto: 'tcp', user_id: 1048, created_at: '2026-11-03T09:18:00Z' }],
      settings: { rate_limit_pps: 0, rate_burst: 0, logging_on: false },
    },
  ]

  let managedIPs: ManagedIPSummary[] = []
  let selectedView = 'Overview'
  let search = ''
  let loading = true
  let usingDemo = false
  let errorMessage = ''
  let lastUpdated = ''

  $: filteredIPs = managedIPs.filter((item) => item.public_ip.toLowerCase().includes(search.toLowerCase()))
  $: assignmentCount = managedIPs.reduce((total, item) => total + item.assignments.length, 0)
  $: loggingCount = managedIPs.filter((item) => item.settings.logging_on).length
  $: limitedCount = managedIPs.filter((item) => item.settings.rate_limit_pps > 0).length

  async function loadAssignments() {
    loading = true
    errorMessage = ''

    try {
      managedIPs = await listManagedIPs()
      usingDemo = false
      lastUpdated = new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
    } catch (error) {
      managedIPs = demoData
      usingDemo = true
      errorMessage = error instanceof Error ? error.message : 'Unable to reach the API'
    } finally {
      loading = false
    }
  }

  function chooseView(view: string) {
    selectedView = view
  }

  onMount(loadAssignments)
</script>

<svelte:head>
  <title>Purwabaya Control Room</title>
  <meta name="description" content="Public IP NAT and firewall operations dashboard" />
</svelte:head>

<div class="shell">
  <aside class="sidebar">
    <div class="brand">
      <div class="brand-mark">P</div>
      <div><strong>purwabaya</strong><span>network control</span></div>
    </div>

    <div class="nav-label">Workspace</div>
    <nav aria-label="Main navigation">
      {#each ['Overview', 'Assignments', 'Firewall', 'Rate limits', 'Connection'] as view}
        <button class:active={selectedView === view} class="nav-item" onclick={() => chooseView(view)}>
          <span class="nav-dot"></span>{view}
        </button>
      {/each}
    </nav>

    <div class="sidebar-footer">
      <div class="server-state"><span></span> API connected</div>
      <small>Local operator console</small>
    </div>
  </aside>

  <main class="content">
    <header class="topbar">
      <div><p class="eyebrow">Operations / {selectedView}</p><h1>{selectedView}</h1></div>
      <div class="topbar-actions">
        <span class:offline={usingDemo} class="connection-pill"><span></span>{usingDemo ? 'Demo data' : 'Live API'}</span>
        <button class="refresh-button" onclick={loadAssignments} disabled={loading}>{loading ? 'Loading...' : 'Refresh data'}</button>
      </div>
    </header>

    {#if errorMessage}
      <div class="notice" role="status"><strong>API unavailable.</strong> Showing preview data so you can review the interface.<span>{errorMessage}</span></div>
    {/if}

    {#if selectedView === 'Connection'}
      <ConnectionPanel onConnected={loadAssignments} />
    {:else if selectedView === 'Rate limits'}
      <RateLimitPanel onChanged={loadAssignments} />
    {:else if selectedView === 'Firewall'}
      <FirewallPanel />
    {:else if selectedView === 'Overview' || selectedView === 'Assignments'}
      {#if selectedView === 'Assignments'}
        <AssignPortForm />
        <DeassignForm />
      {/if}
      <section class="intro-row">
        <div><h2>Network at a glance</h2><p>Monitor public IP mappings and the policies protecting them.</p></div>
        <span class="updated">{lastUpdated ? `Updated at ${lastUpdated}` : 'Waiting for API'}</span>
      </section>

      <section class="metrics" aria-label="Network summary">
        <article class="metric metric-primary"><span class="metric-label">Managed IPs</span><strong>{managedIPs.length}</strong><span class="metric-detail">active public addresses</span></article>
        <article class="metric"><span class="metric-label">NAT mappings</span><strong>{assignmentCount}</strong><span class="metric-detail">port and host assignments</span></article>
        <article class="metric"><span class="metric-label">Rate limited</span><strong>{limitedCount}</strong><span class="metric-detail">policies currently applied</span></article>
        <article class="metric metric-warning"><span class="metric-label">Logging enabled</span><strong>{loggingCount}</strong><span class="metric-detail">drop logging policies</span></article>
      </section>

      <section class="table-section">
        <div class="section-heading">
          <div><h2>Assigned public IPs</h2><p>Every mapping currently managed by this node.</p></div>
          <label class="search-box"><span>Search IP</span><input bind:value={search} placeholder="203.0.113.10" /></label>
        </div>

        <div class="table-wrap">
          <table>
            <thead><tr><th>Public IP</th><th>Mode</th><th>Forwarding</th><th>Local target</th><th>Policy</th><th>Logging</th></tr></thead>
            <tbody>
              {#each filteredIPs as item}
                {#each item.assignments as assignment}
                  <tr>
                    <td><strong class="ip-address">{item.public_ip}</strong><small>ID {assignment.id}</small></td>
                    <td><span class="mode-badge">{item.mode}</span></td>
                    <td><strong>{assignment.proto.toUpperCase()} {assignment.public_port}</strong><small>{assignment.type}</small></td>
                    <td><strong>{assignment.local_ip}</strong><small>port {assignment.local_port}</small></td>
                    <td>{#if item.settings.rate_limit_pps > 0}<span class="policy-badge">{item.settings.rate_limit_pps} pps</span>{:else}<span class="muted">Open</span>{/if}</td>
                    <td><span class:enabled={item.settings.logging_on} class="logging-state">{item.settings.logging_on ? 'Enabled' : 'Off'}</span></td>
                  </tr>
                {:else}
                  <tr><td><strong class="ip-address">{item.public_ip}</strong></td><td><span class="mode-badge">{item.mode}</span></td><td colspan="4" class="muted">No port assignments</td></tr>
                {/each}
              {:else}
                <tr><td colspan="6" class="empty-state">No public IP matches your search.</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>
    {:else}
      <section class="coming-soon"><span class="coming-kicker">Next workspace</span><h2>{selectedView}</h2><p>This view is ready for the next API-backed workflow. The dashboard foundation is in place.</p></section>
    {/if}
  </main>
</div>
