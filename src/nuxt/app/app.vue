<template>
  <div :class="{ 'app-shell': !isStandalone }">
    <NuxtRouteAnnouncer />
    <nav v-if="!isStandalone" class="nav">
      <NuxtLink to="/bookings" class="nav__brand">STK</NuxtLink>
      <NuxtLink to="/bookings">
        Bokningar
        <span v-if="pendingCount > 0" class="nav__badge">{{ pendingCount }}</span>
      </NuxtLink>
      <NuxtLink to="/installningar">Inställningar</NuxtLink>
      <NuxtLink to="/historik">Historik</NuxtLink>
      <NuxtLink to="/lunch">Lunch</NuxtLink>
      <a v-if="me?.authenticated" href="/logout" class="nav__logout">Logga ut</a>
    </nav>
    <NuxtPage />
  </div>
</template>

<script setup lang="ts">
import { fetchMe } from '~/composables/useMe'
import type { Me } from '~/composables/useMe'
import { usePendingConflictCount } from '~/composables/usePendingConflictCount'

// Lunchsidan är en fristående meny (designad som ett affisch) och ska inte
// visa appens navigation.
const route = useRoute()
const isStandalone = computed(() => route.path.replace(/\/$/, '') === '/lunch')

/** Inloggad användare, om gatewayen har satt en session. */
const me = ref<Me | null>(null)

/** Antal konflikter som väntar på beslut - visas som badge på Bokningar. */
const { pendingCount, refreshPendingConflictCount } = usePendingConflictCount()

onMounted(async () => {
  void refreshPendingConflictCount()

  try {
    me.value = await fetchMe()
  } catch {
    me.value = null
  }
})

// Uppdatera räknaren när man byter sida (t.ex. tillbaka till Bokningar).
watch(
  () => route.path,
  () => {
    if (!isStandalone.value) {
      void refreshPendingConflictCount()
    }
  },
)
</script>

<style scoped>
.nav {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.15rem;
  padding: 0.4rem 1.25rem;
  background: var(--color-primary);
  color: var(--color-white);
  box-shadow: 0 2px 10px rgba(10, 26, 92, 0.25);
}

.nav a.nav__brand,
.nav a.nav__brand:hover,
.nav a.nav__brand.router-link-active {
  margin-right: 1.25rem;
  padding: 0.5rem 0;
  background: transparent;
  border-radius: 0;
  color: var(--color-white);
  font-family: var(--font-heading);
  font-size: 1.125rem;
  font-weight: 800;
  letter-spacing: 0.04em;
  text-decoration: none;
}

.nav a {
  padding: 0.45rem 0.75rem;
  border-radius: var(--radius-sm);
  color: rgba(255, 255, 255, 0.82);
  font-family: var(--font-body);
  font-size: 0.9375rem;
  font-weight: 500;
  letter-spacing: 0.01em;
  text-decoration: none;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.nav a:hover {
  background: rgba(31, 115, 188, 0.35);
  color: var(--color-white);
  text-decoration: none;
}

.nav a.router-link-active {
  background: var(--color-accent);
  color: var(--color-white);
}

.nav__logout {
  margin-left: auto;
}

.nav__badge {
  display: inline-block;
  margin-left: 0.35rem;
  padding: 0.05rem 0.45rem;
  border-radius: 999px;
  background: var(--color-white);
  color: var(--color-primary);
  font-size: 0.7rem;
  font-weight: 700;
  line-height: 1.5;
  vertical-align: middle;
}
</style>
