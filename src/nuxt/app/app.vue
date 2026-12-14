<template>
  <div>
    <NuxtRouteAnnouncer />
    <nav v-if="!isStandalone" class="nav">
      <NuxtLink to="/">Start</NuxtLink>
      <NuxtLink to="/bookings">Bokningar</NuxtLink>
      <NuxtLink to="/konflikter">Konflikter</NuxtLink>
      <NuxtLink to="/installningar">Inställningar</NuxtLink>
      <NuxtLink to="/historik">Historik</NuxtLink>
      <a v-if="me?.authenticated" href="/logout" class="nav__logout">Logga ut</a>
      <NuxtLink to="/lunch">Lunch</NuxtLink>
    </nav>
    <NuxtPage />
  </div>
</template>

<script setup lang="ts">
import { fetchMe } from '~/composables/useMe'
import type { Me } from '~/composables/useMe'

// Lunchsidan är en fristående meny (designad som ett affisch) och ska inte
// visa appens navigation.
const route = useRoute()
const isStandalone = computed(() => route.path.replace(/\/$/, '') === '/lunch')

/** Inloggad användare, om gatewayen har satt en session. */
const me = ref<Me | null>(null)

onMounted(async () => {
  try {
    me.value = await fetchMe()
  } catch {
    me.value = null
  }
})
</script>

<style scoped>
.nav {
  display: flex;
  gap: 1rem;
  padding: 0.75rem 1.25rem;
  border-bottom: 1px solid var(--color-border, #e2e8f0);
}

.nav a {
  color: var(--color-muted, #64748b);
  text-decoration: none;
  font-weight: 500;
}

.nav a.router-link-active {
  color: var(--color-accent, #2563eb);
}

.nav__logout {
  margin-left: auto;
}
</style>
