/**
 * Klient för konflikterna i Go API:t.
 *
 * En konflikt uppstår när en kommunbokning behöver en tid som redan är bokad
 * i MATCHi. Kommunen har förtur, men medlemmen flyttas bara efter att en
 * anställd godkänt förslaget.
 */

/** Ett förslag på hur medlemmens bokning kan räddas. */
export interface Recommendation {
  kind: string
  court_name?: string
  start: string
  end: string
  summary: string
  alternatives?: Recommendation[]
}

/** En konflikt mellan en kommunbokning och en medlemsbokning. */
export interface Conflict {
  id: number
  kommun_appointment_id: number
  kommun_resource_id: number
  matchi_court_id: number
  matchi_court_name: string
  desired_start: string
  desired_end: string
  member_booking_id?: string
  member_slot_ids?: string[]
  member_start: string
  member_end: string
  member_title?: string
  member_customer_id?: number
  member_type?: string
  recommendation: Recommendation
  status: string
  approved_by?: string
  notified_at?: string
  executed_at?: string
  last_error?: string
  created_at: string
  updated_at: string
}

/** Hämtar konflikter med en given status. */
export async function fetchConflicts(status = 'proposed'): Promise<Conflict[]> {
  return await $fetch<Conflict[]>('/api/conflicts', { query: { status } })
}

/** Godkänner förslaget och utför avbokning och ombokning. */
export async function approveConflict(id: number, approvedBy: string): Promise<Conflict> {
  return await $fetch<Conflict>(`/api/conflicts/${id}/approve`, {
    method: 'POST',
    body: { approved_by: approvedBy },
  })
}

/** Kvitterar att medlemmen är kontaktad. */
export async function markConflictNotified(id: number): Promise<Conflict> {
  return await $fetch<Conflict>(`/api/conflicts/${id}/notified`, { method: 'POST' })
}

/** Avvisar förslaget. Ingenting ändras i MATCHi. */
export async function rejectConflict(id: number, approvedBy: string): Promise<Conflict> {
  return await $fetch<Conflict>(`/api/conflicts/${id}/reject`, {
    method: 'POST',
    body: { approved_by: approvedBy },
  })
}
