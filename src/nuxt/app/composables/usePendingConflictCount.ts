/**
 * Delad räknare för konflikter som väntar på beslut.
 *
 * Håller antalet synkat mellan menyns badge och konfliktkön under /bookings,
 * utan att båda behöver hämta listan var för sig.
 */

const pendingCount = ref(0)

/** Sätt antalet direkt (används av konfliktkön när den redan hämtat listan). */
export function setPendingConflictCount(count: number): void {
  pendingCount.value = count
}

/** Hämta antalet väntande konflikter från API:t. */
export async function refreshPendingConflictCount(): Promise<void> {
  try {
    const conflicts = await fetchConflicts('proposed')
    pendingCount.value = conflicts.length
  } catch {
    // Behåll senaste värdet - menyn ska inte visa en felaktig badge vid
    // tillfälliga fel.
  }
}

export function usePendingConflictCount() {
  return { pendingCount, refreshPendingConflictCount }
}
