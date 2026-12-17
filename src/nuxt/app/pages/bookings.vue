<script setup lang="ts">
import { fetchAppointments } from '~/composables/useAppointments'
import type { Appointment } from '~/composables/useAppointments'
import { fetchConflicts } from '~/composables/useConflicts'
import type { Conflict } from '~/composables/useConflicts'
import { fetchCourtMappings } from '~/composables/useCourtMappings'
import type { CourtMapping } from '~/composables/useCourtMappings'
import { fetchLocalBookings } from '~/composables/useLocalBookings'
import type { LocalBooking } from '~/composables/useLocalBookings'
import { cancelMatchiBooking } from '~/composables/useMatchiCancel'
import { linkMatchiBooking } from '~/composables/useMatchiLink'
import { fetchMatchiSlots } from '~/composables/useMatchiSlots'
import type { MatchiSlot } from '~/composables/useMatchiSlots'

/**
 * Dagsvy för Baldershallen: ett dygn i taget, en rad per bana.
 *
 * Schemat läses från MATCHi (skrapning, några sekunder) och kommunens
 * bokningar från Actor Smartbook. Bokningar som är speglade i MATCHi markeras
 * som kommunbokningar, medlemsbokningar visas med det namn schemat anger och
 * olösta konflikter markeras rött.
 */

const timeZone = 'Europe/Stockholm'

const dateFormatter = new Intl.DateTimeFormat('sv-SE', {
  timeZone,
  weekday: 'long',
  day: 'numeric',
  month: 'long',
  year: 'numeric',
})

const timeFormatter = new Intl.DateTimeFormat('sv-SE', {
  timeZone,
  hour: '2-digit',
  minute: '2-digit',
})

const dayFormatter = new Intl.DateTimeFormat('sv-SE', { timeZone, year: 'numeric', month: '2-digit', day: '2-digit' })

/** Dagens datum i Europe/Stockholm, som YYYY-MM-DD. */
function todayInStockholm(): string {
  const parts = dayFormatter.formatToParts(new Date())
  const year = parts.find((part) => part.type === 'year')?.value ?? '1970'
  const month = parts.find((part) => part.type === 'month')?.value ?? '01'
  const day = parts.find((part) => part.type === 'day')?.value ?? '01'

  return `${year}-${month}-${day}`
}

const route = useRoute()
const router = useRouter()

/** Datumet kan anges i adressen, så att ett dygn går att bokmärka. */
function initialDate(): string {
  const query = route.query.date
  if (typeof query === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(query)) {
    return query
  }

  return todayInStockholm()
}

const date = ref(initialDate())

const slots = ref<MatchiSlot[]>([])
const appointments = ref<Appointment[]>([])
const localBookings = ref<LocalBooking[]>([])
const conflicts = ref<Conflict[]>([])
const courtMappings = ref<CourtMapping[]>([])

const loading = ref(false)
const error = ref<string | null>(null)
const loaded = ref(false)

/** Blocket som visas i detaljvyn. */
const selected = ref<Block | null>(null)

/** Om avbokningen väntar på bekräftelse. */
const cancelConfirmOpen = ref(false)

/** Om en avbokning pågår. */
const cancelling = ref(false)

/** Felmeddelande från en avbokning. */
const cancelError = ref<string | null>(null)

/** Bokningar som just bokas i MATCHi. */
const bookingInProgress = ref<Set<number>>(new Set())

/** Felmeddelanden per kommunbokning. */
const bookingErrors = ref<Map<number, string>>(new Map())

function formatTime(value: string): string {
  return timeFormatter.format(new Date(value))
}

function formatDay(value: string): string {
  return dateFormatter.format(new Date(`${value}T12:00:00`))
}

function addDays(date: string, days: number): string {
  const parsed = new Date(`${date}T12:00:00Z`)
  parsed.setUTCDate(parsed.getUTCDate() + days)

  return parsed.toISOString().slice(0, 10)
}

/** En sammanhängande tid i schemat. */
interface Block {
  start: number
  end: number
  court: string
  kind: 'free' | 'kommun' | 'kommun-utan-matchi' | 'member' | 'conflict'
  bookingId?: string

  /** MATCHis slot-id för bokningen, används för länken till MATCHi. */
  slotId?: string

  /** Alla MATCHis slot-id:n för blocket, används vid avbokning. */
  slotIds?: string[]

  /** Kundens namn - det som visas i blocket. */
  label: string

  /** Övrig text från MATCHi, t.ex. aktivitet eller "Blockerad". */
  comment?: string

  /** Full titel från MATCHi. */
  title?: string

  /** Kommunbokningen, när blocket hör till en sådan. */
  appointment?: Appointment

  /** True när kommunbokningen avbokats manuellt via stk. */
  manuallyCancelled?: boolean
}

interface CourtRow {
  court: string
  blocks: Block[]

  /** Kommunbokningar på raden som ännu inte är bokade i MATCHi. */
  pending: Block[]
}

/**
 * Banans namn för jämförelse.
 *
 * MATCHi och kopplingstabellen skriver inte alltid banorna likadant: MATCHi
 * byter namn på dem ibland, och kopplingen kan ha en förklaring i en parentes
 * ("Coworking (Endast klubben)" mot schemats "Coworking"). Jämförelsen sker
 * därför utan skiftläge, extra blanksteg och en avslutande parentes.
 */
