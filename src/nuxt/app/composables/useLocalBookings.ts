/**
 * Klient för den lokala speglingen av bokningar i Go API:t.
 *
 * Tabellen innehåller de bokningar som synkroniseringen har kopplat mellan
 * det kommunala systemet och MATCHi. Bokningar med status "conflict" är
 * sådana där MATCHi-tiden redan är bokad av någon annan. Bokningar med
 * status "manually_cancelled" har avbokats manuellt via stk och synkas inte
 * tillbaka.
 */

/** En bokning i den lokala speglingen. */
export interface LocalBooking {
  /** Id:t för bokningen i det kommunala bokningssystemet. */
  kommun_appointment_id: number
  /** Resursens id i det kommunala bokningssystemet. */
  kommun_resource_id: number
  /** MATCHis id för banan eller salen. */
  matchi_court_id: number
  matchi_booking_id?: string
  matchi_slot_id?: string
  /** Starttid för kommunens bokning (RFC3339). */
  start_time: string
  /** Sluttid för kommunens bokning (RFC3339). */
  end_time: string
  /** "synced", "conflict" eller "manually_cancelled". */
  status: string
  /** Beskrivning av konflikten, när status är "conflict". */
  last_error?: string
}

/**
 * Hämtar den lokala speglingen för en period.
 *
 * API:t behandlar `to` som en exklusiv gräns, så periodens sista dag skickas
 * som dagen efter. Då ingår hela slutdagen i resultatet.
 */
export async function fetchLocalBookings(from: string, to: string): Promise<LocalBooking[]> {
  return await $fetch<LocalBooking[]>('/api/bookings', {
    query: {
      from,
      to: addDays(to, 1),
    },
  })
}
