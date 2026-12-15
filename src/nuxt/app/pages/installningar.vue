<script setup lang="ts">
import { fetchMe } from '~/composables/useMe'
import type { Me } from '~/composables/useMe'
import { fetchSettings, updateSetting } from '~/composables/useSettings'
import type { Setting } from '~/composables/useSettings'

/**
 * Inställningar: affärspolicy som kan ändras utan deploy.
 *
 * Standardvärdena finns i koden. Bara ändrade värden sparas, och varje
 * ändring loggas i ändringsloggen.
 */

const settings = ref<Setting[]>([])

/** Inloggad användare och roller. */
const me = ref<Me | null>(null)
const loading = ref(false)
const error = ref<string | null>(null)

/** Namnet som sparas på ändringen. */
const updatedBy = ref('')

/** Redigerade värden per nyckel. */
const draft = ref<Map<string, string>>(new Map())

/** Nycklar som sparas just nu. */
const saving = ref<Set<string>>(new Set())

/** Kvittenser per nyckel. */
const messages = ref<Map<string, string>>(new Map())

const dateFormatter = new Intl.DateTimeFormat('sv-SE', {
  timeZone: 'Europe/Stockholm',
  dateStyle: 'short',
  timeStyle: 'short',
})

function formatWhen(value?: string): string {
  return value ? dateFormatter.format(new Date(value)) : ''
}

function valueOf(setting: Setting): string {
  return draft.value.get(setting.key) ?? setting.value
}

function setValue(setting: Setting, value: string): void {
  const updated = new Map(draft.value)
  updated.set(setting.key, value)
  draft.value = updated
}

function isDirty(setting: Setting): boolean {
  return valueOf(setting) !== setting.value
}

function isSaving(setting: Setting): boolean {
  return saving.value.has(setting.key)
}

function messageFor(setting: Setting): string | undefined {
  return messages.value.get(setting.key)
}

function isDefault(setting: Setting): boolean {
  return setting.updated_at === undefined
}

async function load(): Promise<void> {
  loading.value = true
  error.value = null

  try {
    settings.value = await fetchSettings()
    draft.value = new Map()
  } catch (cause: unknown) {
    error.value = messageFrom(cause, 'Kunde inte hämta inställningarna.')
    settings.value = []
  } finally {
    loading.value = false
  }
}

async function save(setting: Setting): Promise<void> {
  saving.value = new Set(saving.value).add(setting.key)
  setMessage(setting.key, '')

  try {
    const updated = await updateSetting(setting.key, valueOf(setting), updatedBy.value)

    settings.value = settings.value.map((entry) => (entry.key === updated.key ? updated : entry))

    const cleared = new Map(draft.value)
    cleared.delete(setting.key)
    draft.value = cleared

    setMessage(setting.key, 'Sparat.')
  } catch (cause: unknown) {
    setMessage(setting.key, messageFrom(cause, 'Kunde inte spara.'))
  } finally {
    const pending = new Set(saving.value)
    pending.delete(setting.key)
    saving.value = pending
  }
}