function courtKey(name: string): string {
  return name
    .replace(/\s*\([^)]*\)\s*$/, '')
    .replace(/\s+/g, ' ')
    .trim()
    .toLowerCase()
}

/** Kommunbokningar som är speglade i MATCHi, per boknings-id. */
const syncedByBookingID = computed(() => {
  const map = new Map<string, LocalBooking>()

  for (const booking of localBookings.value) {
    if (booking.status === 'synced' && booking.matchi_booking_id) {
      map.set(booking.matchi_booking_id, booking)
    }
  }

  return map
})

/** Olösta konflikter, per medlemmens boknings-id i MATCHi. */
const conflictByMemberBookingID = computed(() => {
  const map = new Map<string, Conflict>()

  for (const conflict of conflicts.value) {
    if (conflict.member_booking_id) {
      map.set(conflict.member_booking_id, conflict)
    }
  }

  return map
})

const appointmentsByID = computed(() => {
  const map = new Map<number, Appointment>()

  for (const appointment of appointments.value) {
    map.set(appointment.id, appointment)
  }

  return map
})

/** Kommunbokningar i dygnet, grupperade per mappad MATCHi-bana. */
const appointmentsByCourt = computed(() => {
  const map = new Map<string, Appointment[]>()

  for (const appointment of appointments.value) {
    const court = courtFor(appointment)
    if (court === undefined) {
      continue
    }

    const key = courtKey(court.matchi_court_name)
    const existing = map.get(key)
    if (existing) {
      existing.push(appointment)
    } else {
      map.set(key, [appointment])
    }
  }

  return map
})

/**
 * Kommunbokningen som täcker ett block på en bana.
 *
 * MATCHi-bokningen kan vara skapad av synkroniseringen eller manuellt; i
 * båda fallen räcker det att tiderna överlappar för att blocket ska räknas
 * som en kommunbokning.
 */
function appointmentForBlock(court: string, start: number, end: number): Appointment | undefined {
  const candidates = appointmentsByCourt.value.get(courtKey(court)) ?? []

  return candidates.find((appointment) => {
    const appointmentStart = new Date(appointment.start).getTime()
    const appointmentEnd = new Date(appointment.end).getTime()

    return appointmentStart < end && appointmentEnd > start
  })
}

/** Schemats tidsaxel, avrundad till hela timmar. */
const axis = computed(() => {
  const hour = 60 * 60 * 1000
  let earliest = Number.POSITIVE_INFINITY
  let latest = 0

  for (const slot of slots.value) {
    earliest = Math.min(earliest, new Date(slot.start).getTime())
    latest = Math.max(latest, new Date(slot.end).getTime())
  }

  // Kommunbokningar som saknas i MATCHi ritas också ut, så axeln måste rymma dem.
  for (const block of pendingBlocks.value) {
    earliest = Math.min(earliest, block.start)
    latest = Math.max(latest, block.end)
  }

  if (earliest === Number.POSITIVE_INFINITY) {
    const start = new Date(`${date.value}T07:00:00`).getTime()
    return { start, end: start + 16 * hour }
  }

  const start = Math.floor(earliest / hour) * hour
  const end = Math.ceil(latest / hour) * hour

  return { start, end: end > start ? end : start + hour }
})

/** Timmarkeringar överst i vyn. */
const hourMarks = computed(() => {
  const marks: { time: number; label: string }[] = []
  const hour = 60 * 60 * 1000

  for (let time = axis.value.start; time < axis.value.end; time += hour) {
    marks.push({ time, label: timeFormatter.format(new Date(time)) })
  }

  return marks
})

/** Banorna i schemat, i namnordning, med de obokade kommunbokningarna. */
const courtRows = computed<CourtRow[]>(() => {
  const byCourt = new Map<string, MatchiSlot[]>()

  for (const slot of slots.value) {
    const existing = byCourt.get(slot.court_name)
    if (existing) {
      existing.push(slot)
    } else {
      byCourt.set(slot.court_name, [slot])
    }
  }

  const rows: CourtRow[] = []
  const courtKeys = new Set<string>()

  for (const [court, courtSlots] of byCourt.entries()) {
    const key = courtKey(court)
    courtKeys.add(key)

    rows.push({
      court,
      blocks: buildBlocks(court, courtSlots),
      pending: pendingByCourt.value.get(key) ?? [],
    })
  }

  // Resurser som saknar koppling till en MATCHi-bana får en egen rad, så att
  // deras bokningar inte försvinner ur vyn.
  for (const [key, blocks] of pendingByCourt.value.entries()) {
    if (courtKeys.has(key)) {
      continue
    }

    rows.push({ court: blocks[0]?.court ?? key, blocks: [], pending: blocks })
  }

  return rows.sort(
    (a, b) => courtRank(a.court) - courtRank(b.court) || a.court.localeCompare(b.court, 'sv', { numeric: true }),
  )
})

/** Bantyperna i den ordning de visas i schemat. */
const COURT_TYPE_ORDER = ['padel', 'tennis', 'badminton', 'squash', 'pickleball', 'bordtennis']

/**
 * Bantypen ur namnet - första ordet efter numret.
 *
 * "3. Padel - Balder" ger "padel" och "1. Bordtennis" ger "bordtennis".
 * Jämförelsen sker på hela ordet, inte som delsträng: annars hade
 * "bordtennis" matchat "tennis".
 */
function courtType(court: string): string {
  return (
    court
      .replace(/^\s*\d+\.\s*/, '')
      .split(/[\s-]+/)[0] ?? ''
  ).toLowerCase()
}

