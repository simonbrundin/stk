<script setup lang="ts">
import {
  approveConflict,
  fetchConflicts,
  markConflictNotified,
  rejectConflict,
} from '~/composables/useConflicts'
import type { Conflict, Recommendation } from '~/composables/useConflicts'
import { setPendingConflictCount } from '~/composables/usePendingConflictCount'

/**
 * Kön av konflikter: kommunbokningar som behöver en tid som redan är bokad i
 * MATCHi. Kommunen har förtur, men medlemmen flyttas bara efter att en
 * anställd godkänt förslaget - och medlemmen kontaktas alltid manuellt.
 *
 * Visas under dagsvyn på /bookings.
 */

const emit = defineEmits<{ changed: [] }>()

const conflicts = ref<Conflict[]>([])

/** Genomförda konflikter som väntar på att medlemmen ska kontaktas. */
const pendingContact = ref<Conflict[]>([])
const loading = ref(false)
const error = ref<string | null>(null)
const approvedBy = ref('')

/** Konflikter som just nu hanteras. */
const busy = ref<Set<number>>(new Set())

/** Kvittenser, en per konflikt. */
const messages = ref<Map<number, string>>(new Map())

const timeZone = 'Europe/Stockholm'

const dateFormatter = new Intl.DateTimeFormat('sv-SE', {
  timeZone,
  weekday: 'long',
  day: 'numeric',
  month: 'long',
})

const timeFormatter = new Intl.DateTimeFormat('sv-SE', {
  timeZone,
  hour: '2-digit',
  minute: '2-digit',
})

function formatDay(value: string): string {
  return dateFormatter.format(new Date(value))
}

function formatTime(value: string): string {
  return timeFormatter.format(new Date(value))
}

function isBusy(conflict: Conflict): boolean {
  return busy.value.has(conflict.id)
}

function messageFor(conflict: Conflict): string | undefined {
  return messages.value.get(conflict.id)
}

function recommendationOf(conflict: Conflict): Recommendation | undefined {
  return conflict.recommendation?.kind ? conflict.recommendation : undefined
}

function alternativesOf(conflict: Conflict): Recommendation[] {
  return conflict.recommendation?.alternatives ?? []
}

/** Hur många minuter medlemmen får kvar med förslaget. */
function minutesFor(recommendation: Recommendation): number {
  if (recommendation.kind === 'none') {
    return 0
  }

  return Math.round((new Date(recommendation.end).getTime() - new Date(recommendation.start).getTime()) / 60_000)
}

async function load(): Promise<void> {
  loading.value = true
  error.value = null

  try {
    const [proposed, executed] = await Promise.all([
      fetchConflicts('proposed'),
      fetchConflicts('executed'),
    ])

    conflicts.value = proposed
    pendingContact.value = executed
    setPendingConflictCount(proposed.length)
  } catch (cause: unknown) {
    error.value = messageFrom(cause, 'Kunde inte hämta konflikterna.')
    conflicts.value = []
    pendingContact.value = []
  } finally {
    loading.value = false
  }
}

async function approve(conflict: Conflict): Promise<void> {
  await decide(conflict, async () => {
    await approveConflict(conflict.id, approvedBy.value)
    setMessage(conflict.id, 'Genomförd. Medlemmen måste kontaktas manuellt.')
  })
}

async function markNotified(conflict: Conflict): Promise<void> {
  await decide(conflict, async () => {
    await markConflictNotified(conflict.id)
    setMessage(conflict.id, 'Kvitterat. Medlemmen är meddelad.')
  })
}

async function reject(conflict: Conflict): Promise<void> {
  await decide(conflict, async () => {
    await rejectConflict(conflict.id, approvedBy.value)
    setMessage(conflict.id, 'Avvisad. Ingen tid ändrades i MATCHi.')
  })
}

/** Kör ett beslut och laddar om listan. */
async function decide(conflict: Conflict, action: () => Promise<void>): Promise<void> {
  busy.value = new Set(busy.value).add(conflict.id)

  try {
    await action()
    await load()
    // Låt dagsvyn ovan uppdatera schemat - godkännande ändrar i MATCHi.
    emit('changed')
  } catch (cause: unknown) {
    setMessage(conflict.id, messageFrom(cause, 'Åtgärden misslyckades.'))
  } finally {
    const pending = new Set(busy.value)
    pending.delete(conflict.id)
    busy.value = pending
  }
}

function setMessage(id: number, message: string): void {
  const updated = new Map(messages.value)
  updated.set(id, message)
  messages.value = updated
}

function messageFrom(cause: unknown, fallback: string): string {
  if (cause && typeof cause === 'object' && 'data' in cause) {
    const data = (cause as { data?: { error?: string } }).data
    if (data?.error) {
      return data.error
    }
  }

  return cause instanceof Error ? cause.message : fallback
}

onMounted(() => {
  void load()
})
</script>

