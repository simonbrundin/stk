/**
 * Klient för /me: vem som är inloggad och vilka roller token ger.
 */

/** Den inloggade användaren. */
export interface Me {
  user: string
  roles: string[]
  authenticated: boolean
  required: boolean
}

/** Hämtar uppgifterna om den inloggade användaren. */
export async function fetchMe(): Promise<Me> {
  const me = await $fetch<Me>('/api/me')

  // API:t kan svara null när rollistan är tom - normalisera här.
  return { ...me, roles: me.roles ?? [] }
}