/**
 * Sorteringsvikt för en bana.
 *
 * Banorna grupperas efter typ (padel för sig, tennis för sig, ...) så att
 * samma sorts banor hamnar intill varandra, och sorteras sedan i namnordning
 * inom typen. Idrottshallarna och lokalerna som inte är banor läggs sist -
 * de används mest och blir lättast att hitta längst ner.
 */
function courtRank(court: string): number {
  const index = COURT_TYPE_ORDER.indexOf(courtType(court))

  return index === -1 ? COURT_TYPE_ORDER.length : index
}

/** Hur en bokad tid ska beskrivas. */
function describeBooking(
  bookingID: string,
  court: string,
  start: number,
  end: number,
  title?: string,
): Pick<Block, 'kind' | 'label' | 'comment' | 'title' | 'appointment'> {
  // Konflikter först: medlemmens bokning ligger i vägen för kommunen.
  if (conflictByMemberBookingID.value.has(bookingID)) {
    return {
      kind: 'conflict',
      label: 'Konflikt – kommun vill boka',
      comment: 'Medlemmens tid behövs för en kommunbokning',
      title,
    }
  }

  const synced = syncedByBookingID.value.get(bookingID)
  if (synced) {
    const appointment = appointmentsByID.value.get(synced.kommun_appointment_id)
    const { customer, comment } = splitLabel(
      appointment?.description || appointment?.location || 'Kommunbokning',
    )

    return { kind: 'kommun', label: customer, comment, title, appointment }
  }

  // Fallback: tiden täcks av en kommunbokning på banan. Det gör att schemat
  // visar kommunens bokningar även innan synkroniseringen hunnit spara dem
  // (t.ex. i dev, där sync går i dry run).
  const appointment = appointmentForBlock(court, start, end)
  if (appointment) {
    const { customer, comment } = splitLabel(
      appointment.description || appointment.location || 'Kommunbokning',
    )

    return { kind: 'kommun', label: customer, comment, title, appointment }
  }

  const member = splitMemberTitle(title, court)

  return { kind: 'member', label: member.customer, comment: member.comment, title }
}

/**
 * Delar upp en etikett i kund och aktivitet.
 *
 * Kommunens beskrivningar ser ut som "Kristna Skolan Oasen - Skolidrott", där
 * första delen är kunden och resten är aktiviteten.
 */
function splitLabel(value: string): { customer: string; comment: string } {
  const cleaned = cleanLabel(value)
  const [customer, ...rest] = cleaned.split(' - ')

  return {
    customer: (customer ?? '').trim() || cleaned || 'Bokning',
    comment: rest.join(' - ').trim(),
  }
}

/** Tar bort dubbelblanksteg och radbrytningar ur en etikett. */
function cleanLabel(value: string): string {
  return value.replace(/\s+/g, ' ').trim()
}

/**
 * MATCHi markerar bokningar vars kund tagits bort med "Borttagen Kund" i
 * titeln. De ritas i en gråare ton så att de inte förväxlas med aktiva
 * medlemsbokningar.
 */
function isRemovedCustomer(block: Block): boolean {
  return block.label.startsWith('Borttagen Kund')
}

/**
 * Delar upp MATCHis schematitel i kund och kommentar.
 *
 * Titeln ser ut som "Anna S. 1. Badminton 08:30 - 09:00 - Blockerad". Tiden
 * och banans namn plockas bort, så att etiketten bara blir kundens namn - och
 * så att två halvtimmar av samma bokning får samma etikett och kan slås ihop.
 */
function splitMemberTitle(title: string | undefined, court: string): { customer: string; comment: string } {
  if (!title) {
    return { customer: 'Bokad', comment: '' }
  }

  let rest = cleanLabel(title.replace(/\d{1,2}:\d{2}\s*-\s*\d{1,2}:\d{2}/, ''))

  if (court) {
    rest = cleanLabel(rest.replace(court, ''))
  }

  const [customer, ...commentParts] = rest.split(' - ')

  return {
    customer: (customer ?? '').trim() || 'Bokad',
    comment: commentParts.join(' - ').trim(),
  }
}

/** Slår ihop slotter till sammanhängande block per bana. */
function buildBlocks(court: string, courtSlots: MatchiSlot[]): Block[] {
  const sorted = [...courtSlots].sort(
    (a, b) => new Date(a.start).getTime() - new Date(b.start).getTime(),
  )

  const blocks: Block[] = []

  for (const slot of sorted) {
    const start = new Date(slot.start).getTime()
    const end = new Date(slot.end).getTime()
    const last = blocks[blocks.length - 1]

    if (slot.free) {
      if (last && last.kind === 'free' && last.end === start) {
        last.end = end
        continue
      }

      blocks.push({ start, end, court, kind: 'free', label: 'Ledig' })
      continue
    }

    const bookingID = slot.booking_id || slot.slot_id
    const description = describeBooking(bookingID, court, start, end, slot.title)

    // MATCHi kan ge varje halvtimme ett eget boknings-id. Block som hör till
    // samma bokning (samma typ och etikett) slås därför ihop när de ligger
    // intill varandra.
    if (
      last &&
      last.kind === description.kind &&
      last.label === description.label &&
      last.comment === description.comment &&
      last.end === start
    ) {
      last.end = end
      if (last.slotIds) {
        last.slotIds.push(slot.slot_id)
      }
      continue
    }

    blocks.push({
      start,
      end,
      court,
      bookingId: bookingID,
      slotId: slot.slot_id,
      slotIds: slot.slot_id ? [slot.slot_id] : [],
      ...description,
    })
  }

  return blocks
}