<template>
  <section id="konflikter" class="conflicts">
    <header class="conflicts__header">
      <h2>
        Konflikter
        <span v-if="conflicts.length > 0" class="count-badge">{{ conflicts.length }}</span>
      </h2>
      <p class="conflicts__lead">
        Kommunbokningar som behöver en tid som redan är bokad i MATCHi.
        Kommunen har förtur - men ingenting ändras förrän ni godkänner förslaget.
      </p>
      <p class="conflicts__hint">
        Medlemmen kontaktas alltid manuellt, även när återbetalningen sker
        automatiskt.
      </p>
    </header>

    <section class="panel">
      <div class="toolbar">
        <label class="field">
          <span class="field__label">Ditt namn (sparas på beslutet)</span>
          <input v-model="approvedBy" type="text" class="field__input" placeholder="t.ex. anna" />
        </label>
        <button type="button" class="button" :disabled="loading" @click="load">
          {{ loading ? 'Hämtar…' : 'Uppdatera' }}
        </button>
      </div>

      <p v-if="error" class="notice notice--error">{{ error }}</p>
    </section>

    <section v-if="pendingContact.length > 0" class="panel">
      <h3 class="section__title">Att meddela</h3>
      <p class="conflicts__hint">
        Tiderna är ändrade i MATCHi. Ring eller mejla medlemmen och kvittera här.
      </p>

      <ul class="contact">
        <li v-for="conflict in pendingContact" :key="conflict.id" class="contact__item">
          <div>
            <p class="contact__title">
              {{ formatDay(conflict.desired_start) }}
              {{ formatTime(conflict.desired_start) }}–{{ formatTime(conflict.desired_end) }}
            </p>
            <p class="contact__detail">
              {{ conflict.matchi_court_name }}
              <span v-if="conflict.member_title"> · {{ conflict.member_title }}</span>
              <span v-if="conflict.member_customer_id"> · kund {{ conflict.member_customer_id }}</span>
            </p>
            <p class="contact__detail">{{ conflict.recommendation?.summary }}</p>
          </div>

          <button
            type="button"
            class="button button--approve"
            :disabled="isBusy(conflict)"
            @click="markNotified(conflict)"
          >
            Medlemmen är meddelad
          </button>
        </li>
      </ul>
    </section>

    <section class="panel">
      <p v-if="loading && conflicts.length === 0" class="notice">Hämtar konflikter…</p>
      <p v-else-if="conflicts.length === 0" class="notice">
        Inga konflikter väntar just nu.
      </p>

      <article v-for="conflict in conflicts" :key="conflict.id" class="conflict">
        <header class="conflict__head">
          <div>
            <h3 class="conflict__title">
              {{ formatDay(conflict.desired_start) }}
              {{ formatTime(conflict.desired_start) }}–{{ formatTime(conflict.desired_end) }}
            </h3>
            <p class="conflict__court">{{ conflict.matchi_court_name }}</p>
          </div>
          <span class="badge">Kommunen har förtur</span>
        </header>

        <dl class="conflict__facts">
          <dt>Medlemmens bokning</dt>
          <dd>
            {{ formatTime(conflict.member_start) }}–{{ formatTime(conflict.member_end) }}
            <span v-if="conflict.member_title"> · {{ conflict.member_title }}</span>
          </dd>
          <dt>Kund-id</dt>
          <dd>{{ conflict.member_customer_id || 'saknas' }}</dd>
        </dl>

        <div v-if="recommendationOf(conflict)" class="conflict__recommendation">
          <p class="conflict__label">Förslag</p>
          <p class="conflict__summary">{{ recommendationOf(conflict)?.summary }}</p>
          <p v-if="minutesFor(recommendationOf(conflict)!) > 0" class="conflict__meta">
            {{ minutesFor(recommendationOf(conflict)!) }} min speltid
          </p>

          <details v-if="alternativesOf(conflict).length" class="conflict__alternatives">
            <summary>Andra alternativ</summary>
            <ul>
              <li v-for="(alternative, index) in alternativesOf(conflict)" :key="index">
                {{ alternative.summary }}
                <span v-if="minutesFor(alternative) > 0">({{ minutesFor(alternative) }} min)</span>
              </li>
            </ul>
          </details>
        </div>

        <p v-if="messageFor(conflict)" class="notice notice--success">
          {{ messageFor(conflict) }}
        </p>

        <div class="conflict__actions">
          <button
            type="button"
            class="button button--approve"
            :disabled="isBusy(conflict)"
            @click="approve(conflict)"
          >
            {{ isBusy(conflict) ? 'Hanterar…' : 'Godkänn och genomför' }}
          </button>
          <button
            type="button"
            class="button button--reject"
            :disabled="isBusy(conflict)"
            @click="reject(conflict)"
          >
            Avvisa
          </button>
        </div>
      </article>
    </section>
  </section>
</template>

<style scoped>
.conflicts {
  margin-top: 2.5rem;
  padding-top: 1.5rem;
  border-top: 2px solid var(--color-border);
}

.conflicts__header h2 {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin: 0 0 0.25rem;
  color: var(--color-primary);
  font-family: var(--font-heading);
  font-size: 1.5rem;
  font-weight: 700;
  letter-spacing: -0.01em;
}

