/**
 * Klient för inställningarna i Go API:t.
 *
 * Inställningarna är affärspolicy som kan ändras utan deploy. Standardvärden
 * finns i koden; bara ändrade värden sparas i databasen.
 */

/** En inställning med metadata. */
export interface Setting {
  key: string
  value: string
  default: string
  type: 'int' | 'bool' | 'text' | 'regex'
  description: string
  updated_at?: string
  updated_by?: string
}

/** Hämtar alla inställningar. */
export async function fetchSettings(): Promise<Setting[]> {
  return await $fetch<Setting[]>('/api/settings')
}

/** Sparar en inställning. */
export async function updateSetting(key: string, value: string, updatedBy: string): Promise<Setting> {
  return await $fetch<Setting>(`/api/settings/${encodeURIComponent(key)}`, {
    method: 'PUT',
    body: { value, updated_by: updatedBy },
  })
}