/** Blockets position i procent av tidsaxeln. */
function blockStyle(block: Block): Record<string, string> {
  const total = axis.value.end - axis.value.start
  const left = ((block.start - axis.value.start) / total) * 100
  const width = ((block.end - block.start) / total) * 100

  return {
    left: `${left}%`,
    width: `${Math.max(width, 0.2)}%`,
  }
}

/** Länken till bokningen i MATCHi. */
function matchiBookingUrl(slotId: string): string {
  return `https://www.matchi.se/facility/booking/bookingForm/s${encodeURIComponent(slotId)}?slotId=${encodeURIComponent(slotId)}`
}

/** Öppnar detaljvyn för ett block. */
function selectBlock(block: Block): void {
  if (block.kind !== 'free') {
    cancelConfirmOpen.value = false
    cancelError.value = null
    selected.value = block
  }
}

/** Stänger detaljvyn. */
function closeSelected(): void {
  if (cancelling.value) {
    return
  }

  selected.value = null
  cancelConfirmOpen.value = false
  cancelError.value = null
}

/** Öppnar bekräftelserutan för avbokning. */
function requestCancel(): void {
  cancelError.value = null
  cancelConfirmOpen.value = true
}

/** Stänger bekräftelserutan utan att avboka. */
function closeCancelConfirm(): void {
  if (cancelling.value) {
    return
  }

  cancelConfirmOpen.value = false
  cancelError.value = null
}

/** Avbokar bokningen i MATCHi och laddar om dygnet. */
async function confirmCancel(): Promise<void> {
  const block = selected.value
  if (!block || !block.slotId) {
    return
  }

  const slotIDs = block.slotIds && block.slotIds.length > 0 ? block.slotIds : [block.slotId]
  const appointment = block.kind === 'kommun' ? block.appointment : undefined
  const court = appointment ? courtFor(appointment) : undefined

  cancelling.value = true
  cancelError.value = null

  try {
    await cancelMatchiBooking({
      slot_ids: slotIDs,
      refund: true,
      appointment_id: appointment?.id,
      matchi_court_id: court?.matchi_court_id,
    })
    cancelling.value = false
    closeCancelConfirm()
    closeSelected()
    await load()
  } catch (cause: unknown) {
    cancelling.value = false
    const message =
      cause && typeof cause === 'object' && 'data' in cause
        ? ((cause as { data?: { error?: string } }).data?.error ?? '')
        : ''

    cancelError.value = message !== '' ? message : 'Kunde inte avboka bokningen.'
  }
}

/** Beskrivning av blockets typ. */
function kindLabel(kind: Block['kind']): string {
  switch (kind) {
    case 'kommun':
      return 'Kommunbokning'
    case 'kommun-utan-matchi':
      return 'Kommunbokning – inte bokad i MATCHi'
    case 'conflict':
      return 'Konflikt – medlemmens tid behövs för kommunen'
    case 'member':
      return 'Medlemsbokning'
    default:
      return 'Ledig'
  }
}

/** Blockets tid som text. */
function blockTime(block: Block): string {
  return `${formatTime(new Date(block.start).toISOString())}–${formatTime(new Date(block.end).toISOString())}`
}

/** Om kommunbokningen avbokats manuellt via stk. */
function isManuallyCancelled(appointment: Appointment, court: CourtMapping | undefined): boolean {
  return localBookings.value.some(
    (booking) =>
      booking.kommun_appointment_id === appointment.id &&
      booking.status === 'manually_cancelled' &&
      (court === undefined || booking.matchi_court_id === court.matchi_court_id),
  )
}

/** MATCHi-banan som en kommunbokning hör till. */
function courtFor(appointment: Appointment): CourtMapping | undefined {
  const location = appointment.location.trim().toLowerCase()

  const byName = courtMappings.value.find(
    (mapping) => mapping.kommun_resource_name.trim().toLowerCase() === location,
  )
  if (byName) {
    return byName
  }

  const resourceIds = appointment.resources.map((resource) => resource.id)

  return courtMappings.value.find((mapping) => resourceIds.includes(mapping.kommun_resource_id))
}

/** Kommunbokningar i dygnet som ännu inte är bokade i MATCHi. */
const pendingAppointments = computed(() =>
  appointments.value
    .filter((appointment) => !isBookedInSchedule(appointment))
    .sort((a, b) => new Date(a.start).getTime() - new Date(b.start).getTime()),
)

/**
 * Blocken för de kommunbokningar som saknas i MATCHi.
 *
 * De ritas på den mappade banans rad (eller på en egen rad när resursen
 * saknar koppling), i en egen färg, så att de syns i dagsvyn i stället för i
 * en lista under schemat.
 */
const pendingBlocks = computed<Block[]>(() =>
  pendingAppointments.value.map((appointment) => {
    const court = courtFor(appointment)
    const manuallyCancelled = isManuallyCancelled(appointment, court)
    const { customer, comment } = splitLabel(
      appointment.description || appointment.location || 'Kommunbokning',
    )

    return {
      start: new Date(appointment.start).getTime(),
      end: new Date(appointment.end).getTime(),
      court: court?.matchi_court_name ?? appointment.location,
      kind: 'kommun-utan-matchi',
      label: manuallyCancelled ? `Manuellt avbokad · ${customer}` : customer,
      comment,
      appointment,
      manuallyCancelled,
    }
  }),
)

