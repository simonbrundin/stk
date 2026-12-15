<script setup lang="ts">
// Startskärmen är borttagen. I appen är /bookings förstasidan; på GitHub
// Pages (den statiska lunchsajten) finns bara /lunch, så roten går dit.
const config = useRuntimeConfig()
const target = config.public.pagesBuild ? '/lunch' : '/bookings'

await navigateTo(target, { replace: true })
</script>

<template>
  <div />
</template>
