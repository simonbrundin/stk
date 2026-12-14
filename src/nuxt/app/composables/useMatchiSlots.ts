/**
 * Klient för MATCHis dygnsschema.
 *
 * Schemat innehåller anläggningens alla banor för ett dygn, med halvtimmar
 * som fria eller bokade.
 */

/** En tidsslot i MATCHis schema. */
export interface MatchiSlot {
  court_name: string
  slot_id: string
  start: string
  end: string
  free: boolean
  bookable: boolean
  status?: string
  booking_id?: string
  group_id?: string
  title?: string
}

/** Ett dygns schema för anläggningen. */
export interface MatchiSchedule {
  slots: MatchiSlot[]
}

/**
 * Hämtar schemat för ett dygn.
 *
 * Anropet skrapar MATCHi och tar några sekunder, så det ska bara göras när
 * användaren väljer ett dygn.
 */
export async function fetchMatchiSlots(date: string): Promise<MatchiSchedule> {
  return await $fetch<MatchiSchedule>('/api/matchi/slots', { query: { date } })
}