/** De obokade kommunbokningarna, grupperade per bana. */
const pendingByCourt = computed(() => {
  const map = new Map<string, Block[]>()

  for (const block of pendingBlocks.value) {
    const key = courtKey(block.court)
    const existing = map.get(key)
    if (existing) {
      existing.push(block)
    } else {
      map.set(key, [block])
    }
  }

  return map
})

/** MATCHis boknings-id:n som finns i dygnets schema. */
const scheduleBookingIDs = computed(() => {
  const ids = new Set<string>()

  for (const slot of slots.value) {
    if (!slot.free && slot.booking_id) {
      ids.add(slot.booking_id)
    }
  }

  return ids
})

/**
 * Om kommunbokningen är bokad i MATCHi.
 *
 * Två saker räknas som bokad: att speglingen i `bookings` pekar på en bokning
 * som finns i dygnets schema (samma sanning som kalenderns gröna block), eller
 * att en bokad tid på den mappade banan överlappar bokningen. Schemat är
 * sanningen för vad som är bokat i MATCHi, oavsett om bokningen skapades av
 * synkroniseringen eller för hand.
 */
function isBookedInSchedule(appointment: Appointment): boolean {
  const synced = localBookings.value.some(
    (booking) =>
      booking.kommun_appointment_id === appointment.id &&
      booking.status === 'synced' &&
      booking.matchi_booking_id !== undefined &&
      scheduleBookingIDs.value.has(booking.matchi_booking_id),
  )
  if (synced) {
    return true
  }

  const court = courtFor(appointment)
  if (court === undefined) {
    return false
  }

  const start = new Date(appointment.start).getTime()
  const end = new Date(appointment.end).getTime()
  const key = courtKey(court.matchi_court_name)

  return slots.value.some(
    (slot) =>
      courtKey(slot.court_name) === key &&
      !slot.free &&
      new Date(slot.start).getTime() < end &&
      new Date(slot.end).getTime() > start,
  )
}

function hasConflict(appointment: Appointment): boolean {
  return localBookings.value.some(
    (booking) => booking.kommun_appointment_id === appointment.id && booking.status === 'conflict',
  )
}

function canBookInMatchi(appointment: Appointment): boolean {
  if (isBookedInSchedule(appointment) || hasConflict(appointment)) {
    return false
  }

  if (courtFor(appointment) === undefined) {
    return false
  }

  return new Date(appointment.start).getTime() > Date.now()
}

function isBooking(appointment: Appointment): boolean {
  return bookingInProgress.value.has(appointment.id)
}

function bookingError(appointment: Appointment): string | undefined {
  return bookingErrors.value.get(appointment.id)
}

/** Bokar en kommunbokning i MATCHi och laddar om dygnet. */
async function bookInMatchi(appointment: Appointment): Promise<void> {
  const court = courtFor(appointment)
  if (court === undefined) {
    return
  }

  bookingInProgress.value = new Set(bookingInProgress.value).add(appointment.id)
  const cleared = new Map(bookingErrors.value)
  cleared.delete(appointment.id)
  bookingErrors.value = cleared

  try {
    await linkMatchiBooking({
      appointment_id: appointment.id,
      start: appointment.start,
      end: appointment.end,
      matchi_court_id: court.matchi_court_id,
    })

    await load()
    selected.value = null
  } catch (cause: unknown) {
    const message =
      cause && typeof cause === 'object' && 'data' in cause
        ? ((cause as { data?: { error?: string } }).data?.error ?? '')
        : ''

    const updated = new Map(bookingErrors.value)
    updated.set(appointment.id, message !== '' ? message : 'Kunde inte boka tiden i MATCHi.')
    bookingErrors.value = updated
  } finally {
    const pending = new Set(bookingInProgress.value)
    pending.delete(appointment.id)
    bookingInProgress.value = pending
  }
}

async function load(): Promise<void> {
  loading.value = true
  error.value = null

  try {
    const [schedule, appointmentResponse] = await Promise.all([
      fetchMatchiSlots(date.value),
      // Klienten skickar periodens sista dag som dagen efter (API:t är
      // exklusivt), så bara dygnets datum skickas in.
      fetchAppointments(date.value, date.value),
    ])

    slots.value = schedule.slots
    appointments.value = appointmentResponse.appointments
    loaded.value = true
  } catch (cause: unknown) {
    error.value =
      cause && typeof cause === 'object' && 'data' in cause
        ? ((cause as { data?: { error?: string } }).data?.error ?? '')
        : cause instanceof Error
          ? cause.message
          : 'Kunde inte hämta schemat.'

    slots.value = []
    appointments.value = []
  } finally {
    loading.value = false
  }

  await Promise.all([loadLocalBookings(), loadConflicts(), loadCourtMappings()])
}

async function loadLocalBookings(): Promise<void> {
  try {
    localBookings.value = await fetchLocalBookings(date.value, date.value)
  } catch {
    localBookings.value = []
  }
}

async function loadConflicts(): Promise<void> {
  try {
    conflicts.value = await fetchConflicts()
  } catch {
    conflicts.value = []
  }
}

async function loadCourtMappings(): Promise<void> {
  try {
    courtMappings.value = await fetchCourtMappings()
  } catch {
    courtMappings.value = []
  }
}

