/**
 * Klient för att avboka en bokning i MATCHi.
 *
 * Avbokningen görs bara i MATCHi - kommunens bokningssystem påverkas inte.
 * Avbokas en kommunbokning markeras den som manuellt avbokad så att synken
 * inte bokar tillbaka den. Ingen notis skickas till kunden, medlemmen
 * kontaktas manuellt.
 */

/** En begäran om att avboka bokningar i MATCHi. */
export interface CancelBookingRequest {
  /** MATCHis slot-id:n för bokningarna som ska avbokas. */
  slot_ids: string[]
  /** Ge kunden full återbetalning. */
  refund?: boolean
  /** Kommunbokningens id när en kommunbokning avbokas. */
  appointment_id?: number
  /** MATCHis id för banan/salen som bokningen ligger på. */
  matchi_court_id?: number
}

/** Avbokar en eller flera bokningar i MATCHi. */
export async function cancelMatchiBooking(request: CancelBookingRequest): Promise<void> {
  await $fetch('/api/matchi/bookings/cancel', {
    method: 'POST',
    body: request,
  })
}
