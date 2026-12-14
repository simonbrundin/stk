<script setup lang="ts">
import { fetchChanges } from '~/composables/useChanges'
import type { Change } from '~/composables/useChanges'

/** Ändringsloggen: vad som faktiskt förändrades, av vem och när. */

const changes = ref<Change[]>([])
const loading = ref(false)
const error = ref<string | null>(null)

const dateFormatter = new Intl.DateTimeFormat('sv-SE', {
  timeZone: 'Europe/Stockholm',
  dateStyle: 'short',
  timeStyle: 'medium',
})

const actionLabels: Record<string, string> = {
  created: 'Skapad i MATCHi',
  adopted: 'Adopterad',
  moved: 'Flyttad',
  comment_updated: 'Kommentar uppdaterad',
  conflict_opened: 'Konflikt öppnad',
  conflict_resolved: 'Konflikt löst',
  approved: 'Godkänd',
  rejected: 'Avvisad',
  notified: 'Medlem meddelad',
  orphan_cancelled: 'Avbokad (borta ur kommunen)',
  setting_changed: 'Inställning ändrad',
}

function actionLabel(action: string): string {
  return actionLabels[action] ?? action
}

function formatWhen(value: string): string {
  return dateFormatter.format(new Date(value))
}

/** Kort beskrivning av before/after, för tooltip. */
function values(change: Change): string {
  const before = change.before ? JSON.stringify(change.before) : ''
  const after = change.after ? JSON.stringify(change.after) : ''

  if (before && after) {
    return `${before} → ${after}`
  }

  return after || before
}

async function load(): Promise<void> {
  loading.value = true
  error.value = null

  try {
    changes.value = await fetchChanges(100)
  } catch (cause: unknown) {
    error.value = cause instanceof Error ? cause.message : 'Kunde inte hämta historiken.'
    changes.value = []
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void load()
})
</script>

<template>
  <main class="page">
    <header class="page__header">
      <h1>Historik</h1>
      <p class="page__lead">
        De senaste ändringarna som synkroniseringen och personalen gjort.
        Loggen är append-only — rader ändras aldrig.
      </p>
    </header>

    <section class="panel">
      <p v-if="error" class="notice notice--error">{{ error }}</p>
      <p v-else-if="loading && changes.length === 0" class="notice">Hämtar historiken…</p>
      <p v-else-if="changes.length === 0" class="notice">
        Inga ändringar loggade ännu.
      </p>

      <table v-if="changes.length" class="table">
        <thead>
          <tr>
            <th>Tid</th>
            <th>Vem</th>
            <th>Åtgärd</th>
            <th>Bokning</th>
            <th>Detalj</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="change in changes" :key="change.id">
            <td class="nowrap">{{ formatWhen(change.created_at) }}</td>
            <td>{{ change.actor }}</td>
            <td>
              <span class="badge" :class="`badge--${change.action}`">{{ actionLabel(change.action) }}</span>
            </td>
            <td class="nowrap">
              <span v-if="change.kommun_appointment_id">#{{ change.kommun_appointment_id }}</span>
              <span v-if="change.matchi_court_id" class="muted"> · bana {{ change.matchi_court_id }}</span>
            </td>
            <td :title="values(change)">{{ change.detail || values(change) }}</td>
          </tr>
        </tbody>
      </table>
    </section>
  </main>
</template>

<style scoped>
.page {
  max-width: 72rem;
  margin: 0 auto;
  padding: 2.5rem 1.25rem 4rem;
  color: var(--color-text, #1f2933);
}

.page__header h1 {
  margin: 0 0 0.25rem;
  font-size: 1.75rem;
}

.page__lead {
  margin: 0 0 1.5rem;
  color: var(--color-muted, #64748b);
}

.panel {
  background: var(--color-surface, #fff);
  border: 1px solid var(--color-border, #e2e8f0);
  border-radius: 0.75rem;
  padding: 1.25rem;
  overflow-x: auto;
}

.table {
  width: 100%;
  border-collapse: collapse;
  font-size: 0.875rem;
}

.table th {
  text-align: left;
  font-size: 0.75rem;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  color: var(--color-muted, #64748b);
  padding: 0.4rem 0.6rem;
  border-bottom: 1px solid var(--color-border, #e2e8f0);
}

.table td {
  padding: 0.45rem 0.6rem;
  border-bottom: 1px solid #f1f5f9;
  vertical-align: top;
}

.nowrap {
  white-space: nowrap;
}

.muted {
  color: var(--color-muted, #64748b);
}

.badge {
  padding: 0.1rem 0.5rem;
  border-radius: 999px;
  background: #f1f5f9;
  color: #334155;
  font-size: 0.75rem;
  white-space: nowrap;
}

.badge--created,
.badge--adopted {
  background: #dcfce7;
  color: #15803d;
}

.badge--conflict_opened {
  background: #fee2e2;
  color: #b91c1c;
}

.badge--approved {
  background: #dbeafe;
  color: #1d4ed8;
}

.badge--setting_changed {
  background: #fef3c7;
  color: #92400e;
}

.notice {
  margin: 0;
  padding: 0.6rem 0.75rem;
  border-radius: 0.5rem;
  background: #f8fafc;
  color: #334155;
}

.notice--error {
  background: #fef2f2;
  color: #b91c1c;
}
</style>