function step(days: number): void {
  date.value = addDays(date.value, days)
  syncQuery()
  void load()
}

/** Speglar valt datum i adressen. */
function syncQuery(): void {
  void router.replace({ query: { ...route.query, date: date.value } })
}

function goToday(): void {
  date.value = todayInStockholm()
  syncQuery()
  void load()
}

function closeOnEscape(event: KeyboardEvent): void {
  if (event.key !== 'Escape' || cancelling.value) {
    return
  }

  if (cancelConfirmOpen.value) {
    closeCancelConfirm()
    return
  }

  closeSelected()
}

onMounted(() => {
  syncQuery()
  void load()
  window.addEventListener('keydown', closeOnEscape)
})

onUnmounted(() => {
  window.removeEventListener('keydown', closeOnEscape)
})
</script>

<template>
  <main class="page">
    <header class="page__header">
      <h1>Bokningar</h1>
      <p class="page__lead">
        Ett dygn i taget, en rad per bana. Schemat läses från MATCHi och
        kommunens bokningar från Actor Smartbook.
      </p>
    </header>

    <section class="panel">
      <div class="toolbar">
        <button type="button" class="button" :disabled="loading" aria-label="Föregående dygn" @click="step(-1)">
          ‹
        </button>

        <label class="field">
          <span class="field__label">Dygn</span>
          <input
            v-model="date"
            type="date"
            class="field__input"
            :disabled="loading"
            @change="syncQuery(); load()"
          />
        </label>

        <button type="button" class="button" :disabled="loading" aria-label="Nästa dygn" @click="step(1)">
          ›
        </button>

        <button type="button" class="button" :disabled="loading" @click="goToday">Idag</button>

        <span class="toolbar__day">{{ formatDay(date) }}</span>

        <button type="button" class="button" :disabled="loading" @click="load">
          {{ loading ? 'Läser MATCHi…' : 'Uppdatera' }}
        </button>
      </div>

      <p v-if="error" class="notice notice--error">{{ error }}</p>
      <p v-else-if="loading" class="notice">Läser schemat för dygnet från MATCHi – det tar några sekunder.</p>

      <ul class="legend">
        <li><span class="swatch swatch--kommun"></span> Kommunbokning</li>
        <li><span class="swatch swatch--kommun-utan-matchi"></span> Kommunbokning utan MATCHi-bokning</li>
        <li><span class="swatch swatch--member"></span> Medlemsbokning</li>
        <li><span class="swatch swatch--removed"></span> Borttagen kund</li>
        <li><span class="swatch swatch--conflict"></span> Konflikt</li>
        <li><span class="swatch swatch--free"></span> Ledig</li>
      </ul>
    </section>

    <section v-if="loaded && courtRows.length > 0" class="panel panel--grid">
      <div class="ruler">
        <div class="ruler__court"></div>
        <div class="ruler__track">
          <span
            v-for="mark in hourMarks"
            :key="mark.time"
            class="ruler__mark"
            :style="{ left: `${((mark.time - axis.start) / (axis.end - axis.start)) * 100}%` }"
          >
            {{ mark.label }}
          </span>
        </div>
      </div>

      <div v-for="row in courtRows" :key="row.court" class="row">
        <div class="row__court" :title="row.court">{{ row.court }}</div>
        <div class="row__track">
          <div
            v-for="(block, index) in row.blocks"
            :key="index"
            class="block"
            :class="[
              `block--${block.kind}`,
              { 'block--clickable': block.kind !== 'free', 'block--removed': isRemovedCustomer(block) },
            ]"
            :style="blockStyle(block)"
            :title="`${block.label} · ${blockTime(block)}`"
            :role="block.kind === 'free' ? undefined : 'button'"
            :tabindex="block.kind === 'free' ? undefined : 0"
            @click="selectBlock(block)"
            @keydown.enter.prevent="selectBlock(block)"
            @keydown.space.prevent="selectBlock(block)"
          >
            <span v-if="block.kind !== 'free'" class="block__label">{{ block.label }}</span>
          </div>

          <div
            v-for="block in row.pending"
            :key="`pending-${block.appointment?.id}`"
            class="block block--kommun-utan-matchi block--clickable"
            :style="blockStyle(block)"
            :title="`${block.label} · ${blockTime(block)}`"
            role="button"
            tabindex="0"
            @click="selectBlock(block)"
            @keydown.enter.prevent="selectBlock(block)"
            @keydown.space.prevent="selectBlock(block)"
          >
            <span class="block__label">{{ block.label }}</span>
          </div>
        </div>
      </div>
    </section>

    <ConflictQueue @changed="load" />

    <div v-if="selected" class="modal" @click.self="closeSelected">
      <div class="modal__card" role="dialog" aria-modal="true" aria-label="Bokningsdetaljer">
        <header class="modal__head">
          <h2 class="modal__title">{{ selected.label }}</h2>
          <button type="button" class="modal__close" aria-label="Stäng" @click="closeSelected">×</button>
        </header>

        <dl class="modal__facts">
          <dt>Bana</dt>
          <dd>{{ selected.court }}</dd>

          <dt>Tid</dt>
          <dd>{{ blockTime(selected) }}</dd>

          <dt>Typ</dt>
          <dd>{{ selected.manuallyCancelled ? 'Manuellt avbokad' : kindLabel(selected.kind) }}</dd>

          <template v-if="selected.comment">
            <dt>Kommentar</dt>
            <dd>{{ selected.comment }}</dd>
          </template>

          <template v-if="selected.bookingId">
            <dt>MATCHi-bokning</dt>
            <dd>{{ selected.bookingId }}</dd>
          </template>

          <template v-if="selected.slotId">
            <dt>MATCHi-länk</dt>
            <dd>
              <a
                :href="matchiBookingUrl(selected.slotId)"
                class="modal__link"
                target="_blank"
                rel="noopener noreferrer"
              >
                Öppna i MATCHi ↗
              </a>
            </dd>
          </template>

          <template v-if="selected.title">
            <dt>Titel i MATCHi</dt>
            <dd>{{ selected.title }}</dd>
          </template>

          <template v-if="selected.appointment">
            <dt>Kommunbokning</dt>
            <dd>#{{ selected.appointment.id }}</dd>

            <dt>Resurs</dt>
            <dd>{{ selected.appointment.location }}</dd>

            <dt>Beskrivning</dt>
            <dd>{{ selected.appointment.description || '—' }}</dd>

            <dt>Återkommande</dt>
            <dd>{{ selected.appointment.recurring ? 'Ja' : 'Nej' }}</dd>
          </template>
        </dl>

        <footer v-if="selected.kind === 'kommun-utan-matchi' && selected.appointment" class="modal__foot">
          <span v-if="hasConflict(selected.appointment)" class="badge badge--conflict">Konflikt i MATCHi</span>

          <button
            v-else-if="canBookInMatchi(selected.appointment)"
            type="button"
            class="button button--matchi"
            :disabled="isBooking(selected.appointment)"
            @click="bookInMatchi(selected.appointment)"
          >
            {{ isBooking(selected.appointment) ? 'Bokar…' : 'Boka i MATCHi' }}
          </button>

          <span v-else class="badge badge--muted">Kan inte bokas automatiskt</span>

          <span v-if="bookingError(selected.appointment)" class="modal__error">
            {{ bookingError(selected.appointment) }}
          </span>
        </footer>

        <footer v-if="selected.slotId" class="modal__foot">
          <button type="button" class="button button--danger" @click="requestCancel">Avboka i MATCHi</button>
        </footer>
      </div>
    </div>

    <div v-if="selected && cancelConfirmOpen" class="modal modal--confirm" @click.self="closeCancelConfirm">
      <div class="modal__card" role="alertdialog" aria-modal="true" aria-label="Bekräfta avbokning">
        <header class="modal__head">
          <h2 class="modal__title">Avboka bokning?</h2>
        </header>

        <p class="confirm__text">
          {{ selected.label }} på {{ selected.court }}, {{ blockTime(selected) }}, avbokas i MATCHi.
        </p>
        <p class="confirm__hint">
          <template v-if="selected.kind === 'kommun'">
            Kommunens bokningssystem påverkas inte. Bokningen markeras som manuellt avbokad och synkas inte
            tillbaka.
          </template>
          <template v-else>Kommunens bokningssystem påverkas inte.</template>
          Eventuell betalning återbetalas och inget meddelande skickas till kunden.
        </p>

        <span v-if="cancelError" class="modal__error">{{ cancelError }}</span>

        <footer class="modal__foot">
          <button type="button" class="button" :disabled="cancelling" @click="closeCancelConfirm">Avbryt</button>
          <button type="button" class="button button--danger" :disabled="cancelling" @click="confirmCancel">
            {{ cancelling ? 'Avbokar…' : 'Avboka' }}
          </button>
        </footer>
      </div>
    </div>
  </main>