function setMessage(key: string, message: string): void {
  const updated = new Map(messages.value)
  updated.set(key, message)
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

async function loadMe(): Promise<void> {
  try {
    me.value = await fetchMe()
  } catch {
    me.value = null
  }
}

onMounted(() => {
  void load()
  void loadMe()
})
</script>

<template>
  <main class="page">
    <header class="page__header">
      <h1>Inställningar</h1>
      <p class="page__lead">
        Policy som styr synkroniseringen. Ändringar slår igenom vid nästa
        synkkörning och loggas i ändringsloggen.
      </p>
      <p class="page__hint">
        Standardvärdet används när inget annat sparats. Säkerhetsbrytare som
        torrkörning och mejl ligger kvar som miljövariabler.
      </p>
    </header>

    <section class="panel">
      <div class="who">
        <div>
          <p class="who__label">Inloggad</p>
          <p class="who__user">{{ me?.authenticated ? me.user : 'Ingen inloggning (dev)' }}</p>
        </div>

        <div v-if="me?.authenticated">
          <p class="who__label">Roller</p>
          <p class="who__roles">
            <span v-for="role in me.roles ?? []" :key="role" class="badge">{{ role }}</span>
            <span v-if="(me.roles ?? []).length === 0" class="muted">inga roller i projektet</span>
          </p>
        </div>

        <a v-if="me?.authenticated" href="/logout" class="button button--ghost">Logga ut</a>
      </div>

      <p v-if="me?.authenticated" class="page__hint">
        Rollen <code>admin</code> krävs för att spara ändringar. Namnet ovan
        sparas på ändringen.
      </p>
    </section>

    <section class="panel">
      <label class="field">
        <span class="field__label">Ditt namn (reserv om inloggning saknas)</span>
        <input v-model="updatedBy" type="text" class="field__input" placeholder="t.ex. anna" />
      </label>

      <p v-if="error" class="notice notice--error">{{ error }}</p>
    </section>

    <section class="panel">
      <p v-if="loading && settings.length === 0" class="notice">Hämtar inställningarna…</p>

      <article v-for="setting in settings" :key="setting.key" class="setting">
        <header class="setting__head">
          <div>
            <h2 class="setting__title">{{ setting.key }}</h2>
            <p class="setting__description">{{ setting.description }}</p>
          </div>
          <span class="badge" :class="{ 'badge--muted': isDefault(setting) }">
            {{ isDefault(setting) ? 'Standardvärde' : 'Ändrad' }}
          </span>
        </header>

        <div class="setting__row">
          <label v-if="setting.type === 'bool'" class="check">
            <input
              type="checkbox"
              :checked="valueOf(setting) === 'true'"
              @change="setValue(setting, ($event.target as HTMLInputElement).checked ? 'true' : 'false')"
            />
            <span>{{ valueOf(setting) === 'true' ? 'Ja' : 'Nej' }}</span>
          </label>

          <input
            v-else-if="setting.type === 'int'"
            class="field__input"
            type="number"
            min="1"
            :value="valueOf(setting)"
            @input="setValue(setting, ($event.target as HTMLInputElement).value)"
          />

          <input
            v-else
            class="field__input field__input--wide"
            type="text"
            :value="valueOf(setting)"
            :placeholder="setting.default || '(tomt)'"
            @input="setValue(setting, ($event.target as HTMLInputElement).value)"
          />

          <button
            type="button"
            class="button"
            :disabled="isSaving(setting) || !isDirty(setting)"
            @click="save(setting)"
          >
            {{ isSaving(setting) ? 'Sparar…' : 'Spara' }}
          </button>
        </div>

        <p class="setting__meta">
          Standard: <code>{{ setting.default || '(tomt)' }}</code>
          <span v-if="setting.updated_at">
            · ändrad {{ formatWhen(setting.updated_at) }}
            <span v-if="setting.updated_by"> av {{ setting.updated_by }}</span>
          </span>
        </p>

        <p v-if="messageFor(setting)" class="notice notice--success">{{ messageFor(setting) }}</p>
      </article>
    </section>
  </main>
</template>

<style scoped>
.page {
  max-width: 52rem;
  margin: 0 auto;
  padding: 2.5rem 1.25rem 4rem;
  color: var(--color-text);
}

.page__header h1 {
  margin: 0 0 0.25rem;
  color: var(--color-primary);
  font-family: var(--font-heading);
  font-size: 1.85rem;
  font-weight: 700;
}

.page__lead {
  margin: 0 0 0.25rem;
  color: var(--color-muted);
}

.page__hint {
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

.field {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
  max-width: 20rem;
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
  min-width: 8rem;
}

.field__input:focus {
  border-color: var(--color-accent);
  outline: 2px solid var(--color-accent-soft);
  outline-offset: 0;
}

.field__input--wide {
  min-width: 22rem;
}

.who {
  display: flex;
  align-items: center;
  gap: 1.5rem;
  flex-wrap: wrap;
}

.who__label {
  margin: 0;
  font-size: 0.75rem;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  color: var(--color-muted);
}

.who__user {
  margin: 0.15rem 0 0;
  color: var(--color-primary);
  font-weight: 600;
}

.who__roles {
  display: flex;
  gap: 0.35rem;
  margin: 0.25rem 0 0;
}

.muted {
  color: var(--color-muted);
  font-size: 0.875rem;
}

.button--ghost {
  margin-left: auto;
  background: transparent;
  border-color: var(--color-border-strong);
  color: var(--color-primary);
  text-decoration: none;
}

.setting {
  padding: 0.85rem 0;
  border-bottom: 1px solid var(--color-border);
}

.setting:last-child {
  border-bottom: none;
}

.setting__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem;
}

.setting__title {
  margin: 0;
  color: var(--color-primary);
  font-size: 0.95rem;
  font-family: var(--font-mono);
  font-weight: 600;
}

.setting__description {
  margin: 0.15rem 0 0;
  color: var(--color-muted);
  font-size: 0.875rem;
}

.setting__row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  margin-top: 0.6rem;
  flex-wrap: wrap;
}

.setting__meta {
  margin: 0.5rem 0 0;
  color: var(--color-muted);
  font-size: 0.8rem;
}

.setting__meta code {
  font-size: 0.8rem;
}

.check {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  font-size: 0.9rem;
}

.button {
  padding: 0.45rem 0.9rem;
  border: 1px solid var(--color-accent);
  border-radius: var(--radius-sm);
  background: var(--color-accent);
  color: var(--color-white);
  font: inherit;
  font-weight: 600;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.button:hover:not(:disabled) {
  background: var(--color-primary);
  border-color: var(--color-primary);
}

.button:disabled {
  opacity: 0.45;
  cursor: default;
}

.button--ghost:hover:not(:disabled) {
  background: var(--color-accent-soft);
  border-color: var(--color-accent);
}

.badge {
  padding: 0.1rem 0.5rem;
  border-radius: 999px;
  background: var(--color-accent-soft);
  color: var(--color-primary);
  font-size: 0.75rem;
  font-weight: 600;
  white-space: nowrap;
}

.badge--muted {
  background: var(--color-primary-soft);
  color: var(--color-muted);
}

.notice {
  margin: 0.6rem 0 0;
  padding: 0.5rem 0.75rem;
  border-radius: var(--radius-sm);
  background: var(--color-accent-soft);
  color: var(--color-primary);
  font-size: 0.875rem;
}

.notice--error {
  background: var(--color-danger-bg);
  color: var(--color-danger);
}

.notice--success {
  background: var(--color-success-bg);
  color: var(--color-success);
}
</style>