.count-badge {
  padding: 0.05rem 0.5rem;
  border-radius: 999px;
  background: var(--color-accent);
  color: var(--color-white);
  font-family: var(--font-body);
  font-size: 0.8rem;
  font-weight: 600;
  line-height: 1.5;
}

.conflicts__lead {
  margin: 0 0 0.25rem;
  color: var(--color-muted);
}

.conflicts__hint {
  margin: 0 0 1.5rem;
  color: var(--color-muted);
  font-size: 0.875rem;
}

.panel {
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  padding: 1.25rem;
  margin-bottom: 1.25rem;
  box-shadow: var(--shadow);
}

.toolbar {
  display: flex;
  align-items: flex-end;
  gap: 1rem;
  flex-wrap: wrap;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}

.field__label {
  font-size: 0.8125rem;
  font-weight: 600;
  color: var(--color-muted);
}

.field__input {
  padding: 0.5rem 0.65rem;
  border: 1px solid var(--color-border-strong);
  border-radius: var(--radius-sm);
  background: var(--color-surface);
  color: var(--color-text);
  font: inherit;
  min-width: 12rem;
}

.field__input:focus {
  border-color: var(--color-accent);
  outline: 2px solid var(--color-accent-soft);
  outline-offset: 0;
}

.button {
  padding: 0.5rem 0.9rem;
  border: 1px solid var(--color-border-strong);
  border-radius: var(--radius-sm);
  background: var(--color-surface);
  color: var(--color-primary);
  font: inherit;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.button:hover:not(:disabled) {
  background: var(--color-accent-soft);
  border-color: var(--color-accent);
}

.button:disabled {
  opacity: 0.6;
  cursor: progress;
}

.button--approve {
  background: var(--color-accent);
  border-color: var(--color-accent);
  color: var(--color-white);
}

.button--approve:hover:not(:disabled) {
  background: var(--color-primary);
  border-color: var(--color-primary);
}

.button--reject {
  color: var(--color-danger);
  border-color: #fca5a5;
}

.button--reject:hover:not(:disabled) {
  background: var(--color-danger-bg);
  border-color: var(--color-danger);
}

.notice {
  margin: 0.75rem 0 0;
  padding: 0.6rem 0.75rem;
  border-radius: var(--radius-sm);
  background: var(--color-accent-soft);
  color: var(--color-primary);
}

.notice--error {
  background: var(--color-danger-bg);
  color: var(--color-danger);
}

.notice--success {
  background: var(--color-success-bg);
  color: var(--color-success);
}

.conflict {
  border: 1px solid #fca5a5;
  background: #fef2f2;
  border-radius: 0.75rem;
  padding: 1rem;
  margin-bottom: 1rem;
}

.conflict__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem;
}

.conflict__title {
  margin: 0;
  color: var(--color-primary);
  font-family: var(--font-heading);
  font-size: 1.05rem;
  font-weight: 600;
}

.conflict__court {
  margin: 0.15rem 0 0;
  color: var(--color-muted);
  font-size: 0.9rem;
}

.badge {
  padding: 0.1rem 0.55rem;
  border-radius: 999px;
  background: var(--color-accent-soft);
  color: var(--color-primary);
  font-size: 0.75rem;
  font-weight: 600;
  white-space: nowrap;
}

.conflict__facts {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 0.25rem 1rem;
  margin: 0.75rem 0;
}

.conflict__facts dt {
  font-weight: 600;
  color: var(--color-muted);
}

.conflict__facts dd {
  margin: 0;
}

.conflict__recommendation {
  background: var(--color-surface);
  border: 1px solid #f3d5d5;
  border-radius: var(--radius-sm);
  padding: 0.75rem;
  margin-bottom: 0.75rem;
}

.conflict__label {
  margin: 0;
  font-size: 0.75rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--color-muted);
}

.conflict__summary {
  margin: 0.25rem 0 0;
  font-weight: 600;
}

.conflict__meta {
  margin: 0.25rem 0 0;
  color: var(--color-muted);
  font-size: 0.875rem;
}

.conflict__alternatives {
  margin-top: 0.5rem;
  font-size: 0.875rem;
}

.conflict__alternatives ul {
  margin: 0.35rem 0 0;
  padding-left: 1.25rem;
}

.section__title {
  margin: 0 0 0.35rem;
  color: var(--color-primary);
  font-family: var(--font-heading);
  font-size: 1.05rem;
  font-weight: 600;
}

.contact {
  margin: 0.75rem 0 0;
  padding: 0;
  list-style: none;
}

.contact__item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  padding: 0.65rem 0;
  border-bottom: 1px solid var(--color-border);
}

.contact__title {
  margin: 0;
  color: var(--color-primary);
  font-weight: 600;
  text-transform: capitalize;
}

.contact__detail {
  margin: 0.15rem 0 0;
  color: var(--color-muted);
  font-size: 0.875rem;
}

.conflict__actions {
  display: flex;
  gap: 0.5rem;
}
</style>