</template>

<style scoped>
.page {
  max-width: 72rem;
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
  letter-spacing: -0.01em;
}

.page__lead {
  margin: 0 0 1.5rem;
  color: var(--color-muted);
}

.panel {
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  padding: 1.25rem;
  margin-bottom: 1.25rem;
  box-shadow: var(--shadow);
}

.panel--grid {
  overflow-x: auto;
}

.toolbar {
  display: flex;
  align-items: flex-end;
  gap: 0.75rem;
  flex-wrap: wrap;
}

.toolbar__day {
  margin-left: auto;
  color: var(--color-primary);
  font-family: var(--font-heading);
  font-weight: 600;
  text-transform: capitalize;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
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
}

.field__input:focus {
  border-color: var(--color-accent);
  outline: 2px solid var(--color-accent-soft);
  outline-offset: 0;
}

.button {
  padding: 0.45rem 0.85rem;
  border: 1px solid var(--color-border-strong);
  border-radius: var(--radius-sm);
  background: var(--color-surface);
  color: var(--color-primary);
  font: inherit;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.button:hover:not(:disabled) {
  background: var(--color-accent-soft);
  border-color: var(--color-accent);
}

.button:disabled {
  opacity: 0.6;
  cursor: progress;
}

.button--danger {
  border-color: var(--color-danger);
  color: var(--color-danger);
}

.button--danger:hover:not(:disabled) {
  background: var(--color-danger-bg);
  border-color: var(--color-danger);
}

.notice {
  margin: 0.75rem 0 0;
  padding: 0.6rem 0.75rem;
  border-radius: var(--radius-sm);
  background: var(--color-accent-soft);
  color: var(--color-primary);
}

.notice--error {
  background: var(--color-danger-bg);
  color: var(--color-danger);
}

.legend {
  display: flex;
  flex-wrap: wrap;
  gap: 1rem;
  margin: 1rem 0 0;
  padding: 0;
  list-style: none;
  font-size: 0.8125rem;
  color: var(--color-muted);
}

.legend li {
  display: flex;
  align-items: center;
  gap: 0.35rem;
}

.swatch {
  width: 0.85rem;
  height: 0.85rem;
  border-radius: 0.2rem;
  border: 1px solid rgba(0, 0, 0, 0.1);
}

.swatch--kommun {
  background: #bbf7d0;
}

.swatch--kommun-utan-matchi {
  background: #fde68a;
}

.swatch--member {
  background: #e2e8f0;
}

.swatch--removed {
  background: #d4d4d8;
}

.swatch--conflict {
  background: #fecaca;
}

.swatch--free {
  background: #fff;
}

.ruler {
  display: flex;
  min-width: 48rem;
  margin-bottom: 0.35rem;
}

.ruler__court {
  width: 12rem;
  flex: none;
}

.ruler__track {
  position: relative;
  flex: 1;
  height: 1.1rem;
  border-bottom: 1px solid var(--color-border);
}

.ruler__mark {
  position: absolute;
  top: 0;
  transform: translateX(-50%);
  font-size: 0.7rem;
  color: var(--color-muted);
}

.row {
  display: flex;
  align-items: stretch;
  min-width: 48rem;
  border-bottom: 1px solid #e9eff7;
}

.row__court {
  width: 12rem;
  flex: none;
  padding: 0.55rem 0.5rem 0.55rem 0;
  color: var(--color-primary);
  font-weight: 600;
  font-size: 0.85rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.row__track {
  position: relative;
  flex: 1;
  height: 2.4rem;
  background: repeating-linear-gradient(
    to right,
    #fff 0,
    #fff calc(100% / 16 - 1px),
    #eef3fa calc(100% / 16 - 1px),
    #eef3fa calc(100% / 16)
  );
}

.block {
  position: absolute;
  top: 0.25rem;
  bottom: 0.25rem;
  border-radius: 0.3rem;
  overflow: hidden;
  font-size: 0.7rem;
  line-height: 1.9rem;
  white-space: nowrap;
  padding: 0 0.3rem;
  box-sizing: border-box;
}

.block__label {
  text-overflow: ellipsis;
  overflow: hidden;
  display: block;
}

.block--free {
  background: transparent;
}

.block--clickable {
  cursor: pointer;
}

.block--clickable:hover {
  filter: brightness(0.96);
}

.block--clickable:focus-visible {
  outline: 2px solid var(--color-accent);
  outline-offset: 1px;
}

.modal {
  position: fixed;
  inset: 0;
  background: rgba(10, 26, 92, 0.5);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1.25rem;
  z-index: 50;
}

.modal--confirm {
  z-index: 60;
  background: rgba(10, 26, 92, 0.35);
}

.modal__card {
  background: var(--color-surface);
  border-radius: var(--radius);
  padding: 1.25rem 1.5rem;
  width: min(28rem, 100%);
  box-shadow: 0 20px 45px rgba(10, 26, 92, 0.35);
}

.modal__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem;
  margin-bottom: 0.75rem;
}

.modal__title {
  margin: 0;
  color: var(--color-primary);
  font-family: var(--font-heading);
  font-size: 1.15rem;
  font-weight: 600;
}

.modal__close {
  border: none;
  background: transparent;
  font-size: 1.4rem;
  line-height: 1;
  cursor: pointer;
  color: var(--color-muted);
}

.modal__close:hover {
  color: var(--color-primary);
}

.modal__facts {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 0.35rem 1rem;
  margin: 0;
}

.modal__facts dt {
  font-weight: 600;
  color: var(--color-muted);
}

.modal__facts dd {
  margin: 0;
  word-break: break-word;
}

.modal__link {
  color: var(--color-primary);
  font-weight: 600;
  text-decoration: underline;
}

.modal__foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.6rem;
  margin-top: 1rem;
  padding-top: 0.9rem;
  border-top: 1px solid var(--color-border);
}

