/**
 * Klient för att avboka en bokning i MATCHi.
 *
 * Avbokningen görs bara i MATCHi - kommunens bokningssystem påverkas inte.
 * Ingen notis skickas till kunden, medlemmen kontaktas manuellt.
 */

/** En begäran om att avboka bokningar i MATCHi. */
export interface CancelBookingRequest {
  /** MATCHis slot-id:n för bokningarna som ska avbokas. */
  slot_ids: string[]
  /** Ge kunden full återbetalning. */
  refund?: boolean
}

/** Avbokar en eller flera bokningar i MATCHi. */
export async function cancelMatchiBooking(request: CancelBookingRequest): Promise<void> {
  await $fetch('/api/matchi/bookings/cancel', {
    method: 'POST',
    body: request,
  })
}
