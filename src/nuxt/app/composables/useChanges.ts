/**
 * Klient för ändringsloggen i Go API:t.
 *
 * Loggen är append-only och beskriver faktiska förändringar: vad som hände,
 * vem som gjorde det och värdena före och efter.
 */

/** En rad i ändringsloggen. */
export interface Change {
  id: number
  created_at: string
  run_id?: string
  actor: string
  action: string
  kommun_appointment_id?: number
  matchi_court_id?: number
  matchi_booking_id?: string
  matchi_slot_id?: string
  before?: unknown
  after?: unknown
  detail?: string
  error?: string
}

/** Hämtar de senaste ändringarna. */
export async function fetchChanges(limit = 100): Promise<Change[]> {
  return await $fetch<Change[]>('/api/changes', { query: { limit } })
}