.modal__error {
  margin: 0;
  color: var(--color-danger);
  font-size: 0.8rem;
}

.confirm__text {
  margin: 0 0 0.5rem;
}

.confirm__hint {
  margin: 0;
  color: var(--color-muted);
  font-size: 0.85rem;
}

.block--kommun {
  background: #bbf7d0;
  color: #14532d;
  border: 1px solid #86efac;
}

.block--kommun-utan-matchi {
  background: #fde68a;
  color: #78350f;
  border: 1px dashed #d97706;
  z-index: 1;
}

.block--member {
  background: #e2e8f0;
  color: #334155;
  border: 1px solid #cbd5e1;
}

.block--removed {
  background: #d4d4d8;
  color: #52525b;
  border: 1px solid #a1a1aa;
}

.block--conflict {
  background: #fecaca;
  color: #7f1d1d;
  border: 1px solid #fca5a5;
}

.button--matchi {
  border-color: #15803d;
  color: #15803d;
  border-radius: 999px;
  padding: 0.15rem 0.65rem;
  font-size: 0.75rem;
}

.badge {
  padding: 0.1rem 0.5rem;
  border-radius: 999px;
  font-size: 0.75rem;
  white-space: nowrap;
}

.badge--conflict {
  background: #fee2e2;
  color: #b91c1c;
}

.badge--muted {
  background: var(--color-primary-soft);
  color: var(--color-muted);
}
</style>
